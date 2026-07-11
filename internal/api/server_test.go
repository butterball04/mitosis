package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/butterball04/mitosis/internal/api"
	"github.com/butterball04/mitosis/internal/branch"
	"github.com/butterball04/mitosis/internal/connector"
	"github.com/butterball04/mitosis/internal/diff"
	"github.com/butterball04/mitosis/internal/verify"
	"github.com/butterball04/mitosis/internal/zfs"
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

func (m *mockZFS) CreateSnapshot(name string) (string, error) { return name, nil }
func (m *mockZFS) ListSnapshots() ([]zfs.Snapshot, error)     { return m.snapshots, nil }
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
func (m *mockZFS) DestroyBranch(name string) error           { delete(m.branches, name); return nil }
func (m *mockZFS) GetBranchDiskUsage(string) (uint64, error) { return 1024, nil }
func (m *mockZFS) PruneSnapshots(int) error                  { return nil }
func (m *mockZFS) SetQuota(name, quota string) error {
	m.quotas[name] = quota
	return nil
}
func (m *mockZFS) ListBranchDatasets() ([]string, error) { return m.branchDatasets, nil }
func (m *mockZFS) GetDatasetCreationTime(string) (time.Time, error) {
	return time.Now().Add(-10 * time.Minute), nil
}

type mockRuntime struct {
	running map[string]bool
}

func newMockRuntime() *mockRuntime {
	return &mockRuntime{running: make(map[string]bool)}
}

func (m *mockRuntime) CreateBranch(_ context.Context, req connector.CreateBranchRequest) (*connector.BranchRuntimeInstance, error) {
	m.running[req.BranchName] = true
	return &connector.BranchRuntimeInstance{ContainerID: "container-" + req.BranchName}, nil
}
func (m *mockRuntime) DeleteBranch(_ context.Context, name string) error {
	delete(m.running, name)
	return nil
}
func (m *mockRuntime) SuspendBranch(_ context.Context, name string) error {
	delete(m.running, name)
	return nil
}
func (m *mockRuntime) ResumeBranch(_ context.Context, req connector.CreateBranchRequest) (*connector.BranchRuntimeInstance, error) {
	m.running[req.BranchName] = true
	return &connector.BranchRuntimeInstance{ContainerID: "container-" + req.BranchName}, nil
}
func (m *mockRuntime) IsBranchReady(_ context.Context, name string) bool { return m.running[name] }
func (m *mockRuntime) GetActiveConnections(_ context.Context, _ string, _ int) (int, error) {
	return 0, nil
}

// --- Mock SyncHandler ---

type mockSyncHandler struct {
	initCalled     bool
	initForce      bool
	initBackground bool
	initErr        error
	snapshotCalled bool
	snapshotErr    error
	repairCalled   bool
	repairErr      error
	state          branch.SyncState
}

func (m *mockSyncHandler) Init(force bool, background bool) error {
	m.initCalled = true
	m.initForce = force
	m.initBackground = background
	return m.initErr
}

func (m *mockSyncHandler) Snapshot() error {
	m.snapshotCalled = true
	return m.snapshotErr
}

func (m *mockSyncHandler) Repair() error {
	m.repairCalled = true
	return m.repairErr
}

func (m *mockSyncHandler) Status() branch.SyncState {
	return m.state
}

type fakeDiffEngine struct {
	schemaChanges []diff.TableDiff
	rowDeltas     []diff.TableRowDelta
	schemaErr     error
	rowErr        error
	branchAddr    string
	baseAddr      string
	rowCalls      int
}

func (f *fakeDiffEngine) SchemaDiff(_ context.Context, branchAddr, baseAddr string) ([]diff.TableDiff, error) {
	f.branchAddr = branchAddr
	f.baseAddr = baseAddr
	return f.schemaChanges, f.schemaErr
}

func (f *fakeDiffEngine) RowDeltas(_ context.Context, branchAddr, baseAddr string) ([]diff.TableRowDelta, error) {
	f.branchAddr = branchAddr
	f.baseAddr = baseAddr
	f.rowCalls++
	return f.rowDeltas, f.rowErr
}

type fakeVerifyRunner struct {
	req    verify.MigrationRequest
	result *verify.MigrationResult
	err    error
}

func (f *fakeVerifyRunner) RunMigration(_ context.Context, req verify.MigrationRequest) (*verify.MigrationResult, error) {
	f.req = req
	return f.result, f.err
}

// --- Helpers ---

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	ts, _ := newTestServerWithManager(t)
	return ts
}

func newTestServerWithManager(t *testing.T, opts ...api.RouterOption) (*httptest.Server, *branch.Manager) {
	t.Helper()
	z := newMockZFS()
	m := newMockRuntime()
	mgr := branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:   4001,
		PortRangeEnd:     4010,
		MaxBranches:      10,
		DefaultZFSQuota:  "10G",
		AdvertiseAddress: "10.0.1.50",
	})
	handler := api.NewRouter(mgr, "test-token", opts...)
	return httptest.NewServer(handler), mgr
}

func newTestServerWithSync(t *testing.T) (*httptest.Server, *branch.Manager, *mockSyncHandler) {
	t.Helper()
	z := newMockZFS()
	m := newMockRuntime()
	mgr := branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:   4001,
		PortRangeEnd:     4010,
		MaxBranches:      10,
		DefaultZFSQuota:  "10G",
		AdvertiseAddress: "10.0.1.50",
	})
	sh := &mockSyncHandler{
		state: branch.SyncState{Phase: branch.SyncPhaseIdle},
	}
	handler := api.NewRouter(mgr, "test-token", api.WithSyncHandler(sh))
	return httptest.NewServer(handler), mgr, sh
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

// parseErrorResponse decodes the structured error envelope.
func parseErrorResponse(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	var result map[string]any
	json.NewDecoder(resp.Body).Decode(&result)
	return result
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
	if result["dsn"] == nil || result["dsn"] == "" {
		t.Error("create response should include dsn field")
	}
	if result["snapshot_age_seconds"] == nil {
		t.Error("create response should include snapshot_age_seconds field")
	}
	// Create response includes credentials (username, password, connection_string with password)
	if result["username"] != "root" {
		t.Errorf("username = %v, want root", result["username"])
	}
	// Password may be empty if credential generation (4.1) isn't wired yet
	if _, ok := result["password"]; !ok {
		t.Error("password field should be present in create response")
	}
	connStr, _ := result["connection_string"].(string)
	if !strings.HasPrefix(connStr, "mysql://root:") {
		t.Errorf("connection_string = %v, want prefix mysql://root:", result["connection_string"])
	}
}

func TestCreateBranchBlockedWhenReplicationStopped(t *testing.T) {
	ts, mgr, sh := newTestServerWithSync(t)
	defer ts.Close()
	sh.state = branch.SyncState{
		Phase:                 branch.SyncPhaseReady,
		ReplicationRunning:    false,
		ReplicationCheckedAt:  time.Now(),
		ReplicationLagSeconds: nil,
	}

	resp := doRequest(t, "POST", ts.URL+"/api/v1/branches", `{"name":"blocked"}`, "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusConflict)
	}
	result := parseErrorResponse(t, resp)
	errorBody := result["error"].(map[string]any)
	if errorBody["code"] != "replication_unhealthy" {
		t.Fatalf("error.code = %v, want replication_unhealthy", errorBody["code"])
	}
	branches, err := mgr.List()
	if err != nil || len(branches) != 0 {
		t.Fatalf("branches after rejected create = %d, err=%v", len(branches), err)
	}
}

func TestCreateBranchBlockedWhenLatestSnapshotIsStale(t *testing.T) {
	z := newMockZFS()
	z.snapshots = []zfs.Snapshot{{
		Name:    "mitosis-pool/base@snap-stale",
		Created: time.Now().Add(-2 * time.Hour),
	}}
	mgr := branch.NewManager(z, newMockRuntime(), branch.ManagerConfig{PortRangeStart: 4001, PortRangeEnd: 4010, MaxBranches: 10})
	lag := 0
	sh := &mockSyncHandler{state: branch.SyncState{
		Phase:                 branch.SyncPhaseReady,
		ReplicationRunning:    true,
		ReplicationLagSeconds: &lag,
		ReplicationCheckedAt:  time.Now(),
	}}
	ts := httptest.NewServer(api.NewRouter(
		mgr,
		"test-token",
		api.WithSyncHandler(sh),
		api.WithDiffConfig(api.DiffConfig{SnapshotIntervalMinutes: 30}),
	))
	defer ts.Close()

	resp := doRequest(t, "POST", ts.URL+"/api/v1/branches", `{"name":"blocked-stale"}`, "test-token")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusConflict)
	}
	result := parseErrorResponse(t, resp)
	errorBody := result["error"].(map[string]any)
	if errorBody["code"] != "snapshot_too_stale" {
		t.Fatalf("error.code = %v", errorBody["code"])
	}
}

func TestCreateBranchEndpointAcceptsTTL(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()

	resp := doRequest(t, "POST", ts.URL+"/api/v1/branches", `{"name":"feat-ttl","ttl":"1h"}`, "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusCreated)
	}

	var result map[string]any
	json.NewDecoder(resp.Body).Decode(&result)

	if result["expires_at"] == nil || result["expires_at"] == "" {
		t.Fatalf("expires_at = %v, want a non-empty timestamp", result["expires_at"])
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

// --- Connect endpoint tests ---

func TestConnectEndpointReturnsCredentials(t *testing.T) {
	ts, mgr := newTestServerWithManager(t, api.WithProxyStatus(api.ProxyStatus{
		Enabled:     true,
		Listen:      "0.0.0.0:3306",
		RoutingMode: "user",
	}))
	defer ts.Close()

	// Create a branch
	doRequest(t, "POST", ts.URL+"/api/v1/branches", `{"name":"feat-1"}`, "test-token")

	// Set credentials on the branch (simulating credential generation)
	mgr.SetCredentials("feat-1", branch.BranchCredentials{
		Username: "br_feat_1",
		Password: "s3cret-pass",
	})

	resp := doRequest(t, "POST", ts.URL+"/api/v1/branches/feat-1/connect", "", "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var result map[string]any
	json.NewDecoder(resp.Body).Decode(&result)

	if result["name"] != "feat-1" {
		t.Errorf("name = %v, want feat-1", result["name"])
	}
	if result["host"] != "10.0.1.50" {
		t.Errorf("host = %v, want 10.0.1.50", result["host"])
	}
	if result["port"] != float64(3306) {
		t.Errorf("port = %v, want 3306", result["port"])
	}
	if result["username"] != "br_feat_1__feat-1" {
		t.Errorf("username = %v, want br_feat_1__feat-1", result["username"])
	}
	if result["password"] != "s3cret-pass" {
		t.Errorf("password = %v, want s3cret-pass", result["password"])
	}
	wantConn := "mysql://br_feat_1__feat-1:s3cret-pass@10.0.1.50:3306"
	if result["connection_string"] != wantConn {
		t.Errorf("connection_string = %v, want %v", result["connection_string"], wantConn)
	}
	if result["dsn"] != wantConn {
		t.Errorf("dsn = %v, want %v", result["dsn"], wantConn)
	}
}

func TestConnectEndpoint404ForNonexistent(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()

	resp := doRequest(t, "POST", ts.URL+"/api/v1/branches/no-such-branch/connect", "", "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusNotFound)
	}

	var result map[string]any
	json.NewDecoder(resp.Body).Decode(&result)
	errObj, _ := result["error"].(map[string]any)
	if errObj == nil {
		t.Fatal("expected structured error envelope")
	}
	if errObj["code"] != "branch_not_found" {
		t.Errorf("error code = %v, want branch_not_found", errObj["code"])
	}
}

func TestConnectEndpointAutoResumesSuspendedBranch(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()

	// Create and suspend
	doRequest(t, "POST", ts.URL+"/api/v1/branches", `{"name":"feat-1"}`, "test-token")
	doRequest(t, "POST", ts.URL+"/api/v1/branches/feat-1/suspend", "", "test-token")

	resp := doRequest(t, "POST", ts.URL+"/api/v1/branches/feat-1/connect", "", "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var result map[string]any
	json.NewDecoder(resp.Body).Decode(&result)
	if resumed, _ := result["resumed"].(bool); !resumed {
		t.Fatalf("resumed = %v, want true", result["resumed"])
	}
	if result["connection_string"] == nil || result["connection_string"] == "" {
		t.Fatal("expected connection_string in resumed connect response")
	}
}

func TestDeleteEndpointIsIdempotentForNonexistentBranch(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()

	resp := doRequest(t, "DELETE", ts.URL+"/api/v1/branches/no-such-branch", "", "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var result map[string]any
	json.NewDecoder(resp.Body).Decode(&result)
	if deleted, _ := result["deleted"].(bool); deleted {
		t.Fatalf("deleted = %v, want false", result["deleted"])
	}
}

// --- Credential redaction tests ---

func TestCreateEndpointIncludesCredentials(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()

	resp := doRequest(t, "POST", ts.URL+"/api/v1/branches", `{"name":"feat-1"}`, "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusCreated)
	}

	var result map[string]any
	json.NewDecoder(resp.Body).Decode(&result)

	// Create response must include username and password fields
	if _, ok := result["username"]; !ok {
		t.Error("create response should include 'username' field")
	}
	if _, ok := result["password"]; !ok {
		t.Error("create response should include 'password' field")
	}
}

func TestListEndpointDoesNotIncludePassword(t *testing.T) {
	ts, mgr := newTestServerWithManager(t)
	defer ts.Close()

	doRequest(t, "POST", ts.URL+"/api/v1/branches", `{"name":"feat-1"}`, "test-token")

	// Set credentials so there's a real password to potentially leak
	mgr.SetCredentials("feat-1", branch.BranchCredentials{
		Username: "br_feat_1",
		Password: "s3cret-pass",
	})

	resp := doRequest(t, "GET", ts.URL+"/api/v1/branches", "", "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var result []map[string]any
	json.NewDecoder(resp.Body).Decode(&result)

	if len(result) != 1 {
		t.Fatalf("got %d branches, want 1", len(result))
	}

	b := result[0]
	if _, ok := b["password"]; ok {
		t.Error("list response should NOT include 'password' field")
	}
	// connection_string in list should NOT contain password
	connStr, _ := b["connection_string"].(string)
	if strings.Contains(connStr, "s3cret-pass") {
		t.Errorf("list connection_string should not contain password, got %v", connStr)
	}
}

func TestGetEndpointDoesNotIncludePassword(t *testing.T) {
	ts, mgr := newTestServerWithManager(t)
	defer ts.Close()

	doRequest(t, "POST", ts.URL+"/api/v1/branches", `{"name":"feat-1"}`, "test-token")

	// Set credentials so there's a real password to potentially leak
	mgr.SetCredentials("feat-1", branch.BranchCredentials{
		Username: "br_feat_1",
		Password: "s3cret-pass",
	})

	resp := doRequest(t, "GET", ts.URL+"/api/v1/branches/feat-1", "", "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var result map[string]any
	json.NewDecoder(resp.Body).Decode(&result)

	if _, ok := result["password"]; ok {
		t.Error("get response should NOT include 'password' field")
	}
	// connection_string in get should NOT contain password
	connStr, _ := result["connection_string"].(string)
	if strings.Contains(connStr, "s3cret-pass") {
		t.Errorf("get connection_string should not contain password, got %v", connStr)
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

// --- Sync API tests ---

func TestSyncInitEndpoint(t *testing.T) {
	ts, _, sh := newTestServerWithSync(t)
	defer ts.Close()

	resp := doRequest(t, "POST", ts.URL+"/api/v1/sync/init", `{"force": false}`, "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	if !sh.initCalled {
		t.Error("expected Init to be called")
	}
	if sh.initForce {
		t.Error("expected force=false")
	}
	if sh.initBackground {
		t.Error("expected background=false")
	}
}

func TestSyncInitForceEndpoint(t *testing.T) {
	ts, _, sh := newTestServerWithSync(t)
	defer ts.Close()

	resp := doRequest(t, "POST", ts.URL+"/api/v1/sync/init", `{"force": true}`, "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	if !sh.initCalled {
		t.Error("expected Init to be called")
	}
	if !sh.initForce {
		t.Error("expected force=true")
	}
}

func TestSyncInitBackgroundEndpoint(t *testing.T) {
	ts, _, sh := newTestServerWithSync(t)
	defer ts.Close()

	resp := doRequest(t, "POST", ts.URL+"/api/v1/sync/init", `{"force": false, "background": true}`, "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	if !sh.initCalled {
		t.Error("expected Init to be called")
	}
	if !sh.initBackground {
		t.Error("expected background=true")
	}
}

func TestSyncInitError(t *testing.T) {
	ts, _, sh := newTestServerWithSync(t)
	defer ts.Close()

	sh.initErr = fmt.Errorf("cannot init sync while phase is %q", "dumping")

	resp := doRequest(t, "POST", ts.URL+"/api/v1/sync/init", `{}`, "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
	}

	result := parseErrorResponse(t, resp)
	errObj, _ := result["error"].(map[string]any)
	if errObj == nil {
		t.Fatal("expected structured error")
	}
	if errObj["code"] != "sync_failed" {
		t.Errorf("error code = %v, want sync_failed", errObj["code"])
	}
}

func TestSyncInitConflict(t *testing.T) {
	ts, _, sh := newTestServerWithSync(t)
	defer ts.Close()

	sh.initErr = fmt.Errorf("another sync operation is in progress")

	resp := doRequest(t, "POST", ts.URL+"/api/v1/sync/init", `{}`, "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusConflict)
	}

	result := parseErrorResponse(t, resp)
	errObj, _ := result["error"].(map[string]any)
	if errObj == nil {
		t.Fatal("expected structured error")
	}
	if errObj["code"] != "sync_conflict" {
		t.Errorf("error code = %v, want sync_conflict", errObj["code"])
	}
}

func TestSyncStatusEndpoint(t *testing.T) {
	ts, _, sh := newTestServerWithSync(t)
	defer ts.Close()

	sh.state = branch.SyncState{
		Phase:                     branch.SyncPhaseReady,
		ErrorClass:                "",
		TablesTotal:               42,
		TablesCompleted:           17,
		BytesTotal:                1024,
		BytesTransferred:          512,
		ThroughputBytesPerSec:     64,
		EstimatedRemainingSeconds: 8,
	}

	resp := doRequest(t, "GET", ts.URL+"/api/v1/sync/status", "", "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var result map[string]any
	json.NewDecoder(resp.Body).Decode(&result)
	if result["phase"] != "ready" {
		t.Errorf("phase = %v, want ready", result["phase"])
	}
	if result["tables_total"] != float64(42) {
		t.Errorf("tables_total = %v, want 42", result["tables_total"])
	}
	if result["tables_completed"] != float64(17) {
		t.Errorf("tables_completed = %v, want 17", result["tables_completed"])
	}
	if result["bytes_total"] != float64(1024) {
		t.Errorf("bytes_total = %v, want 1024", result["bytes_total"])
	}
	if result["bytes_transferred"] != float64(512) {
		t.Errorf("bytes_transferred = %v, want 512", result["bytes_transferred"])
	}
	if result["throughput_bytes_per_sec"] != float64(64) {
		t.Errorf("throughput_bytes_per_sec = %v, want 64", result["throughput_bytes_per_sec"])
	}
	if result["estimated_remaining_seconds"] != float64(8) {
		t.Errorf("estimated_remaining_seconds = %v, want 8", result["estimated_remaining_seconds"])
	}
}

func TestSyncSnapshotEndpoint(t *testing.T) {
	ts, _, sh := newTestServerWithSync(t)
	defer ts.Close()

	resp := doRequest(t, "POST", ts.URL+"/api/v1/sync/snapshot", "", "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	if !sh.snapshotCalled {
		t.Error("expected Snapshot to be called")
	}
}

func TestSyncSnapshotError(t *testing.T) {
	ts, _, sh := newTestServerWithSync(t)
	defer ts.Close()

	sh.snapshotErr = fmt.Errorf("cannot snapshot: sync phase is %q, must be %q", "idle", "ready")

	resp := doRequest(t, "POST", ts.URL+"/api/v1/sync/snapshot", "", "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
	}
}

func TestSyncRepairEndpoint(t *testing.T) {
	ts, _, sh := newTestServerWithSync(t)
	defer ts.Close()

	resp := doRequest(t, "POST", ts.URL+"/api/v1/sync/repair", "", "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	if !sh.repairCalled {
		t.Error("expected Repair to be called")
	}
}

func TestSyncRepairError(t *testing.T) {
	ts, _, sh := newTestServerWithSync(t)
	defer ts.Close()

	sh.repairErr = fmt.Errorf("cannot repair: error class is %q, only %q errors are repairable", "dump", "replication")

	resp := doRequest(t, "POST", ts.URL+"/api/v1/sync/repair", "", "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
	}

	result := parseErrorResponse(t, resp)
	errObj, _ := result["error"].(map[string]any)
	if errObj == nil {
		t.Fatal("expected structured error")
	}
	if errObj["code"] != "repair_failed" {
		t.Errorf("error code = %v, want repair_failed", errObj["code"])
	}
}

// --- Snapshot list tests ---

func TestListSnapshotsEndpoint(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()

	resp := doRequest(t, "GET", ts.URL+"/api/v1/snapshots", "", "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var result []map[string]any
	json.NewDecoder(resp.Body).Decode(&result)

	if len(result) != 1 {
		t.Fatalf("got %d snapshots, want 1", len(result))
	}
	if result[0]["name"] != "mitosis-pool/base@snap-20260406-140000" {
		t.Errorf("snapshot name = %v, want mitosis-pool/base@snap-20260406-140000", result[0]["name"])
	}
}

// --- Enhanced status tests ---

func TestStatusEndpointIncludesSyncPhase(t *testing.T) {
	ts, _, sh := newTestServerWithSync(t)
	defer ts.Close()

	sh.state = branch.SyncState{Phase: branch.SyncPhaseReady}

	resp := doRequest(t, "GET", ts.URL+"/api/v1/status", "", "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var result map[string]any
	json.NewDecoder(resp.Body).Decode(&result)

	if result["connector_type"] != "mysql" {
		t.Errorf("connector_type = %v, want mysql", result["connector_type"])
	}
	if result["sync_phase"] != "ready" {
		t.Errorf("sync_phase = %v, want ready", result["sync_phase"])
	}
	if result["branches_total"] != float64(0) {
		t.Errorf("branches_total = %v, want 0", result["branches_total"])
	}
}

func TestStatusEndpointIncludesReplicationHealth(t *testing.T) {
	ts, _, sh := newTestServerWithSync(t)
	defer ts.Close()
	lag := 4
	checkedAt := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	sh.state = branch.SyncState{
		Phase:                 branch.SyncPhaseReady,
		ReplicationRunning:    true,
		ReplicationLagSeconds: &lag,
		ReplicationCheckedAt:  checkedAt,
	}

	resp := doRequest(t, "GET", ts.URL+"/api/v1/status", "", "test-token")
	defer resp.Body.Close()

	var result map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if result["replication_running"] != true {
		t.Errorf("replication_running = %v, want true", result["replication_running"])
	}
	if result["replication_lag_seconds"] != float64(4) {
		t.Errorf("replication_lag_seconds = %v, want 4", result["replication_lag_seconds"])
	}
	if result["replication_checked_at"] != checkedAt.Format(time.RFC3339) {
		t.Errorf("replication_checked_at = %v", result["replication_checked_at"])
	}
}

func TestStatusEndpointUsesZFSCreationTimeForLegacySnapshotName(t *testing.T) {
	created := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	z := newMockZFS()
	z.snapshots = []zfs.Snapshot{{
		Name:    "mitosis-pool/base@snap-init",
		Created: created,
	}}
	mgr := branch.NewManager(z, newMockRuntime(), branch.ManagerConfig{
		PortRangeStart: 4001,
		PortRangeEnd:   4010,
		MaxBranches:    10,
	})
	sh := &mockSyncHandler{state: branch.SyncState{
		Phase:            branch.SyncPhaseReady,
		LastSnapshotName: "mitosis-pool/base@snap-init",
	}}
	ts := httptest.NewServer(api.NewRouter(
		mgr,
		"test-token",
		api.WithSyncHandler(sh),
		api.WithDiffConfig(api.DiffConfig{SnapshotIntervalMinutes: 30}),
	))
	defer ts.Close()

	resp := doRequest(t, "GET", ts.URL+"/api/v1/status", "", "test-token")
	defer resp.Body.Close()

	var result map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	age := int64(result["snapshot_age_seconds"].(float64))
	if age < int64((2*time.Hour-time.Minute).Seconds()) || age > int64((2*time.Hour+time.Minute).Seconds()) {
		t.Fatalf("snapshot_age_seconds = %d, want about 7200", age)
	}
	if result["snapshot_stale"] != true {
		t.Fatalf("snapshot_stale = %v, want true", result["snapshot_stale"])
	}
}

func TestStatusEndpointReconcilesToNewestZFSSnapshot(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	z := newMockZFS()
	z.snapshots = []zfs.Snapshot{
		{Name: "mitosis-pool/base@snap-old", Created: now.Add(-2 * time.Hour)},
		{Name: "mitosis-pool/base@snap-new", Created: now.Add(-10 * time.Minute)},
	}
	mgr := branch.NewManager(z, newMockRuntime(), branch.ManagerConfig{PortRangeStart: 4001, PortRangeEnd: 4010, MaxBranches: 10})
	lag := 0
	sh := &mockSyncHandler{state: branch.SyncState{
		Phase:                 branch.SyncPhaseReady,
		LastSnapshotName:      "mitosis-pool/base@snap-old",
		ReplicationRunning:    true,
		ReplicationLagSeconds: &lag,
		ReplicationCheckedAt:  now,
	}}
	ts := httptest.NewServer(api.NewRouter(
		mgr,
		"test-token",
		api.WithSyncHandler(sh),
		api.WithDiffConfig(api.DiffConfig{SnapshotIntervalMinutes: 30}),
	))
	defer ts.Close()

	resp := doRequest(t, "GET", ts.URL+"/api/v1/status", "", "test-token")
	defer resp.Body.Close()
	var result map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result["last_snapshot_name"] != "mitosis-pool/base@snap-new" {
		t.Fatalf("last_snapshot_name = %v", result["last_snapshot_name"])
	}
	if result["snapshot_stale"] != false {
		t.Fatalf("snapshot_stale = %v, want false", result["snapshot_stale"])
	}
}

func TestStatusEndpointWithoutSyncHandler(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()

	resp := doRequest(t, "GET", ts.URL+"/api/v1/status", "", "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var result map[string]any
	json.NewDecoder(resp.Body).Decode(&result)

	// Should still work, using sync state from manager
	if result["connector_type"] != "mysql" {
		t.Errorf("connector_type = %v, want mysql", result["connector_type"])
	}
	// Default sync phase is empty string (zero value)
	if _, ok := result["sync_phase"]; !ok {
		t.Error("sync_phase field should be present")
	}
}

func TestStatusEndpointIncludesProxyStatus(t *testing.T) {
	ts, _ := newTestServerWithManager(t, api.WithProxyStatus(api.ProxyStatus{
		Enabled:     true,
		Listen:      "0.0.0.0:3306",
		RoutingMode: "user",
		ActiveConnections: func() int64 {
			return 3
		},
	}))
	defer ts.Close()

	resp := doRequest(t, "GET", ts.URL+"/api/v1/status", "", "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var result map[string]any
	json.NewDecoder(resp.Body).Decode(&result)

	proxyObj, ok := result["proxy"].(map[string]any)
	if !ok {
		t.Fatalf("proxy = %#v, want object", result["proxy"])
	}
	if proxyObj["listen"] != "0.0.0.0:3306" {
		t.Errorf("proxy.listen = %v, want 0.0.0.0:3306", proxyObj["listen"])
	}
	if proxyObj["routing_mode"] != "user" {
		t.Errorf("proxy.routing_mode = %v, want user", proxyObj["routing_mode"])
	}
	if proxyObj["active_connections"] != float64(3) {
		t.Errorf("proxy.active_connections = %v, want 3", proxyObj["active_connections"])
	}
}

func TestStatusEndpointIncludesPolicySettings(t *testing.T) {
	z := newMockZFS()
	m := newMockRuntime()
	mgr := branch.NewManager(z, m, branch.ManagerConfig{
		PortRangeStart:     4001,
		PortRangeEnd:       4010,
		MaxBranches:        10,
		DefaultZFSQuota:    "10G",
		DefaultTTL:         72 * time.Hour,
		RequiredPrefix:     "dev-",
		AdvertiseAddress:   "10.0.1.50",
		IdleTimeoutMinutes: 60,
	})
	ts := httptest.NewServer(api.NewRouter(mgr, "test-token"))
	defer ts.Close()

	resp := doRequest(t, "GET", ts.URL+"/api/v1/status", "", "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var result map[string]any
	json.NewDecoder(resp.Body).Decode(&result)

	if result["default_ttl"] != "72h0m0s" {
		t.Errorf("default_ttl = %v, want 72h0m0s", result["default_ttl"])
	}
	if result["required_prefix"] != "dev-" {
		t.Errorf("required_prefix = %v, want dev-", result["required_prefix"])
	}
	if result["idle_timeout_minutes"] != float64(60) {
		t.Errorf("idle_timeout_minutes = %v, want 60", result["idle_timeout_minutes"])
	}
}

func TestDiffEndpointReturnsStructuredDiffAndFiltersTables(t *testing.T) {
	engine := &fakeDiffEngine{
		schemaChanges: []diff.TableDiff{
			{
				Table: "app.users",
				Changes: []diff.SchemaChange{
					{Type: "add_column", Column: "email_verified", Definition: "tinyint(1) DEFAULT 0"},
				},
			},
			{
				Table: "app.orders",
				Changes: []diff.SchemaChange{
					{Type: "add_index", Index: "idx_status", Definition: "KEY `idx_status` (`status`)"},
				},
			},
		},
		rowDeltas: []diff.TableRowDelta{
			{Table: "app.users", Inserts: 5},
			{Table: "app.orders", Deletes: 2},
		},
	}

	ts, mgr := newTestServerWithManager(t, api.WithDiffConfig(api.DiffConfig{
		Engine:                  engine,
		BaseAddr:                "127.0.0.1:3307",
		SnapshotIntervalMinutes: 30,
	}))
	defer ts.Close()

	if _, err := mgr.Create("feat-diff", "mitosis-pool/base@snap-20260406-140000"); err != nil {
		t.Fatalf("Create() error: %v", err)
	}

	resp := doRequest(t, "GET", ts.URL+"/api/v1/branches/feat-diff/diff?tables=users&schema_only=true", "", "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var result diff.Result
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decode diff response: %v", err)
	}

	if len(result.SchemaChanges) != 1 || result.SchemaChanges[0].Table != "app.users" {
		t.Fatalf("schema_changes = %#v, want only app.users", result.SchemaChanges)
	}
	if len(result.RowDeltas) != 0 {
		t.Fatalf("row_deltas = %#v, want empty when schema_only=true", result.RowDeltas)
	}
	if result.SnapshotAgeSeconds <= 0 {
		t.Fatalf("snapshot_age_seconds = %d, want > 0", result.SnapshotAgeSeconds)
	}
	if engine.rowCalls != 0 {
		t.Fatalf("rowCalls = %d, want 0 when schema_only=true", engine.rowCalls)
	}
	if engine.baseAddr != "127.0.0.1:3307" {
		t.Fatalf("baseAddr = %q, want 127.0.0.1:3307", engine.baseAddr)
	}
	if !strings.HasPrefix(engine.branchAddr, "mysql://root:") {
		t.Fatalf("branchAddr = %q, want mysql DSN", engine.branchAddr)
	}
}

func TestVerifyMigrationEndpointPassesThroughRunnerRequest(t *testing.T) {
	runner := &fakeVerifyRunner{
		result: &verify.MigrationResult{
			Result:      "pass",
			File:        "001_add_email_verified.sql",
			DurationMS:  300,
			Statements:  1,
			RiskSummary: verify.RiskSafe,
			Risks: []verify.RiskAssessment{
				{Statement: "ALTER TABLE users ADD COLUMN email_verified BOOLEAN DEFAULT false", Risk: verify.RiskSafe, Reason: "instant DDL on MySQL 8.0+"},
			},
			Caveat: verify.PerformanceCaveat,
		},
	}

	ts, _ := newTestServerWithManager(t, api.WithVerifyRunner(runner))
	defer ts.Close()

	body := `{"sql":"ALTER TABLE users ADD COLUMN email_verified BOOLEAN DEFAULT false;","tool":"raw","keep":true,"file":"001_add_email_verified.sql"}`
	resp := doRequest(t, "POST", ts.URL+"/api/v1/verify/migration", body, "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
	if runner.req.SQL != "ALTER TABLE users ADD COLUMN email_verified BOOLEAN DEFAULT false;" {
		t.Fatalf("runner.req.SQL = %q", runner.req.SQL)
	}
	if runner.req.Tool != "raw" {
		t.Fatalf("runner.req.Tool = %q, want raw", runner.req.Tool)
	}
	if !runner.req.Keep {
		t.Fatal("runner.req.Keep = false, want true")
	}
	if runner.req.File != "001_add_email_verified.sql" {
		t.Fatalf("runner.req.File = %q, want 001_add_email_verified.sql", runner.req.File)
	}

	var result map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decode verify response: %v", err)
	}
	if result["result"] != "pass" {
		t.Fatalf("result = %v, want pass", result["result"])
	}
}

// --- Structured error format tests ---

func TestErrorResponseFormat(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()

	// Get a non-existent branch to trigger an error
	resp := doRequest(t, "GET", ts.URL+"/api/v1/branches/nonexistent", "", "test-token")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusNotFound)
	}

	var result map[string]any
	json.NewDecoder(resp.Body).Decode(&result)

	errObj, ok := result["error"].(map[string]any)
	if !ok {
		t.Fatal("expected 'error' to be a structured object")
	}
	if errObj["code"] != "branch_not_found" {
		t.Errorf("error.code = %v, want branch_not_found", errObj["code"])
	}
	if errObj["message"] == nil || errObj["message"] == "" {
		t.Error("error.message should not be empty")
	}
	if errObj["status"] != float64(404) {
		t.Errorf("error.status = %v, want 404", errObj["status"])
	}
	if result["hint"] == nil || result["hint"] == "" {
		t.Error("expected hint in structured error response")
	}
}

func TestAuthErrorFormat(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()

	resp := doRequest(t, "GET", ts.URL+"/api/v1/branches", "", "")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusUnauthorized)
	}

	var result map[string]any
	json.NewDecoder(resp.Body).Decode(&result)

	errObj, ok := result["error"].(map[string]any)
	if !ok {
		t.Fatal("expected 'error' to be a structured object")
	}
	if errObj["code"] != "unauthorized" {
		t.Errorf("error.code = %v, want unauthorized", errObj["code"])
	}
}
