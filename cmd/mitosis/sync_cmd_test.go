package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/butterball04/mitosis/internal/client"
)

type fakeSyncClient struct {
	initCalled     bool
	initForce      bool
	initBackground bool
	initErr        error
	statuses       []*client.SyncStatusResponse
	statusIndex    int
	statusErr      error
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
