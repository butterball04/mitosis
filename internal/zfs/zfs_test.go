package zfs_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/anuragdhingra/mitosis/internal/zfs"
)

// --- Mock command runner ---

type mockRunner struct {
	commands []string // records "name arg1 arg2 ..."
	outputs  map[string]string
	errors   map[string]error
}

func newMockRunner() *mockRunner {
	return &mockRunner{
		outputs: make(map[string]string),
		errors:  make(map[string]error),
	}
}

func (m *mockRunner) Run(name string, args ...string) ([]byte, error) {
	cmd := name + " " + strings.Join(args, " ")
	m.commands = append(m.commands, cmd)

	if err, ok := m.errors[cmd]; ok {
		return nil, err
	}
	if out, ok := m.outputs[cmd]; ok {
		return []byte(out), nil
	}
	// Check prefix matches for flexibility
	for prefix, out := range m.outputs {
		if strings.HasPrefix(cmd, prefix) {
			return []byte(out), nil
		}
	}
	return []byte{}, nil
}

func (m *mockRunner) lastCommand() string {
	if len(m.commands) == 0 {
		return ""
	}
	return m.commands[len(m.commands)-1]
}

func newTestManager(runner *mockRunner) zfs.Manager {
	return zfs.NewManagerWithRunner(
		"mitosis-pool",
		"mitosis-pool/base",
		"mitosis-pool/branches",
		"/mitosis/branches",
		runner,
	)
}

// --- Parsing tests ---

func TestParseSnapshotList(t *testing.T) {
	output := "mitosis-pool/base@snap-20260406-140000\t1712412000\t1024\nmitosis-pool/base@snap-20260406-143000\t1712413800\t2048\n"

	snapshots, err := zfs.ParseSnapshotList(output)
	if err != nil {
		t.Fatalf("ParseSnapshotList() error: %v", err)
	}
	if len(snapshots) != 2 {
		t.Fatalf("got %d snapshots, want 2", len(snapshots))
	}
	if snapshots[0].Name != "mitosis-pool/base@snap-20260406-140000" {
		t.Errorf("snapshots[0].Name = %q", snapshots[0].Name)
	}
	if snapshots[0].UsedBytes != 1024 {
		t.Errorf("snapshots[0].UsedBytes = %d, want 1024", snapshots[0].UsedBytes)
	}
	if snapshots[1].UsedBytes != 2048 {
		t.Errorf("snapshots[1].UsedBytes = %d, want 2048", snapshots[1].UsedBytes)
	}
}

func TestParseSnapshotListEmpty(t *testing.T) {
	snapshots, err := zfs.ParseSnapshotList("")
	if err != nil {
		t.Fatalf("ParseSnapshotList() error: %v", err)
	}
	if len(snapshots) != 0 {
		t.Errorf("got %d snapshots, want 0", len(snapshots))
	}
}

func TestParseDatasetList(t *testing.T) {
	output := "mitosis-pool/branches\nmitosis-pool/branches/feat-1\nmitosis-pool/branches/debug-42\n"

	datasets, err := zfs.ParseDatasetList(output, "mitosis-pool/branches")
	if err != nil {
		t.Fatalf("ParseDatasetList() error: %v", err)
	}
	if len(datasets) != 2 {
		t.Fatalf("got %d datasets, want 2", len(datasets))
	}
	if datasets[0] != "feat-1" {
		t.Errorf("datasets[0] = %q, want %q", datasets[0], "feat-1")
	}
	if datasets[1] != "debug-42" {
		t.Errorf("datasets[1] = %q, want %q", datasets[1], "debug-42")
	}
}

func TestParseDatasetListEmpty(t *testing.T) {
	datasets, err := zfs.ParseDatasetList("", "mitosis-pool/branches")
	if err != nil {
		t.Fatalf("ParseDatasetList() error: %v", err)
	}
	if len(datasets) != 0 {
		t.Errorf("got %d datasets, want 0", len(datasets))
	}
}

// --- Command construction tests ---

func TestCreateSnapshotRunsCorrectCommand(t *testing.T) {
	runner := newMockRunner()
	mgr := newTestManager(runner)

	name, err := mgr.CreateSnapshot("snap-20260406-140000")
	if err != nil {
		t.Fatalf("CreateSnapshot() error: %v", err)
	}

	want := "zfs snapshot mitosis-pool/base@snap-20260406-140000"
	if runner.lastCommand() != want {
		t.Errorf("command = %q, want %q", runner.lastCommand(), want)
	}
	if name != "mitosis-pool/base@snap-20260406-140000" {
		t.Errorf("name = %q, want full snapshot path", name)
	}
}

func TestCreateBranchRunsCloneWithMountpoint(t *testing.T) {
	runner := newMockRunner()
	mgr := newTestManager(runner)

	mountpoint, err := mgr.CreateBranch("mitosis-pool/base@snap-latest", "feat-1")
	if err != nil {
		t.Fatalf("CreateBranch() error: %v", err)
	}

	want := "zfs clone -o mountpoint=/mitosis/branches/feat-1 mitosis-pool/base@snap-latest mitosis-pool/branches/feat-1"
	if runner.lastCommand() != want {
		t.Errorf("command = %q, want %q", runner.lastCommand(), want)
	}
	if mountpoint != "/mitosis/branches/feat-1" {
		t.Errorf("mountpoint = %q, want /mitosis/branches/feat-1", mountpoint)
	}
}

func TestDestroyBranchRunsCorrectCommand(t *testing.T) {
	runner := newMockRunner()
	mgr := newTestManager(runner)

	err := mgr.DestroyBranch("feat-1")
	if err != nil {
		t.Fatalf("DestroyBranch() error: %v", err)
	}

	want := "zfs destroy mitosis-pool/branches/feat-1"
	if runner.lastCommand() != want {
		t.Errorf("command = %q, want %q", runner.lastCommand(), want)
	}
}

func TestSetQuotaRunsCorrectCommand(t *testing.T) {
	runner := newMockRunner()
	mgr := newTestManager(runner)

	err := mgr.SetQuota("feat-1", "10G")
	if err != nil {
		t.Fatalf("SetQuota() error: %v", err)
	}

	want := "zfs set quota=10G mitosis-pool/branches/feat-1"
	if runner.lastCommand() != want {
		t.Errorf("command = %q, want %q", runner.lastCommand(), want)
	}
}

func TestGetBranchDiskUsageParsesOutput(t *testing.T) {
	runner := newMockRunner()
	runner.outputs["zfs get -Hp -o value used mitosis-pool/branches/feat-1"] = "1048576\n"
	mgr := newTestManager(runner)

	usage, err := mgr.GetBranchDiskUsage("feat-1")
	if err != nil {
		t.Fatalf("GetBranchDiskUsage() error: %v", err)
	}
	if usage != 1048576 {
		t.Errorf("usage = %d, want 1048576", usage)
	}
}

func TestListSnapshotsReturnsLatest(t *testing.T) {
	runner := newMockRunner()
	runner.outputs["zfs list -t snapshot -Hp -o name,creation,used -s creation mitosis-pool/base"] =
		"mitosis-pool/base@snap-1\t1712412000\t1024\nmitosis-pool/base@snap-2\t1712413800\t2048\n"
	mgr := newTestManager(runner)

	latest, err := mgr.GetLatestSnapshot()
	if err != nil {
		t.Fatalf("GetLatestSnapshot() error: %v", err)
	}
	if latest != "mitosis-pool/base@snap-2" {
		t.Errorf("latest = %q, want snap-2", latest)
	}
}

func TestPruneSnapshotsKeepsN(t *testing.T) {
	runner := newMockRunner()
	runner.outputs["zfs list -t snapshot -Hp -o name,creation,used -s creation mitosis-pool/base"] =
		"mitosis-pool/base@snap-1\t1712410000\t1024\nmitosis-pool/base@snap-2\t1712412000\t1024\nmitosis-pool/base@snap-3\t1712414000\t1024\n"
	mgr := newTestManager(runner)

	err := mgr.PruneSnapshots(2)
	if err != nil {
		t.Fatalf("PruneSnapshots() error: %v", err)
	}

	// Should destroy snap-1 only (keep snap-2 and snap-3)
	found := false
	for _, cmd := range runner.commands {
		if cmd == "zfs destroy mitosis-pool/base@snap-1" {
			found = true
		}
		if cmd == "zfs destroy mitosis-pool/base@snap-2" || cmd == "zfs destroy mitosis-pool/base@snap-3" {
			t.Errorf("should not destroy %q", cmd)
		}
	}
	if !found {
		t.Error("expected to destroy snap-1")
	}
}

func TestCreateSnapshotReturnsErrorOnFailure(t *testing.T) {
	runner := newMockRunner()
	runner.errors["zfs snapshot mitosis-pool/base@bad-snap"] = fmt.Errorf("dataset not found")
	mgr := newTestManager(runner)

	_, err := mgr.CreateSnapshot("bad-snap")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}
