package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/butterball04/mitosis/internal/config"
)

func TestLoadServerConfig_ValidYAML(t *testing.T) {
	yamlContent := `
connector:
  type: "mysql"

source:
  host: "mydb.abc123.us-east-1.rds.amazonaws.com"
  port: 3306
  version: "8.0"
  dump_user: "mitosis_dump"
  dump_password:
    env: "MITOSIS_DUMP_PASSWORD"
  replication_user: "mitosis_repl"
  replication_password:
    env: "MITOSIS_REPL_PASSWORD"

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
  port_range_end: 4050
  idle_timeout_minutes: 60
  max_branches: 20
  default_zfs_quota: "10G"
  default_ttl: "72h"
  required_prefix: "dev-"

docker:
  image: "mysql:8.0"
  network: "mitosis-net"

api:
  listen: "0.0.0.0:8400"
  token:
    env: "MITOSIS_API_TOKEN"
  tls:
    mode: "self_signed"
    cert_file: "tls/server.crt"
    key_file: "tls/server.key"

sync:
  parallelism: 4
  snapshot_interval_minutes: 30
  snapshot_retention: 5
  long_query_guard_seconds: 300

proxy:
  enabled: true
  listen: "0.0.0.0:3306"
  routing_mode: "user"
  resume_timeout: "45s"
  max_connections: 250
`

	dir := t.TempDir()
	path := filepath.Join(dir, "server.yaml")
	if err := os.WriteFile(path, []byte(yamlContent), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.LoadServerConfig(path)
	if err != nil {
		t.Fatalf("LoadServerConfig() error: %v", err)
	}

	// Connector
	if cfg.Connector.Type != "mysql" {
		t.Errorf("Connector.Type = %q, want %q", cfg.Connector.Type, "mysql")
	}

	// Source
	if cfg.Source.Host != "mydb.abc123.us-east-1.rds.amazonaws.com" {
		t.Errorf("Source.Host = %q, want %q", cfg.Source.Host, "mydb.abc123.us-east-1.rds.amazonaws.com")
	}
	if cfg.Source.Port != 3306 {
		t.Errorf("Source.Port = %d, want 3306", cfg.Source.Port)
	}
	if cfg.Source.Version != "8.0" {
		t.Errorf("Source.Version = %q, want %q", cfg.Source.Version, "8.0")
	}
	if cfg.Source.DumpUser != "mitosis_dump" {
		t.Errorf("Source.DumpUser = %q, want %q", cfg.Source.DumpUser, "mitosis_dump")
	}
	if cfg.Source.DumpPassword.Env != "MITOSIS_DUMP_PASSWORD" {
		t.Errorf("Source.DumpPassword.Env = %q, want %q", cfg.Source.DumpPassword.Env, "MITOSIS_DUMP_PASSWORD")
	}
	if cfg.Source.ReplicationUser != "mitosis_repl" {
		t.Errorf("Source.ReplicationUser = %q, want %q", cfg.Source.ReplicationUser, "mitosis_repl")
	}
	if cfg.Source.ReplicationPassword.Env != "MITOSIS_REPL_PASSWORD" {
		t.Errorf("Source.ReplicationPassword.Env = %q, want %q", cfg.Source.ReplicationPassword.Env, "MITOSIS_REPL_PASSWORD")
	}

	// Host
	if cfg.Host.AdvertiseAddress != "10.0.1.50" {
		t.Errorf("Host.AdvertiseAddress = %q, want %q", cfg.Host.AdvertiseAddress, "10.0.1.50")
	}

	// Branches
	if cfg.Branches.MaxBranches != 20 {
		t.Errorf("Branches.MaxBranches = %d, want 20", cfg.Branches.MaxBranches)
	}
	if cfg.Branches.PortRangeEnd != 4050 {
		t.Errorf("Branches.PortRangeEnd = %d, want 4050", cfg.Branches.PortRangeEnd)
	}
	if cfg.Branches.DefaultTTL != "72h" {
		t.Errorf("Branches.DefaultTTL = %q, want %q", cfg.Branches.DefaultTTL, "72h")
	}
	if cfg.Branches.RequiredPrefix != "dev-" {
		t.Errorf("Branches.RequiredPrefix = %q, want %q", cfg.Branches.RequiredPrefix, "dev-")
	}

	// API
	if cfg.API.Listen != "0.0.0.0:8400" {
		t.Errorf("API.Listen = %q, want %q", cfg.API.Listen, "0.0.0.0:8400")
	}
	if cfg.API.Token.Env != "MITOSIS_API_TOKEN" {
		t.Errorf("API.Token.Env = %q, want %q", cfg.API.Token.Env, "MITOSIS_API_TOKEN")
	}
	if cfg.API.TLS.Mode != "self_signed" {
		t.Errorf("API.TLS.Mode = %q, want %q", cfg.API.TLS.Mode, "self_signed")
	}
	if cfg.API.TLS.CertFile != "tls/server.crt" {
		t.Errorf("API.TLS.CertFile = %q, want %q", cfg.API.TLS.CertFile, "tls/server.crt")
	}
	if cfg.API.TLS.KeyFile != "tls/server.key" {
		t.Errorf("API.TLS.KeyFile = %q, want %q", cfg.API.TLS.KeyFile, "tls/server.key")
	}

	// Sync
	if cfg.Sync.LongQueryGuardSeconds != 300 {
		t.Errorf("Sync.LongQueryGuardSeconds = %d, want 300", cfg.Sync.LongQueryGuardSeconds)
	}
	if cfg.Sync.Parallelism != 4 {
		t.Errorf("Sync.Parallelism = %d, want 4", cfg.Sync.Parallelism)
	}

	// Proxy
	if !cfg.Proxy.Enabled {
		t.Error("Proxy.Enabled = false, want true")
	}
	if cfg.Proxy.Listen != "0.0.0.0:3306" {
		t.Errorf("Proxy.Listen = %q, want %q", cfg.Proxy.Listen, "0.0.0.0:3306")
	}
	if cfg.Proxy.RoutingMode != "user" {
		t.Errorf("Proxy.RoutingMode = %q, want %q", cfg.Proxy.RoutingMode, "user")
	}
	if cfg.Proxy.ResumeTimeout != "45s" {
		t.Errorf("Proxy.ResumeTimeout = %q, want %q", cfg.Proxy.ResumeTimeout, "45s")
	}
	if cfg.Proxy.MaxConns != 250 {
		t.Errorf("Proxy.MaxConns = %d, want 250", cfg.Proxy.MaxConns)
	}
}

func TestLoadServerConfig_MissingConnectorType(t *testing.T) {
	yamlContent := `
source:
  host: "mydb.rds.amazonaws.com"
  dump_user: "mitosis_dump"
  dump_password:
    value: "test"
`

	dir := t.TempDir()
	path := filepath.Join(dir, "server.yaml")
	if err := os.WriteFile(path, []byte(yamlContent), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := config.LoadServerConfig(path)
	if err == nil {
		t.Fatal("LoadServerConfig() expected error for missing connector.type, got nil")
	}
	if !strings.Contains(err.Error(), "connector.type") {
		t.Errorf("error = %q, want it to mention connector.type", err.Error())
	}
}

func TestLoadServerConfig_AppliesDefaults(t *testing.T) {
	yamlContent := `
connector:
  type: "mysql"

source:
  host: "mydb.rds.amazonaws.com"
`

	dir := t.TempDir()
	path := filepath.Join(dir, "server.yaml")
	if err := os.WriteFile(path, []byte(yamlContent), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.LoadServerConfig(path)
	if err != nil {
		t.Fatalf("LoadServerConfig() error: %v", err)
	}

	if cfg.Source.Port != 3306 {
		t.Errorf("Source.Port = %d, want default 3306", cfg.Source.Port)
	}
	if cfg.Branches.MaxBranches != 20 {
		t.Errorf("Branches.MaxBranches = %d, want default 20", cfg.Branches.MaxBranches)
	}
	if cfg.Branches.PortRangeStart != 4001 {
		t.Errorf("Branches.PortRangeStart = %d, want default 4001", cfg.Branches.PortRangeStart)
	}
	if cfg.Branches.PortRangeEnd != 4050 {
		t.Errorf("Branches.PortRangeEnd = %d, want default 4050", cfg.Branches.PortRangeEnd)
	}
	if cfg.Branches.IdleTimeoutMinutes != 60 {
		t.Errorf("Branches.IdleTimeoutMinutes = %d, want default 60", cfg.Branches.IdleTimeoutMinutes)
	}
	if cfg.Branches.DefaultZFSQuota != "10G" {
		t.Errorf("Branches.DefaultZFSQuota = %q, want default %q", cfg.Branches.DefaultZFSQuota, "10G")
	}
	if cfg.Sync.Parallelism != 4 {
		t.Errorf("Sync.Parallelism = %d, want default 4", cfg.Sync.Parallelism)
	}
	if cfg.Sync.SnapshotIntervalMinutes != 30 {
		t.Errorf("Sync.SnapshotIntervalMinutes = %d, want default 30", cfg.Sync.SnapshotIntervalMinutes)
	}
	if cfg.Sync.SnapshotRetention != 5 {
		t.Errorf("Sync.SnapshotRetention = %d, want default 5", cfg.Sync.SnapshotRetention)
	}
	if cfg.Sync.LongQueryGuardSeconds != 300 {
		t.Errorf("Sync.LongQueryGuardSeconds = %d, want default 300", cfg.Sync.LongQueryGuardSeconds)
	}
	if cfg.API.Listen != "0.0.0.0:8400" {
		t.Errorf("API.Listen = %q, want default %q", cfg.API.Listen, "0.0.0.0:8400")
	}
	if cfg.API.TLS.Mode != "self_signed" {
		t.Errorf("API.TLS.Mode = %q, want default %q", cfg.API.TLS.Mode, "self_signed")
	}
	if cfg.Docker.Image != "mysql:8.0" {
		t.Errorf("Docker.Image = %q, want default %q", cfg.Docker.Image, "mysql:8.0")
	}
	if cfg.Docker.Network != "mitosis-net" {
		t.Errorf("Docker.Network = %q, want default %q", cfg.Docker.Network, "mitosis-net")
	}
	if cfg.Proxy.Listen != "0.0.0.0:3306" {
		t.Errorf("Proxy.Listen = %q, want default %q", cfg.Proxy.Listen, "0.0.0.0:3306")
	}
	if cfg.Proxy.RoutingMode != "user" {
		t.Errorf("Proxy.RoutingMode = %q, want default %q", cfg.Proxy.RoutingMode, "user")
	}
	if cfg.Proxy.ResumeTimeout != "30s" {
		t.Errorf("Proxy.ResumeTimeout = %q, want default %q", cfg.Proxy.ResumeTimeout, "30s")
	}
	if cfg.Proxy.MaxConns != 200 {
		t.Errorf("Proxy.MaxConns = %d, want default 200", cfg.Proxy.MaxConns)
	}
}

func TestLoadServerConfig_MissingFile(t *testing.T) {
	_, err := config.LoadServerConfig("/nonexistent/path/server.yaml")
	if err == nil {
		t.Fatal("LoadServerConfig() expected error for missing file, got nil")
	}
}

func TestLoadServerConfig_InvalidYAML(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.yaml")
	if err := os.WriteFile(path, []byte("connector:\n  type: [invalid\n"), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := config.LoadServerConfig(path)
	if err == nil {
		t.Fatal("LoadServerConfig() expected error for invalid YAML, got nil")
	}
}

func TestLoadServerConfig_InlineSecretValue(t *testing.T) {
	yamlContent := `
connector:
  type: "mysql"

source:
  host: "localhost"
  dump_user: "root"
  dump_password:
    value: "plaintext-password"
`

	dir := t.TempDir()
	path := filepath.Join(dir, "server.yaml")
	if err := os.WriteFile(path, []byte(yamlContent), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.LoadServerConfig(path)
	if err != nil {
		t.Fatalf("LoadServerConfig() error: %v", err)
	}

	if cfg.Source.DumpPassword.Value != "plaintext-password" {
		t.Errorf("Source.DumpPassword.Value = %q, want %q", cfg.Source.DumpPassword.Value, "plaintext-password")
	}
}
