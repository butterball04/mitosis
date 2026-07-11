package branch

import (
	"encoding/json"
	"fmt"
	"time"
)

// SyncPhase represents the current phase of the sync lifecycle.
type SyncPhase string

const (
	SyncPhaseIdle        SyncPhase = "idle"
	SyncPhaseDumping     SyncPhase = "dumping"
	SyncPhaseLoading     SyncPhase = "loading"
	SyncPhaseReplicating SyncPhase = "replicating"
	SyncPhaseReady       SyncPhase = "ready"
	SyncPhaseError       SyncPhase = "error"
)

// SyncState tracks the current state of the initial sync pipeline.
type SyncState struct {
	Phase                     SyncPhase `json:"phase"`
	ErrorClass                string    `json:"error_class,omitempty"`
	ErrorDetail               string    `json:"error_detail,omitempty"`
	StartedAt                 time.Time `json:"started_at,omitempty"`
	CompletedAt               time.Time `json:"completed_at,omitempty"`
	TablesTotal               int       `json:"tables_total,omitempty"`
	TablesCompleted           int       `json:"tables_completed,omitempty"`
	BytesTotal                int64     `json:"bytes_total,omitempty"`
	BytesTransferred          int64     `json:"bytes_transferred,omitempty"`
	ThroughputBytesPerSec     float64   `json:"throughput_bytes_per_sec,omitempty"`
	EstimatedRemainingSeconds int64     `json:"estimated_remaining_seconds,omitempty"`
	LastSnapshotName          string    `json:"last_snapshot_name,omitempty"`
	ReplicationRunning        bool      `json:"replication_running"`
	ReplicationLagSeconds     *int      `json:"replication_lag_seconds,omitempty"`
	ReplicationCheckedAt      time.Time `json:"replication_checked_at,omitempty"`
	ReplicationError          string    `json:"replication_error,omitempty"`
}

// CanInitSync returns nil if sync init is allowed from the current state.
// It is allowed from idle or error, or from ready if force is true.
func (s SyncState) CanInitSync(force bool) error {
	switch s.Phase {
	case SyncPhaseIdle, SyncPhaseError:
		return nil
	case SyncPhaseReady:
		if force {
			return nil
		}
		return fmt.Errorf("sync is already ready; use force to re-initialize")
	default:
		return fmt.Errorf("cannot init sync while phase is %q", s.Phase)
	}
}

// CanSnapshot returns nil if taking a snapshot is allowed (only when phase is ready).
func (s SyncState) CanSnapshot() error {
	if s.Phase != SyncPhaseReady {
		return fmt.Errorf("cannot snapshot: sync phase is %q, must be %q", s.Phase, SyncPhaseReady)
	}
	return nil
}

// CanRepair returns nil if sync repair is allowed. Operators may explicitly
// reconfigure a channel from ready because older state files did not persist
// replication health and could report ready while the IO thread was stopped.
func (s SyncState) CanRepair() error {
	if s.Phase == SyncPhaseReady {
		return nil
	}
	if s.Phase != SyncPhaseError {
		return fmt.Errorf("cannot repair: sync phase is %q, must be %q or %q", s.Phase, SyncPhaseReady, SyncPhaseError)
	}
	if s.ErrorClass != "replication" {
		return fmt.Errorf("cannot repair: error class is %q, only %q errors are repairable", s.ErrorClass, "replication")
	}
	return nil
}

// BranchCredentials holds per-branch database credentials.
type BranchCredentials struct {
	Username  string    `json:"username"`
	Password  string    `json:"password"`
	CreatedAt time.Time `json:"created_at"`
}

// StateFileV2 is the v2 on-disk state schema.
type StateFileV2 struct {
	Version   int                `json:"version"`
	Connector string             `json:"connector"`
	Sync      SyncState          `json:"sync"`
	Branches  map[string]*Branch `json:"branches"`
}

// stateFileV2Wire is the JSON wire format that uses BranchDisk for branches.
type stateFileV2Wire struct {
	Version   int                    `json:"version"`
	Connector string                 `json:"connector"`
	Sync      SyncState              `json:"sync"`
	Branches  map[string]*BranchDisk `json:"branches"`
}

// MarshalJSON serializes StateFileV2 to JSON, including branch credentials.
func (s StateFileV2) MarshalJSON() ([]byte, error) {
	wire := stateFileV2Wire{
		Version:   s.Version,
		Connector: s.Connector,
		Sync:      s.Sync,
		Branches:  make(map[string]*BranchDisk, len(s.Branches)),
	}
	for name, b := range s.Branches {
		d := MarshalBranchForDisk(b)
		wire.Branches[name] = &d
	}
	return json.Marshal(wire)
}

// UnmarshalJSON deserializes StateFileV2 from JSON, restoring branch credentials.
func (s *StateFileV2) UnmarshalJSON(data []byte) error {
	var wire stateFileV2Wire
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	s.Version = wire.Version
	s.Connector = wire.Connector
	s.Sync = wire.Sync
	s.Branches = make(map[string]*Branch, len(wire.Branches))
	for name, d := range wire.Branches {
		s.Branches[name] = UnmarshalBranchFromDisk(*d)
	}
	return nil
}

// BranchDisk is the on-disk representation that includes credentials.
type BranchDisk struct {
	Branch
	Credentials BranchCredentials `json:"credentials"`
}

// MarshalBranchForDisk converts a Branch to its on-disk representation,
// embedding credentials that are excluded from API JSON serialization.
func MarshalBranchForDisk(b *Branch) BranchDisk {
	return BranchDisk{
		Branch:      *b,
		Credentials: b.Credentials,
	}
}

// UnmarshalBranchFromDisk converts the on-disk representation back to a Branch,
// restoring the credentials field that json:"-" would otherwise skip.
func UnmarshalBranchFromDisk(d BranchDisk) *Branch {
	b := d.Branch
	b.Credentials = d.Credentials
	return &b
}
