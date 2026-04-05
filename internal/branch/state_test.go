package branch_test

import (
	"path/filepath"
	"testing"

	"github.com/anuragdhingra/mitosis/internal/branch"
)

func TestPersistAndLoadState(t *testing.T) {
	z := newMockZFS()
	m := newMockMySQL()

	dir := t.TempDir()
	stateFile := filepath.Join(dir, "state.json")

	mgr := branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:   4001,
		PortRangeEnd:     4010,
		MaxBranches:      10,
		DefaultZFSQuota:  "10G",
		AdvertiseAddress: "10.0.1.50",
		StateFile:        stateFile,
	})

	// Create two branches
	mgr.Create("branch-a", "")
	mgr.Create("branch-b", "")
	mgr.Suspend("branch-b")

	err := mgr.PersistState()
	if err != nil {
		t.Fatalf("PersistState() error: %v", err)
	}

	// Create a new manager and load state
	mgr2 := branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:   4001,
		PortRangeEnd:     4010,
		MaxBranches:      10,
		DefaultZFSQuota:  "10G",
		AdvertiseAddress: "10.0.1.50",
		StateFile:        stateFile,
	})

	err = mgr2.LoadState()
	if err != nil {
		t.Fatalf("LoadState() error: %v", err)
	}

	list, _ := mgr2.List()
	if len(list) != 2 {
		t.Fatalf("List() after LoadState() returned %d branches, want 2", len(list))
	}

	a, err := mgr2.Get("branch-a")
	if err != nil {
		t.Fatalf("Get(branch-a) after load error: %v", err)
	}
	if a.Port != 4001 {
		t.Errorf("branch-a Port = %d, want 4001", a.Port)
	}
	if a.DesiredStatus != "running" {
		t.Errorf("branch-a DesiredStatus = %q, want %q", a.DesiredStatus, "running")
	}

	b, err := mgr2.Get("branch-b")
	if err != nil {
		t.Fatalf("Get(branch-b) after load error: %v", err)
	}
	if b.DesiredStatus != "suspended" {
		t.Errorf("branch-b DesiredStatus = %q, want %q", b.DesiredStatus, "suspended")
	}

	// Port pool should reflect loaded state — 4001 and 4002 are used
	br, err := mgr2.Create("branch-c", "")
	if err != nil {
		t.Fatalf("Create() after LoadState() error: %v", err)
	}
	if br.Port != 4003 {
		t.Errorf("branch-c Port = %d, want 4003 (4001 and 4002 occupied)", br.Port)
	}
}

func TestReconcileRemovesOrphanDatasets(t *testing.T) {
	z := newMockZFS()
	// Simulate an orphan ZFS dataset with no corresponding state
	z.branches["orphan-branch"] = "/mitosis/branches/orphan-branch"
	z.branchDatasets = []string{"orphan-branch"}

	m := newMockMySQL()
	mgr := newTestManager(z, m)

	err := mgr.Reconcile()
	if err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}

	// Orphan should be destroyed
	if _, exists := z.branches["orphan-branch"]; exists {
		t.Error("Reconcile() should have destroyed orphan dataset 'orphan-branch'")
	}
}

func TestReconcileFixesStaleState(t *testing.T) {
	z := newMockZFS()
	m := newMockMySQL()
	mgr := newTestManager(z, m)

	// Create a branch normally
	mgr.Create("feat-1", "")

	// Now simulate: ZFS dataset was manually removed
	delete(z.branches, "feat-1")
	z.branchDatasets = []string{} // no datasets exist

	err := mgr.Reconcile()
	if err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}

	// Branch should be removed from state
	_, err = mgr.Get("feat-1")
	if err == nil {
		t.Error("Reconcile() should have removed branch with missing ZFS dataset")
	}
}

func TestReconcileMarksRunningAsSuspendedWhenContainerGone(t *testing.T) {
	z := newMockZFS()
	m := newMockMySQL()
	mgr := newTestManager(z, m)

	mgr.Create("feat-1", "")

	// Simulate: container was killed externally
	delete(m.running, "feat-1")
	// But ZFS dataset still exists
	z.branchDatasets = []string{"feat-1"}

	err := mgr.Reconcile()
	if err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}

	b, err := mgr.Get("feat-1")
	if err != nil {
		t.Fatalf("Get() after Reconcile() error: %v", err)
	}
	if b.ActualStatus != "suspended" {
		t.Errorf("ActualStatus = %q, want %q after container disappeared", b.ActualStatus, "suspended")
	}
}
