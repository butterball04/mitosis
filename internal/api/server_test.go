package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anuragdhingra/mitosis/internal/api"
	"github.com/anuragdhingra/mitosis/internal/branch"
	"github.com/anuragdhingra/mitosis/internal/mysql"
	"github.com/anuragdhingra/mitosis/internal/zfs"
)

// --- Mocks (same as branch tests — system boundary mocks) ---

type mockZFS struct {
	snapshots      []zfs.Snapshot
	branches       map[string]string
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

func (m *mockZFS) CreateSnapshot(name string) (string, error)         { return name, nil }
func (m *mockZFS) ListSnapshots() ([]zfs.Snapshot, error)             { return m.snapshots, nil }
func (m *mockZFS) GetLatestSnapshot() (string, error) {
	if len(m.snapshots) == 0 {
		return "", fmt.Errorf("no snapshots")
	}
	return m.snapshots[len(m.snapshots)-1].Name, nil
}
func (m *mockZFS) CreateBranch(snap, name string) (string, error) {
	mp := "/mitosis/branches/" + name
	m.branches[name] = mp
	return mp, nil
}
func (m *mockZFS) DestroyBranch(name string) error  { delete(m.branches, name); return nil }
func (m *mockZFS) GetBranchDiskUsage(string) (uint64, error) { return 1024, nil }
func (m *mockZFS) PruneSnapshots(int) error                  { return nil }
func (m *mockZFS) SetQuota(name, quota string) error {
	m.quotas[name] = quota
	return nil
}
func (m *mockZFS) ListBranchDatasets() ([]string, error) { return m.branchDatasets, nil }

type mockMySQL struct {
	running map[string]bool
}

func newMockMySQL() *mockMySQL {
	return &mockMySQL{running: make(map[string]bool)}
}

func (m *mockMySQL) StartBranch(name, dataDir string, port int) (*mysql.BranchInstance, error) {
	m.running[name] = true
	return &mysql.BranchInstance{
		Name: name, ContainerID: "container-" + name, Port: port, DataDir: dataDir, Status: "running",
	}, nil
}
func (m *mockMySQL) StopBranch(name string) error                       { delete(m.running, name); return nil }
func (m *mockMySQL) IsReady(name string) bool                           { return m.running[name] }
func (m *mockMySQL) GetActiveConnections(string, int) (int, error)      { return 0, nil }
func (m *mockMySQL) ListContainers(string) ([]mysql.ContainerInfo, error) { return nil, nil }

// --- Helpers ---

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	z := newMockZFS()
	m := newMockMySQL()
	mgr := branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:   4001,
		PortRangeEnd:     4010,
		MaxBranches:      10,
		DefaultZFSQuota:  "10G",
		AdvertiseAddress: "10.0.1.50",
	})
	handler := api.NewRouter(mgr, "test-token")
	return httptest.NewServer(handler)
}

func doRequest(t *testing.T, method, url, body, token string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// --- Tests ---

func TestCreateBranchEndpoint(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()

	resp := doRequest(t, "POST", ts.URL+"/api/v1/branches", `{"name":"feat-1"}`, "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusCreated)
	}

	var result map[string]any
	json.NewDecoder(resp.Body).Decode(&result)

	if result["name"] != "feat-1" {
		t.Errorf("name = %v, want feat-1", result["name"])
	}
	if result["host"] != "10.0.1.50" {
		t.Errorf("host = %v, want 10.0.1.50", result["host"])
	}
	if result["port"] != float64(4001) {
		t.Errorf("port = %v, want 4001", result["port"])
	}
	if result["connection_string"] != "mysql://root@10.0.1.50:4001" {
		t.Errorf("connection_string = %v, want mysql://root@10.0.1.50:4001", result["connection_string"])
	}
}

func TestListBranchesEndpoint(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()

	doRequest(t, "POST", ts.URL+"/api/v1/branches", `{"name":"b1"}`, "test-token")
	doRequest(t, "POST", ts.URL+"/api/v1/branches", `{"name":"b2"}`, "test-token")

	resp := doRequest(t, "GET", ts.URL+"/api/v1/branches", "", "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var result []map[string]any
	json.NewDecoder(resp.Body).Decode(&result)

	if len(result) != 2 {
		t.Errorf("got %d branches, want 2", len(result))
	}
}

func TestGetBranchEndpoint(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()

	doRequest(t, "POST", ts.URL+"/api/v1/branches", `{"name":"feat-1"}`, "test-token")

	resp := doRequest(t, "GET", ts.URL+"/api/v1/branches/feat-1", "", "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var result map[string]any
	json.NewDecoder(resp.Body).Decode(&result)
	if result["name"] != "feat-1" {
		t.Errorf("name = %v, want feat-1", result["name"])
	}
}

func TestDeleteBranchEndpoint(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()

	doRequest(t, "POST", ts.URL+"/api/v1/branches", `{"name":"feat-1"}`, "test-token")

	resp := doRequest(t, "DELETE", ts.URL+"/api/v1/branches/feat-1", "", "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	// Verify it's gone
	resp2 := doRequest(t, "GET", ts.URL+"/api/v1/branches/feat-1", "", "test-token")
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusNotFound {
		t.Errorf("after delete, GET status = %d, want %d", resp2.StatusCode, http.StatusNotFound)
	}
}

func TestSuspendAndResumeEndpoints(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()

	doRequest(t, "POST", ts.URL+"/api/v1/branches", `{"name":"feat-1"}`, "test-token")

	// Suspend
	resp := doRequest(t, "POST", ts.URL+"/api/v1/branches/feat-1/suspend", "", "test-token")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("suspend status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
	var susResult map[string]any
	json.NewDecoder(resp.Body).Decode(&susResult)
	if susResult["status"] != "suspended" {
		t.Errorf("suspend status = %v, want suspended", susResult["status"])
	}

	// Resume
	resp2 := doRequest(t, "POST", ts.URL+"/api/v1/branches/feat-1/resume", "", "test-token")
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("resume status = %d, want %d", resp2.StatusCode, http.StatusOK)
	}
	var resResult map[string]any
	json.NewDecoder(resp2.Body).Decode(&resResult)
	if resResult["status"] != "running" {
		t.Errorf("resume status = %v, want running", resResult["status"])
	}
}

func TestAuthRejectsUnauthorized(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()

	// No token
	resp := doRequest(t, "GET", ts.URL+"/api/v1/branches", "", "")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("no token: status = %d, want %d", resp.StatusCode, http.StatusUnauthorized)
	}

	// Wrong token
	resp2 := doRequest(t, "GET", ts.URL+"/api/v1/branches", "", "wrong-token")
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Errorf("wrong token: status = %d, want %d", resp2.StatusCode, http.StatusUnauthorized)
	}
}
