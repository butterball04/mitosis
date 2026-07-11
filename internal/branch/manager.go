package branch

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/butterball04/mitosis/internal/connector"
	"github.com/butterball04/mitosis/internal/zfs"
)

type Branch struct {
	Name               string            `json:"name"`
	Host               string            `json:"host"`
	Port               int               `json:"port"`
	User               string            `json:"user"`
	Snapshot           string            `json:"snapshot"`
	DesiredStatus      string            `json:"desired_status"`
	ActualStatus       string            `json:"actual_status"`
	DataDir            string            `json:"data_dir"`
	ZFSDataset         string            `json:"zfs_dataset"`
	ContainerID        string            `json:"container_id"`
	CreatedAt          time.Time         `json:"created_at"`
	ExpiresAt          time.Time         `json:"expires_at,omitempty"`
	LastActivity       time.Time         `json:"last_activity"`
	DiskUsage          uint64            `json:"disk_usage_bytes"`
	Credentials        BranchCredentials `json:"-"`
	CredentialsPending bool              `json:"credentials_pending"`
}

type ManagerConfig struct {
	PortRangeStart     int
	PortRangeEnd       int
	MaxBranches        int
	DefaultZFSQuota    string
	DefaultTTL         time.Duration
	RequiredPrefix     string
	AdvertiseAddress   string
	StateFile          string
	IdleTimeoutMinutes int
}

type CreateOptions struct {
	TTL *time.Duration
}

type Manager struct {
	zfs               zfs.Manager
	runtime           connector.BranchRuntime
	config            ManagerConfig
	branches          map[string]*Branch
	sync              SyncState
	mu                sync.RWMutex
	portPool          *PortPool
	activeConnections func(string) int64
}

// SetActiveConnectionCounter installs the proxy-owned per-branch connection
// counter used by idle suspension. Passing nil restores the runtime fallback.
func (mgr *Manager) SetActiveConnectionCounter(counter func(string) int64) {
	mgr.mu.Lock()
	mgr.activeConnections = counter
	mgr.mu.Unlock()
}

func NewManager(z zfs.Manager, runtime connector.BranchRuntime, cfg ManagerConfig) *Manager {
	return &Manager{
		zfs:      z,
		runtime:  runtime,
		config:   cfg,
		branches: make(map[string]*Branch),
		portPool: NewPortPool(cfg.PortRangeStart, cfg.PortRangeEnd),
		sync:     SyncState{Phase: SyncPhaseIdle},
	}
}

func (mgr *Manager) AdvertiseAddress() string {
	return mgr.config.AdvertiseAddress
}

func (mgr *Manager) MaxBranches() int {
	return mgr.config.MaxBranches
}

func (mgr *Manager) IdleTimeoutMinutes() int {
	return mgr.config.IdleTimeoutMinutes
}

func (mgr *Manager) DefaultTTL() time.Duration {
	return mgr.config.DefaultTTL
}

func (mgr *Manager) RequiredPrefix() string {
	return mgr.config.RequiredPrefix
}

func (mgr *Manager) Create(name string, fromSnapshot string, options ...CreateOptions) (*Branch, error) {
	if err := ValidateName(name); err != nil {
		return nil, fmt.Errorf("invalid branch name: %w", err)
	}
	if mgr.config.RequiredPrefix != "" && !strings.HasPrefix(name, mgr.config.RequiredPrefix) && !isInternalBranchName(name) {
		return nil, fmt.Errorf("branch name %q must start with required prefix %q", name, mgr.config.RequiredPrefix)
	}

	mgr.mu.Lock()

	if _, exists := mgr.branches[name]; exists {
		mgr.mu.Unlock()
		return nil, fmt.Errorf("branch %q already exists", name)
	}

	if len(mgr.branches) >= mgr.config.MaxBranches {
		mgr.mu.Unlock()
		return nil, fmt.Errorf("max branches (%d) reached", mgr.config.MaxBranches)
	}

	snapshot := fromSnapshot
	if snapshot == "" {
		var err error
		snapshot, err = mgr.zfs.GetLatestSnapshot()
		if err != nil {
			mgr.mu.Unlock()
			return nil, fmt.Errorf("get latest snapshot: %w", err)
		}
	}

	port, err := mgr.portPool.Allocate()
	if err != nil {
		mgr.mu.Unlock()
		return nil, fmt.Errorf("allocate port: %w", err)
	}

	dataDir, err := mgr.zfs.CreateBranch(snapshot, name)
	if err != nil {
		mgr.portPool.Release(port)
		mgr.mu.Unlock()
		return nil, fmt.Errorf("create zfs branch: %w", err)
	}

	if mgr.config.DefaultZFSQuota != "" {
		if err := mgr.zfs.SetQuota(name, mgr.config.DefaultZFSQuota); err != nil {
			mgr.zfs.DestroyBranch(name)
			mgr.portPool.Release(port)
			mgr.mu.Unlock()
			return nil, fmt.Errorf("set zfs quota: %w", err)
		}
	}

	creds, err := GenerateCredentials()
	if err != nil {
		mgr.zfs.DestroyBranch(name)
		mgr.portPool.Release(port)
		mgr.mu.Unlock()
		return nil, fmt.Errorf("generate credentials: %w", err)
	}

	instance, err := mgr.runtime.CreateBranch(context.TODO(), connector.CreateBranchRequest{
		BranchName: name,
		DataDir:    dataDir,
		Port:       port,
		Password:   creds.Password,
	})
	if err != nil {
		mgr.zfs.DestroyBranch(name)
		mgr.portPool.Release(port)
		mgr.mu.Unlock()
		return nil, fmt.Errorf("start branch runtime: %w", err)
	}

	b := &Branch{
		Name:          name,
		Host:          mgr.config.AdvertiseAddress,
		Port:          port,
		User:          "root",
		Snapshot:      snapshot,
		DesiredStatus: "running",
		ActualStatus:  "running",
		DataDir:       dataDir,
		ZFSDataset:    "mitosis-pool/branches/" + name,
		ContainerID:   instance.ContainerID,
		CreatedAt:     time.Now(),
		LastActivity:  time.Now(),
		Credentials:   creds,
	}
	if ttl := mgr.effectiveTTL(options...); ttl > 0 {
		b.ExpiresAt = b.CreatedAt.Add(ttl)
	}

	mgr.branches[name] = b
	mgr.mu.Unlock()

	if err := mgr.PersistState(); err != nil {
		return b, fmt.Errorf("persist state after create: %w", err)
	}

	return b, nil
}

func (mgr *Manager) effectiveTTL(options ...CreateOptions) time.Duration {
	if len(options) > 0 && options[0].TTL != nil {
		return *options[0].TTL
	}
	return mgr.config.DefaultTTL
}

func isInternalBranchName(name string) bool {
	return strings.HasPrefix(name, "verify-")
}

func (mgr *Manager) Delete(name string) error {
	mgr.mu.Lock()

	b, exists := mgr.branches[name]
	if !exists {
		mgr.mu.Unlock()
		return nil
	}

	if err := mgr.runtime.DeleteBranch(context.TODO(), name); err != nil {
		mgr.mu.Unlock()
		return fmt.Errorf("delete branch runtime: %w", err)
	}
	if err := mgr.zfs.DestroyBranch(name); err != nil {
		mgr.mu.Unlock()
		return fmt.Errorf("destroy branch storage: %w", err)
	}
	mgr.portPool.Release(b.Port)
	delete(mgr.branches, name)
	mgr.mu.Unlock()

	if err := mgr.PersistState(); err != nil {
		return fmt.Errorf("persist state after delete: %w", err)
	}

	return nil
}

func (mgr *Manager) Get(name string) (*Branch, error) {
	mgr.mu.RLock()
	b, exists := mgr.branches[name]
	mgr.mu.RUnlock()
	if !exists {
		return nil, fmt.Errorf("branch %q not found", name)
	}
	return mgr.branchWithUsage(b), nil
}

func (mgr *Manager) List() ([]*Branch, error) {
	mgr.mu.RLock()
	list := make([]*Branch, 0, len(mgr.branches))
	for _, b := range mgr.branches {
		list = append(list, b)
	}
	mgr.mu.RUnlock()

	result := make([]*Branch, 0, len(list))
	for _, b := range list {
		result = append(result, mgr.branchWithUsage(b))
	}
	return result, nil
}

func (mgr *Manager) branchWithUsage(b *Branch) *Branch {
	copy := *b
	if mgr.zfs != nil {
		if usage, err := mgr.zfs.GetBranchDiskUsage(b.Name); err == nil {
			copy.DiskUsage = usage
		}
	}
	return &copy
}

func (mgr *Manager) Suspend(name string) error {
	mgr.mu.Lock()

	b, exists := mgr.branches[name]
	if !exists {
		mgr.mu.Unlock()
		return fmt.Errorf("branch %q not found", name)
	}

	if err := mgr.runtime.SuspendBranch(context.TODO(), name); err != nil {
		mgr.mu.Unlock()
		return fmt.Errorf("suspend branch: %w", err)
	}

	b.DesiredStatus = "suspended"
	b.ActualStatus = "suspended"
	mgr.mu.Unlock()

	if err := mgr.PersistState(); err != nil {
		return fmt.Errorf("persist state after suspend: %w", err)
	}

	return nil
}

func (mgr *Manager) Resume(name string) error {
	mgr.mu.Lock()

	b, exists := mgr.branches[name]
	if !exists {
		mgr.mu.Unlock()
		return fmt.Errorf("branch %q not found", name)
	}

	// 4.4: If this is a v0 branch with credentials_pending, generate credentials now.
	if b.CredentialsPending {
		creds, err := GenerateCredentials()
		if err != nil {
			mgr.mu.Unlock()
			return fmt.Errorf("generate credentials for pending branch: %w", err)
		}
		b.Credentials = creds
		b.CredentialsPending = false
	}

	instance, err := mgr.runtime.ResumeBranch(context.TODO(), connector.CreateBranchRequest{
		BranchName: name,
		DataDir:    b.DataDir,
		Port:       b.Port,
		Password:   b.Credentials.Password,
	})
	if err != nil {
		mgr.mu.Unlock()
		return fmt.Errorf("resume branch: %w", err)
	}

	b.ContainerID = instance.ContainerID
	b.DesiredStatus = "running"
	b.ActualStatus = "running"
	b.LastActivity = time.Now()
	mgr.mu.Unlock()

	if err := mgr.PersistState(); err != nil {
		return fmt.Errorf("persist state after resume: %w", err)
	}

	return nil
}

// SetCredentials sets the credentials on a branch. This is used by the
// credential generation pipeline and is also useful for testing.
func (mgr *Manager) SetCredentials(name string, creds BranchCredentials) error {
	mgr.mu.Lock()
	defer mgr.mu.Unlock()

	b, exists := mgr.branches[name]
	if !exists {
		return fmt.Errorf("branch %q not found", name)
	}
	b.Credentials = creds
	b.CredentialsPending = false
	return nil
}

// MarkCredentialsPending sets the CredentialsPending flag on a branch.
// This is used during v0 → v1 migration and testing.
func (mgr *Manager) MarkCredentialsPending(name string) error {
	mgr.mu.Lock()
	defer mgr.mu.Unlock()

	b, exists := mgr.branches[name]
	if !exists {
		return fmt.Errorf("branch %q not found", name)
	}
	b.CredentialsPending = true
	return nil
}

// SyncState returns a copy of the current sync state.
func (mgr *Manager) SyncState() SyncState {
	mgr.mu.RLock()
	defer mgr.mu.RUnlock()
	return mgr.sync
}

// SyncStatePtr returns a pointer to the internal SyncState for use by the
// SyncManager. Callers must coordinate access with the Manager's own locking
// (the SyncManager serialises writes with its own mutex and calls PersistState
// after each transition).
func (mgr *Manager) SyncStatePtr() *SyncState {
	return &mgr.sync
}

// IsBranchReady reports whether the branch runtime is ready to accept connections.
func (mgr *Manager) IsBranchReady(ctx context.Context, name string) bool {
	mgr.mu.RLock()
	defer mgr.mu.RUnlock()

	if mgr.runtime == nil {
		return false
	}
	if _, exists := mgr.branches[name]; !exists {
		return false
	}
	return mgr.runtime.IsBranchReady(ctx, name)
}

// ListSnapshots returns the list of ZFS snapshots.
func (mgr *Manager) ListSnapshots() ([]SnapshotInfo, error) {
	snaps, err := mgr.zfs.ListSnapshots()
	if err != nil {
		return nil, err
	}
	result := make([]SnapshotInfo, len(snaps))
	for i, s := range snaps {
		result[i] = SnapshotInfo{
			Name:      s.Name,
			CreatedAt: s.Created,
			UsedBytes: s.UsedBytes,
		}
	}
	return result, nil
}

func (mgr *Manager) MonitorIdle(ctx context.Context) {
	ticker := time.NewTicker(60 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			_ = mgr.RunPolicySweep()
		case <-ctx.Done():
			return
		}
	}
}

func (mgr *Manager) RunPolicySweep() error {
	if err := mgr.deleteExpiredBranches(); err != nil {
		return err
	}
	if mgr.checkIdleBranches() {
		if err := mgr.PersistState(); err != nil {
			return fmt.Errorf("persist state after policy sweep: %w", err)
		}
	}
	return nil
}

func (mgr *Manager) deleteExpiredBranches() error {
	now := time.Now()

	mgr.mu.RLock()
	expired := make([]string, 0)
	for name, b := range mgr.branches {
		if !b.ExpiresAt.IsZero() && !b.ExpiresAt.After(now) {
			expired = append(expired, name)
		}
	}
	mgr.mu.RUnlock()

	for _, name := range expired {
		if err := mgr.Delete(name); err != nil {
			return fmt.Errorf("delete expired branch %q: %w", name, err)
		}
	}

	return nil
}

func (mgr *Manager) checkIdleBranches() bool {
	// idle_timeout_minutes: 0 means idle suspension is disabled
	if mgr.config.IdleTimeoutMinutes <= 0 {
		return false
	}

	mgr.mu.Lock()
	defer mgr.mu.Unlock()

	changed := false
	for name, b := range mgr.branches {
		if b.ActualStatus != "running" {
			continue
		}
		active := 0
		if mgr.activeConnections != nil {
			active = int(mgr.activeConnections(name))
		} else {
			if mgr.runtime == nil {
				continue
			}
			var err error
			active, err = mgr.runtime.GetActiveConnections(context.TODO(), name, b.Port)
			if err != nil {
				continue
			}
		}
		if active == 0 {
			if b.LastActivity.IsZero() {
				b.LastActivity = time.Now()
			}
			if time.Since(b.LastActivity) > time.Duration(mgr.config.IdleTimeoutMinutes)*time.Minute {
				if err := mgr.runtime.SuspendBranch(context.TODO(), name); err != nil {
					continue
				}
				b.DesiredStatus = "suspended"
				b.ActualStatus = "suspended"
				changed = true
			}
		} else {
			b.LastActivity = time.Now()
		}
	}
	return changed
}
