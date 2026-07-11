package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/butterball04/mitosis/internal/client"
)

func resetCLIState() {
	cfgPath = ""
	apiURL = ""
	jsonOut = false
	quietOut = false
	urlOnly = false
	noColor = false
	insecureSkipTLSVerify = false
	resetDeprecationWarnings()
}

func writeTestConfig(t *testing.T, apiBase string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.yaml")
	content := fmt.Sprintf("api:\n  url: %q\n  token: %q\n", apiBase, "test-token")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestVersionCommandJSONOutput(t *testing.T) {
	t.Cleanup(resetCLIState)
	resetCLIState()

	root := buildRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"version", "--json"})

	if err := root.Execute(); err != nil {
		t.Fatalf("version command failed: %v", err)
	}

	var payload map[string]string
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("version output is not valid JSON: %v\n%s", err, out.String())
	}
	if payload["version"] != "dev" {
		t.Errorf("version = %q, want dev", payload["version"])
	}
}

func TestBranchListCommandJSONOutput(t *testing.T) {
	t.Cleanup(resetCLIState)
	resetCLIState()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/branches" {
			t.Fatalf("path = %q, want /api/v1/branches", r.URL.Path)
		}
		json.NewEncoder(w).Encode([]map[string]any{
			{
				"name":                  "dev-alpha",
				"host":                  "10.0.1.50",
				"port":                  4001,
				"status":                "running",
				"disk_usage_bytes":      1024,
				"created_at":            "2026-04-11T12:00:00Z",
				"ttl_remaining_seconds": 7200,
				"expires_at":            "2026-04-11T14:00:00Z",
			},
			{
				"name":             "dev-beta",
				"host":             "10.0.1.50",
				"port":             4002,
				"status":           "suspended",
				"disk_usage_bytes": 2048,
				"created_at":       "2026-04-11T11:30:00Z",
			},
		})
	}))
	defer ts.Close()

	root := buildRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"--config", writeTestConfig(t, ts.URL), "list", "--json"})

	if err := root.Execute(); err != nil {
		t.Fatalf("branch list failed: %v", err)
	}

	var payload []map[string]any
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("branch list output is not valid JSON: %v\n%s", err, out.String())
	}
	if len(payload) != 2 {
		t.Fatalf("got %d branches, want 2", len(payload))
	}
	if payload[0]["name"] != "dev-alpha" {
		t.Errorf("first branch = %v, want dev-alpha", payload[0]["name"])
	}
}

func TestStatusCommandJSONOutputIncludesDerivedFields(t *testing.T) {
	t.Cleanup(resetCLIState)
	resetCLIState()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/status":
			json.NewEncoder(w).Encode(map[string]any{
				"connector_type":       "mysql",
				"branches_active":      1,
				"branches_suspended":   1,
				"branches_total":       2,
				"max_branches":         10,
				"idle_timeout_minutes": 60,
				"default_ttl":          "72h0m0s",
				"required_prefix":      "dev-",
				"advertise_address":    "db.internal",
				"replication_running":  true,
				"seconds_behind":       2,
				"sync_phase":           "loading",
				"proxy": map[string]any{
					"enabled":            true,
					"listen":             "0.0.0.0:3306",
					"routing_mode":       "user",
					"active_connections": 4,
				},
			})
		case "/api/v1/branches":
			json.NewEncoder(w).Encode([]map[string]any{
				{"name": "dev-alpha", "disk_usage_bytes": 1024},
				{"name": "dev-beta", "disk_usage_bytes": 2048},
			})
		case "/api/v1/sync/status":
			json.NewEncoder(w).Encode(map[string]any{
				"phase":                       "loading",
				"tables_total":                42,
				"tables_completed":            21,
				"bytes_total":                 4096,
				"bytes_transferred":           2048,
				"estimated_remaining_seconds": 5,
			})
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer ts.Close()

	root := buildRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"--config", writeTestConfig(t, ts.URL), "status", "--json"})

	if err := root.Execute(); err != nil {
		t.Fatalf("status failed: %v", err)
	}

	var payload map[string]any
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("status output is not valid JSON: %v\n%s", err, out.String())
	}
	if payload["system_health"] != "syncing" {
		t.Errorf("system_health = %v, want syncing", payload["system_health"])
	}
	if payload["disk_usage_bytes"] != float64(3072) {
		t.Errorf("disk_usage_bytes = %v, want 3072", payload["disk_usage_bytes"])
	}
	syncPayload, ok := payload["sync"].(map[string]any)
	if !ok {
		t.Fatalf("sync payload missing or not an object: %#v", payload["sync"])
	}
	if syncPayload["tables_total"] != float64(42) {
		t.Errorf("sync.tables_total = %v, want 42", syncPayload["tables_total"])
	}
	proxyPayload, ok := payload["proxy"].(map[string]any)
	if !ok {
		t.Fatalf("proxy payload missing or not an object: %#v", payload["proxy"])
	}
	if proxyPayload["listen"] != "0.0.0.0:3306" {
		t.Errorf("proxy.listen = %v, want 0.0.0.0:3306", proxyPayload["listen"])
	}
}

func TestQuietSuppressesVersionOutput(t *testing.T) {
	t.Cleanup(resetCLIState)
	resetCLIState()

	root := buildRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"version", "--quiet"})

	if err := root.Execute(); err != nil {
		t.Fatalf("version command failed: %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("expected no output with --quiet, got %q", out.String())
	}
}

func TestDeriveSystemHealthRejectsStaleSnapshot(t *testing.T) {
	health := deriveSystemHealth(map[string]any{
		"sync_phase":          "ready",
		"replication_running": true,
		"snapshot_stale":      true,
	})
	if health != "unhealthy" {
		t.Fatalf("health = %q, want unhealthy", health)
	}
}

func TestRenderCommandErrorIncludesHint(t *testing.T) {
	t.Cleanup(resetCLIState)
	resetCLIState()

	var out bytes.Buffer
	renderCommandError(&out, &client.APIError{
		Code:    "branch_not_found",
		Message: "branch \"dev-missing\" not found",
		Hint:    "run `mitosis list` to find a valid branch name",
	})

	if !strings.Contains(out.String(), "Hint: run `mitosis list`") {
		t.Fatalf("expected rendered error to include hint, got %q", out.String())
	}
}

func TestConnectCommandPrintsResumeMessage(t *testing.T) {
	t.Cleanup(resetCLIState)
	resetCLIState()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/branches/feat-1/connect":
			json.NewEncoder(w).Encode(map[string]any{
				"name":              "feat-1",
				"host":              "mitosis.internal",
				"port":              3306,
				"username":          "root__feat-1",
				"password":          "s3cret-pass",
				"dsn":               "mysql://root__feat-1:s3cret-pass@mitosis.internal:3306",
				"connection_string": "mysql://root__feat-1:s3cret-pass@mitosis.internal:3306",
				"resumed":           true,
			})
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer ts.Close()

	root := buildRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"--config", writeTestConfig(t, ts.URL), "connect", "feat-1"})

	if err := root.Execute(); err != nil {
		t.Fatalf("connect failed: %v", err)
	}

	if !strings.Contains(out.String(), "Resuming branch...") {
		t.Fatalf("expected connect output to include resume message, got %q", out.String())
	}
	if strings.Contains(out.String(), "s3cret-pass") {
		t.Fatalf("connect output leaked branch password: %q", out.String())
	}
	if !strings.Contains(out.String(), "mysql://root__feat-1:****@mitosis.internal:3306") {
		t.Fatalf("expected connect output to include redacted proxy DSN, got %q", out.String())
	}
}

func TestDeleteCommandReportsNotFoundWithoutError(t *testing.T) {
	t.Cleanup(resetCLIState)
	resetCLIState()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/branches/ghost" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode(map[string]any{
			"name":    "ghost",
			"deleted": false,
		})
	}))
	defer ts.Close()

	root := buildRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"--config", writeTestConfig(t, ts.URL), "delete", "ghost"})

	if err := root.Execute(); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	if !strings.Contains(out.String(), "did not exist") {
		t.Fatalf("expected delete output to note missing branch, got %q", out.String())
	}
}

func TestDiffCommandHumanOutputIncludesFreshnessWarning(t *testing.T) {
	t.Cleanup(resetCLIState)
	resetCLIState()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/branches/feat-1/diff":
			json.NewEncoder(w).Encode(map[string]any{
				"branch":               "feat-1",
				"base_snapshot":        "snap-20260411-120000",
				"snapshot_age_seconds": 7200,
				"schema_changes": []map[string]any{
					{
						"table": "app.users",
						"changes": []map[string]any{
							{"type": "add_column", "column": "email_verified", "definition": "tinyint(1) DEFAULT 0"},
						},
					},
				},
				"row_deltas": []map[string]any{
					{"table": "app.users", "inserts": 12, "updates": 0, "deletes": 0},
				},
			})
		case "/api/v1/status":
			json.NewEncoder(w).Encode(map[string]any{"snapshot_interval_minutes": 30})
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer ts.Close()

	root := buildRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"--config", writeTestConfig(t, ts.URL), "diff", "feat-1"})

	if err := root.Execute(); err != nil {
		t.Fatalf("diff failed: %v", err)
	}

	output := out.String()
	if !strings.Contains(output, `Branch "feat-1" vs snap-20260411-120000`) {
		t.Fatalf("expected diff output header, got %q", output)
	}
	if !strings.Contains(output, "Warning: Snapshot is 2h0m0s old. Diff may not reflect recent production changes.") {
		t.Fatalf("expected freshness warning, got %q", output)
	}
	if !strings.Contains(output, "ADD COLUMN email_verified tinyint(1) DEFAULT 0") {
		t.Fatalf("expected rendered schema change, got %q", output)
	}
	if !strings.Contains(output, "Note: Row counts are approximate InnoDB estimates (TABLE_ROWS).") {
		t.Fatalf("expected row delta estimate note, got %q", output)
	}
}

func TestVerifyMigrationCommandPrintsPassResult(t *testing.T) {
	t.Cleanup(resetCLIState)
	resetCLIState()

	sqlFile := filepath.Join(t.TempDir(), "001_add_email_verified.sql")
	if err := os.WriteFile(sqlFile, []byte("ALTER TABLE users ADD COLUMN email_verified BOOLEAN DEFAULT false;"), 0600); err != nil {
		t.Fatalf("write sql file: %v", err)
	}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/verify/migration" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode(map[string]any{
			"result":       "pass",
			"file":         "001_add_email_verified.sql",
			"duration_ms":  300,
			"statements":   1,
			"risk_summary": "safe",
			"risks": []map[string]any{
				{"statement": "ALTER TABLE users ADD COLUMN email_verified BOOLEAN DEFAULT false", "risk": "safe", "reason": "instant DDL on MySQL 8.0+"},
			},
			"schema_diff": map[string]any{
				"branch":               "verify-20260415-120000",
				"base_snapshot":        "snap-20260411-120000",
				"snapshot_age_seconds": 300,
				"schema_changes": []map[string]any{
					{
						"table": "app.users",
						"changes": []map[string]any{
							{"type": "add_column", "column": "email_verified", "definition": "BOOLEAN DEFAULT false"},
						},
					},
				},
				"row_deltas": []map[string]any{},
			},
			"caveat": "Branch performance is not representative of production. Hardware, load, and buffer pool differ.",
		})
	}))
	defer ts.Close()

	root := buildRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"--config", writeTestConfig(t, ts.URL), "verify", "migration", sqlFile})

	if err := root.Execute(); err != nil {
		t.Fatalf("verify migration failed: %v", err)
	}

	output := out.String()
	if !strings.Contains(output, "Verifying migration: 001_add_email_verified.sql") {
		t.Fatalf("expected verify header, got %q", output)
	}
	if !strings.Contains(output, "Result: PASS") {
		t.Fatalf("expected PASS output, got %q", output)
	}
	if !strings.Contains(output, "Risk analysis:") {
		t.Fatalf("expected risk analysis section, got %q", output)
	}
}

func TestVerifyMigrationCommandQuietReturnsExitCodeTwo(t *testing.T) {
	t.Cleanup(resetCLIState)
	resetCLIState()

	sqlFile := filepath.Join(t.TempDir(), "002_drop_old_flag.sql")
	if err := os.WriteFile(sqlFile, []byte("ALTER TABLE users DROP COLUMN old_flag;"), 0600); err != nil {
		t.Fatalf("write sql file: %v", err)
	}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/verify/migration" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode(map[string]any{
			"result":       "pass_with_warnings",
			"file":         "002_drop_old_flag.sql",
			"duration_ms":  250,
			"statements":   1,
			"risk_summary": "caution",
			"risks": []map[string]any{
				{"statement": "ALTER TABLE users DROP COLUMN old_flag", "risk": "caution", "reason": "drop column can trigger rebuild"},
			},
			"caveat": "Branch performance is not representative of production. Hardware, load, and buffer pool differ.",
		})
	}))
	defer ts.Close()

	stdout, stderr, err := executeCommand(t, "--config", writeTestConfig(t, ts.URL), "verify", "migration", sqlFile, "--quiet")
	if err == nil {
		t.Fatal("expected non-zero exit error for caution result, got nil")
	}

	var exitErr *exitCodeError
	if !errors.As(err, &exitErr) {
		t.Fatalf("error = %T, want *exitCodeError", err)
	}
	if exitErr.Code != 2 {
		t.Fatalf("exit code = %d, want 2", exitErr.Code)
	}
	if stdout != "" || stderr != "" {
		t.Fatalf("expected quiet verify to produce no output, got stdout=%q stderr=%q", stdout, stderr)
	}
}

func TestBranchListFiltersVerifyBranches(t *testing.T) {
	t.Cleanup(resetCLIState)
	resetCLIState()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/branches" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode([]map[string]any{
			{"name": "dev-alpha", "host": "10.0.1.50", "port": 4001, "status": "running"},
			{"name": "verify-20260415-120000", "host": "10.0.1.50", "port": 4002, "status": "running"},
		})
	}))
	defer ts.Close()

	root := buildRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"--config", writeTestConfig(t, ts.URL), "list", "--json"})

	if err := root.Execute(); err != nil {
		t.Fatalf("list failed: %v", err)
	}

	var payload []map[string]any
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("list output is not valid JSON: %v\n%s", err, out.String())
	}
	if len(payload) != 1 || payload[0]["name"] != "dev-alpha" {
		t.Fatalf("payload = %#v, want only dev-alpha", payload)
	}
}
