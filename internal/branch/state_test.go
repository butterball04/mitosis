package branch_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/butterball04/mitosis/internal/branch"
)

func TestPersistAndLoadState(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()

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

// --- Reconcile report mode (default) tests ---

func TestReconcileReportModeDoesNotDestroyOrphans(t *testing.T) {
	z := newMockZFS()
	// Simulate an orphan ZFS dataset with no corresponding state
	z.branches["orphan-branch"] = "/mitosis/branches/orphan-branch"
	z.branchDatasets = []string{"orphan-branch"}

	m := newMockRuntime()
	mgr := newTestManager(z, m)

	err := mgr.Reconcile()
	if err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}

	// In report mode, orphan should NOT be destroyed
	if _, exists := z.branches["orphan-branch"]; !exists {
		t.Error("Reconcile() report mode should NOT destroy orphan datasets")
	}
}

func TestReconcileReportModeDoesNotRemoveStaleState(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := newTestManager(z, m)

	// Create a branch normally
	mgr.Create("feat-1", "")

	// Simulate: ZFS dataset was manually removed
	delete(z.branches, "feat-1")
	z.branchDatasets = []string{} // no datasets exist

	err := mgr.Reconcile()
	if err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}

	// In report mode, stale state should NOT be removed
	_, err = mgr.Get("feat-1")
	if err != nil {
		t.Error("Reconcile() report mode should NOT remove stale state entries")
	}
}

func TestReconcileReportModeMarksSuspendedWhenContainerGone(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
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

// --- Reconcile cleanup mode tests ---

func TestReconcileCleanupRemovesOrphanDatasets(t *testing.T) {
	z := newMockZFS()
	z.branches["orphan-branch"] = "/mitosis/branches/orphan-branch"
	z.branchDatasets = []string{"orphan-branch"}

	m := newMockRuntime()
	mgr := newTestManager(z, m)

	err := mgr.ReconcileWithConfig(branch.ReconcileConfig{Cleanup: true})
	if err != nil {
		t.Fatalf("ReconcileWithConfig() error: %v", err)
	}

	if _, exists := z.branches["orphan-branch"]; exists {
		t.Error("ReconcileWithConfig(cleanup=true) should destroy orphan datasets")
	}
}

func TestReconcileCleanupRemovesStaleState(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := newTestManager(z, m)

	mgr.Create("feat-1", "")

	delete(z.branches, "feat-1")
	z.branchDatasets = []string{}

	err := mgr.ReconcileWithConfig(branch.ReconcileConfig{Cleanup: true})
	if err != nil {
		t.Fatalf("ReconcileWithConfig() error: %v", err)
	}

	_, err = mgr.Get("feat-1")
	if err == nil {
		t.Error("ReconcileWithConfig(cleanup=true) should remove stale state entries")
	}
}

func TestReconcileCleanupAgeGuardProtectsYoungDatasets(t *testing.T) {
	z := newMockZFS()
	z.branches["young-orphan"] = "/mitosis/branches/young-orphan"
	z.branchDatasets = []string{"young-orphan"}
	// Mark this dataset as created just now (less than 5 minutes ago)
	z.creationTimes["young-orphan"] = time.Now()

	m := newMockRuntime()
	mgr := newTestManager(z, m)

	err := mgr.ReconcileWithConfig(branch.ReconcileConfig{Cleanup: true})
	if err != nil {
		t.Fatalf("ReconcileWithConfig() error: %v", err)
	}

	// Young orphan should NOT be destroyed due to age guard
	if _, exists := z.branches["young-orphan"]; !exists {
		t.Error("ReconcileWithConfig(cleanup=true) should skip orphan datasets younger than 5 minutes")
	}
}

func TestReconcileCleanupDestroysOldOrphans(t *testing.T) {
	z := newMockZFS()
	z.branches["old-orphan"] = "/mitosis/branches/old-orphan"
	z.branchDatasets = []string{"old-orphan"}
	// Mark this dataset as created 10 minutes ago
	z.creationTimes["old-orphan"] = time.Now().Add(-10 * time.Minute)

	m := newMockRuntime()
	mgr := newTestManager(z, m)

	err := mgr.ReconcileWithConfig(branch.ReconcileConfig{Cleanup: true})
	if err != nil {
		t.Fatalf("ReconcileWithConfig() error: %v", err)
	}

	if _, exists := z.branches["old-orphan"]; exists {
		t.Error("ReconcileWithConfig(cleanup=true) should destroy orphans older than 5 minutes")
	}
}

func TestReconcileCleanupMarksContainerGoneAsSuspended(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := newTestManager(z, m)

	mgr.Create("feat-1", "")
	delete(m.running, "feat-1")
	z.branchDatasets = []string{"feat-1"}

	err := mgr.ReconcileWithConfig(branch.ReconcileConfig{Cleanup: true})
	if err != nil {
		t.Fatalf("ReconcileWithConfig() error: %v", err)
	}

	b, err := mgr.Get("feat-1")
	if err != nil {
		t.Fatalf("Get() after ReconcileWithConfig() error: %v", err)
	}
	if b.ActualStatus != "suspended" {
		t.Errorf("ActualStatus = %q, want %q", b.ActualStatus, "suspended")
	}
}

// --- 3.4 State migration tests ---

func TestLoadStateV1MigratesToV2(t *testing.T) {
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "state.json")

	// Write a v1 state file manually
	v1Data := map[string]interface{}{
		"version": 1,
		"branches": map[string]interface{}{
			"branch-a": map[string]interface{}{
				"name":           "branch-a",
				"host":           "10.0.1.50",
				"port":           4001,
				"user":           "root",
				"desired_status": "running",
				"actual_status":  "running",
			},
		},
	}
	data, _ := json.Marshal(v1Data)
	os.WriteFile(stateFile, data, 0644)

	z := newMockZFS()
	m := newMockRuntime()
	mgr := branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:   4001,
		PortRangeEnd:     4010,
		MaxBranches:      10,
		DefaultZFSQuota:  "10G",
		AdvertiseAddress: "10.0.1.50",
		StateFile:        stateFile,
	})

	err := mgr.LoadState()
	if err != nil {
		t.Fatalf("LoadState() error: %v", err)
	}

	// Verify branch was loaded
	b, err := mgr.Get("branch-a")
	if err != nil {
		t.Fatalf("Get(branch-a) error: %v", err)
	}

	// credentials_pending should be true after migration
	if !b.CredentialsPending {
		t.Error("CredentialsPending should be true after v1→v2 migration")
	}

	// Persist and re-read to verify v2 format on disk
	err = mgr.PersistState()
	if err != nil {
		t.Fatalf("PersistState() error: %v", err)
	}

	raw, _ := os.ReadFile(stateFile)
	var onDisk map[string]interface{}
	json.Unmarshal(raw, &onDisk)

	if v, ok := onDisk["version"].(float64); !ok || int(v) != 2 {
		t.Errorf("persisted version = %v, want 2", onDisk["version"])
	}
	if c, ok := onDisk["connector"].(string); !ok || c != "mysql" {
		t.Errorf("persisted connector = %v, want %q", onDisk["connector"], "mysql")
	}
	syncMap, ok := onDisk["sync"].(map[string]interface{})
	if !ok {
		t.Fatal("persisted state missing 'sync' object")
	}
	if phase, ok := syncMap["phase"].(string); !ok || phase != "idle" {
		t.Errorf("sync.phase = %v, want %q", syncMap["phase"], "idle")
	}
}

func TestLoadStateMissingVersionTreatedAsV1(t *testing.T) {
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "state.json")

	// Write a state file with NO version field
	noVersion := map[string]interface{}{
		"branches": map[string]interface{}{
			"old-branch": map[string]interface{}{
				"name":           "old-branch",
				"host":           "10.0.1.50",
				"port":           4001,
				"user":           "root",
				"desired_status": "running",
				"actual_status":  "running",
			},
		},
	}
	data, _ := json.Marshal(noVersion)
	os.WriteFile(stateFile, data, 0644)

	z := newMockZFS()
	m := newMockRuntime()
	mgr := branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:   4001,
		PortRangeEnd:     4010,
		MaxBranches:      10,
		DefaultZFSQuota:  "10G",
		AdvertiseAddress: "10.0.1.50",
		StateFile:        stateFile,
	})

	err := mgr.LoadState()
	if err != nil {
		t.Fatalf("LoadState() error: %v", err)
	}

	b, err := mgr.Get("old-branch")
	if err != nil {
		t.Fatalf("Get(old-branch) error: %v", err)
	}

	// Should be treated as v1, so credentials_pending = true
	if !b.CredentialsPending {
		t.Error("CredentialsPending should be true when version is missing (treated as v1)")
	}
}

func TestLoadStateFutureVersionFails(t *testing.T) {
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "state.json")

	futureData := map[string]interface{}{
		"version": 99,
	}
	data, _ := json.Marshal(futureData)
	os.WriteFile(stateFile, data, 0644)

	z := newMockZFS()
	m := newMockRuntime()
	mgr := branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:   4001,
		PortRangeEnd:     4010,
		MaxBranches:      10,
		DefaultZFSQuota:  "10G",
		AdvertiseAddress: "10.0.1.50",
		StateFile:        stateFile,
	})

	err := mgr.LoadState()
	if err == nil {
		t.Fatal("LoadState() expected error for future version, got nil")
	}
	if !strings.Contains(err.Error(), "99") {
		t.Errorf("error should mention version 99, got: %v", err)
	}
	if !strings.Contains(err.Error(), "newer") || !strings.Contains(err.Error(), "upgrade") {
		t.Errorf("error should suggest upgrading, got: %v", err)
	}
}

func TestLoadStateV2PreservesCredentials(t *testing.T) {
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "state.json")

	// Write a valid v2 state file with credentials embedded in branches
	createdAt := time.Now().Truncate(time.Second)
	v2Data := map[string]interface{}{
		"version":   2,
		"connector": "mysql",
		"sync": map[string]interface{}{
			"phase": "ready",
		},
		"branches": map[string]interface{}{
			"branch-x": map[string]interface{}{
				"name":                "branch-x",
				"host":                "10.0.1.50",
				"port":                4001,
				"user":                "root",
				"desired_status":      "running",
				"actual_status":       "running",
				"credentials_pending": false,
				"credentials": map[string]interface{}{
					"username":   "br_branch_x",
					"password":   "s3cret",
					"created_at": createdAt.Format(time.RFC3339),
				},
			},
		},
	}
	data, _ := json.MarshalIndent(v2Data, "", "  ")
	os.WriteFile(stateFile, data, 0644)

	z := newMockZFS()
	m := newMockRuntime()
	mgr := branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:   4001,
		PortRangeEnd:     4010,
		MaxBranches:      10,
		DefaultZFSQuota:  "10G",
		AdvertiseAddress: "10.0.1.50",
		StateFile:        stateFile,
	})

	err := mgr.LoadState()
	if err != nil {
		t.Fatalf("LoadState() error: %v", err)
	}

	b, err := mgr.Get("branch-x")
	if err != nil {
		t.Fatalf("Get(branch-x) error: %v", err)
	}

	if b.CredentialsPending {
		t.Error("CredentialsPending should be false for v2 branch")
	}
	if b.Credentials.Username != "br_branch_x" {
		t.Errorf("Credentials.Username = %q, want %q", b.Credentials.Username, "br_branch_x")
	}
	if b.Credentials.Password != "s3cret" {
		t.Errorf("Credentials.Password = %q, want %q", b.Credentials.Password, "s3cret")
	}
}

// --- 3.5 Atomic write / 0600 permission tests ---

func TestPersistStateFilePermissions(t *testing.T) {
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "state.json")

	z := newMockZFS()
	m := newMockRuntime()
	mgr := branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:   4001,
		PortRangeEnd:     4010,
		MaxBranches:      10,
		DefaultZFSQuota:  "10G",
		AdvertiseAddress: "10.0.1.50",
		StateFile:        stateFile,
	})

	mgr.Create("perm-test", "")

	// PersistState is already called by Create, but call again explicitly
	err := mgr.PersistState()
	if err != nil {
		t.Fatalf("PersistState() error: %v", err)
	}

	info, err := os.Stat(stateFile)
	if err != nil {
		t.Fatalf("stat state file: %v", err)
	}

	perm := info.Mode().Perm()
	if perm != 0600 {
		t.Errorf("state file permissions = %o, want 0600", perm)
	}
}

func TestPersistStateAtomicWrite(t *testing.T) {
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "state.json")

	z := newMockZFS()
	m := newMockRuntime()
	mgr := branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:   4001,
		PortRangeEnd:     4010,
		MaxBranches:      10,
		DefaultZFSQuota:  "10G",
		AdvertiseAddress: "10.0.1.50",
		StateFile:        stateFile,
	})

	mgr.Create("atomic-test", "")

	err := mgr.PersistState()
	if err != nil {
		t.Fatalf("PersistState() error: %v", err)
	}

	// Verify the file exists and contains valid JSON
	data, err := os.ReadFile(stateFile)
	if err != nil {
		t.Fatalf("reading state file: %v", err)
	}

	var state map[string]interface{}
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("state file is not valid JSON: %v", err)
	}

	if v, ok := state["version"].(float64); !ok || int(v) != 2 {
		t.Errorf("version = %v, want 2", state["version"])
	}

	// Temp file should not remain after successful write
	tmpFile := stateFile + ".tmp"
	if _, err := os.Stat(tmpFile); !os.IsNotExist(err) {
		t.Error("temp file should not exist after successful PersistState")
	}
}

// --- 3.6 Persist-after-mutation tests ---

func newTestManagerWithState(z *mockZFS, m *mockRuntime, stateFile string) *branch.Manager {
	return branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:   4001,
		PortRangeEnd:     4010,
		MaxBranches:      10,
		DefaultZFSQuota:  "10G",
		AdvertiseAddress: "10.0.1.50",
		StateFile:        stateFile,
	})
}

func readStateFromDisk(t *testing.T, path string) map[string]interface{} {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read state file: %v", err)
	}
	var state map[string]interface{}
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("unmarshal state file: %v", err)
	}
	return state
}

func TestCreatePersistsState(t *testing.T) {
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "state.json")

	z := newMockZFS()
	m := newMockRuntime()
	mgr := newTestManagerWithState(z, m, stateFile)

	_, err := mgr.Create("new-branch", "")
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}

	state := readStateFromDisk(t, stateFile)
	branches, ok := state["branches"].(map[string]interface{})
	if !ok {
		t.Fatal("state file missing 'branches' object")
	}
	if _, exists := branches["new-branch"]; !exists {
		t.Error("state file should contain 'new-branch' after Create")
	}
}

func TestDeletePersistsState(t *testing.T) {
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "state.json")

	z := newMockZFS()
	m := newMockRuntime()
	mgr := newTestManagerWithState(z, m, stateFile)

	mgr.Create("to-delete", "")

	// Verify it was persisted
	state := readStateFromDisk(t, stateFile)
	branches := state["branches"].(map[string]interface{})
	if _, exists := branches["to-delete"]; !exists {
		t.Fatal("precondition: branch should exist before delete")
	}

	err := mgr.Delete("to-delete")
	if err != nil {
		t.Fatalf("Delete() error: %v", err)
	}

	state = readStateFromDisk(t, stateFile)
	branches = state["branches"].(map[string]interface{})
	if _, exists := branches["to-delete"]; exists {
		t.Error("state file should not contain 'to-delete' after Delete")
	}
}

func TestSuspendPersistsState(t *testing.T) {
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "state.json")

	z := newMockZFS()
	m := newMockRuntime()
	mgr := newTestManagerWithState(z, m, stateFile)

	mgr.Create("to-suspend", "")

	err := mgr.Suspend("to-suspend")
	if err != nil {
		t.Fatalf("Suspend() error: %v", err)
	}

	state := readStateFromDisk(t, stateFile)
	branches := state["branches"].(map[string]interface{})
	branchData, ok := branches["to-suspend"].(map[string]interface{})
	if !ok {
		t.Fatal("state file missing 'to-suspend' branch")
	}
	if branchData["desired_status"] != "suspended" {
		t.Errorf("desired_status = %v, want %q", branchData["desired_status"], "suspended")
	}
	if branchData["actual_status"] != "suspended" {
		t.Errorf("actual_status = %v, want %q", branchData["actual_status"], "suspended")
	}
}

func TestResumePersistsState(t *testing.T) {
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "state.json")

	z := newMockZFS()
	m := newMockRuntime()
	mgr := newTestManagerWithState(z, m, stateFile)

	mgr.Create("to-resume", "")
	mgr.Suspend("to-resume")

	err := mgr.Resume("to-resume")
	if err != nil {
		t.Fatalf("Resume() error: %v", err)
	}

	state := readStateFromDisk(t, stateFile)
	branches := state["branches"].(map[string]interface{})
	branchData, ok := branches["to-resume"].(map[string]interface{})
	if !ok {
		t.Fatal("state file missing 'to-resume' branch")
	}
	if branchData["desired_status"] != "running" {
		t.Errorf("desired_status = %v, want %q", branchData["desired_status"], "running")
	}
	if branchData["actual_status"] != "running" {
		t.Errorf("actual_status = %v, want %q", branchData["actual_status"], "running")
	}
}
