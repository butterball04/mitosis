package config_test

import (
	"os"
	"testing"

	"github.com/butterball04/mitosis/internal/config"
)

func TestResolveServerConfigPath_FlagBeatsEnv(t *testing.T) {
	t.Setenv("MITOSIS_DATA_DIR", "/env/path")
	path := config.ResolveServerConfigPath("/flag/path/server.yaml")
	if path != "/flag/path/server.yaml" {
		t.Errorf("got %q, want /flag/path/server.yaml", path)
	}
}

func TestResolveServerConfigPath_EnvBeatsDefault(t *testing.T) {
	t.Setenv("MITOSIS_DATA_DIR", "/env/data")
	path := config.ResolveServerConfigPath("")
	want := "/env/data/server.yaml"
	if path != want {
		t.Errorf("got %q, want %q", path, want)
	}
}

func TestResolveServerConfigPath_DefaultPath(t *testing.T) {
	os.Unsetenv("MITOSIS_DATA_DIR")
	path := config.ResolveServerConfigPath("")
	want := "/var/lib/mitosis/server.yaml"
	if path != want {
		t.Errorf("got %q, want %q", path, want)
	}
}

func TestResolveClientConfigPath_FlagBeatsEnv(t *testing.T) {
	t.Setenv("MITOSIS_CONFIG", "/env/config.yaml")
	path := config.ResolveClientConfigPath("/flag/config.yaml")
	if path != "/flag/config.yaml" {
		t.Errorf("got %q, want /flag/config.yaml", path)
	}
}

func TestResolveClientConfigPath_EnvBeatsDefault(t *testing.T) {
	t.Setenv("MITOSIS_CONFIG", "/env/config.yaml")
	path := config.ResolveClientConfigPath("")
	if path != "/env/config.yaml" {
		t.Errorf("got %q, want /env/config.yaml", path)
	}
}

func TestResolveClientConfigPath_DefaultPath(t *testing.T) {
	os.Unsetenv("MITOSIS_CONFIG")
	path := config.ResolveClientConfigPath("")
	// Default should be ~/.mitosis/config.yaml
	home, _ := os.UserHomeDir()
	want := home + "/.mitosis/config.yaml"
	if path != want {
		t.Errorf("got %q, want %q", path, want)
	}
}
