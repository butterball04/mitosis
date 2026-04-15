package config

import (
	"fmt"
	"os"

	"github.com/butterball04/mitosis/internal/secret"
	"gopkg.in/yaml.v3"
)

// v0RawConfig captures the v0-era keys that need migration.
type v0RawConfig struct {
	Source struct {
		User     string `yaml:"user"`
		Password string `yaml:"password"`
	} `yaml:"source"`
	API struct {
		Token string `yaml:"token"`
	} `yaml:"api"`
}

// LoadServerConfigCompat loads a server config file with backward compatibility
// for v0 keys. Returns the config, any deprecation warnings, and an error.
func LoadServerConfigCompat(path string) (*ServerConfig, []string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}

	// First pass: detect v0 keys
	var raw v0RawConfig
	yaml.Unmarshal(data, &raw) // ignore errors, just best-effort

	var warnings []string

	// Check if v0 source.user/password are present (they don't exist in v1 schema)
	hasV0Source := raw.Source.User != "" || raw.Source.Password != ""

	// Check if api.token is a plain string (v0) vs a struct (v1)
	hasV0Token := raw.API.Token != ""

	// Second pass: unmarshal into ServerConfig
	// SecretRef's custom UnmarshalYAML handles plain string -> Value conversion
	var cfg ServerConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, nil, err
	}

	// Apply v0 migrations
	if hasV0Source {
		if raw.Source.User != "" && cfg.Source.DumpUser == "" {
			cfg.Source.DumpUser = raw.Source.User
			warnings = append(warnings, fmt.Sprintf("deprecated: source.user is now source.dump_user"))
		}
		if raw.Source.Password != "" && cfg.Source.DumpPassword.IsEmpty() {
			cfg.Source.DumpPassword = secret.SecretRef{Value: raw.Source.Password}
			warnings = append(warnings, fmt.Sprintf("deprecated: source.password is now source.dump_password with secret ref"))
		}
	}

	if hasV0Token {
		warnings = append(warnings, fmt.Sprintf("deprecated: api.token as string is now api.token with secret ref"))
	}

	applyServerDefaults(&cfg)

	if err := validateServerConfig(&cfg); err != nil {
		return nil, nil, err
	}

	return &cfg, warnings, nil
}
