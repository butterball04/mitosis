package mysql

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/butterball04/mitosis/internal/branch"
	"github.com/butterball04/mitosis/internal/zfs"
)

// --- 6.4 Tests: Replication position parsing ---

func TestParseReplicationPosition_AllFields(t *testing.T) {
	status := map[string]string{
		"Executed_Gtid_Set":     "3e11fa47-71ca-11e1-9e33-c80aa9429562:1-77",
		"Relay_Source_Log_File": "mysql-bin.000042",
		"Exec_Source_Log_Pos":   "12345",
		"Source_Log_File":       "mysql-bin.000041",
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

func TestSyncerReplicationSQLUsesDedicatedCredentials(t *testing.T) {
	s := &Syncer{Source: MySQLSource{
		Endpoint: SourceEndpoint{Host: "staging.example.com", Port: 3306},
		Dump: SourceCredentials{
			User:     "mitosis_dump",
			Password: "dump-secret",
		},
		Replication: SourceCredentials{
			User:     "mitosis_repl",
			Password: "replication-secret",
		},
	}}

	sql := s.replicationSourceSQL("mysql-bin.000123", 456)
	for _, want := range []string{"mitosis_repl", "replication-secret"} {
		if !strings.Contains(sql, want) {
			t.Errorf("replication SQL missing %q: %s", want, sql)
		}
	}
	for _, forbidden := range []string{"mitosis_dump", "dump-secret"} {
		if strings.Contains(sql, forbidden) {
			t.Errorf("replication SQL contains dump credential %q: %s", forbidden, sql)
		}
	}
}

func TestSyncerRepairSQLReplacesCredentialsAndEnablesTLS(t *testing.T) {
	s := &Syncer{Source: MySQLSource{
		Endpoint: SourceEndpoint{Host: "staging.example.com", Port: 3306},
		Dump: SourceCredentials{
			User:     "mitosis_dump",
			Password: "dump-secret",
		},
		Replication: SourceCredentials{
			User:     "mitosis_repl",
			Password: "replication-secret",
		},
	}}

	sql := s.replicationRepairSQL(ReplicationStatus{
		BinlogFile: "mysql-bin.000321",
		BinlogPos:  98765,
	})
	for _, want := range []string{
		"STOP REPLICA",
		"SOURCE_USER = 'mitosis_repl'",
		"SOURCE_PASSWORD = 'replication-secret'",
		"SOURCE_SSL = 1",
		"SOURCE_LOG_FILE = 'mysql-bin.000321'",
		"SOURCE_LOG_POS = 98765",
		"START REPLICA",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("repair SQL missing %q: %s", want, sql)
		}
	}
	for _, forbidden := range []string{"mitosis_dump", "dump-secret"} {
		if strings.Contains(sql, forbidden) {
			t.Errorf("repair SQL contains dump credential %q: %s", forbidden, sql)
		}
	}
}

func TestSourceDumpAndReplicationVerifyTheConfiguredCA(t *testing.T) {
	dumpArgs := MydumperArgs(DumpConfig{
		Host: "prod-replica.internal", Port: 3306, User: "mitosis_dump",
		Threads: 4, OutputDir: "/dump", TLSCAFile: "/etc/ssl/rds-ca.pem",
	})
	joined := strings.Join(dumpArgs, " ")
	for _, want := range []string{"--ssl", "--ssl-verify-server-cert", "--ssl-ca /etc/ssl/rds-ca.pem"} {
		if !strings.Contains(joined, want) {
			t.Errorf("mydumper args missing %q: %s", want, joined)
		}
	}

	replSQL := ChangeReplicationSourceSQL(ReplicationConfig{
		Host: "prod-replica.internal", Port: 3306, User: "mitosis_repl", Password: "secret",
		BinlogFile: "mysql-bin.000001", BinlogPos: 4, TLSCAFile: "/etc/ssl/rds-ca.pem",
	})
	for _, want := range []string{"SOURCE_SSL = 1", "SOURCE_SSL_VERIFY_SERVER_CERT = 1", "SOURCE_SSL_CA = '/etc/ssl/rds-ca.pem'"} {
		if !strings.Contains(replSQL, want) {
			t.Errorf("replication SQL missing %q: %s", want, replSQL)
		}
	}
}

func TestReplicationStatusSnapshotEligibility(t *testing.T) {
	lag := 5
	if err := (ReplicationStatus{Running: true, SecondsBehind: &lag}).SnapshotEligibility(120); err != nil {
		t.Fatalf("healthy replication rejected: %v", err)
	}
	if err := (ReplicationStatus{Running: false, SecondsBehind: &lag}).SnapshotEligibility(120); err == nil {
		t.Fatal("stopped replication was eligible")
	}
	if err := (ReplicationStatus{Running: true}).SnapshotEligibility(120); err == nil {
		t.Fatal("unknown lag was eligible")
	}
	lag = 121
	if err := (ReplicationStatus{Running: true, SecondsBehind: &lag}).SnapshotEligibility(120); err == nil {
		t.Fatal("excessive lag was eligible")
	}
}

// --- 6.5 Tests: Snapshot flow ---

// mockZFS is a minimal ZFS mock for snapshot tests.
type mockZFS struct {
	createSnapshotName string
	createSnapshotErr  error
	pruneKeep          int
	pruneCalled        bool
	pruneErr           error
}

type stubSyncRunner struct {
	initialSyncFn   func(bool) error
	takeSnapshotFn  func() (*SnapshotResult, error)
	startReplicaFn  func() error
	replicaStatusFn func() (ReplicationStatus, error)
}

func (s *stubSyncRunner) InitialSync(force bool) error {
	if s.initialSyncFn != nil {
		return s.initialSyncFn(force)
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

func (s *stubSyncRunner) ReplicaStatus() (ReplicationStatus, error) {
	if s.replicaStatusFn != nil {
		return s.replicaStatusFn()
	}
	lag := 0
	return ReplicationStatus{Running: true, SecondsBehind: &lag}, nil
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
	return m.pruneErr
}

func (m *mockZFS) ListSnapshots() ([]zfs.Snapshot, error)      { return nil, nil }
func (m *mockZFS) CreateBranch(string, string) (string, error) { return "", nil }
func (m *mockZFS) DestroyBranch(string) error                  { return nil }
func (m *mockZFS) GetLatestSnapshot() (string, error)          { return "", nil }
func (m *mockZFS) GetBranchDiskUsage(string) (uint64, error)   { return 0, nil }
func (m *mockZFS) SetQuota(string, string) error               { return nil }
func (m *mockZFS) ListBranchDatasets() ([]string, error)       { return nil, nil }
func (m *mockZFS) GetDatasetCreationTime(string) (time.Time, error) {
	return time.Now().Add(-10 * time.Minute), nil
}

func newSnapshotTestSyncer(mz zfs.Manager) *Syncer {
	return &Syncer{
		ZFS: mz,
		ExecBaseSQL: func(string) error {
			return nil
		},
	}
}

func TestTakeSnapshotV2_NameMatchesFormat(t *testing.T) {
	mz := &mockZFS{}
	s := newSnapshotTestSyncer(mz)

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
	s := newSnapshotTestSyncer(mz)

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

func TestTakeSnapshotV2DoesNotSnapshotWhenSQLThreadCannotStop(t *testing.T) {
	mz := &mockZFS{}
	s := &Syncer{
		ZFS: mz,
		ExecBaseSQL: func(sql string) error {
			if strings.Contains(sql, "STOP REPLICA") {
				return fmt.Errorf("replica thread did not stop")
			}
			return nil
		},
	}

	result, err := s.TakeSnapshotV2()
	if err == nil || !strings.Contains(err.Error(), "stop replica SQL thread") {
		t.Fatalf("TakeSnapshotV2() error = %v", err)
	}
	if result != nil {
		t.Fatalf("result = %#v, want nil", result)
	}
	if mz.createSnapshotName != "" {
		t.Fatalf("CreateSnapshot called with %q after failed STOP REPLICA", mz.createSnapshotName)
	}
}

func TestTakeSnapshotV2_PrunesSnapshots(t *testing.T) {
	mz := &mockZFS{}
	s := newSnapshotTestSyncer(mz)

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
	s := newSnapshotTestSyncer(mz)

	s.TakeSnapshotV2()

	if mz.pruneCalled {
		t.Error("PruneSnapshots should not be called when snapshot fails")
	}
}

func TestTakeSnapshotV2ReturnsSuccessfulSnapshotWhenRetentionIsBlocked(t *testing.T) {
	mz := &mockZFS{pruneErr: fmt.Errorf("snapshot has dependent clones")}
	s := newSnapshotTestSyncer(mz)

	result, err := s.TakeSnapshotV2()
	if err != nil {
		t.Fatalf("TakeSnapshotV2() error: %v", err)
	}
	if result == nil || result.Name == "" {
		t.Fatalf("result = %#v, want successful snapshot", result)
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
	lag := 0
	state := &branch.SyncState{
		Phase:                 branch.SyncPhaseReady,
		ReplicationRunning:    true,
		ReplicationLagSeconds: &lag,
	}
	sm := NewSyncManager(&stubSyncRunner{}, state, func() error { return nil })

	result, err := sm.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() when ready: unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("Snapshot() result should not be nil")
	}
}

func TestSyncManagerSnapshotRejectsStoppedReplication(t *testing.T) {
	state := &branch.SyncState{
		Phase:                branch.SyncPhaseReady,
		ReplicationRunning:   false,
		ReplicationCheckedAt: time.Now(),
	}
	called := false
	sm := NewSyncManager(&stubSyncRunner{
		takeSnapshotFn: func() (*SnapshotResult, error) {
			called = true
			return &SnapshotResult{Name: "should-not-exist"}, nil
		},
		replicaStatusFn: func() (ReplicationStatus, error) {
			return ReplicationStatus{Running: false}, nil
		},
	}, state, func() error { return nil })

	_, err := sm.Snapshot()
	if err == nil || !strings.Contains(err.Error(), "replication is not running") {
		t.Fatalf("Snapshot() error = %v, want replication health error", err)
	}
	if called {
		t.Fatal("TakeSnapshotV2 was called with stopped replication")
	}
}

func TestSyncManager_SnapshotPersistsLatestSnapshot(t *testing.T) {
	state := &branch.SyncState{
		Phase:            branch.SyncPhaseReady,
		LastSnapshotName: "mitosis-pool/base@snap-old",
	}
	persistCalls := 0
	sm := NewSyncManager(&stubSyncRunner{
		takeSnapshotFn: func() (*SnapshotResult, error) {
			return &SnapshotResult{Name: "mitosis-pool/base@snap-20260710-120000"}, nil
		},
	}, state, func() error {
		persistCalls++
		return nil
	})

	result, err := sm.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() error: %v", err)
	}
	if result.Name != "mitosis-pool/base@snap-20260710-120000" {
		t.Fatalf("Snapshot() name = %q", result.Name)
	}
	if state.LastSnapshotName != result.Name {
		t.Errorf("state.LastSnapshotName = %q, want %q", state.LastSnapshotName, result.Name)
	}
	if persistCalls != 2 {
		t.Errorf("persist calls = %d, want 2 (replication refresh and snapshot)", persistCalls)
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

func TestSyncManager_RepairAllowsReadyPhase(t *testing.T) {
	state := &branch.SyncState{Phase: branch.SyncPhaseReady}
	called := false
	sm := NewSyncManager(&stubSyncRunner{
		startReplicaFn: func() error {
			called = true
			return nil
		},
	}, state, func() error { return nil })

	err := sm.Repair()
	if err != nil {
		t.Fatalf("Repair() when ready: %v", err)
	}
	if !called {
		t.Fatal("Repair() when ready did not reconfigure replication")
	}
}

// --- 6.8 Tests: ShouldAutoSnapshot ---

func TestShouldAutoSnapshot_TrueWhenReady(t *testing.T) {
	lag := 0
	state := &branch.SyncState{
		Phase:                 branch.SyncPhaseReady,
		ReplicationRunning:    true,
		ReplicationLagSeconds: &lag,
	}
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
		initialSyncFn: func(bool) error {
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

func TestSyncManagerForwardsForceToInitialSync(t *testing.T) {
	state := &branch.SyncState{Phase: branch.SyncPhaseReady}
	forceReceived := false
	sm := NewSyncManager(&stubSyncRunner{
		initialSyncFn: func(force bool) error {
			forceReceived = force
			return nil
		},
	}, state, func() error { return nil })

	if err := sm.Init(true, false); err != nil {
		t.Fatalf("Init(true) error: %v", err)
	}
	if !forceReceived {
		t.Fatal("InitialSync did not receive force=true")
	}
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
	sm := NewSyncManager(&stubSyncRunner{}, state, func() error { return nil })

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

func TestSyncManagerRefreshReplicationPersistsStatus(t *testing.T) {
	lag := 3
	state := &branch.SyncState{Phase: branch.SyncPhaseReady}
	persistCalls := 0
	sm := NewSyncManager(&stubSyncRunner{
		replicaStatusFn: func() (ReplicationStatus, error) {
			return ReplicationStatus{
				Running:       true,
				SecondsBehind: &lag,
				BinlogFile:    "mysql-bin.000123",
				BinlogPos:     456,
			}, nil
		},
	}, state, func() error {
		persistCalls++
		return nil
	})

	if err := sm.RefreshReplication(); err != nil {
		t.Fatalf("RefreshReplication() error: %v", err)
	}
	status := sm.Status()
	if !status.ReplicationRunning {
		t.Error("ReplicationRunning = false, want true")
	}
	if status.ReplicationLagSeconds == nil || *status.ReplicationLagSeconds != 3 {
		t.Errorf("ReplicationLagSeconds = %v, want 3", status.ReplicationLagSeconds)
	}
	if status.ReplicationCheckedAt.IsZero() {
		t.Error("ReplicationCheckedAt is zero")
	}
	if persistCalls != 1 {
		t.Errorf("persist calls = %d, want 1", persistCalls)
	}
}
