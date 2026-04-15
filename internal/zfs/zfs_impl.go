package zfs

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// CommandRunner abstracts command execution for testability.
type CommandRunner interface {
	Run(name string, args ...string) ([]byte, error)
}

// execRunner runs real commands via os/exec.
type execRunner struct{}

func (e *execRunner) Run(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).CombinedOutput()
}

type zfsManager struct {
	pool         string
	baseDataset  string
	branchPrefix string
	branchDir    string
	runner       CommandRunner
}

// NewManager creates a ZFS manager. Uses real exec by default.
func NewManager(pool, baseDataset, branchPrefix, branchDir string) Manager {
	return &zfsManager{
		pool:         pool,
		baseDataset:  baseDataset,
		branchPrefix: branchPrefix,
		branchDir:    branchDir,
		runner:       &execRunner{},
	}
}

// NewManagerWithRunner creates a ZFS manager with a custom command runner (for testing).
func NewManagerWithRunner(pool, baseDataset, branchPrefix, branchDir string, runner CommandRunner) Manager {
	return &zfsManager{
		pool:         pool,
		baseDataset:  baseDataset,
		branchPrefix: branchPrefix,
		branchDir:    branchDir,
		runner:       runner,
	}
}

func (m *zfsManager) CreateSnapshot(name string) (string, error) {
	fullName := fmt.Sprintf("%s@%s", m.baseDataset, name)
	_, err := m.runner.Run("zfs", "snapshot", fullName)
	if err != nil {
		return "", fmt.Errorf("zfs snapshot %s: %w", fullName, err)
	}
	return fullName, nil
}

func (m *zfsManager) ListSnapshots() ([]Snapshot, error) {
	out, err := m.runner.Run("zfs", "list", "-t", "snapshot", "-Hp",
		"-o", "name,creation,used", "-s", "creation", m.baseDataset)
	if err != nil {
		return nil, fmt.Errorf("zfs list snapshots: %w", err)
	}
	return ParseSnapshotList(string(out))
}

func (m *zfsManager) CreateBranch(snapshotName string, branchName string) (string, error) {
	dataset := fmt.Sprintf("%s/%s", m.branchPrefix, branchName)
	mountpoint := fmt.Sprintf("%s/%s", m.branchDir, branchName)

	_, err := m.runner.Run("zfs", "clone",
		"-o", fmt.Sprintf("mountpoint=%s", mountpoint),
		snapshotName, dataset)
	if err != nil {
		return "", fmt.Errorf("zfs clone: %w", err)
	}
	return mountpoint, nil
}

func (m *zfsManager) DestroyBranch(branchName string) error {
	dataset := fmt.Sprintf("%s/%s", m.branchPrefix, branchName)
	_, err := m.runner.Run("zfs", "destroy", dataset)
	if err != nil {
		return fmt.Errorf("zfs destroy %s: %w", dataset, err)
	}
	return nil
}

func (m *zfsManager) GetLatestSnapshot() (string, error) {
	snapshots, err := m.ListSnapshots()
	if err != nil {
		return "", err
	}
	if len(snapshots) == 0 {
		return "", fmt.Errorf("no snapshots available")
	}
	return snapshots[len(snapshots)-1].Name, nil
}

func (m *zfsManager) GetBranchDiskUsage(branchName string) (uint64, error) {
	dataset := fmt.Sprintf("%s/%s", m.branchPrefix, branchName)
	out, err := m.runner.Run("zfs", "get", "-Hp", "-o", "value", "used", dataset)
	if err != nil {
		return 0, fmt.Errorf("zfs get used %s: %w", dataset, err)
	}
	return strconv.ParseUint(strings.TrimSpace(string(out)), 10, 64)
}

func (m *zfsManager) PruneSnapshots(keep int) error {
	snapshots, err := m.ListSnapshots()
	if err != nil {
		return err
	}
	if len(snapshots) <= keep {
		return nil
	}
	toRemove := snapshots[:len(snapshots)-keep]
	for _, s := range toRemove {
		if _, err := m.runner.Run("zfs", "destroy", s.Name); err != nil {
			return fmt.Errorf("zfs destroy snapshot %s: %w", s.Name, err)
		}
	}
	return nil
}

func (m *zfsManager) SetQuota(branchName string, quota string) error {
	dataset := fmt.Sprintf("%s/%s", m.branchPrefix, branchName)
	_, err := m.runner.Run("zfs", "set", fmt.Sprintf("quota=%s", quota), dataset)
	if err != nil {
		return fmt.Errorf("zfs set quota on %s: %w", dataset, err)
	}
	return nil
}

func (m *zfsManager) ListBranchDatasets() ([]string, error) {
	out, err := m.runner.Run("zfs", "list", "-t", "filesystem", "-Hp",
		"-o", "name", "-r", m.branchPrefix)
	if err != nil {
		return nil, fmt.Errorf("zfs list branch datasets: %w", err)
	}
	return ParseDatasetList(string(out), m.branchPrefix)
}

func (m *zfsManager) GetDatasetCreationTime(branchName string) (time.Time, error) {
	dataset := fmt.Sprintf("%s/%s", m.branchPrefix, branchName)
	out, err := m.runner.Run("zfs", "get", "-Hp", "-o", "value", "creation", dataset)
	if err != nil {
		return time.Time{}, fmt.Errorf("zfs get creation %s: %w", dataset, err)
	}
	epoch, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse creation time for %s: %w", dataset, err)
	}
	return time.Unix(epoch, 0), nil
}

// --- Parsing functions (exported for testing) ---

func ParseSnapshotList(output string) ([]Snapshot, error) {
	output = strings.TrimSpace(output)
	if output == "" {
		return nil, nil
	}
	var snapshots []Snapshot
	for _, line := range strings.Split(output, "\n") {
		parts := strings.Split(line, "\t")
		if len(parts) < 3 {
			continue
		}
		usedBytes, err := strconv.ParseUint(parts[2], 10, 64)
		if err != nil {
			usedBytes = 0
		}
		created, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			created = 0
		}
		snapshots = append(snapshots, Snapshot{
			Name:      parts[0],
			Created:   time.Unix(created, 0),
			UsedBytes: usedBytes,
		})
	}
	return snapshots, nil
}

func ParseDatasetList(output string, prefix string) ([]string, error) {
	output = strings.TrimSpace(output)
	if output == "" {
		return nil, nil
	}
	var datasets []string
	for _, line := range strings.Split(output, "\n") {
		name := strings.TrimSpace(line)
		if name == prefix {
			continue // skip the parent dataset itself
		}
		if strings.HasPrefix(name, prefix+"/") {
			branchName := strings.TrimPrefix(name, prefix+"/")
			datasets = append(datasets, branchName)
		}
	}
	return datasets, nil
}
