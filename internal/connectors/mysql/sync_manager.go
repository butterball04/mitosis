package mysql

import (
	"fmt"
	"sync"
	"time"

	"github.com/butterball04/mitosis/internal/branch"
)

// SyncManager wraps a Syncer with state management, concurrency control,
// and phase gate checks. It serializes mutating sync operations behind a
// mutex and transitions the shared SyncState through the state machine
// defined in branch/state_v2.go.
type syncRunner interface {
	InitialSync(force bool) error
	TakeSnapshotV2() (*SnapshotResult, error)
	StartReplica() error
	ReplicaStatus() (ReplicationStatus, error)
}

// RefreshReplication polls the base replica and durably records its health.
func (sm *SyncManager) RefreshReplication() error {
	status, err := sm.syncer.ReplicaStatus()
	now := time.Now()

	sm.stateMu.Lock()
	sm.state.ReplicationCheckedAt = now
	if err != nil {
		sm.state.ReplicationRunning = false
		sm.state.ReplicationLagSeconds = nil
		sm.state.ReplicationError = err.Error()
	} else {
		sm.state.ReplicationRunning = status.Running
		sm.state.ReplicationLagSeconds = status.SecondsBehind
		sm.state.ReplicationError = status.LastError
	}
	sm.stateMu.Unlock()

	if persistErr := sm.persist(); persistErr != nil {
		return fmt.Errorf("persist replication status: %w", persistErr)
	}
	return err
}

type SyncManager struct {
	syncer  syncRunner
	state   *branch.SyncState
	mu      sync.Mutex
	stateMu sync.RWMutex
	persist func() error
}

// NewSyncManager creates a SyncManager that manages the given Syncer's
// lifecycle. The state pointer must point to the Manager's SyncState field
// so updates are visible to PersistState. The persist callback is called
// after every state transition to write the state to disk.
func NewSyncManager(syncer syncRunner, state *branch.SyncState, persist func() error) *SyncManager {
	return &SyncManager{
		syncer:  syncer,
		state:   state,
		persist: persist,
	}
}

// Init starts an initial sync. It checks CanInitSync, transitions phases,
// runs the underlying Syncer.InitialSync, and updates state accordingly.
// If force is true, re-initialization from "ready" state is allowed.
// The background flag is reserved for asynchronous execution.
func (sm *SyncManager) Init(force bool, background bool) error {
	if !sm.mu.TryLock() {
		return fmt.Errorf("another sync operation is in progress")
	}

	sm.stateMu.Lock()
	if err := sm.state.CanInitSync(force); err != nil {
		sm.stateMu.Unlock()
		sm.mu.Unlock()
		return err
	}

	sm.state.Phase = branch.SyncPhaseDumping
	sm.state.ErrorClass = ""
	sm.state.ErrorDetail = ""
	sm.state.StartedAt = time.Now()
	sm.state.CompletedAt = time.Time{}
	sm.state.TablesTotal = 0
	sm.state.TablesCompleted = 0
	sm.state.BytesTotal = 0
	sm.state.BytesTransferred = 0
	sm.state.ThroughputBytesPerSec = 0
	sm.state.EstimatedRemainingSeconds = 0
	sm.state.LastSnapshotName = ""
	sm.stateMu.Unlock()
	if err := sm.persist(); err != nil {
		sm.mu.Unlock()
		return fmt.Errorf("persist state after phase transition: %w", err)
	}

	if background {
		go sm.runInit(force)
		return nil
	}

	return sm.runInit(force)
}

func (sm *SyncManager) runInit(force bool) error {
	defer sm.mu.Unlock()

	if syncer, ok := sm.syncer.(*Syncer); ok {
		syncer.Progress = sm.applyProgress
		defer func() { syncer.Progress = nil }()
	}

	if err := sm.syncer.InitialSync(force); err != nil {
		sm.stateMu.RLock()
		failedPhase := sm.state.Phase
		sm.stateMu.RUnlock()

		sm.stateMu.Lock()
		sm.state.Phase = branch.SyncPhaseError
		sm.state.ErrorClass = errorClassForPhase(failedPhase)
		sm.state.ErrorDetail = err.Error()
		sm.stateMu.Unlock()
		sm.persist() // best-effort persist on error
		return err
	}

	sm.stateMu.Lock()
	sm.state.Phase = branch.SyncPhaseReady
	sm.state.CompletedAt = time.Now()
	sm.stateMu.Unlock()
	if err := sm.persist(); err != nil {
		return fmt.Errorf("persist state after sync complete: %w", err)
	}

	return nil
}

func (sm *SyncManager) applyProgress(progress SyncProgress) {
	sm.stateMu.Lock()
	defer sm.stateMu.Unlock()

	if progress.Phase != "" {
		sm.state.Phase = progress.Phase
	}
	sm.state.TablesTotal = progress.TablesTotal
	sm.state.TablesCompleted = progress.TablesCompleted
	sm.state.BytesTotal = progress.BytesTotal
	sm.state.BytesTransferred = progress.BytesTransferred
	sm.state.ThroughputBytesPerSec = progress.ThroughputBytesPerSec
	sm.state.EstimatedRemainingSeconds = progress.EstimatedRemainingSeconds
	if progress.LastSnapshotName != "" {
		sm.state.LastSnapshotName = progress.LastSnapshotName
	}
}

func errorClassForPhase(phase branch.SyncPhase) string {
	switch phase {
	case branch.SyncPhaseDumping:
		return "dump"
	case branch.SyncPhaseLoading:
		return "load"
	case branch.SyncPhaseReplicating:
		return "replication"
	default:
		return string(phase)
	}
}

// Snapshot takes a point-in-time snapshot. It checks CanSnapshot before
// proceeding, and delegates to the Syncer's TakeSnapshot method.
func (sm *SyncManager) Snapshot() (*SnapshotResult, error) {
	if !sm.mu.TryLock() {
		return nil, fmt.Errorf("another sync operation is in progress")
	}
	defer sm.mu.Unlock()

	sm.stateMu.RLock()
	err := sm.state.CanSnapshot()
	sm.stateMu.RUnlock()
	if err != nil {
		return nil, err
	}

	if err := sm.RefreshReplication(); err != nil {
		return nil, fmt.Errorf("refresh replication before snapshot: %w", err)
	}
	if err := sm.replicationSnapshotEligibility(); err != nil {
		return nil, err
	}

	result, err := sm.syncer.TakeSnapshotV2()
	if err != nil {
		return nil, err
	}

	sm.stateMu.Lock()
	sm.state.LastSnapshotName = result.Name
	sm.stateMu.Unlock()
	if err := sm.persist(); err != nil {
		return result, fmt.Errorf("persist state after snapshot: %w", err)
	}

	return result, nil
}

// Repair attempts to reconnect MySQL replication. It is only allowed when
// the sync state is in error with error_class "replication".
func (sm *SyncManager) Repair() error {
	if !sm.mu.TryLock() {
		return fmt.Errorf("another sync operation is in progress")
	}
	defer sm.mu.Unlock()

	sm.stateMu.RLock()
	err := sm.state.CanRepair()
	sm.stateMu.RUnlock()
	if err != nil {
		return err
	}

	if err := sm.syncer.StartReplica(); err != nil {
		sm.stateMu.Lock()
		sm.state.ErrorDetail = err.Error()
		sm.stateMu.Unlock()
		sm.persist() // best-effort
		return fmt.Errorf("repair replication: %w", err)
	}

	sm.stateMu.Lock()
	sm.state.Phase = branch.SyncPhaseReady
	sm.state.ErrorClass = ""
	sm.state.ErrorDetail = ""
	sm.stateMu.Unlock()
	if err := sm.persist(); err != nil {
		return fmt.Errorf("persist state after repair: %w", err)
	}

	return nil
}

// Status returns a copy of the current sync state.
func (sm *SyncManager) Status() branch.SyncState {
	sm.stateMu.RLock()
	defer sm.stateMu.RUnlock()
	return *sm.state
}

// SnapshotNoResult is the same as Snapshot but discards the result.
// It satisfies the api.SyncHandler interface.
func (sm *SyncManager) SnapshotNoResult() error {
	_, err := sm.Snapshot()
	return err
}

// ShouldAutoSnapshot returns true if the sync state is ready and an
// automatic snapshot should be taken.
func (sm *SyncManager) ShouldAutoSnapshot() bool {
	sm.stateMu.RLock()
	defer sm.stateMu.RUnlock()
	return sm.state.Phase == branch.SyncPhaseReady &&
		sm.state.ReplicationRunning &&
		sm.state.ReplicationLagSeconds != nil &&
		*sm.state.ReplicationLagSeconds <= 120
}

func (sm *SyncManager) replicationSnapshotEligibility() error {
	sm.stateMu.RLock()
	defer sm.stateMu.RUnlock()
	status := ReplicationStatus{
		Running:       sm.state.ReplicationRunning,
		SecondsBehind: sm.state.ReplicationLagSeconds,
	}
	if err := status.SnapshotEligibility(120); err != nil {
		return fmt.Errorf("cannot snapshot: %w", err)
	}
	return nil
}
