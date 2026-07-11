package client_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/butterball04/mitosis/internal/client"
	"github.com/butterball04/mitosis/internal/verify"
)

func newTestAPI(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/v1/branches", func(w http.ResponseWriter, r *http.Request) {
		var req map[string]string
		json.NewDecoder(r.Body).Decode(&req)
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{
			"name": req["name"], "host": "10.0.1.50", "port": 4001,
			"user": "root", "username": "root", "password": "branch-secret", "status": "running",
			"connection_string": "mysql://root:branch-secret@10.0.1.50:4001",
		})
	})

	mux.HandleFunc("GET /api/v1/branches", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]map[string]any{
			{"name": "feat-1", "host": "10.0.1.50", "port": 4001, "status": "running", "disk_usage_bytes": 1258291},
			{"name": "feat-2", "host": "10.0.1.50", "port": 4002, "status": "suspended", "disk_usage_bytes": 50855936},
		})
	})

	mux.HandleFunc("GET /api/v1/branches/feat-1", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"name": "feat-1", "host": "10.0.1.50", "port": 4001,
			"user": "root", "status": "running",
			"connection_string": "mysql://root@10.0.1.50:4001",
		})
	})

	mux.HandleFunc("DELETE /api/v1/branches/feat-1", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]bool{"deleted": true})
	})

	mux.HandleFunc("POST /api/v1/branches/feat-1/suspend", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"name": "feat-1", "status": "suspended"})
	})

	mux.HandleFunc("POST /api/v1/branches/feat-1/resume", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"name": "feat-1", "status": "running", "host": "10.0.1.50", "port": 4001,
		})
	})

	mux.HandleFunc("POST /api/v1/branches/feat-1/connect", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"name": "feat-1", "host": "10.0.1.50", "port": 4001,
			"username": "root", "password": "s3cret-pass",
			"connection_string": "mysql://root:s3cret-pass@10.0.1.50:4001",
		})
	})

	mux.HandleFunc("GET /api/v1/status", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"branches_active": 2, "branches_suspended": 1,
			"replication_running": true, "seconds_behind": 0,
		})
	})

	mux.HandleFunc("GET /api/v1/sync/status", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"phase":                       "loading",
			"tables_total":                42,
			"tables_completed":            21,
			"bytes_total":                 2048,
			"bytes_transferred":           1024,
			"throughput_bytes_per_sec":    128,
			"estimated_remaining_seconds": 8,
			"last_snapshot_name":          "snap-20260411-101500",
		})
	})

	return httptest.NewServer(mux)
}

func TestClientCreateBranch(t *testing.T) {
	ts := newTestAPI(t)
	defer ts.Close()

	c := client.New(ts.URL, "test-token")
	b, err := c.CreateBranch("debug-42", "")
	if err != nil {
		t.Fatalf("CreateBranch() error: %v", err)
	}
	if b.Name != "debug-42" {
		t.Errorf("Name = %q, want %q", b.Name, "debug-42")
	}
	if b.Port != 4001 {
		t.Errorf("Port = %v, want 4001", b.Port)
	}
	if b.ConnectionString != "mysql://root:branch-secret@10.0.1.50:4001" {
		t.Errorf("ConnectionString = %q", b.ConnectionString)
	}
	if b.Username != "root" || b.Password != "branch-secret" {
		t.Errorf("credentials = %q/%q", b.Username, b.Password)
	}
}

func TestClientCreateBranchWithTTL(t *testing.T) {
	var gotBody map[string]string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{
			"name": "debug-42", "host": "10.0.1.50", "port": 4001,
			"user": "root", "status": "running",
			"connection_string": "mysql://root@10.0.1.50:4001",
			"expires_at":        "2026-04-12T00:00:00Z",
		})
	}))
	defer ts.Close()

	c := client.New(ts.URL, "test-token")
	b, err := c.CreateBranch("debug-42", "", "1h")
	if err != nil {
		t.Fatalf("CreateBranch() error: %v", err)
	}
	if gotBody["ttl"] != "1h" {
		t.Errorf("ttl = %q, want %q", gotBody["ttl"], "1h")
	}
	if b.ExpiresAt != "2026-04-12T00:00:00Z" {
		t.Errorf("ExpiresAt = %q, want %q", b.ExpiresAt, "2026-04-12T00:00:00Z")
	}
}

func TestClientListBranches(t *testing.T) {
	ts := newTestAPI(t)
	defer ts.Close()

	c := client.New(ts.URL, "test-token")
	branches, err := c.ListBranches()
	if err != nil {
		t.Fatalf("ListBranches() error: %v", err)
	}
	if len(branches) != 2 {
		t.Fatalf("got %d branches, want 2", len(branches))
	}
	if branches[0].Name != "feat-1" {
		t.Errorf("branches[0].Name = %q, want feat-1", branches[0].Name)
	}
}

func TestClientGetBranch(t *testing.T) {
	ts := newTestAPI(t)
	defer ts.Close()

	c := client.New(ts.URL, "test-token")
	b, err := c.GetBranch("feat-1")
	if err != nil {
		t.Fatalf("GetBranch() error: %v", err)
	}
	if b.Name != "feat-1" {
		t.Errorf("Name = %q, want feat-1", b.Name)
	}
}

func TestClientDeleteBranch(t *testing.T) {
	ts := newTestAPI(t)
	defer ts.Close()

	c := client.New(ts.URL, "test-token")
	result, err := c.DeleteBranch("feat-1")
	if err != nil {
		t.Fatalf("DeleteBranch() error: %v", err)
	}
	if !result.Deleted {
		t.Fatal("DeleteBranch() = deleted false, want true")
	}
}

func TestClientSuspendBranch(t *testing.T) {
	ts := newTestAPI(t)
	defer ts.Close()

	c := client.New(ts.URL, "test-token")
	err := c.SuspendBranch("feat-1")
	if err != nil {
		t.Fatalf("SuspendBranch() error: %v", err)
	}
}

func TestClientResumeBranch(t *testing.T) {
	ts := newTestAPI(t)
	defer ts.Close()

	c := client.New(ts.URL, "test-token")
	b, err := c.ResumeBranch("feat-1")
	if err != nil {
		t.Fatalf("ResumeBranch() error: %v", err)
	}
	if b.Status != "running" {
		t.Errorf("Status = %q, want running", b.Status)
	}
}

func TestClientConnectBranch(t *testing.T) {
	ts := newTestAPI(t)
	defer ts.Close()

	c := client.New(ts.URL, "test-token")
	info, err := c.ConnectBranch("feat-1")
	if err != nil {
		t.Fatalf("ConnectBranch() error: %v", err)
	}
	if info.Name != "feat-1" {
		t.Errorf("Name = %q, want feat-1", info.Name)
	}
	if info.Host != "10.0.1.50" {
		t.Errorf("Host = %q, want 10.0.1.50", info.Host)
	}
	if info.Port != 4001 {
		t.Errorf("Port = %v, want 4001", info.Port)
	}
	if info.Username != "root" {
		t.Errorf("Username = %q, want root", info.Username)
	}
	if info.Password != "s3cret-pass" {
		t.Errorf("Password = %q, want s3cret-pass", info.Password)
	}
	if info.ConnectionString != "mysql://root:s3cret-pass@10.0.1.50:4001" {
		t.Errorf("ConnectionString = %q", info.ConnectionString)
	}
}

func TestClientDiffBranch(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/branches/feat-1/diff" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if got := r.URL.Query().Get("tables"); got != "users,orders" {
			t.Fatalf("tables query = %q, want users,orders", got)
		}
		if got := r.URL.Query().Get("schema_only"); got != "true" {
			t.Fatalf("schema_only query = %q, want true", got)
		}
		json.NewEncoder(w).Encode(map[string]any{
			"branch":               "feat-1",
			"base_snapshot":        "snap-20260411-120000",
			"snapshot_age_seconds": 3600,
			"schema_changes": []map[string]any{
				{
					"table": "app.users",
					"changes": []map[string]any{
						{"type": "add_column", "column": "email_verified", "definition": "tinyint(1) DEFAULT 0"},
					},
				},
			},
			"row_deltas": []map[string]any{},
		})
	}))
	defer ts.Close()

	c := client.New(ts.URL, "test-token")
	result, err := c.DiffBranch("feat-1", []string{"users", "orders"}, true)
	if err != nil {
		t.Fatalf("DiffBranch() error: %v", err)
	}
	if result.Branch != "feat-1" {
		t.Fatalf("Branch = %q, want feat-1", result.Branch)
	}
	if len(result.SchemaChanges) != 1 {
		t.Fatalf("len(schema_changes) = %d, want 1", len(result.SchemaChanges))
	}
	if len(result.RowDeltas) != 0 {
		t.Fatalf("row_deltas = %#v, want empty", result.RowDeltas)
	}
}

func TestClientVerifyMigration(t *testing.T) {
	var body map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/verify/migration" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		json.NewEncoder(w).Encode(map[string]any{
			"result":       "pass_with_warnings",
			"file":         "001_add_column.sql",
			"duration_ms":  250,
			"statements":   1,
			"risk_summary": "caution",
			"risks": []map[string]any{
				{"statement": "ALTER TABLE users DROP COLUMN old_flag", "risk": "caution", "reason": "drop column can trigger rebuild"},
			},
			"warnings": []string{"Ephemeral branch preserved for debugging"},
			"caveat":   verify.PerformanceCaveat,
		})
	}))
	defer ts.Close()

	c := client.New(ts.URL, "test-token")
	result, err := c.VerifyMigration(verify.MigrationRequest{
		SQL:  "ALTER TABLE users DROP COLUMN old_flag;",
		Tool: "raw",
		Keep: true,
		File: "001_add_column.sql",
		TTL:  5 * time.Minute,
	})
	if err != nil {
		t.Fatalf("VerifyMigration() error: %v", err)
	}
	if body["sql"] != "ALTER TABLE users DROP COLUMN old_flag;" {
		t.Fatalf("sql = %v, want ALTER TABLE users DROP COLUMN old_flag;", body["sql"])
	}
	if body["file"] != "001_add_column.sql" {
		t.Fatalf("file = %v, want 001_add_column.sql", body["file"])
	}
	if body["ttl"] != "5m0s" {
		t.Fatalf("ttl = %v, want 5m0s", body["ttl"])
	}
	if result.Result != "pass_with_warnings" {
		t.Fatalf("Result = %q, want pass_with_warnings", result.Result)
	}
	if result.RiskSummary != "caution" {
		t.Fatalf("RiskSummary = %q, want caution", result.RiskSummary)
	}
}

func TestClientSyncStatus(t *testing.T) {
	ts := newTestAPI(t)
	defer ts.Close()

	c := client.New(ts.URL, "test-token")
	status, err := c.SyncStatus()
	if err != nil {
		t.Fatalf("SyncStatus() error: %v", err)
	}
	if status.Phase != "loading" {
		t.Errorf("Phase = %q, want loading", status.Phase)
	}
	if status.TablesTotal != 42 {
		t.Errorf("TablesTotal = %d, want 42", status.TablesTotal)
	}
	if status.TablesCompleted != 21 {
		t.Errorf("TablesCompleted = %d, want 21", status.TablesCompleted)
	}
	if status.BytesTotal != 2048 {
		t.Errorf("BytesTotal = %d, want 2048", status.BytesTotal)
	}
	if status.BytesTransferred != 1024 {
		t.Errorf("BytesTransferred = %d, want 1024", status.BytesTransferred)
	}
	if status.ThroughputBytesPerSec != 128 {
		t.Errorf("ThroughputBytesPerSec = %v, want 128", status.ThroughputBytesPerSec)
	}
	if status.EstimatedRemainingSeconds != 8 {
		t.Errorf("EstimatedRemainingSeconds = %d, want 8", status.EstimatedRemainingSeconds)
	}
	if status.LastSnapshotName != "snap-20260411-101500" {
		t.Errorf("LastSnapshotName = %q, want snap-20260411-101500", status.LastSnapshotName)
	}
}

func TestClientSyncInitBackground(t *testing.T) {
	var gotBody map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/sync/init" {
			t.Fatalf("path = %q, want /api/v1/sync/init", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		json.NewEncoder(w).Encode(map[string]any{"status": "ok"})
	}))
	defer ts.Close()

	c := client.New(ts.URL, "test-token")
	if err := c.SyncInit(true, true); err != nil {
		t.Fatalf("SyncInit() error: %v", err)
	}
	if gotBody["force"] != true {
		t.Errorf("force = %v, want true", gotBody["force"])
	}
	if gotBody["background"] != true {
		t.Errorf("background = %v, want true", gotBody["background"])
	}
}

func TestClientReturnsStructuredAPIErrorWithHint(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{
				"code":    "create_failed",
				"message": "branch name \"foo\" must start with required prefix \"dev-\"",
				"status":  http.StatusBadRequest,
			},
			"hint": "create the branch with the required prefix \"dev-\"",
		})
	}))
	defer ts.Close()

	c := client.New(ts.URL, "test-token")
	_, err := c.CreateBranch("foo", "")
	if err == nil {
		t.Fatal("CreateBranch() expected an error, got nil")
	}

	apiErr, ok := err.(*client.APIError)
	if !ok {
		t.Fatalf("error type = %T, want *client.APIError", err)
	}
	if apiErr.Code != "create_failed" {
		t.Errorf("Code = %q, want %q", apiErr.Code, "create_failed")
	}
	if apiErr.Hint != "create the branch with the required prefix \"dev-\"" {
		t.Errorf("Hint = %q", apiErr.Hint)
	}
}

func TestClientSendsAuthHeader(t *testing.T) {
	var gotAuth string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		json.NewEncoder(w).Encode(map[string]any{})
	}))
	defer ts.Close()

	c := client.New(ts.URL, "my-secret")
	c.GetBranch("x")

	if gotAuth != "Bearer my-secret" {
		t.Errorf("Authorization = %q, want %q", gotAuth, "Bearer my-secret")
	}
}
