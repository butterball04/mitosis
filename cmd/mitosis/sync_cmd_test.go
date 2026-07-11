package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/butterball04/mitosis/internal/client"
	"github.com/butterball04/mitosis/internal/config"
	"github.com/butterball04/mitosis/internal/secret"
)

func TestSyncPlanEstimatesCapacityWithoutStartingSync(t *testing.T) {
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "mysql-args")
	mysql := filepath.Join(binDir, "mysql")
	zfs := filepath.Join(binDir, "zfs")
	script := `#!/bin/sh
printf '%s\n' "$@" > "$MITOSIS_TEST_ARGS_FILE"
test "$MYSQL_PWD" = "dump-secret" || exit 31
printf '3\t56\t1073741824\n'
`
	if err := os.WriteFile(mysql, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zfs, []byte("#!/bin/sh\nprintf '5368709120\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("MITOSIS_TEST_ARGS_FILE", argsFile)
	t.Setenv("MITOSIS_DUMP_PASSWORD", "dump-secret")

	configPath := filepath.Join(t.TempDir(), "server.yaml")
	if err := config.WriteServerConfigTemplate(configPath); err != nil {
		t.Fatal(err)
	}
	serverCfg, err := config.LoadServerConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	serverCfg.Source.Host = "prod-replica.internal"
	serverCfg.Source.DumpPassword = secret.SecretRef{Env: "MITOSIS_DUMP_PASSWORD"}
	caPath := filepath.Join(t.TempDir(), "rds-ca.pem")
	if err := os.WriteFile(caPath, []byte("test-ca"), 0o600); err != nil {
		t.Fatal(err)
	}
	serverCfg.Source.TLS = config.SourceTLSConfig{Mode: "VERIFY_IDENTITY", CAFile: caPath}
	if err := config.WriteServerConfig(configPath, serverCfg); err != nil {
		t.Fatal(err)
	}

	stdout, _, err := executeCommand(t, "--config", configPath, "admin", "sync", "plan", "--json")
	if err != nil {
		t.Fatalf("sync plan failed: %v\n%s", err, stdout)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}
	if got["schemas"] != float64(3) || got["tables"] != float64(56) || got["estimated_source_bytes"] != float64(1073741824) {
		t.Fatalf("unexpected plan: %#v", got)
	}
	if got["recommended_free_bytes"] != float64(3221225472) || got["sync_started"] != false {
		t.Fatalf("unexpected safety fields: %#v", got)
	}
	if got["available_bytes"] != float64(5368709120) || got["capacity_ready"] != true || got["source_read_concurrency"] != float64(4) {
		t.Fatalf("unexpected capacity/load fields: %#v", got)
	}
	if got["estimated_duration_seconds"].(float64) < 20 || got["estimated_duration_seconds"].(float64) > 22 {
		t.Fatalf("unexpected duration estimate: %#v", got)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(args), "dump-secret") || !strings.Contains(string(args), "information_schema.TABLES") ||
		!strings.Contains(string(args), "--ssl-mode=VERIFY_IDENTITY") || !strings.Contains(string(args), "--ssl-ca="+caPath) {
		t.Fatalf("unsafe sync-plan mysql args: %s", args)
	}
}

type fakeSyncClient struct {
	initCalled     bool
	initForce      bool
	initBackground bool
	initErr        error
	statuses       []*client.SyncStatusResponse
	statusIndex    int
	statusErr      error
}

func TestSyncInitRequiresExplicitConfirmationBeforeCallingAPI(t *testing.T) {
	originalNewSyncClient := newSyncClient
	t.Cleanup(func() { newSyncClient = originalNewSyncClient })
	fake := &fakeSyncClient{}
	newSyncClient = func() (syncAPI, error) { return fake, nil }

	_, _, err := executeCommand(t, "admin", "sync", "init", "--background")
	if err == nil || !strings.Contains(err.Error(), "--confirm") {
		t.Fatalf("error = %v, want explicit confirmation guidance", err)
	}
	if fake.initCalled {
		t.Fatal("sync API was called without explicit confirmation")
	}
}

func (f *fakeSyncClient) SyncInit(force bool, background bool) error {
	f.initCalled = true
	f.initForce = force
	f.initBackground = background
	return f.initErr
}

func (f *fakeSyncClient) SyncStatus() (*client.SyncStatusResponse, error) {
	if f.statusErr != nil {
		return nil, f.statusErr
	}
	if len(f.statuses) == 0 {
		return &client.SyncStatusResponse{}, nil
	}
	if f.statusIndex >= len(f.statuses) {
		return f.statuses[len(f.statuses)-1], nil
	}
	status := f.statuses[f.statusIndex]
	f.statusIndex++
	return status, nil
}

func (f *fakeSyncClient) SyncSnapshot() error { return nil }
func (f *fakeSyncClient) SyncRepair() error   { return nil }
func (f *fakeSyncClient) ListSnapshots() ([]client.SnapshotInfo, error) {
	return nil, nil
}

func TestRunSyncInitBackgroundReturnsHint(t *testing.T) {
	fake := &fakeSyncClient{}
	var out bytes.Buffer

	err := runSyncInit(&out, fake, true, true)
	if err != nil {
		t.Fatalf("runSyncInit() error: %v", err)
	}
	if !fake.initCalled {
		t.Fatal("expected SyncInit to be called")
	}
	if !fake.initForce {
		t.Error("expected force=true")
	}
	if !fake.initBackground {
		t.Error("expected background=true")
	}
	if !strings.Contains(out.String(), "Sync started in background.") {
		t.Errorf("output = %q, want background confirmation", out.String())
	}
	if !strings.Contains(out.String(), "mitosis admin sync status") {
		t.Errorf("output = %q, want sync status hint", out.String())
	}
}

func TestRenderSyncStatusIncludesProgressFields(t *testing.T) {
	now := time.Date(2026, 4, 11, 12, 5, 0, 0, time.UTC)
	status := &client.SyncStatusResponse{
		Phase:                     "loading",
		StartedAt:                 time.Date(2026, 4, 11, 12, 0, 0, 0, time.UTC).Format(time.RFC3339),
		TablesTotal:               42,
		TablesCompleted:           21,
		BytesTotal:                2048,
		BytesTransferred:          1024,
		ThroughputBytesPerSec:     128,
		EstimatedRemainingSeconds: 8,
		LastSnapshotName:          "snap-20260411-120500",
	}

	rendered := renderSyncStatus(status, now)

	for _, want := range []string{
		"Phase:      loading",
		"Phases:     [x] dump  [>] load  [ ] replication  [ ] snapshot",
		"Elapsed:    5m0s",
		"Tables:     21/42",
		"Bytes:      1.0 KB / 2.0 KB",
		"Throughput: 128 B/s",
		"ETA:        ~8s",
		"Snapshot:   snap-20260411-120500",
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("rendered status missing %q:\n%s", want, rendered)
		}
	}
}

func TestRunSyncInitForegroundPrintsSummary(t *testing.T) {
	originalNow := syncNow
	originalSleep := syncSleep
	t.Cleanup(func() {
		syncNow = originalNow
		syncSleep = originalSleep
	})

	syncNow = func() time.Time {
		return time.Date(2026, 4, 11, 12, 5, 0, 0, time.UTC)
	}
	syncSleep = func(time.Duration) {}

	fake := &fakeSyncClient{
		statuses: []*client.SyncStatusResponse{
			{
				Phase:            "ready",
				StartedAt:        time.Date(2026, 4, 11, 12, 0, 0, 0, time.UTC).Format(time.RFC3339),
				CompletedAt:      time.Date(2026, 4, 11, 12, 5, 0, 0, time.UTC).Format(time.RFC3339),
				LastSnapshotName: "snap-20260411-120500",
			},
		},
	}

	var out bytes.Buffer
	err := runSyncInit(&out, fake, false, false)
	if err != nil {
		t.Fatalf("runSyncInit() error: %v", err)
	}
	if !fake.initBackground {
		t.Error("foreground path should request async sync and poll status")
	}
	if !strings.Contains(out.String(), "Sync Complete") {
		t.Errorf("output = %q, want completion summary", out.String())
	}
	if !strings.Contains(out.String(), "Duration: 5m0s") {
		t.Errorf("output = %q, want duration", out.String())
	}
	if !strings.Contains(out.String(), "Next: mitosis create <name>") {
		t.Errorf("output = %q, want next-step hint", out.String())
	}
}

func TestRunSyncInitForegroundReturnsRecoveryHintOnError(t *testing.T) {
	originalNow := syncNow
	originalSleep := syncSleep
	t.Cleanup(func() {
		syncNow = originalNow
		syncSleep = originalSleep
	})

	syncNow = time.Now
	syncSleep = func(time.Duration) {}

	fake := &fakeSyncClient{
		statuses: []*client.SyncStatusResponse{
			{
				Phase:       "error",
				ErrorClass:  "replication",
				ErrorDetail: "replica stopped",
			},
		},
	}

	var out bytes.Buffer
	err := runSyncInit(&out, fake, false, false)
	if err == nil {
		t.Fatal("expected runSyncInit() to return an error")
	}
	var cliErr *cliError
	if !errors.As(err, &cliErr) {
		t.Fatalf("error type = %T, want *cliError", err)
	}
	if !strings.Contains(cliErr.Hint, "mitosis admin sync repair") {
		t.Errorf("Hint = %q, want repair guidance", cliErr.Hint)
	}
}
