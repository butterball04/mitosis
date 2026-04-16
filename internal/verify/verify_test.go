package verify

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/butterball04/mitosis/internal/branch"
	"github.com/butterball04/mitosis/internal/connector"
	"github.com/butterball04/mitosis/internal/diff"
	"github.com/butterball04/mitosis/internal/zfs"
)

type runnerMockZFS struct {
	snapshots []zfs.Snapshot
	branches  map[string]string
}

func newRunnerMockZFS() *runnerMockZFS {
	return &runnerMockZFS{
		snapshots: []zfs.Snapshot{{Name: "mitosis-pool/base@snap-20260406-140000"}},
		branches:  map[string]string{},
	}
}

func (m *runnerMockZFS) CreateSnapshot(name string) (string, error) { return name, nil }
func (m *runnerMockZFS) ListSnapshots() ([]zfs.Snapshot, error)     { return m.snapshots, nil }
func (m *runnerMockZFS) GetLatestSnapshot() (string, error) {
	return m.snapshots[len(m.snapshots)-1].Name, nil
}
func (m *runnerMockZFS) CreateBranch(snapshotName string, branchName string) (string, error) {
	path := "/mitosis/branches/" + branchName
	m.branches[branchName] = path
	return path, nil
}
func (m *runnerMockZFS) DestroyBranch(branchName string) error {
	delete(m.branches, branchName)
	return nil
}
func (m *runnerMockZFS) GetBranchDiskUsage(string) (uint64, error) { return 1024, nil }
func (m *runnerMockZFS) PruneSnapshots(int) error                  { return nil }
func (m *runnerMockZFS) SetQuota(string, string) error             { return nil }
func (m *runnerMockZFS) ListBranchDatasets() ([]string, error)     { return nil, nil }
func (m *runnerMockZFS) GetDatasetCreationTime(string) (time.Time, error) {
	return time.Now().Add(-10 * time.Minute), nil
}

type runnerMockRuntime struct {
	running map[string]bool
}

func newRunnerMockRuntime() *runnerMockRuntime {
	return &runnerMockRuntime{running: map[string]bool{}}
}

func (m *runnerMockRuntime) CreateBranch(_ context.Context, req connector.CreateBranchRequest) (*connector.BranchRuntimeInstance, error) {
	m.running[req.BranchName] = true
	return &connector.BranchRuntimeInstance{ContainerID: "container-" + req.BranchName}, nil
}
func (m *runnerMockRuntime) DeleteBranch(_ context.Context, branchName string) error {
	delete(m.running, branchName)
	return nil
}
func (m *runnerMockRuntime) SuspendBranch(_ context.Context, branchName string) error {
	delete(m.running, branchName)
	return nil
}
func (m *runnerMockRuntime) ResumeBranch(_ context.Context, req connector.CreateBranchRequest) (*connector.BranchRuntimeInstance, error) {
	m.running[req.BranchName] = true
	return &connector.BranchRuntimeInstance{ContainerID: "container-" + req.BranchName}, nil
}
func (m *runnerMockRuntime) IsBranchReady(_ context.Context, branchName string) bool {
	return m.running[branchName]
}
func (m *runnerMockRuntime) GetActiveConnections(_ context.Context, _ string, _ int) (int, error) {
	return 0, nil
}

type runnerDiffEngine struct {
	schema     []diff.TableDiff
	rows       []diff.TableRowDelta
	branchAddr string
	baseAddr   string
}

func (r *runnerDiffEngine) SchemaDiff(_ context.Context, branchAddr, baseAddr string) ([]diff.TableDiff, error) {
	r.branchAddr = branchAddr
	r.baseAddr = baseAddr
	return r.schema, nil
}

func (r *runnerDiffEngine) RowDeltas(_ context.Context, branchAddr, baseAddr string) ([]diff.TableRowDelta, error) {
	r.branchAddr = branchAddr
	r.baseAddr = baseAddr
	return r.rows, nil
}

type runnerMySQL struct {
	execTarget string
	execSQL    string
	execErr    error
	version    string
	tableSizes string
}

func (r *runnerMySQL) Query(_ context.Context, target string, sql string) (string, error) {
	switch {
	case strings.Contains(sql, "SELECT VERSION()"):
		if r.version != "" {
			return r.version, nil
		}
		return "8.0.36", nil
	case strings.Contains(sql, "information_schema.tables"):
		if r.tableSizes != "" {
			return r.tableSizes, nil
		}
		return "users\t1024", nil
	default:
		return "", nil
	}
}

func (r *runnerMySQL) Exec(_ context.Context, target string, sql string) error {
	r.execTarget = target
	r.execSQL = sql
	return r.execErr
}

func newVerifyTestManager(requiredPrefix string) *branch.Manager {
	return branch.NewManager(newRunnerMockZFS(), newRunnerMockRuntime(), branch.ManagerConfig{
		PortRangeStart:   4001,
		PortRangeEnd:     4010,
		MaxBranches:      10,
		DefaultZFSQuota:  "10G",
		RequiredPrefix:   requiredPrefix,
		AdvertiseAddress: "10.0.1.50",
	})
}

func TestRunMigrationPassesAndDeletesEphemeralBranch(t *testing.T) {
	diffEngine := &runnerDiffEngine{
		schema: []diff.TableDiff{
			{
				Table: "app.users",
				Changes: []diff.SchemaChange{
					{Type: "add_column", Column: "email_verified", Definition: "tinyint(1) DEFAULT 0"},
				},
			},
		},
	}
	mysqlRunner := &runnerMySQL{}
	mgr := newVerifyTestManager("dev-")
	fixedNow := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)
	runner := NewRunner(
		mgr,
		diffEngine,
		WithMySQLRunner(mysqlRunner),
		WithBaseTarget("127.0.0.1:3307"),
		WithClock(func() time.Time { return fixedNow }),
	)

	result, err := runner.RunMigration(context.Background(), MigrationRequest{
		SQL:  "ALTER TABLE users ADD COLUMN email_verified BOOLEAN DEFAULT false;",
		File: "001_add_email_verified.sql",
	})
	if err != nil {
		t.Fatalf("RunMigration() error: %v", err)
	}

	if result.Result != "pass" {
		t.Fatalf("result.Result = %q, want pass", result.Result)
	}
	if result.File != "001_add_email_verified.sql" {
		t.Fatalf("result.File = %q, want 001_add_email_verified.sql", result.File)
	}
	if result.RiskSummary != RiskSafe {
		t.Fatalf("result.RiskSummary = %q, want safe", result.RiskSummary)
	}
	if result.SchemaDiff == nil || len(result.SchemaDiff.SchemaChanges) != 1 {
		t.Fatalf("schema diff = %#v, want 1 table diff", result.SchemaDiff)
	}
	if mysqlRunner.execSQL != "ALTER TABLE users ADD COLUMN email_verified BOOLEAN DEFAULT false;" {
		t.Fatalf("execSQL = %q", mysqlRunner.execSQL)
	}
	if !strings.HasPrefix(mysqlRunner.execTarget, "mysql://root:") {
		t.Fatalf("execTarget = %q, want mysql DSN", mysqlRunner.execTarget)
	}
	if !strings.Contains(mysqlRunner.execTarget, "@127.0.0.1:4001") {
		t.Fatalf("execTarget = %q, want branch port 4001", mysqlRunner.execTarget)
	}
	if diffEngine.baseAddr != "127.0.0.1:3307" {
		t.Fatalf("baseAddr = %q, want 127.0.0.1:3307", diffEngine.baseAddr)
	}

	branches, err := mgr.List()
	if err != nil {
		t.Fatalf("List() error: %v", err)
	}
	if len(branches) != 0 {
		t.Fatalf("len(branches) = %d, want 0 after cleanup", len(branches))
	}
}

func TestRunMigrationKeepsEphemeralBranchAndBypassesRequiredPrefix(t *testing.T) {
	diffEngine := &runnerDiffEngine{}
	mysqlRunner := &runnerMySQL{}
	mgr := newVerifyTestManager("dev-")
	runner := NewRunner(mgr, diffEngine, WithMySQLRunner(mysqlRunner))

	result, err := runner.RunMigration(context.Background(), MigrationRequest{
		SQL:  "ALTER TABLE users DROP COLUMN old_flag;",
		Keep: true,
	})
	if err != nil {
		t.Fatalf("RunMigration() error: %v", err)
	}

	if result.Result != "pass_with_warnings" {
		t.Fatalf("result.Result = %q, want pass_with_warnings", result.Result)
	}
	if result.RiskSummary != RiskCaution {
		t.Fatalf("result.RiskSummary = %q, want caution", result.RiskSummary)
	}

	branches, err := mgr.List()
	if err != nil {
		t.Fatalf("List() error: %v", err)
	}
	if len(branches) != 1 {
		t.Fatalf("len(branches) = %d, want 1 kept branch", len(branches))
	}
	if !strings.HasPrefix(branches[0].Name, "verify-") {
		t.Fatalf("branch name = %q, want verify- prefix", branches[0].Name)
	}
	if branches[0].ExpiresAt.IsZero() {
		t.Fatal("kept verify branch should have a TTL-based expiration time")
	}
}

func TestRunMigrationReturnsFailWhenExecutionFails(t *testing.T) {
	diffEngine := &runnerDiffEngine{}
	mysqlRunner := &runnerMySQL{execErr: fmt.Errorf("syntax error near 'BROKEN'")}
	mgr := newVerifyTestManager("")
	runner := NewRunner(mgr, diffEngine, WithMySQLRunner(mysqlRunner))

	result, err := runner.RunMigration(context.Background(), MigrationRequest{
		SQL: "BROKEN SQL;",
	})
	if err != nil {
		t.Fatalf("RunMigration() error: %v", err)
	}

	if result.Result != "fail" {
		t.Fatalf("result.Result = %q, want fail", result.Result)
	}
	if !strings.Contains(result.Error, "syntax error") {
		t.Fatalf("result.Error = %q, want syntax error", result.Error)
	}

	branches, err := mgr.List()
	if err != nil {
		t.Fatalf("List() error: %v", err)
	}
	if len(branches) != 0 {
		t.Fatalf("len(branches) = %d, want 0 after failed cleanup", len(branches))
	}
}
