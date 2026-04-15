package main

import (
	"bytes"
	"encoding/json"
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
	root.SetArgs([]string{"--config", writeTestConfig(t, ts.URL), "branch", "list", "--json"})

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

func TestRenderCommandErrorIncludesHint(t *testing.T) {
	t.Cleanup(resetCLIState)
	resetCLIState()

	var out bytes.Buffer
	renderCommandError(&out, &client.APIError{
		Code:    "branch_not_found",
		Message: "branch \"dev-missing\" not found",
		Hint:    "run `mitosis branch list` to find a valid branch name",
	})

	if !strings.Contains(out.String(), "Hint: run `mitosis branch list`") {
		t.Fatalf("expected rendered error to include hint, got %q", out.String())
	}
}
