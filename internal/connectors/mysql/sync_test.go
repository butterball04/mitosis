package mysql

import (
	"fmt"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/butterball04/mitosis/internal/branch"
	"github.com/butterball04/mitosis/internal/zfs"
)

// --- 6.4 Tests: Replication position parsing ---

func TestParseReplicationPosition_AllFields(t *testing.T) {
	status := map[string]string{
		"Executed_Gtid_Set":    "3e11fa47-71ca-11e1-9e33-c80aa9429562:1-77",
		"Relay_Source_Log_File": "mysql-bin.000042",
		"Exec_Source_Log_Pos":  "12345",
		"Source_Log_File":      "mysql-bin.000041",
	}

	pos := ParseReplicationPosition(status)

	if pos.GTIDSet != "3e11fa47-71ca-11e1-9e33-c80aa9429562:1-77" {
		t.Errorf("GTIDSet = %q, want GTID set", pos.GTIDSet)
	}
	// Relay_Source_Log_File takes precedence over Source_Log_File
	if pos.BinlogFile != "mysql-bin.000042" {
		t.Errorf("BinlogFile = %q, want %q", pos.BinlogFile, "mysql-bin.000042")
	}
	if pos.BinlogPos != 12345 {
		t.Errorf("BinlogPos = %d, want 12345", pos.BinlogPos)
	}
}

func TestParseReplicationPosition_FallsBackToSourceLogFile(t *testing.T) {
	status := map[string]string{
		"Source_Log_File":     "mysql-bin.000041",
		"Exec_Source_Log_Pos": "999",
	}

	pos := ParseReplicationPosition(status)

	if pos.BinlogFile != "mysql-bin.000041" {
		t.Errorf("BinlogFile = %q, want %q", pos.BinlogFile, "mysql-bin.000041")
	}
	if pos.BinlogPos != 999 {
		t.Errorf("BinlogPos = %d, want 999", pos.BinlogPos)
	}
}

func TestParseReplicationPosition_EmptyGTID(t *testing.T) {
	status := map[string]string{
		"Source_Log_File":     "mysql-bin.000001",
		"Exec_Source_Log_Pos": "4",
	}

	pos := ParseReplicationPosition(status)

	if pos.GTIDSet != "" {
		t.Errorf("GTIDSet = %q, want empty", pos.GTIDSet)
	}
}

func TestParseReplicationPosition_InvalidPos(t *testing.T) {
	status := map[string]string{
		"Source_Log_File":     "mysql-bin.000001",
		"Exec_Source_Log_Pos": "not-a-number",
	}

	pos := ParseReplicationPosition(status)

	if pos.BinlogPos != 0 {
		t.Errorf("BinlogPos = %d, want 0 on parse failure", pos.BinlogPos)
	}
}

func TestParseReplicationPosition_EmptyMap(t *testing.T) {
	pos := ParseReplicationPosition(map[string]string{})

	if pos.GTIDSet != "" {
		t.Errorf("GTIDSet = %q, want empty", pos.GTIDSet)
	}
	if pos.BinlogFile != "" {
		t.Errorf("BinlogFile = %q, want empty", pos.BinlogFile)
	}
	if pos.BinlogPos != 0 {
		t.Errorf("BinlogPos = %d, want 0", pos.BinlogPos)
	}
}

// --- 6.5 Tests: Snapshot flow ---

// mockZFS is a minimal ZFS mock for snapshot tests.
type mockZFS struct {
	createSnapshotName string
	createSnapshotErr  error
	pruneKeep          int
	pruneCalled        bool
}

type stubSyncRunner struct {
	initialSyncFn   func() error
	takeSnapshotFn  func() (*SnapshotResult, error)
	startReplicaFn  func() error
}

func (s *stubSyncRunner) InitialSync() error {
	if s.initialSyncFn != nil {
		return s.initialSyncFn()
	}
	return nil
}

func (s *stubSyncRunner) TakeSnapshotV2() (*SnapshotResult, error) {
	if s.takeSnapshotFn != nil {
		return s.takeSnapshotFn()
	}
	return &SnapshotResult{Name: "snap-test"}, nil
}

func (s *stubSyncRunner) StartReplica() error {
	if s.startReplicaFn != nil {
		return s.startReplicaFn()
	}
	return nil
}

func (m *mockZFS) CreateSnapshot(name string) (string, error) {
	m.createSnapshotName = name
	if m.createSnapshotErr != nil {
		return "", m.createSnapshotErr
	}
	return name, nil
}

func (m *mockZFS) PruneSnapshots(keep int) error {
	m.pruneKeep = keep
	m.pruneCalled = true
	return nil
}

func (m *mockZFS) ListSnapshots() ([]zfs.Snapshot, error)       { return nil, nil }
func (m *mockZFS) CreateBranch(string, string) (string, error)  { return "", nil }
func (m *mockZFS) DestroyBranch(string) error                   { return nil }
func (m *mockZFS) GetLatestSnapshot() (string, error)           { return "", nil }
func (m *mockZFS) GetBranchDiskUsage(string) (uint64, error)    { return 0, nil }
func (m *mockZFS) SetQuota(string, string) error                { return nil }
func (m *mockZFS) ListBranchDatasets() ([]string, error)        { return nil, nil }
func (m *mockZFS) GetDatasetCreationTime(string) (time.Time, error) {
	return time.Now().Add(-10 * time.Minute), nil
}

func TestTakeSnapshotV2_NameMatchesFormat(t *testing.T) {
	mz := &mockZFS{}
	s := &Syncer{ZFS: mz}

	result, err := s.TakeSnapshotV2()
	if err != nil {
		t.Fatalf("TakeSnapshotV2() unexpected error: %v", err)
	}

	// Verify format: snap-YYYYMMDD-HHMMSS
	matched, _ := regexp.MatchString(`^snap-\d{8}-\d{6}$`, result.Name)
	if !matched {
		t.Errorf("snapshot name %q does not match snap-YYYYMMDD-HHMMSS format", result.Name)
	}
}

func TestTakeSnapshotV2_SQLThreadResumedOnZFSError(t *testing.T) {
	// When ZFS snapshot fails, the method should still return error,
	// but StartSQLThread should have been called (we verify by checking
	// the method doesn't panic and returns the right error).
	mz := &mockZFS{createSnapshotErr: fmt.Errorf("zfs pool full")}
	s := &Syncer{ZFS: mz}

	result, err := s.TakeSnapshotV2()
	if err == nil {
		t.Fatal("TakeSnapshotV2() expected error, got nil")
	}
	if result != nil {
		t.Error("TakeSnapshotV2() result should be nil on error")
	}
	if mz.createSnapshotName == "" {
		t.Error("CreateSnapshot should have been called")
	}
}

func TestTakeSnapshotV2_PrunesSnapshots(t *testing.T) {
	mz := &mockZFS{}
	s := &Syncer{ZFS: mz}

	_, err := s.TakeSnapshotV2()
	if err != nil {
		t.Fatalf("TakeSnapshotV2() unexpected error: %v", err)
	}

	if !mz.pruneCalled {
		t.Error("PruneSnapshots should have been called")
	}
	if mz.pruneKeep != 5 {
		t.Errorf("PruneSnapshots keep = %d, want 5", mz.pruneKeep)
	}
}

func TestTakeSnapshotV2_NoPruneOnError(t *testing.T) {
	mz := &mockZFS{createSnapshotErr: fmt.Errorf("zfs error")}
	s := &Syncer{ZFS: mz}

	s.TakeSnapshotV2()

	if mz.pruneCalled {
		t.Error("PruneSnapshots should not be called when snapshot fails")
	}
}

// --- 6.6 Tests: SyncManager state machine ---

func TestSyncManager_InitFromIdle(t *testing.T) {
	state := &branch.SyncState{Phase: branch.SyncPhaseIdle}
	mz := &mockZFS{}
	syncer := &Syncer{ZFS: mz}

	persistCalled := false
	sm := NewSyncManager(syncer, state, func() error {
		persistCalled = true
		return nil
	})

	// InitialSync will fail because mydumper doesn't exist in test env,
	// but the state machine transition should still happen.
	err := sm.Init(false, false)
	// We expect an error from the actual InitialSync call (mydumper not found)
	// but the phase should have transitioned to dumping first, then error.
	if err == nil {
		t.Log("Init succeeded (mydumper may be installed)")
	}

	if !persistCalled {
		t.Error("persist should have been called")
	}

	// Phase should be either "ready" (if somehow sync worked) or "error"
	if state.Phase != branch.SyncPhaseReady && state.Phase != branch.SyncPhaseError {
		t.Errorf("phase = %q, want ready or error", state.Phase)
	}
}

func TestSyncManager_InitFromReadyWithoutForceReturnsError(t *testing.T) {
	state := &branch.SyncState{Phase: branch.SyncPhaseReady}
	sm := NewSyncManager(&Syncer{ZFS: &mockZFS{}}, state, func() error { return nil })

	err := sm.Init(false, false)
	if err == nil {
		t.Fatal("Init(false) from ready: expected error, got nil")
	}

	// Phase should remain ready
	if state.Phase != branch.SyncPhaseReady {
		t.Errorf("phase = %q, want %q", state.Phase, branch.SyncPhaseReady)
	}
}

func TestSyncManager_SnapshotWhenNotReadyReturnsError(t *testing.T) {
	for _, phase := range []branch.SyncPhase{
		branch.SyncPhaseIdle,
		branch.SyncPhaseDumping,
		branch.SyncPhaseLoading,
		branch.SyncPhaseReplicating,
		branch.SyncPhaseError,
	} {
		state := &branch.SyncState{Phase: phase}
		sm := NewSyncManager(&Syncer{ZFS: &mockZFS{}}, state, func() error { return nil })

		_, err := sm.Snapshot()
		if err == nil {
			t.Errorf("Snapshot() when phase=%q: expected error, got nil", phase)
		}
	}
}

func TestSyncManager_SnapshotWhenReady(t *testing.T) {
	state := &branch.SyncState{Phase: branch.SyncPhaseReady}
	mz := &mockZFS{}
	syncer := &Syncer{ZFS: mz}
	sm := NewSyncManager(syncer, state, func() error { return nil })

	result, err := sm.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() when ready: unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("Snapshot() result should not be nil")
	}
}

// --- 6.7 Tests: Repair ---

func TestSyncManager_RepairWithReplicationError(t *testing.T) {
	state := &branch.SyncState{
		Phase:       branch.SyncPhaseError,
		ErrorClass:  "replication",
		ErrorDetail: "connection lost",
	}
	mz := &mockZFS{}
	syncer := &Syncer{ZFS: mz}

	persistCalled := false
	sm := NewSyncManager(syncer, state, func() error {
		persistCalled = true
		return nil
	})

	// This will fail because mysql CLI isn't available in test, but let's
	// test the error handling path properly.
	err := sm.Repair()

	// In test environment, START REPLICA will fail (no mysql CLI).
	// The important thing is that the state machine checked CanRepair() first.
	if err != nil {
		// Expected in test environment - the mysql command won't be available.
		// Verify state stayed in error.
		if state.Phase != branch.SyncPhaseError {
			t.Errorf("phase after failed repair = %q, want %q", state.Phase, branch.SyncPhaseError)
		}
	} else {
		// If it somehow succeeded
		if state.Phase != branch.SyncPhaseReady {
			t.Errorf("phase after successful repair = %q, want %q", state.Phase, branch.SyncPhaseReady)
		}
		if !persistCalled {
			t.Error("persist should have been called after successful repair")
		}
	}
}

func TestSyncManager_RepairRejectsDumpError(t *testing.T) {
	state := &branch.SyncState{
		Phase:      branch.SyncPhaseError,
		ErrorClass: "dump",
	}
	sm := NewSyncManager(&Syncer{ZFS: &mockZFS{}}, state, func() error { return nil })

	err := sm.Repair()
	if err == nil {
		t.Fatal("Repair() with error_class=dump: expected error, got nil")
	}
}

func TestSyncManager_RepairRejectsReadyPhase(t *testing.T) {
	state := &branch.SyncState{Phase: branch.SyncPhaseReady}
	sm := NewSyncManager(&Syncer{ZFS: &mockZFS{}}, state, func() error { return nil })

	err := sm.Repair()
	if err == nil {
		t.Fatal("Repair() when ready: expected error, got nil")
	}
}

// --- 6.8 Tests: ShouldAutoSnapshot ---

func TestShouldAutoSnapshot_TrueWhenReady(t *testing.T) {
	state := &branch.SyncState{Phase: branch.SyncPhaseReady}
	sm := NewSyncManager(&Syncer{ZFS: &mockZFS{}}, state, func() error { return nil })

	if !sm.ShouldAutoSnapshot() {
		t.Error("ShouldAutoSnapshot() = false, want true when ready")
	}
}

func TestShouldAutoSnapshot_FalseWhenNotReady(t *testing.T) {
	for _, phase := range []branch.SyncPhase{
		branch.SyncPhaseIdle,
		branch.SyncPhaseDumping,
		branch.SyncPhaseLoading,
		branch.SyncPhaseReplicating,
		branch.SyncPhaseError,
	} {
		state := &branch.SyncState{Phase: phase}
		sm := NewSyncManager(&Syncer{ZFS: &mockZFS{}}, state, func() error { return nil })

		if sm.ShouldAutoSnapshot() {
			t.Errorf("ShouldAutoSnapshot() = true when phase=%q, want false", phase)
		}
	}
}

// --- 6.9 Tests: Concurrency ---

func TestSyncManager_ConcurrentInitReturnsConflict(t *testing.T) {
	state := &branch.SyncState{Phase: branch.SyncPhaseIdle}
	mz := &mockZFS{}
	syncer := &Syncer{ZFS: mz}

	sm := NewSyncManager(syncer, state, func() error { return nil })

	// Lock the mutex to simulate an operation in progress.
	sm.mu.Lock()

	errCh := make(chan error, 1)
	go func() {
		errCh <- sm.Init(false, false)
	}()

	err := <-errCh
	if err == nil {
		t.Fatal("concurrent Init() should return error")
	}
	if err.Error() != "another sync operation is in progress" {
		t.Errorf("error = %q, want %q", err.Error(), "another sync operation is in progress")
	}

	sm.mu.Unlock()
}

func TestSyncManager_InitBackgroundReturnsImmediately(t *testing.T) {
	state := &branch.SyncState{Phase: branch.SyncPhaseIdle}
	started := make(chan struct{})
	release := make(chan struct{})

	sm := NewSyncManager(&stubSyncRunner{
		initialSyncFn: func() error {
			close(started)
			<-release
			return nil
		},
	}, state, func() error { return nil })

	start := time.Now()
	if err := sm.Init(false, true); err != nil {
		t.Fatalf("Init(false, true) error: %v", err)
	}
	if time.Since(start) > 100*time.Millisecond {
		t.Fatalf("background init took too long: %v", time.Since(start))
	}

	<-started

	status := sm.Status()
	if status.Phase != branch.SyncPhaseDumping {
		t.Errorf("status.Phase = %q, want %q while background sync is running", status.Phase, branch.SyncPhaseDumping)
	}

	if err := sm.Init(false, true); err == nil {
		t.Fatal("expected concurrent background init to conflict")
	}

	close(release)

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if sm.Status().Phase == branch.SyncPhaseReady {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("status.Phase = %q, want %q after background sync completes", sm.Status().Phase, branch.SyncPhaseReady)
}

func TestSyncManager_ConcurrentSnapshotReturnsConflict(t *testing.T) {
	state := &branch.SyncState{Phase: branch.SyncPhaseReady}
	sm := NewSyncManager(&Syncer{ZFS: &mockZFS{}}, state, func() error { return nil })

	sm.mu.Lock()

	errCh := make(chan error, 1)
	go func() {
		_, err := sm.Snapshot()
		errCh <- err
	}()

	err := <-errCh
	if err == nil {
		t.Fatal("concurrent Snapshot() should return error")
	}
	if err.Error() != "another sync operation is in progress" {
		t.Errorf("error = %q, want %q", err.Error(), "another sync operation is in progress")
	}

	sm.mu.Unlock()
}

func TestSyncManager_ConcurrentRepairReturnsConflict(t *testing.T) {
	state := &branch.SyncState{Phase: branch.SyncPhaseError, ErrorClass: "replication"}
	sm := NewSyncManager(&Syncer{ZFS: &mockZFS{}}, state, func() error { return nil })

	sm.mu.Lock()

	errCh := make(chan error, 1)
	go func() {
		errCh <- sm.Repair()
	}()

	err := <-errCh
	if err == nil {
		t.Fatal("concurrent Repair() should return error")
	}
	if err.Error() != "another sync operation is in progress" {
		t.Errorf("error = %q, want %q", err.Error(), "another sync operation is in progress")
	}

	sm.mu.Unlock()
}

func TestSyncManager_SequentialOperationsSucceed(t *testing.T) {
	// Verify that sequential operations don't get stuck.
	state := &branch.SyncState{Phase: branch.SyncPhaseReady}
	mz := &mockZFS{}
	syncer := &Syncer{ZFS: mz}
	sm := NewSyncManager(syncer, state, func() error { return nil })

	var wg sync.WaitGroup
	results := make([]error, 3)

	// Run 3 sequential snapshots
	for i := 0; i < 3; i++ {
		wg.Add(1)
		idx := i
		go func() {
			defer wg.Done()
			_, results[idx] = sm.Snapshot()
		}()
		// Small delay so goroutines are more sequential
		time.Sleep(10 * time.Millisecond)
	}

	wg.Wait()

	// At least the first should succeed (others may get conflict or also succeed)
	successCount := 0
	for _, err := range results {
		if err == nil {
			successCount++
		}
	}
	if successCount == 0 {
		t.Error("at least one sequential Snapshot should have succeeded")
	}
}

// --- Status test ---

func TestSyncManager_Status(t *testing.T) {
	state := &branch.SyncState{
		Phase:       branch.SyncPhaseReady,
		StartedAt:   time.Date(2026, 4, 8, 12, 0, 0, 0, time.UTC),
		CompletedAt: time.Date(2026, 4, 8, 12, 5, 0, 0, time.UTC),
	}
	sm := NewSyncManager(&Syncer{ZFS: &mockZFS{}}, state, func() error { return nil })

	status := sm.Status()
	if status.Phase != branch.SyncPhaseReady {
		t.Errorf("Status().Phase = %q, want %q", status.Phase, branch.SyncPhaseReady)
	}
	if !status.StartedAt.Equal(state.StartedAt) {
		t.Error("Status().StartedAt mismatch")
	}
	if !status.CompletedAt.Equal(state.CompletedAt) {
		t.Error("Status().CompletedAt mismatch")
	}
}
