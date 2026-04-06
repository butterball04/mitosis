package branch

import (
	"context"
	"fmt"
	"regexp"
	"sync"
	"time"

	"github.com/butterball04/mitosis/internal/mysql"
	"github.com/butterball04/mitosis/internal/zfs"
)

var validBranchName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]{0,62}$`)

type Branch struct {
	Name          string `json:"name"`
	Host          string `json:"host"`
	Port          int    `json:"port"`
	User          string `json:"user"`
	Snapshot      string `json:"snapshot"`
	DesiredStatus string `json:"desired_status"`
	ActualStatus  string `json:"actual_status"`
	DataDir       string `json:"data_dir"`
	ZFSDataset    string `json:"zfs_dataset"`
	ContainerID   string `json:"container_id"`
	CreatedAt     time.Time `json:"created_at"`
	LastActivity  time.Time `json:"last_activity"`
	DiskUsage     uint64    `json:"disk_usage_bytes"`
}

type ManagerConfig struct {
	PortRangeStart     int
	PortRangeEnd       int
	MaxBranches        int
	DefaultZFSQuota    string
	AdvertiseAddress   string
	StateFile          string
	IdleTimeoutMinutes int
}

type Manager struct {
	zfs      zfs.Manager
	mysql    mysql.Engine
	config   ManagerConfig
	branches map[string]*Branch
	mu       sync.RWMutex
	portPool *PortPool
}

func NewManager(z zfs.Manager, m mysql.Engine, cfg ManagerConfig) *Manager {
	return &Manager{
		zfs:      z,
		mysql:    m,
		config:   cfg,
		branches: make(map[string]*Branch),
		portPool: NewPortPool(cfg.PortRangeStart, cfg.PortRangeEnd),
	}
}

func (mgr *Manager) AdvertiseAddress() string {
	return mgr.config.AdvertiseAddress
}

func (mgr *Manager) MaxBranches() int {
	return mgr.config.MaxBranches
}

func (mgr *Manager) Create(name string, fromSnapshot string) (*Branch, error) {
	if !validBranchName.MatchString(name) {
		return nil, fmt.Errorf("invalid branch name %q: must be alphanumeric with hyphens, 1-63 chars", name)
	}

	mgr.mu.Lock()
	defer mgr.mu.Unlock()

	if _, exists := mgr.branches[name]; exists {
		return nil, fmt.Errorf("branch %q already exists", name)
	}

	if len(mgr.branches) >= mgr.config.MaxBranches {
		return nil, fmt.Errorf("max branches (%d) reached", mgr.config.MaxBranches)
	}

	snapshot := fromSnapshot
	if snapshot == "" {
		var err error
		snapshot, err = mgr.zfs.GetLatestSnapshot()
		if err != nil {
			return nil, fmt.Errorf("get latest snapshot: %w", err)
		}
	}

	port, err := mgr.portPool.Allocate()
	if err != nil {
		return nil, fmt.Errorf("allocate port: %w", err)
	}

	dataDir, err := mgr.zfs.CreateBranch(snapshot, name)
	if err != nil {
		mgr.portPool.Release(port)
		return nil, fmt.Errorf("create zfs branch: %w", err)
	}

	if mgr.config.DefaultZFSQuota != "" {
		if err := mgr.zfs.SetQuota(name, mgr.config.DefaultZFSQuota); err != nil {
			mgr.zfs.DestroyBranch(name)
			mgr.portPool.Release(port)
			return nil, fmt.Errorf("set zfs quota: %w", err)
		}
	}

	instance, err := mgr.mysql.StartBranch(name, dataDir, port)
	if err != nil {
		mgr.zfs.DestroyBranch(name)
		mgr.portPool.Release(port)
		return nil, fmt.Errorf("start mysql: %w", err)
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
	}

	mgr.branches[name] = b
	return b, nil
}

func (mgr *Manager) Delete(name string) error {
	mgr.mu.Lock()
	defer mgr.mu.Unlock()

	b, exists := mgr.branches[name]
	if !exists {
		return fmt.Errorf("branch %q not found", name)
	}

	mgr.mysql.StopBranch(name)
	mgr.zfs.DestroyBranch(name)
	mgr.portPool.Release(b.Port)
	delete(mgr.branches, name)
	return nil
}

func (mgr *Manager) Get(name string) (*Branch, error) {
	mgr.mu.RLock()
	defer mgr.mu.RUnlock()

	b, exists := mgr.branches[name]
	if !exists {
		return nil, fmt.Errorf("branch %q not found", name)
	}
	return b, nil
}

func (mgr *Manager) List() ([]*Branch, error) {
	mgr.mu.RLock()
	defer mgr.mu.RUnlock()

	list := make([]*Branch, 0, len(mgr.branches))
	for _, b := range mgr.branches {
		list = append(list, b)
	}
	return list, nil
}

func (mgr *Manager) Suspend(name string) error {
	mgr.mu.Lock()
	defer mgr.mu.Unlock()

	b, exists := mgr.branches[name]
	if !exists {
		return fmt.Errorf("branch %q not found", name)
	}

	if err := mgr.mysql.StopBranch(name); err != nil {
		return fmt.Errorf("stop mysql: %w", err)
	}

	b.DesiredStatus = "suspended"
	b.ActualStatus = "suspended"
	return nil
}

func (mgr *Manager) Resume(name string) error {
	mgr.mu.Lock()
	defer mgr.mu.Unlock()

	b, exists := mgr.branches[name]
	if !exists {
		return fmt.Errorf("branch %q not found", name)
	}

	instance, err := mgr.mysql.StartBranch(name, b.DataDir, b.Port)
	if err != nil {
		return fmt.Errorf("start mysql: %w", err)
	}

	b.ContainerID = instance.ContainerID
	b.DesiredStatus = "running"
	b.ActualStatus = "running"
	b.LastActivity = time.Now()
	return nil
}

func (mgr *Manager) MonitorIdle(ctx context.Context) {
	ticker := time.NewTicker(60 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			mgr.checkIdleBranches()
		case <-ctx.Done():
			return
		}
	}
}

func (mgr *Manager) checkIdleBranches() {
	mgr.mu.Lock()
	defer mgr.mu.Unlock()

	for name, b := range mgr.branches {
		if b.ActualStatus != "running" {
			continue
		}
		if mgr.mysql == nil {
			continue
		}
		active, err := mgr.mysql.GetActiveConnections(name, b.Port)
		if err != nil {
			continue
		}
		if active == 0 {
			if b.LastActivity.IsZero() {
				b.LastActivity = time.Now()
			}
			if time.Since(b.LastActivity) > time.Duration(mgr.config.IdleTimeoutMinutes)*time.Minute {
				mgr.mysql.StopBranch(name)
				b.DesiredStatus = "suspended"
				b.ActualStatus = "suspended"
			}
		} else {
			b.LastActivity = time.Now()
		}
	}
}
