package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostInitAndServiceInstallDoNotRequireSourceAdminCredentials(t *testing.T) {
	dataDir := t.TempDir()
	stdout, _, err := executeCommand(t, "admin", "host", "init", "--data-dir", dataDir, "--json")
	if err != nil {
		t.Fatalf("host init failed: %v\n%s", err, stdout)
	}
	var initResult map[string]any
	if err := json.Unmarshal([]byte(stdout), &initResult); err != nil {
		t.Fatal(err)
	}
	for _, step := range initResult["next_steps"].([]any) {
		if strings.Contains(step.(string), "Edit ") || strings.Contains(step.(string), "mitosis daemon") {
			t.Fatalf("host init returned stale next step %q", step)
		}
	}
	for _, path := range []string{filepath.Join(dataDir, "server.yaml"), filepath.Join(dataDir, "tls", "ca.pem")} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("host init did not create %s: %v", path, err)
		}
	}

	unitPath := filepath.Join(dataDir, "mitosis.service")
	stdout, _, err = executeCommand(t,
		"admin", "host", "install-service",
		"--data-dir", dataDir,
		"--unit-path", unitPath,
		"--json",
	)
	if err != nil {
		t.Fatalf("service install failed: %v\n%s", err, stdout)
	}
	unit, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"EnvironmentFile=-" + filepath.Join(dataDir, "mitosis.env"),
		"mitosis admin daemon --config " + filepath.Join(dataDir, "server.yaml"),
	} {
		if !strings.Contains(string(unit), want) {
			t.Errorf("unit missing %q:\n%s", want, unit)
		}
	}
}
