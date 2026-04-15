package branch_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/butterball04/mitosis/internal/branch"
)

// --- 3.2 SyncState validation tests ---

func TestCanInitSync_AllowsFromIdle(t *testing.T) {
	s := branch.SyncState{Phase: branch.SyncPhaseIdle}
	if err := s.CanInitSync(false); err != nil {
		t.Errorf("CanInitSync(false) from idle: unexpected error: %v", err)
	}
}

func TestCanInitSync_RejectsFromReady_WithoutForce(t *testing.T) {
	s := branch.SyncState{Phase: branch.SyncPhaseReady}
	if err := s.CanInitSync(false); err == nil {
		t.Error("CanInitSync(false) from ready: expected error, got nil")
	}
}

func TestCanInitSync_AllowsFromReady_WithForce(t *testing.T) {
	s := branch.SyncState{Phase: branch.SyncPhaseReady}
	if err := s.CanInitSync(true); err != nil {
		t.Errorf("CanInitSync(true) from ready: unexpected error: %v", err)
	}
}

func TestCanInitSync_AllowsFromError(t *testing.T) {
	s := branch.SyncState{Phase: branch.SyncPhaseError, ErrorClass: "dump"}
	if err := s.CanInitSync(false); err != nil {
		t.Errorf("CanInitSync(false) from error: unexpected error: %v", err)
	}
}

func TestCanInitSync_RejectsFromDumping(t *testing.T) {
	s := branch.SyncState{Phase: branch.SyncPhaseDumping}
	if err := s.CanInitSync(false); err == nil {
		t.Error("CanInitSync(false) from dumping: expected error, got nil")
	}
}

func TestCanSnapshot_OnlyWhenReady(t *testing.T) {
	ready := branch.SyncState{Phase: branch.SyncPhaseReady}
	if err := ready.CanSnapshot(); err != nil {
		t.Errorf("CanSnapshot() when ready: unexpected error: %v", err)
	}

	for _, phase := range []branch.SyncPhase{
		branch.SyncPhaseIdle,
		branch.SyncPhaseDumping,
		branch.SyncPhaseLoading,
		branch.SyncPhaseReplicating,
		branch.SyncPhaseError,
	} {
		s := branch.SyncState{Phase: phase}
		if err := s.CanSnapshot(); err == nil {
			t.Errorf("CanSnapshot() when phase=%q: expected error, got nil", phase)
		}
	}
}

func TestCanRepair_OnlyWhenErrorReplication(t *testing.T) {
	s := branch.SyncState{Phase: branch.SyncPhaseError, ErrorClass: "replication"}
	if err := s.CanRepair(); err != nil {
		t.Errorf("CanRepair() with error_class=replication: unexpected error: %v", err)
	}
}

func TestCanRepair_RejectsDumpAndLoadErrors(t *testing.T) {
	for _, ec := range []string{"dump", "load"} {
		s := branch.SyncState{Phase: branch.SyncPhaseError, ErrorClass: ec}
		if err := s.CanRepair(); err == nil {
			t.Errorf("CanRepair() with error_class=%q: expected error, got nil", ec)
		}
	}
}

func TestCanRepair_RejectsNonErrorPhase(t *testing.T) {
	s := branch.SyncState{Phase: branch.SyncPhaseReady}
	if err := s.CanRepair(); err == nil {
		t.Error("CanRepair() when phase=ready: expected error, got nil")
	}
}

// --- 3.3 Credentials serialization tests ---

func TestBranchCredentialsExcludedFromRegularJSON(t *testing.T) {
	b := branch.Branch{
		Name:         "test-branch",
		Port:         4001,
		Credentials: branch.BranchCredentials{
			Username:  "branch_user",
			Password:  "secret123",
			CreatedAt: time.Date(2026, 4, 8, 12, 0, 0, 0, time.UTC),
		},
		CredentialsPending: false,
	}

	data, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("json.Marshal(Branch) error: %v", err)
	}

	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("json.Unmarshal error: %v", err)
	}

	if _, found := raw["credentials"]; found {
		t.Error("Branch JSON should not contain 'credentials' field (json:\"-\")")
	}
	if _, found := raw["username"]; found {
		t.Error("Branch JSON should not contain 'username' (from credentials)")
	}
	if _, found := raw["password"]; found {
		t.Error("Branch JSON should not contain 'password' (from credentials)")
	}
}

func TestBranchDiskIncludesCredentials(t *testing.T) {
	creds := branch.BranchCredentials{
		Username:  "branch_user",
		Password:  "secret123",
		CreatedAt: time.Date(2026, 4, 8, 12, 0, 0, 0, time.UTC),
	}

	b := &branch.Branch{
		Name:               "test-branch",
		Port:               4001,
		Credentials:        creds,
		CredentialsPending: false,
	}

	disk := branch.MarshalBranchForDisk(b)
	data, err := json.Marshal(disk)
	if err != nil {
		t.Fatalf("json.Marshal(branchDisk) error: %v", err)
	}

	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("json.Unmarshal error: %v", err)
	}

	credsRaw, found := raw["credentials"]
	if !found {
		t.Fatal("branchDisk JSON should contain 'credentials' field")
	}

	credsMap, ok := credsRaw.(map[string]interface{})
	if !ok {
		t.Fatal("credentials should be a JSON object")
	}
	if credsMap["username"] != "branch_user" {
		t.Errorf("credentials.username = %v, want %q", credsMap["username"], "branch_user")
	}
	if credsMap["password"] != "secret123" {
		t.Errorf("credentials.password = %v, want %q", credsMap["password"], "secret123")
	}
}

// --- 3.1 stateFileV2 round-trip test ---

func TestStateFileV2RoundTrip(t *testing.T) {
	now := time.Date(2026, 4, 8, 12, 0, 0, 0, time.UTC)
	creds := branch.BranchCredentials{
		Username:  "branch_user",
		Password:  "s3cret",
		CreatedAt: now,
	}

	original := branch.StateFileV2{
		Version:   2,
		Connector: "mysql",
		Sync: branch.SyncState{
			Phase:       branch.SyncPhaseReady,
			StartedAt:   now.Add(-10 * time.Minute),
			CompletedAt: now,
		},
		Branches: map[string]*branch.Branch{
			"feat-1": {
				Name:               "feat-1",
				Port:               4001,
				Credentials:        creds,
				CredentialsPending: false,
				CreatedAt:          now,
			},
		},
	}

	data, err := original.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON error: %v", err)
	}

	var restored branch.StateFileV2
	if err := restored.UnmarshalJSON(data); err != nil {
		t.Fatalf("UnmarshalJSON error: %v", err)
	}

	if restored.Version != 2 {
		t.Errorf("Version = %d, want 2", restored.Version)
	}
	if restored.Connector != "mysql" {
		t.Errorf("Connector = %q, want %q", restored.Connector, "mysql")
	}
	if restored.Sync.Phase != branch.SyncPhaseReady {
		t.Errorf("Sync.Phase = %q, want %q", restored.Sync.Phase, branch.SyncPhaseReady)
	}
	if !restored.Sync.StartedAt.Equal(now.Add(-10 * time.Minute)) {
		t.Errorf("Sync.StartedAt = %v, want %v", restored.Sync.StartedAt, now.Add(-10*time.Minute))
	}
	if !restored.Sync.CompletedAt.Equal(now) {
		t.Errorf("Sync.CompletedAt = %v, want %v", restored.Sync.CompletedAt, now)
	}

	b, ok := restored.Branches["feat-1"]
	if !ok {
		t.Fatal("Branches should contain 'feat-1'")
	}
	if b.Credentials.Username != "branch_user" {
		t.Errorf("Branch credentials.username = %q, want %q", b.Credentials.Username, "branch_user")
	}
	if b.Credentials.Password != "s3cret" {
		t.Errorf("Branch credentials.password = %q, want %q", b.Credentials.Password, "s3cret")
	}
	if !b.Credentials.CreatedAt.Equal(now) {
		t.Errorf("Branch credentials.created_at = %v, want %v", b.Credentials.CreatedAt, now)
	}
	if b.Name != "feat-1" {
		t.Errorf("Branch name = %q, want %q", b.Name, "feat-1")
	}
	if b.Port != 4001 {
		t.Errorf("Branch port = %d, want 4001", b.Port)
	}
}

func TestUnmarshalBranchFromDiskRestoresCredentials(t *testing.T) {
	creds := branch.BranchCredentials{
		Username:  "user1",
		Password:  "pass1",
		CreatedAt: time.Date(2026, 4, 8, 12, 0, 0, 0, time.UTC),
	}

	b := &branch.Branch{
		Name:               "test-branch",
		Port:               4001,
		Credentials:        creds,
		CredentialsPending: true,
	}

	disk := branch.MarshalBranchForDisk(b)

	// Marshal to JSON and back to simulate disk round-trip
	data, err := json.Marshal(disk)
	if err != nil {
		t.Fatalf("json.Marshal error: %v", err)
	}

	var diskRestored branch.BranchDisk
	if err := json.Unmarshal(data, &diskRestored); err != nil {
		t.Fatalf("json.Unmarshal error: %v", err)
	}

	restored := branch.UnmarshalBranchFromDisk(diskRestored)
	if restored.Credentials.Username != "user1" {
		t.Errorf("Credentials.Username = %q, want %q", restored.Credentials.Username, "user1")
	}
	if restored.Credentials.Password != "pass1" {
		t.Errorf("Credentials.Password = %q, want %q", restored.Credentials.Password, "pass1")
	}
	if restored.CredentialsPending != true {
		t.Error("CredentialsPending should be true")
	}
	if restored.Name != "test-branch" {
		t.Errorf("Name = %q, want %q", restored.Name, "test-branch")
	}
}
