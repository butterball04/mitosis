package mysql_test

import (
	"fmt"
	"testing"

	mysqlconn "github.com/butterball04/mitosis/internal/connectors/mysql"
	"github.com/butterball04/mitosis/internal/mysql"
)

var errMock = fmt.Errorf("mock error")

// mockEngine implements mysql.Engine for testing BaseRuntime.
type mockEngine struct {
	startBranchCalled bool
	startBranchName   string
	startBranchData   string
	startBranchPort   int
	startBranchPwd    string
	startBranchErr    error

	stopBranchCalled bool
	stopBranchName   string
	stopBranchErr    error

	isReadyCalled bool
	isReadyName   string
	isReadyResult bool
}

func (m *mockEngine) StartBranch(branchName string, dataDir string, port int, password string) (*mysql.BranchInstance, error) {
	m.startBranchCalled = true
	m.startBranchName = branchName
	m.startBranchData = dataDir
	m.startBranchPort = port
	m.startBranchPwd = password
	if m.startBranchErr != nil {
		return nil, m.startBranchErr
	}
	return &mysql.BranchInstance{Name: branchName, ContainerID: "abc123"}, nil
}

func (m *mockEngine) StopBranch(branchName string) error {
	m.stopBranchCalled = true
	m.stopBranchName = branchName
	return m.stopBranchErr
}

func (m *mockEngine) IsReady(branchName string) bool {
	m.isReadyCalled = true
	m.isReadyName = branchName
	return m.isReadyResult
}

func (m *mockEngine) GetActiveConnections(_ string, _ int) (int, error) {
	return 0, nil
}

func (m *mockEngine) ListContainers(_ string) ([]mysql.ContainerInfo, error) {
	return nil, nil
}

func TestBaseRuntime_StartCallsEngineWithBase(t *testing.T) {
	eng := &mockEngine{}
	br := mysqlconn.NewBaseRuntime(eng, "/mitosis/base", 3307)

	err := br.Start()
	if err != nil {
		t.Fatalf("Start() unexpected error: %v", err)
	}
	if !eng.startBranchCalled {
		t.Fatal("Start() did not call engine.StartBranch")
	}
	if eng.startBranchName != "base" {
		t.Errorf("StartBranch name = %q, want %q", eng.startBranchName, "base")
	}
	if eng.startBranchData != "/mitosis/base" {
		t.Errorf("StartBranch dataDir = %q, want %q", eng.startBranchData, "/mitosis/base")
	}
	if eng.startBranchPort != 3307 {
		t.Errorf("StartBranch port = %d, want %d", eng.startBranchPort, 3307)
	}
	if eng.startBranchPwd != "" {
		t.Errorf("StartBranch password = %q, want empty", eng.startBranchPwd)
	}
}

func TestBaseRuntime_StartReturnsEngineError(t *testing.T) {
	eng := &mockEngine{
		startBranchErr: errMock,
	}
	br := mysqlconn.NewBaseRuntime(eng, "/mitosis/base", 3307)

	err := br.Start()
	if err == nil {
		t.Fatal("Start() expected error, got nil")
	}
}

func TestBaseRuntime_StopCallsEngine(t *testing.T) {
	eng := &mockEngine{}
	br := mysqlconn.NewBaseRuntime(eng, "/mitosis/base", 3307)

	err := br.Stop()
	if err != nil {
		t.Fatalf("Stop() unexpected error: %v", err)
	}
	if !eng.stopBranchCalled {
		t.Fatal("Stop() did not call engine.StopBranch")
	}
	if eng.stopBranchName != "base" {
		t.Errorf("StopBranch name = %q, want %q", eng.stopBranchName, "base")
	}
}

func TestBaseRuntime_IsHealthyDelegatesToEngine(t *testing.T) {
	eng := &mockEngine{isReadyResult: true}
	br := mysqlconn.NewBaseRuntime(eng, "/mitosis/base", 3307)

	if !br.IsHealthy() {
		t.Error("IsHealthy() = false, want true")
	}
	if !eng.isReadyCalled {
		t.Fatal("IsHealthy() did not call engine.IsReady")
	}
	if eng.isReadyName != "base" {
		t.Errorf("IsReady name = %q, want %q", eng.isReadyName, "base")
	}
}

func TestBaseRuntime_IsHealthyReturnsFalseWhenNotReady(t *testing.T) {
	eng := &mockEngine{isReadyResult: false}
	br := mysqlconn.NewBaseRuntime(eng, "/mitosis/base", 3307)

	if br.IsHealthy() {
		t.Error("IsHealthy() = true, want false")
	}
}

func TestBaseRuntime_StatusReflectsHealthy(t *testing.T) {
	eng := &mockEngine{isReadyResult: true}
	br := mysqlconn.NewBaseRuntime(eng, "/mitosis/base", 3307)

	status := br.Status()
	if !status.Healthy {
		t.Error("Status().Healthy = false, want true")
	}
}

func TestBaseRuntime_StatusReflectsUnhealthy(t *testing.T) {
	eng := &mockEngine{isReadyResult: false}
	br := mysqlconn.NewBaseRuntime(eng, "/mitosis/base", 3307)

	status := br.Status()
	if status.Healthy {
		t.Error("Status().Healthy = true, want false")
	}
}
