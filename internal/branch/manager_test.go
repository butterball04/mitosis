package branch_test

import (
	"fmt"
	"testing"

	"github.com/anuragdhingra/mitosis/internal/branch"
	"github.com/anuragdhingra/mitosis/internal/mysql"
	"github.com/anuragdhingra/mitosis/internal/zfs"
)

// --- Mocks for system boundaries ---

type mockZFS struct {
	snapshots      []zfs.Snapshot
	branches       map[string]string // branchName -> mountpoint
	branchDatasets []string
	quotas         map[string]string
}

func newMockZFS() *mockZFS {
	return &mockZFS{
		snapshots: []zfs.Snapshot{
			{Name: "mitosis-pool/base@snap-20260406-140000"},
		},
		branches:       make(map[string]string),
		branchDatasets: []string{},
		quotas:         make(map[string]string),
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

type mockMySQL struct {
	running map[string]bool
}

func newMockMySQL() *mockMySQL {
	return &mockMySQL{running: make(map[string]bool)}
}

func (m *mockMySQL) StartBranch(branchName string, dataDir string, port int) (*mysql.BranchInstance, error) {
	m.running[branchName] = true
	return &mysql.BranchInstance{
		Name:        branchName,
		ContainerID: "container-" + branchName,
		Port:        port,
		DataDir:     dataDir,
		Status:      "running",
	}, nil
}

func (m *mockMySQL) StopBranch(branchName string) error {
	delete(m.running, branchName)
	return nil
}

func (m *mockMySQL) IsReady(branchName string) bool {
	return m.running[branchName]
}

func (m *mockMySQL) GetActiveConnections(branchName string, port int) (int, error) {
	return 0, nil
}

func (m *mockMySQL) ListContainers(prefix string) ([]mysql.ContainerInfo, error) {
	var containers []mysql.ContainerInfo
	for name, running := range m.running {
		containers = append(containers, mysql.ContainerInfo{
			Name:        name,
			ContainerID: "container-" + name,
			Running:     running,
		})
	}
	return containers, nil
}

// --- Helper ---

func newTestManager(z zfs.Manager, m mysql.Engine) *branch.Manager {
	return branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:  4001,
		PortRangeEnd:    4010,
		MaxBranches:     10,
		DefaultZFSQuota: "10G",
		AdvertiseAddress: "10.0.1.50",
		StateFile:       "", // no persistence in tests
	})
}

// --- Tests ---

func TestCreateBranch(t *testing.T) {
	z := newMockZFS()
	m := newMockMySQL()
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
	m := newMockMySQL()
	mgr := newTestManager(z, m)

	_, err := mgr.Create("invalid name!", "")
	if err == nil {
		t.Fatal("Create() expected error for invalid name, got nil")
	}
}

func TestCreateBranchRejectsDuplicate(t *testing.T) {
	z := newMockZFS()
	m := newMockMySQL()
	mgr := newTestManager(z, m)

	mgr.Create("feat-1", "")
	_, err := mgr.Create("feat-1", "")
	if err == nil {
		t.Fatal("Create() expected error for duplicate name, got nil")
	}
}

func TestCreateBranchEnforcesMaxLimit(t *testing.T) {
	z := newMockZFS()
	m := newMockMySQL()
	mgr := branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:  4001,
		PortRangeEnd:    4010,
		MaxBranches:     2,
		DefaultZFSQuota: "10G",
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
	m := newMockMySQL()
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
	m := newMockMySQL()
	mgr := newTestManager(z, m)

	err := mgr.Delete("nonexistent")
	if err == nil {
		t.Fatal("Delete() expected error for nonexistent branch, got nil")
	}
}

func TestSuspendAndResumeBranch(t *testing.T) {
	z := newMockZFS()
	m := newMockMySQL()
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
	m := newMockMySQL()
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
	m := newMockMySQL()
	mgr := newTestManager(z, m)

	b, err := mgr.Create("feat-1", "mitosis-pool/base@snap-specific")
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}
	if b.Snapshot != "mitosis-pool/base@snap-specific" {
		t.Errorf("Snapshot = %q, want %q", b.Snapshot, "mitosis-pool/base@snap-specific")
	}
}
