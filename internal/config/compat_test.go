package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/butterball04/mitosis/internal/config"
)

func TestLoadServerConfig_V0CompatSourceUser(t *testing.T) {
	yaml := `
connector:
  type: "mysql"
source:
  host: "mydb.rds.amazonaws.com"
  user: "mitosis"
  password: "secret123"
`
	dir := t.TempDir()
	path := filepath.Join(dir, "server.yaml")
	os.WriteFile(path, []byte(yaml), 0644)

	cfg, warnings, err := config.LoadServerConfigCompat(path)
	if err != nil {
		t.Fatalf("LoadServerConfigCompat() error: %v", err)
	}

	// source.user should map to dump_user
	if cfg.Source.DumpUser != "mitosis" {
		t.Errorf("DumpUser = %q, want %q", cfg.Source.DumpUser, "mitosis")
	}
	// source.password should map to dump_password as inline value
	if cfg.Source.DumpPassword.Value != "secret123" {
		t.Errorf("DumpPassword.Value = %q, want %q", cfg.Source.DumpPassword.Value, "secret123")
	}
	// Should have deprecation warnings
	if len(warnings) == 0 {
		t.Error("expected deprecation warnings, got none")
	}
}

func TestLoadServerConfig_V0CompatAPIToken(t *testing.T) {
	yaml := `
connector:
  type: "mysql"
source:
  host: "mydb.rds.amazonaws.com"
api:
  token: "my-bearer-token"
`
	dir := t.TempDir()
	path := filepath.Join(dir, "server.yaml")
	os.WriteFile(path, []byte(yaml), 0644)

	cfg, warnings, err := config.LoadServerConfigCompat(path)
	if err != nil {
		t.Fatalf("LoadServerConfigCompat() error: %v", err)
	}

	// api.token as string should be converted to SecretRef inline value
	if cfg.API.Token.Value != "my-bearer-token" {
		t.Errorf("API.Token.Value = %q, want %q", cfg.API.Token.Value, "my-bearer-token")
	}
	if len(warnings) == 0 {
		t.Error("expected deprecation warnings, got none")
	}
}

func TestLoadServerConfig_V1FormatNoWarnings(t *testing.T) {
	yaml := `
connector:
  type: "mysql"
source:
  host: "mydb.rds.amazonaws.com"
  dump_user: "mitosis_dump"
  dump_password:
    env: "MITOSIS_DUMP_PASSWORD"
api:
  token:
    env: "MITOSIS_API_TOKEN"
`
	dir := t.TempDir()
	path := filepath.Join(dir, "server.yaml")
	os.WriteFile(path, []byte(yaml), 0644)

	_, warnings, err := config.LoadServerConfigCompat(path)
	if err != nil {
		t.Fatalf("LoadServerConfigCompat() error: %v", err)
	}
	if len(warnings) != 0 {
		t.Errorf("expected no warnings for v1 format, got %v", warnings)
	}
}
