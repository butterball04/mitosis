package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/butterball04/mitosis/internal/config"
	"gopkg.in/yaml.v3"
)

func TestWriteServerConfigTemplate_CreatesValidYAML(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.yaml")

	err := config.WriteServerConfigTemplate(path)
	if err != nil {
		t.Fatalf("WriteServerConfigTemplate() error: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error: %v", err)
	}

	// Must be valid YAML
	var raw map[string]interface{}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		t.Fatalf("template is not valid YAML: %v", err)
	}
}

func TestWriteServerConfigTemplate_ParsesBackToServerConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.yaml")

	err := config.WriteServerConfigTemplate(path)
	if err != nil {
		t.Fatalf("WriteServerConfigTemplate() error: %v", err)
	}

	cfg, err := config.LoadServerConfig(path)
	if err != nil {
		t.Fatalf("LoadServerConfig() could not parse template: %v", err)
	}

	if cfg.Connector.Type != "mysql" {
		t.Errorf("Connector.Type = %q, want %q", cfg.Connector.Type, "mysql")
	}
	if cfg.Source.DumpUser != "mitosis_dump" {
		t.Errorf("Source.DumpUser = %q, want %q", cfg.Source.DumpUser, "mitosis_dump")
	}
	if cfg.Source.ReplicationUser != "mitosis_repl" {
		t.Errorf("Source.ReplicationUser = %q, want %q", cfg.Source.ReplicationUser, "mitosis_repl")
	}
	if cfg.API.Token.Env != "MITOSIS_API_TOKEN" {
		t.Errorf("API.Token.Env = %q, want %q", cfg.API.Token.Env, "MITOSIS_API_TOKEN")
	}
	if cfg.Source.DumpPassword.Env != "MITOSIS_DUMP_PASSWORD" {
		t.Errorf("Source.DumpPassword.Env = %q, want %q", cfg.Source.DumpPassword.Env, "MITOSIS_DUMP_PASSWORD")
	}
	if cfg.Source.ReplicationPassword.Env != "MITOSIS_REPL_PASSWORD" {
		t.Errorf("Source.ReplicationPassword.Env = %q, want %q", cfg.Source.ReplicationPassword.Env, "MITOSIS_REPL_PASSWORD")
	}
}

func TestWriteServerConfigTemplate_ContainsEnvVarReferences(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.yaml")

	err := config.WriteServerConfigTemplate(path)
	if err != nil {
		t.Fatalf("WriteServerConfigTemplate() error: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error: %v", err)
	}
	content := string(data)

	envVars := []string{
		"MITOSIS_DUMP_PASSWORD",
		"MITOSIS_REPL_PASSWORD",
		"MITOSIS_API_TOKEN",
	}
	for _, env := range envVars {
		if !strings.Contains(content, env) {
			t.Errorf("template should reference %s", env)
		}
	}
}

func TestWriteServerConfigTemplate_CreatesParentDir(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "deep", "server.yaml")

	err := config.WriteServerConfigTemplate(path)
	if err != nil {
		t.Fatalf("WriteServerConfigTemplate() error: %v", err)
	}

	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Fatal("expected file to exist")
	}
}

func TestWriteServerConfigTemplate_FilePermissions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.yaml")

	err := config.WriteServerConfigTemplate(path)
	if err != nil {
		t.Fatalf("WriteServerConfigTemplate() error: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error: %v", err)
	}
	perm := info.Mode().Perm()
	if perm != 0600 {
		t.Errorf("file permissions = %o, want 0600", perm)
	}
}

func TestWriteClientConfigTemplate_CreatesValidYAML(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")

	err := config.WriteClientConfigTemplate(path, "https://mitosis.example.com:8400", "")
	if err != nil {
		t.Fatalf("WriteClientConfigTemplate() error: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error: %v", err)
	}

	var raw map[string]interface{}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		t.Fatalf("template is not valid YAML: %v", err)
	}
}

func TestWriteClientConfigTemplate_ParsesBackToClientConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")

	err := config.WriteClientConfigTemplate(path, "https://mitosis.example.com:8400", "/path/to/ca.pem")
	if err != nil {
		t.Fatalf("WriteClientConfigTemplate() error: %v", err)
	}

	cfg, err := config.LoadClientConfig(path)
	if err != nil {
		t.Fatalf("LoadClientConfig() could not parse template: %v", err)
	}

	if cfg.API.URL != "https://mitosis.example.com:8400" {
		t.Errorf("API.URL = %q, want %q", cfg.API.URL, "https://mitosis.example.com:8400")
	}
	if cfg.API.CACertFile != "/path/to/ca.pem" {
		t.Errorf("API.CACertFile = %q, want %q", cfg.API.CACertFile, "/path/to/ca.pem")
	}
	if cfg.API.Token.Env != "MITOSIS_API_TOKEN" {
		t.Errorf("API.Token.Env = %q, want %q", cfg.API.Token.Env, "MITOSIS_API_TOKEN")
	}
}

func TestWriteClientConfigTemplate_DefaultAPIURL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")

	err := config.WriteClientConfigTemplate(path, "", "")
	if err != nil {
		t.Fatalf("WriteClientConfigTemplate() error: %v", err)
	}

	cfg, err := config.LoadClientConfig(path)
	if err != nil {
		t.Fatalf("LoadClientConfig() could not parse template: %v", err)
	}

	if cfg.API.URL != "https://localhost:8400" {
		t.Errorf("API.URL = %q, want %q", cfg.API.URL, "https://localhost:8400")
	}
}

func TestWriteClientConfigTemplate_NoCACert(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")

	err := config.WriteClientConfigTemplate(path, "https://my-server:8400", "")
	if err != nil {
		t.Fatalf("WriteClientConfigTemplate() error: %v", err)
	}

	cfg, err := config.LoadClientConfig(path)
	if err != nil {
		t.Fatalf("LoadClientConfig() could not parse template: %v", err)
	}

	if cfg.API.CACertFile != "" {
		t.Errorf("API.CACertFile = %q, want empty when no ca-cert provided", cfg.API.CACertFile)
	}
}

func TestWriteClientConfigTemplate_CreatesParentDir(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "deep", "config.yaml")

	err := config.WriteClientConfigTemplate(path, "", "")
	if err != nil {
		t.Fatalf("WriteClientConfigTemplate() error: %v", err)
	}

	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Fatal("expected file to exist")
	}
}

func TestWriteClientConfigTemplate_FilePermissions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")

	err := config.WriteClientConfigTemplate(path, "", "")
	if err != nil {
		t.Fatalf("WriteClientConfigTemplate() error: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error: %v", err)
	}
	perm := info.Mode().Perm()
	if perm != 0600 {
		t.Errorf("file permissions = %o, want 0600", perm)
	}
}
