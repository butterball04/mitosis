package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/butterball04/mitosis/internal/config"
)

func TestLoadClientConfig_ValidYAML(t *testing.T) {
	yamlContent := `
api:
  url: "https://mitosis.example.internal:8400"
  token:
    env: "MITOSIS_API_TOKEN"
  ca_cert_file: "~/.mitosis/ca.pem"

connect:
  host: "127.0.0.1"
  tunnel:
    enabled: true
    ssh_user: "ubuntu"
    ssh_host: "bastion.example.internal"
    local_host: "127.0.0.1"
`

	dir := t.TempDir()
	path := filepath.Join(dir, "client.yaml")
	if err := os.WriteFile(path, []byte(yamlContent), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.LoadClientConfig(path)
	if err != nil {
		t.Fatalf("LoadClientConfig() error: %v", err)
	}

	// API
	if cfg.API.URL != "https://mitosis.example.internal:8400" {
		t.Errorf("API.URL = %q, want %q", cfg.API.URL, "https://mitosis.example.internal:8400")
	}
	if cfg.API.Token.Env != "MITOSIS_API_TOKEN" {
		t.Errorf("API.Token.Env = %q, want %q", cfg.API.Token.Env, "MITOSIS_API_TOKEN")
	}
	if cfg.API.CACertFile != "~/.mitosis/ca.pem" {
		t.Errorf("API.CACertFile = %q, want %q", cfg.API.CACertFile, "~/.mitosis/ca.pem")
	}

	// Connect
	if cfg.Connect.Host != "127.0.0.1" {
		t.Errorf("Connect.Host = %q, want %q", cfg.Connect.Host, "127.0.0.1")
	}
	if !cfg.Connect.Tunnel.Enabled {
		t.Error("Connect.Tunnel.Enabled = false, want true")
	}
	if cfg.Connect.Tunnel.SSHUser != "ubuntu" {
		t.Errorf("Connect.Tunnel.SSHUser = %q, want %q", cfg.Connect.Tunnel.SSHUser, "ubuntu")
	}
	if cfg.Connect.Tunnel.SSHHost != "bastion.example.internal" {
		t.Errorf("Connect.Tunnel.SSHHost = %q, want %q", cfg.Connect.Tunnel.SSHHost, "bastion.example.internal")
	}
	if cfg.Connect.Tunnel.LocalHost != "127.0.0.1" {
		t.Errorf("Connect.Tunnel.LocalHost = %q, want %q", cfg.Connect.Tunnel.LocalHost, "127.0.0.1")
	}
}

func TestLoadClientConfig_TunnelDefaults(t *testing.T) {
	yamlContent := `
api:
  url: "https://mitosis.example.internal:8400"
  token:
    value: "my-token"
`

	dir := t.TempDir()
	path := filepath.Join(dir, "client.yaml")
	if err := os.WriteFile(path, []byte(yamlContent), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.LoadClientConfig(path)
	if err != nil {
		t.Fatalf("LoadClientConfig() error: %v", err)
	}

	// Tunnel defaults
	if cfg.Connect.Tunnel.Enabled {
		t.Error("Connect.Tunnel.Enabled = true, want default false")
	}
	if cfg.Connect.Tunnel.LocalHost != "127.0.0.1" {
		t.Errorf("Connect.Tunnel.LocalHost = %q, want default %q", cfg.Connect.Tunnel.LocalHost, "127.0.0.1")
	}
}

func TestLoadClientConfig_MissingFile(t *testing.T) {
	_, err := config.LoadClientConfig("/nonexistent/path/client.yaml")
	if err == nil {
		t.Fatal("LoadClientConfig() expected error for missing file, got nil")
	}
}

func TestLoadClientConfig_InvalidYAML(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "client.yaml")
	if err := os.WriteFile(path, []byte("api:\n  url: [invalid\n"), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := config.LoadClientConfig(path)
	if err == nil {
		t.Fatal("LoadClientConfig() expected error for invalid YAML, got nil")
	}
}

func TestLoadClientConfig_InlineToken(t *testing.T) {
	yamlContent := `
api:
  url: "http://localhost:8400"
  token:
    value: "dev-token"
`

	dir := t.TempDir()
	path := filepath.Join(dir, "client.yaml")
	if err := os.WriteFile(path, []byte(yamlContent), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.LoadClientConfig(path)
	if err != nil {
		t.Fatalf("LoadClientConfig() error: %v", err)
	}

	if cfg.API.Token.Value != "dev-token" {
		t.Errorf("API.Token.Value = %q, want %q", cfg.API.Token.Value, "dev-token")
	}
}
