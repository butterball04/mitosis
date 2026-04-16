package verify

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/butterball04/mitosis/internal/branch"
	"github.com/butterball04/mitosis/internal/diff"
	"github.com/butterball04/mitosis/internal/mysqlutil"
)

const PerformanceCaveat = "Branch performance is not representative of production. Hardware, load, and buffer pool differ."

type MigrationResult struct {
	Result      string           `json:"result"`
	File        string           `json:"file,omitempty"`
	DurationMS  int64            `json:"duration_ms"`
	Statements  int              `json:"statements"`
	Error       string           `json:"error,omitempty"`
	SchemaDiff  *diff.Result     `json:"schema_diff,omitempty"`
	RiskSummary string           `json:"risk_summary"`
	Risks       []RiskAssessment `json:"risks"`
	Warnings    []string         `json:"warnings"`
	Caveat      string           `json:"caveat"`
}

type MigrationRequest struct {
	SQL  string        `json:"sql"`
	Tool string        `json:"tool"`
	Keep bool          `json:"keep"`
	TTL  time.Duration `json:"ttl,omitempty"`
	File string        `json:"file,omitempty"`
}

type mysqlRunner interface {
	Query(ctx context.Context, target string, sql string) (string, error)
	Exec(ctx context.Context, target string, sql string) error
}

type Runner struct {
	branchMgr  *branch.Manager
	diffEngine diff.Engine
	mysql      mysqlRunner
	baseTarget string
	now        func() time.Time
}

type RunnerOption func(*Runner)

func WithMySQLRunner(runner mysqlRunner) RunnerOption {
	return func(r *Runner) { r.mysql = runner }
}

func WithBaseTarget(target string) RunnerOption {
	return func(r *Runner) { r.baseTarget = target }
}

func WithClock(now func() time.Time) RunnerOption {
	return func(r *Runner) { r.now = now }
}

func NewRunner(mgr *branch.Manager, de diff.Engine, opts ...RunnerOption) *Runner {
	r := &Runner{
		branchMgr:  mgr,
		diffEngine: de,
		mysql:      &mysqlutil.CLIRunner{},
		baseTarget: "127.0.0.1:3307",
		now:        time.Now,
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

func (r *Runner) RunMigration(ctx context.Context, req MigrationRequest) (*MigrationResult, error) {
	if r.branchMgr == nil {
		return nil, fmt.Errorf("verify runner requires a branch manager")
	}
	if r.diffEngine == nil {
		return nil, fmt.Errorf("verify runner requires a diff engine")
	}
	if r.mysql == nil {
		return nil, fmt.Errorf("verify runner requires a mysql runner")
	}

	started := r.now()
	ttl := req.TTL
	if ttl == 0 {
		ttl = 5 * time.Minute
	}

	branchName := "verify-" + started.UTC().Format("20060102-150405")
	createdBranch, err := r.branchMgr.Create(branchName, "", branch.CreateOptions{TTL: &ttl})
	if err != nil {
		return nil, err
	}

	if !req.Keep {
		defer func() { _ = r.branchMgr.Delete(branchName) }()
	}

	if err := waitUntilReady(ctx, r.branchMgr, branchName, 30*time.Second); err != nil {
		return nil, err
	}

	statements := splitStatements(req.SQL)
	branchTarget := localBranchTarget(createdBranch)
	version, _ := r.mysql.Query(ctx, r.baseTarget, "SELECT VERSION()")
	tableSizes, _ := r.tableSizes(ctx, branchTarget)
	risks, riskSummary := ClassifyAll(statements, tableSizes, firstLine(version))

	result := &MigrationResult{
		File:        req.File,
		Statements:  len(statements),
		RiskSummary: riskSummary,
		Risks:       risks,
		Caveat:      PerformanceCaveat,
	}

	if err := r.applyMigration(ctx, branchTarget, req); err != nil {
		result.Result = "fail"
		result.Error = err.Error()
		result.DurationMS = r.now().Sub(started).Milliseconds()
		return result, nil
	}

	schemaChanges, err := r.diffEngine.SchemaDiff(ctx, branchTarget, r.baseTarget)
	if err != nil {
		return nil, err
	}
	rowDeltas, err := r.diffEngine.RowDeltas(ctx, branchTarget, r.baseTarget)
	if err != nil {
		return nil, err
	}
	result.SchemaDiff = &diff.Result{
		Branch:             branchName,
		BaseSnapshot:       createdBranch.Snapshot,
		SnapshotAgeSeconds: snapshotAgeSeconds(createdBranch.Snapshot, r.now()),
		SchemaChanges:      schemaChanges,
		RowDeltas:          rowDeltas,
	}

	switch riskSummary {
	case RiskDanger:
		result.Result = "fail"
	case RiskCaution:
		result.Result = "pass_with_warnings"
	default:
		result.Result = "pass"
	}

	result.DurationMS = r.now().Sub(started).Milliseconds()
	return result, nil
}

func (r *Runner) applyMigration(ctx context.Context, branchTarget string, req MigrationRequest) error {
	switch req.Tool {
	case "", "raw", "flyway", "liquibase", "goose":
		return r.mysql.Exec(ctx, branchTarget, req.SQL)
	default:
		return fmt.Errorf("unsupported migration tool %q", req.Tool)
	}
}

func (r *Runner) tableSizes(ctx context.Context, target string) (map[string]int64, error) {
	out, err := r.mysql.Query(ctx, target, `
SELECT table_name, COALESCE(data_length + index_length, 0)
FROM information_schema.tables
WHERE table_schema = DATABASE() OR table_schema NOT IN ('mysql', 'information_schema', 'performance_schema', 'sys')
`)
	if err != nil {
		return nil, err
	}

	result := map[string]int64{}
	for _, line := range splitLines(out) {
		fields := splitFields(line)
		if len(fields) < 2 {
			continue
		}
		var size int64
		fmt.Sscan(fields[1], &size)
		result[trimIdentifier(fields[0])] = size
	}
	return result, nil
}

func localBranchTarget(b *branch.Branch) string {
	return fmt.Sprintf("mysql://%s:%s@127.0.0.1:%d", firstNonEmpty(b.Credentials.Username, b.User), b.Credentials.Password, b.Port)
}

func waitUntilReady(ctx context.Context, mgr *branch.Manager, branchName string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if mgr.IsBranchReady(ctx, branchName) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("branch %q did not become ready", branchName)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func snapshotAgeSeconds(snapshot string, now time.Time) int64 {
	if at := strings.LastIndex(snapshot, "@"); at >= 0 {
		snapshot = snapshot[at+1:]
	}
	if !strings.HasPrefix(snapshot, "snap-") {
		return 0
	}
	parsed, err := time.Parse("snap-20060102-150405", snapshot)
	if err != nil {
		return 0
	}
	return int64(now.Sub(parsed).Seconds())
}

func splitLines(out string) []string {
	lines := []string{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, strings.TrimSpace(line))
		}
	}
	return lines
}

func splitFields(line string) []string {
	return strings.Split(strings.TrimSpace(line), "\t")
}

func firstLine(value string) string {
	if idx := strings.Index(value, "\n"); idx >= 0 {
		return strings.TrimSpace(value[:idx])
	}
	return strings.TrimSpace(value)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
