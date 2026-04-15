package config

import (
	"os"
	"path/filepath"
)

const (
	defaultServerDataDir = "/var/lib/mitosis"
	serverConfigFilename = "server.yaml"
	clientConfigFilename = "config.yaml"
)

// ResolveServerConfigPath returns the server config path.
// Priority: flag > MITOSIS_DATA_DIR env > default (/var/lib/mitosis/server.yaml).
func ResolveServerConfigPath(flagPath string) string {
	if flagPath != "" {
		return flagPath
	}
	if dir := os.Getenv("MITOSIS_DATA_DIR"); dir != "" {
		return filepath.Join(dir, serverConfigFilename)
	}
	return filepath.Join(defaultServerDataDir, serverConfigFilename)
}

// ResolveClientConfigPath returns the client config path.
// Priority: flag > MITOSIS_CONFIG env > default (~/.mitosis/config.yaml).
func ResolveClientConfigPath(flagPath string) string {
	if flagPath != "" {
		return flagPath
	}
	if p := os.Getenv("MITOSIS_CONFIG"); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".mitosis", clientConfigFilename)
}
