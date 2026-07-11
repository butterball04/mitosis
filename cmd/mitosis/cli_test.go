package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func executeCommand(t *testing.T, args ...string) (string, string, error) {
	t.Helper()

	resetCLIState()
	root := buildRootCmd()
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs(args)

	err := root.Execute()
	return stdout.String(), stderr.String(), err
}

func TestCommandTreeDeveloperSurface(t *testing.T) {
	root := buildRootCmd()

	topLevel := []string{"create", "connect", "exec", "diff", "verify", "delete", "list", "status", "configure", "version", "admin"}
	for _, name := range topLevel {
		cmd, _, err := root.Find([]string{name})
		if err != nil || cmd.Name() != name {
			t.Errorf("missing top-level command: mitosis %s", name)
		}
	}

	stdout, _, err := executeCommand(t, "--help")
	if err != nil {
		t.Fatalf("root help failed: %v", err)
	}
	for _, want := range []string{"create", "connect", "exec", "diff", "verify", "delete", "list", "status", "configure", "version", "admin"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("root help missing %q:\n%s", want, stdout)
		}
	}
	for _, hidden := range []string{"branch", "sync", "daemon", "setup", "doctor", "init"} {
		if strings.Contains(stdout, "\n  "+hidden+"\t") {
			t.Errorf("root help should not show %q:\n%s", hidden, stdout)
		}
	}
}

func TestExecInjectsBranchURLIntoChildEnvironment(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/branches/agent-task/connect" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"name":              "agent-task",
			"host":              "127.0.0.1",
			"port":              4001,
			"username":          "root",
			"password":          "branch-secret",
			"connection_string": "mysql://root:branch-secret@127.0.0.1:4001",
		})
	}))
	defer ts.Close()

	stdout, _, err := executeCommand(
		t,
		"--config", writeTestConfig(t, ts.URL),
		"exec", "agent-task", "--env", "AGENT_DATABASE_URL", "--",
		"sh", "-c", `printf %s "$AGENT_DATABASE_URL"`,
	)
	if err != nil {
		t.Fatalf("exec command failed: %v", err)
	}
	if stdout != "mysql://root:branch-secret@127.0.0.1:4001" {
		t.Fatalf("child stdout = %q", stdout)
	}
}

func TestCommandTreeAdminSurface(t *testing.T) {
	root := buildRootCmd()

	adminSubs := [][]string{
		{"admin", "connector"},
		{"admin", "source"},
		{"admin", "client"},
		{"admin", "host"},
		{"admin", "sync"},
		{"admin", "policy"},
		{"admin", "health"},
		{"admin", "daemon"},
		{"admin", "suspend"},
	}
	for _, path := range adminSubs {
		cmd, _, err := root.Find(path)
		if err != nil || cmd.Name() != path[len(path)-1] {
			t.Errorf("missing admin command: mitosis %s", strings.Join(path, " "))
		}
	}

	stdout, _, err := executeCommand(t, "admin", "--help")
	if err != nil {
		t.Fatalf("admin help failed: %v", err)
	}
	for _, want := range []string{"connector", "source", "client", "host", "sync", "policy", "health", "daemon", "suspend"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("admin help missing %q:\n%s", want, stdout)
		}
	}
}

func TestDeprecatedAliasBranchCreateWarnsAndDelegates(t *testing.T) {
	t.Cleanup(resetCLIState)
	resetCLIState()

	var requestBody map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/branches" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&requestBody); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"name":                  "dev-feature",
			"host":                  "mitosis.internal",
			"port":                  3306,
			"user":                  "root",
			"dsn":                   "mysql://root__dev-feature:secret@mitosis.internal:3306",
			"connection_string":     "mysql://root__dev-feature:secret@mitosis.internal:3306",
			"snapshot":              "snap-20260411-120000",
			"snapshot_age_seconds":  120,
			"expires_at":            "2026-04-14T14:00:00Z",
			"ttl_remaining_seconds": 7200,
			"status":                "running",
		})
	}))
	defer ts.Close()

	stdout, stderr, err := executeCommand(
		t,
		"--config", writeTestConfig(t, ts.URL),
		"branch", "create", "dev-feature", "--ttl", "2h", "--json",
	)
	if err != nil {
		t.Fatalf("branch create alias failed: %v", err)
	}
	if !strings.Contains(stderr, "deprecated") || !strings.Contains(stderr, "mitosis create dev-feature") {
		t.Fatalf("stderr = %q, want deprecation warning with replacement command", stderr)
	}
	if requestBody["ttl"] != "2h" {
		t.Fatalf("ttl = %v, want 2h", requestBody["ttl"])
	}

	var payload map[string]any
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("stdout is not valid JSON: %v\n%s", err, stdout)
	}
	if payload["name"] != "dev-feature" {
		t.Fatalf("name = %v, want dev-feature", payload["name"])
	}
}

func TestDeprecatedAliasSyncInitWarnsAndDelegates(t *testing.T) {
	t.Cleanup(resetCLIState)
	resetCLIState()

	originalNewSyncClient := newSyncClient
	t.Cleanup(func() { newSyncClient = originalNewSyncClient })

	fake := &fakeSyncClient{}
	newSyncClient = func() (syncAPI, error) { return fake, nil }

	stdout, stderr, err := executeCommand(t, "sync", "init", "--confirm", "--background")
	if err != nil {
		t.Fatalf("sync init alias failed: %v", err)
	}
	if !strings.Contains(stderr, "mitosis admin sync init") {
		t.Fatalf("stderr = %q, want admin sync replacement warning", stderr)
	}
	if !fake.initCalled {
		t.Fatal("expected sync init alias to delegate to sync init handler")
	}
	if !strings.Contains(stdout, "Sync started in background.") {
		t.Fatalf("stdout = %q, want background sync confirmation", stdout)
	}
}

func TestDeprecatedAliasDoctorWarnsAndDelegates(t *testing.T) {
	t.Cleanup(resetCLIState)
	resetCLIState()

	stdout, stderr, err := executeCommand(t, "doctor")
	if err == nil {
		t.Fatal("doctor alias should fail when required host checks fail")
	}
	if !strings.Contains(stderr, "mitosis admin health") {
		t.Fatalf("stderr = %q, want health replacement warning", stderr)
	}
	if !strings.Contains(stdout, "mitosis doctor") {
		t.Fatalf("stdout = %q, want doctor output", stdout)
	}
}

func TestFormatTTLRemaining(t *testing.T) {
	if got := formatTTLRemaining(2 * 3600); got != "2h0m0s" {
		t.Errorf("formatTTLRemaining(2h) = %q, want %q", got, "2h0m0s")
	}
	if got := formatTTLRemaining(30 * 60); got != "! 30m0s" {
		t.Errorf("formatTTLRemaining(30m) = %q, want %q", got, "! 30m0s")
	}
	if got := formatTTLRemaining(0); got != "expired" {
		t.Errorf("formatTTLRemaining(0) = %q, want %q", got, "expired")
	}
}

func TestCommandsIncludeExamples(t *testing.T) {
	root := buildRootCmd()

	commands := [][]string{
		{},
		{"create"},
		{"connect"},
		{"diff"},
		{"verify"},
		{"verify", "migration"},
		{"delete"},
		{"list"},
		{"status"},
		{"configure"},
		{"version"},
		{"admin"},
		{"admin", "connector"},
		{"admin", "connector", "add"},
		{"admin", "connector", "list"},
		{"admin", "source"},
		{"admin", "source", "preflight"},
		{"admin", "source", "grants"},
		{"admin", "source", "configure"},
		{"admin", "client"},
		{"admin", "client", "bundle"},
		{"admin", "host"},
		{"admin", "host", "init"},
		{"admin", "host", "install-service"},
		{"admin", "sync"},
		{"admin", "sync", "plan"},
		{"admin", "sync", "init"},
		{"admin", "sync", "status"},
		{"admin", "sync", "snapshot"},
		{"admin", "sync", "repair"},
		{"admin", "policy"},
		{"admin", "policy", "show"},
		{"admin", "policy", "set"},
		{"admin", "health"},
		{"admin", "daemon"},
		{"admin", "suspend"},
	}

	for _, path := range commands {
		cmd := root
		var err error
		if len(path) > 0 {
			cmd, _, err = root.Find(path)
			if err != nil {
				t.Fatalf("find %v: %v", path, err)
			}
		}
		if strings.TrimSpace(cmd.Example) == "" {
			t.Errorf("command %q missing Example text", cmd.CommandPath())
		}
	}
}

// TestVersionCommandOutput verifies that `mitosis version` prints the expected
// format using the default (uninjected) variable values.
func TestVersionCommandOutput(t *testing.T) {
	root := buildRootCmd()

	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetArgs([]string{"version"})

	if err := root.Execute(); err != nil {
		t.Fatalf("version command failed: %v", err)
	}

	out := buf.String()
	if !strings.Contains(out, "mitosis version dev") {
		t.Errorf("expected output to contain 'mitosis version dev', got: %s", out)
	}
	if !strings.Contains(out, "commit: unknown") {
		t.Errorf("expected output to contain 'commit: unknown', got: %s", out)
	}
	if !strings.Contains(out, "built: unknown") {
		t.Errorf("expected output to contain 'built: unknown', got: %s", out)
	}
}
