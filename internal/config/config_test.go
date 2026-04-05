package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/anuragdhingra/mitosis/internal/config"
)

func TestLoadServerConfig(t *testing.T) {
	yaml := `
source:
  host: "mydb.abc123.us-east-1.rds.amazonaws.com"
  port: 3306
  user: "mitosis"
  password: "secret"
  version: "8.0"

host:
  zfs_pool: "mitosis-pool"
  zfs_dataset: "mitosis-pool/base"
  branch_dataset_prefix: "mitosis-pool/branches"
  data_dir: "/mitosis/base"
  branch_dir: "/mitosis/branches"
  dump_dir: "/mitosis/dump"
  advertise_address: "10.0.1.50"

branches:
  port_range_start: 4001
  port_range_end: 4010
  idle_timeout_minutes: 60
  max_branches: 10
  default_zfs_quota: "10G"

docker:
  image: "mitosis/mysql:8.0"
  network: "mitosis-net"

api:
  listen: "0.0.0.0:8400"
  token: "my-secret-token"

sync:
  parallelism: 4
  snapshot_interval_minutes: 30
  snapshot_retention: 5
`

	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if cfg.Source.Host != "mydb.abc123.us-east-1.rds.amazonaws.com" {
		t.Errorf("Source.Host = %q, want %q", cfg.Source.Host, "mydb.abc123.us-east-1.rds.amazonaws.com")
	}
	if cfg.Source.Port != 3306 {
		t.Errorf("Source.Port = %d, want 3306", cfg.Source.Port)
	}
	if cfg.Source.User != "mitosis" {
		t.Errorf("Source.User = %q, want %q", cfg.Source.User, "mitosis")
	}
	if cfg.Host.AdvertiseAddress != "10.0.1.50" {
		t.Errorf("Host.AdvertiseAddress = %q, want %q", cfg.Host.AdvertiseAddress, "10.0.1.50")
	}
	if cfg.Branches.MaxBranches != 10 {
		t.Errorf("Branches.MaxBranches = %d, want 10", cfg.Branches.MaxBranches)
	}
	if cfg.Branches.DefaultZFSQuota != "10G" {
		t.Errorf("Branches.DefaultZFSQuota = %q, want %q", cfg.Branches.DefaultZFSQuota, "10G")
	}
	if cfg.API.Token != "my-secret-token" {
		t.Errorf("API.Token = %q, want %q", cfg.API.Token, "my-secret-token")
	}
	if cfg.Sync.SnapshotIntervalMinutes != 30 {
		t.Errorf("Sync.SnapshotIntervalMinutes = %d, want 30", cfg.Sync.SnapshotIntervalMinutes)
	}
}

func TestLoadClientConfig(t *testing.T) {
	yaml := `
api:
  url: "http://10.0.1.50:8400"
  token: "team-token"
`

	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if cfg.API.URL != "http://10.0.1.50:8400" {
		t.Errorf("API.URL = %q, want %q", cfg.API.URL, "http://10.0.1.50:8400")
	}
	if cfg.API.Token != "team-token" {
		t.Errorf("API.Token = %q, want %q", cfg.API.Token, "team-token")
	}
	// Server-side fields should be zero values
	if cfg.Source.Host != "" {
		t.Errorf("Source.Host = %q, want empty for client config", cfg.Source.Host)
	}
}

func TestLoadReturnsErrorForMissingFile(t *testing.T) {
	_, err := config.Load("/nonexistent/path/config.yaml")
	if err == nil {
		t.Fatal("Load() expected error for missing file, got nil")
	}
}

func TestLoadReturnsErrorForInvalidYAML(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("source:\n  host: [invalid\n"), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := config.Load(path)
	if err == nil {
		t.Fatal("Load() expected error for invalid YAML, got nil")
	}
}

func TestLoadAppliesDefaults(t *testing.T) {
	yaml := `
source:
  host: "mydb.rds.amazonaws.com"
  user: "mitosis"
  password: "secret"
`

	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if cfg.Source.Port != 3306 {
		t.Errorf("Source.Port = %d, want default 3306", cfg.Source.Port)
	}
	if cfg.Branches.MaxBranches != 10 {
		t.Errorf("Branches.MaxBranches = %d, want default 10", cfg.Branches.MaxBranches)
	}
	if cfg.Branches.PortRangeStart != 4001 {
		t.Errorf("Branches.PortRangeStart = %d, want default 4001", cfg.Branches.PortRangeStart)
	}
	if cfg.Branches.PortRangeEnd != 4010 {
		t.Errorf("Branches.PortRangeEnd = %d, want default 4010", cfg.Branches.PortRangeEnd)
	}
	if cfg.Branches.IdleTimeoutMinutes != 60 {
		t.Errorf("Branches.IdleTimeoutMinutes = %d, want default 60", cfg.Branches.IdleTimeoutMinutes)
	}
	if cfg.Branches.DefaultZFSQuota != "10G" {
		t.Errorf("Branches.DefaultZFSQuota = %q, want default %q", cfg.Branches.DefaultZFSQuota, "10G")
	}
	if cfg.Sync.SnapshotIntervalMinutes != 30 {
		t.Errorf("Sync.SnapshotIntervalMinutes = %d, want default 30", cfg.Sync.SnapshotIntervalMinutes)
	}
	if cfg.Sync.SnapshotRetention != 5 {
		t.Errorf("Sync.SnapshotRetention = %d, want default 5", cfg.Sync.SnapshotRetention)
	}
	if cfg.Sync.Parallelism != 4 {
		t.Errorf("Sync.Parallelism = %d, want default 4", cfg.Sync.Parallelism)
	}
	if cfg.API.Listen != "0.0.0.0:8400" {
		t.Errorf("API.Listen = %q, want default %q", cfg.API.Listen, "0.0.0.0:8400")
	}
	if cfg.Docker.Image != "mitosis/mysql:8.0" {
		t.Errorf("Docker.Image = %q, want default %q", cfg.Docker.Image, "mitosis/mysql:8.0")
	}
	if cfg.Docker.Network != "mitosis-net" {
		t.Errorf("Docker.Network = %q, want default %q", cfg.Docker.Network, "mitosis-net")
	}
}
