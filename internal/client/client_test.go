package client_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/anuragdhingra/mitosis/internal/client"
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
			"user": "root", "status": "running",
			"connection_string": "mysql://root@10.0.1.50:4001",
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

	mux.HandleFunc("GET /api/v1/status", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"branches_active": 2, "branches_suspended": 1,
			"replication_running": true, "seconds_behind": 0,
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
	if b.ConnectionString != "mysql://root@10.0.1.50:4001" {
		t.Errorf("ConnectionString = %q", b.ConnectionString)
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
	err := c.DeleteBranch("feat-1")
	if err != nil {
		t.Fatalf("DeleteBranch() error: %v", err)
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
