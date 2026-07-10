package branch_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/butterball04/mitosis/internal/branch"
	"github.com/butterball04/mitosis/internal/connector"
	"github.com/butterball04/mitosis/internal/zfs"
)

// --- Mocks for system boundaries ---

type mockZFS struct {
	snapshots      []zfs.Snapshot
	branches       map[string]string // branchName -> mountpoint
	branchDatasets []string
	quotas         map[string]string
	creationTimes  map[string]time.Time // branchName -> creation time
	destroyErr     error
}

func newMockZFS() *mockZFS {
	return &mockZFS{
		snapshots: []zfs.Snapshot{
			{Name: "mitosis-pool/base@snap-20260406-140000"},
		},
		branches:       make(map[string]string),
		branchDatasets: []string{},
		quotas:         make(map[string]string),
		creationTimes:  make(map[string]time.Time),
	}
}

func (m *mockZFS) CreateSnapshot(name string) (string, error) {
	return name, nil
}

func (m *mockZFS) ListSnapshots() ([]zfs.Snapshot, error) {
	return m.snapshots, nil
}

func (m *mockZFS) CreateBranch(snapshotName string, branchName string) (string, error) {
	mountpoint := "/mitosis/branches/" + branchName
	m.branches[branchName] = mountpoint
	return mountpoint, nil
}

func (m *mockZFS) DestroyBranch(branchName string) error {
	if m.destroyErr != nil {
		return m.destroyErr
	}
	if _, ok := m.branches[branchName]; !ok {
		return fmt.Errorf("dataset not found: %s", branchName)
	}
	delete(m.branches, branchName)
	return nil
}

func (m *mockZFS) GetLatestSnapshot() (string, error) {
	if len(m.snapshots) == 0 {
		return "", fmt.Errorf("no snapshots available")
	}
	return m.snapshots[len(m.snapshots)-1].Name, nil
}

func (m *mockZFS) GetBranchDiskUsage(branchName string) (uint64, error) {
	return 1024, nil
}

func (m *mockZFS) PruneSnapshots(keep int) error {
	return nil
}

func (m *mockZFS) SetQuota(branchName string, quota string) error {
	m.quotas[branchName] = quota
	return nil
}

func (m *mockZFS) ListBranchDatasets() ([]string, error) {
	return m.branchDatasets, nil
}

func (m *mockZFS) GetDatasetCreationTime(branchName string) (time.Time, error) {
	t, ok := m.creationTimes[branchName]
	if !ok {
		// Default: created 10 minutes ago (old enough to pass age guard)
		return time.Now().Add(-10 * time.Minute), nil
	}
	return t, nil
}

type mockRuntime struct {
	running   map[string]bool
	passwords map[string]string // branchName -> last password passed
	deleteErr error
}

func newMockRuntime() *mockRuntime {
	return &mockRuntime{
		running:   make(map[string]bool),
		passwords: make(map[string]string),
	}
}

func (m *mockRuntime) CreateBranch(_ context.Context, req connector.CreateBranchRequest) (*connector.BranchRuntimeInstance, error) {
	m.running[req.BranchName] = true
	m.passwords[req.BranchName] = req.Password
	return &connector.BranchRuntimeInstance{ContainerID: "container-" + req.BranchName}, nil
}

func (m *mockRuntime) DeleteBranch(_ context.Context, branchName string) error {
	if m.deleteErr != nil {
		return m.deleteErr
	}
	delete(m.running, branchName)
	return nil
}

func (m *mockRuntime) SuspendBranch(_ context.Context, branchName string) error {
	delete(m.running, branchName)
	return nil
}

func (m *mockRuntime) ResumeBranch(_ context.Context, req connector.CreateBranchRequest) (*connector.BranchRuntimeInstance, error) {
	m.running[req.BranchName] = true
	m.passwords[req.BranchName] = req.Password
	return &connector.BranchRuntimeInstance{ContainerID: "container-" + req.BranchName}, nil
}

func (m *mockRuntime) IsBranchReady(_ context.Context, branchName string) bool {
	return m.running[branchName]
}

func (m *mockRuntime) GetActiveConnections(_ context.Context, branchName string, port int) (int, error) {
	return 0, nil
}

// --- Helper ---

func newTestManager(z zfs.Manager, m connector.BranchRuntime) *branch.Manager {
	return branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:   4001,
		PortRangeEnd:     4010,
		MaxBranches:      10,
		DefaultZFSQuota:  "10G",
		AdvertiseAddress: "10.0.1.50",
		StateFile:        "", // no persistence in tests
	})
}

// --- Tests ---

func TestCreateBranch(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := newTestManager(z, m)

	b, err := mgr.Create("feat-1", "")
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}

	if b.Name != "feat-1" {
		t.Errorf("Name = %q, want %q", b.Name, "feat-1")
	}
	if b.Port != 4001 {
		t.Errorf("Port = %d, want 4001", b.Port)
	}
	if b.Host != "10.0.1.50" {
		t.Errorf("Host = %q, want %q", b.Host, "10.0.1.50")
	}
	if b.DesiredStatus != "running" {
		t.Errorf("DesiredStatus = %q, want %q", b.DesiredStatus, "running")
	}
	if b.ActualStatus != "running" {
		t.Errorf("ActualStatus = %q, want %q", b.ActualStatus, "running")
	}
}

func TestCreateBranchRejectsInvalidName(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := newTestManager(z, m)

	_, err := mgr.Create("invalid name!", "")
	if err == nil {
		t.Fatal("Create() expected error for invalid name, got nil")
	}
}

func TestCreateBranchRejectsDuplicate(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := newTestManager(z, m)

	mgr.Create("feat-1", "")
	_, err := mgr.Create("feat-1", "")
	if err == nil {
		t.Fatal("Create() expected error for duplicate name, got nil")
	}
}

func TestCreateBranchEnforcesMaxLimit(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:   4001,
		PortRangeEnd:     4010,
		MaxBranches:      2,
		DefaultZFSQuota:  "10G",
		AdvertiseAddress: "10.0.1.50",
	})

	mgr.Create("branch-1", "")
	mgr.Create("branch-2", "")
	_, err := mgr.Create("branch-3", "")
	if err == nil {
		t.Fatal("Create() expected error when max branches reached, got nil")
	}
}

func TestDeleteBranch(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := newTestManager(z, m)

	mgr.Create("feat-1", "")
	err := mgr.Delete("feat-1")
	if err != nil {
		t.Fatalf("Delete() error: %v", err)
	}

	// Branch should be gone
	_, err = mgr.Get("feat-1")
	if err == nil {
		t.Fatal("Get() expected error after Delete(), got nil")
	}

	// Port should be freed — creating a new branch should get 4001 again
	b, err := mgr.Create("feat-2", "")
	if err != nil {
		t.Fatalf("Create() after Delete() error: %v", err)
	}
	if b.Port != 4001 {
		t.Errorf("Port = %d, want 4001 (reused after delete)", b.Port)
	}
}

func TestDeleteNonexistentBranch(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := newTestManager(z, m)

	err := mgr.Delete("nonexistent")
	if err != nil {
		t.Fatalf("Delete() expected nil for nonexistent branch, got %v", err)
	}
}

func TestDeleteBranchPreservesStateWhenRuntimeDeleteFails(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := newTestManager(z, m)
	if _, err := mgr.Create("feat-delete-retry", ""); err != nil {
		t.Fatalf("Create() error: %v", err)
	}
	m.deleteErr = fmt.Errorf("docker unavailable")

	err := mgr.Delete("feat-delete-retry")
	if err == nil || !strings.Contains(err.Error(), "docker unavailable") {
		t.Fatalf("Delete() error = %v, want runtime cleanup error", err)
	}
	if _, getErr := mgr.Get("feat-delete-retry"); getErr != nil {
		t.Fatalf("branch state was removed after failed delete: %v", getErr)
	}
	if _, exists := z.branches["feat-delete-retry"]; !exists {
		t.Fatal("ZFS dataset was destroyed after runtime delete failed")
	}
}

func TestSuspendAndResumeBranch(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := newTestManager(z, m)

	mgr.Create("feat-1", "")

	err := mgr.Suspend("feat-1")
	if err != nil {
		t.Fatalf("Suspend() error: %v", err)
	}

	b, _ := mgr.Get("feat-1")
	if b.DesiredStatus != "suspended" {
		t.Errorf("after Suspend(), DesiredStatus = %q, want %q", b.DesiredStatus, "suspended")
	}
	if b.ActualStatus != "suspended" {
		t.Errorf("after Suspend(), ActualStatus = %q, want %q", b.ActualStatus, "suspended")
	}

	err = mgr.Resume("feat-1")
	if err != nil {
		t.Fatalf("Resume() error: %v", err)
	}

	b, _ = mgr.Get("feat-1")
	if b.DesiredStatus != "running" {
		t.Errorf("after Resume(), DesiredStatus = %q, want %q", b.DesiredStatus, "running")
	}
	if b.ActualStatus != "running" {
		t.Errorf("after Resume(), ActualStatus = %q, want %q", b.ActualStatus, "running")
	}
}

func TestListBranches(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := newTestManager(z, m)

	mgr.Create("branch-a", "")
	mgr.Create("branch-b", "")

	list, err := mgr.List()
	if err != nil {
		t.Fatalf("List() error: %v", err)
	}
	if len(list) != 2 {
		t.Errorf("List() returned %d branches, want 2", len(list))
	}
}

func TestCreateBranchFromSpecificSnapshot(t *testing.T) {
	z := newMockZFS()
	z.snapshots = append(z.snapshots, zfs.Snapshot{Name: "mitosis-pool/base@snap-specific"})
	m := newMockRuntime()
	mgr := newTestManager(z, m)

	b, err := mgr.Create("feat-1", "mitosis-pool/base@snap-specific")
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}
	if b.Snapshot != "mitosis-pool/base@snap-specific" {
		t.Errorf("Snapshot = %q, want %q", b.Snapshot, "mitosis-pool/base@snap-specific")
	}
}

func TestCreateBranchAppliesDefaultTTL(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:   4001,
		PortRangeEnd:     4010,
		MaxBranches:      10,
		DefaultZFSQuota:  "10G",
		AdvertiseAddress: "10.0.1.50",
		DefaultTTL:       24 * time.Hour,
	})

	b, err := mgr.Create("feat-ttl", "", branch.CreateOptions{})
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}

	if b.ExpiresAt.IsZero() {
		t.Fatal("ExpiresAt should be set when DefaultTTL is configured")
	}

	remaining := b.ExpiresAt.Sub(b.CreatedAt)
	if remaining < 23*time.Hour || remaining > 25*time.Hour {
		t.Errorf("branch TTL = %s, want approximately 24h", remaining)
	}
}

func TestCreateBranchAppliesTTLOverride(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:   4001,
		PortRangeEnd:     4010,
		MaxBranches:      10,
		DefaultZFSQuota:  "10G",
		AdvertiseAddress: "10.0.1.50",
		DefaultTTL:       24 * time.Hour,
	})

	override := time.Hour
	b, err := mgr.Create("feat-short", "", branch.CreateOptions{TTL: &override})
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}

	remaining := b.ExpiresAt.Sub(b.CreatedAt)
	if remaining < 59*time.Minute || remaining > 61*time.Minute {
		t.Errorf("branch TTL = %s, want approximately 1h", remaining)
	}
}

func TestCreateBranchTTLZeroExemptsFromDefault(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:   4001,
		PortRangeEnd:     4010,
		MaxBranches:      10,
		DefaultZFSQuota:  "10G",
		AdvertiseAddress: "10.0.1.50",
		DefaultTTL:       24 * time.Hour,
	})

	exempt := time.Duration(0)
	b, err := mgr.Create("feat-no-ttl", "", branch.CreateOptions{TTL: &exempt})
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}

	if !b.ExpiresAt.IsZero() {
		t.Errorf("ExpiresAt = %v, want zero for explicit TTL exemption", b.ExpiresAt)
	}
}

func TestCreateBranchEnforcesRequiredPrefix(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:   4001,
		PortRangeEnd:     4010,
		MaxBranches:      10,
		DefaultZFSQuota:  "10G",
		AdvertiseAddress: "10.0.1.50",
		RequiredPrefix:   "dev-",
	})

	if _, err := mgr.Create("feature", ""); err == nil {
		t.Fatal("Create() expected prefix enforcement error, got nil")
	}

	if _, err := mgr.Create("dev-feature", ""); err != nil {
		t.Fatalf("Create() with required prefix should succeed: %v", err)
	}
}

func TestRunPolicySweepDeletesExpiredBranch(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:   4001,
		PortRangeEnd:     4010,
		MaxBranches:      10,
		DefaultZFSQuota:  "10G",
		AdvertiseAddress: "10.0.1.50",
		DefaultTTL:       time.Hour,
	})

	b, err := mgr.Create("dev-expired", "")
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}

	b.ExpiresAt = time.Now().Add(-time.Minute)

	if err := mgr.RunPolicySweep(); err != nil {
		t.Fatalf("RunPolicySweep() error: %v", err)
	}

	if _, err := mgr.Get("dev-expired"); err == nil {
		t.Fatal("expired branch should be deleted by policy sweep")
	}
}

func TestRunPolicySweepDoesNotSuspendBranchWithProxiedConnection(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:     4001,
		PortRangeEnd:       4010,
		MaxBranches:        10,
		DefaultZFSQuota:    "10G",
		IdleTimeoutMinutes: 1,
	})
	b, err := mgr.Create("active-agent", "")
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}
	b.LastActivity = time.Now().Add(-10 * time.Minute)
	mgr.SetActiveConnectionCounter(func(name string) int64 {
		if name == "active-agent" {
			return 1
		}
		return 0
	})

	if err := mgr.RunPolicySweep(); err != nil {
		t.Fatalf("RunPolicySweep() error: %v", err)
	}
	got, err := mgr.Get("active-agent")
	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}
	if got.ActualStatus != "running" {
		t.Fatalf("ActualStatus = %q, want running", got.ActualStatus)
	}
}

// --- 4.3: Post-start login verification (password passthrough) ---

func TestCreateBranchPassesPasswordToRuntime(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := newTestManager(z, m)

	b, err := mgr.Create("feat-1", "")
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}

	// The password passed to the runtime should match the generated credentials
	gotPassword := m.passwords["feat-1"]
	if gotPassword == "" {
		t.Fatal("runtime received empty password; expected generated credential")
	}
	if gotPassword != b.Credentials.Password {
		t.Errorf("runtime password = %q, want %q (from branch credentials)", gotPassword, b.Credentials.Password)
	}
}

func TestResumePassesPasswordToRuntime(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := newTestManager(z, m)

	b, err := mgr.Create("feat-1", "")
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}
	originalPassword := b.Credentials.Password

	mgr.Suspend("feat-1")

	err = mgr.Resume("feat-1")
	if err != nil {
		t.Fatalf("Resume() error: %v", err)
	}

	// The password passed on Resume should match the original credentials
	gotPassword := m.passwords["feat-1"]
	if gotPassword != originalPassword {
		t.Errorf("resume runtime password = %q, want %q", gotPassword, originalPassword)
	}
}

// --- 4.4: credentials_pending migration path ---

func TestResumeWithCredentialsPendingGeneratesCredentials(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := newTestManager(z, m)

	// Create a branch normally
	b, err := mgr.Create("legacy-branch", "")
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}

	// Simulate a v0 branch: clear credentials and set credentials_pending
	mgr.SetCredentials("legacy-branch", branch.BranchCredentials{})
	b, _ = mgr.Get("legacy-branch")
	// SetCredentials clears CredentialsPending, so we need a way to set it.
	// We'll use the exported MarkCredentialsPending method.
	mgr.MarkCredentialsPending("legacy-branch")

	b, _ = mgr.Get("legacy-branch")
	if !b.CredentialsPending {
		t.Fatal("expected CredentialsPending=true after MarkCredentialsPending")
	}
	if b.Credentials.Password != "" {
		t.Fatal("expected empty password after clearing credentials")
	}

	// Suspend and Resume
	mgr.Suspend("legacy-branch")
	err = mgr.Resume("legacy-branch")
	if err != nil {
		t.Fatalf("Resume() error: %v", err)
	}

	b, _ = mgr.Get("legacy-branch")
	if b.CredentialsPending {
		t.Error("CredentialsPending should be false after Resume with migration")
	}
	if b.Credentials.Password == "" {
		t.Error("Password should be generated after Resume with credentials_pending")
	}
	if b.Credentials.Username != "root" {
		t.Errorf("Username = %q, want %q", b.Credentials.Username, "root")
	}

	// Verify the generated password was passed to the runtime
	gotPassword := m.passwords["legacy-branch"]
	if gotPassword != b.Credentials.Password {
		t.Errorf("runtime password = %q, want %q", gotPassword, b.Credentials.Password)
	}
}

func TestResumeWithoutCredentialsPendingUsesExistingCredentials(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := newTestManager(z, m)

	b, err := mgr.Create("feat-1", "")
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}
	originalPassword := b.Credentials.Password

	if b.CredentialsPending {
		t.Fatal("CredentialsPending should be false for newly created branch")
	}

	mgr.Suspend("feat-1")
	err = mgr.Resume("feat-1")
	if err != nil {
		t.Fatalf("Resume() error: %v", err)
	}

	b, _ = mgr.Get("feat-1")
	if b.Credentials.Password != originalPassword {
		t.Errorf("Password changed after Resume; got %q, want %q", b.Credentials.Password, originalPassword)
	}
}
