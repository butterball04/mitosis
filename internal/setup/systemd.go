package setup

import (
	"fmt"
	"path/filepath"
)

// GenerateSystemdUnit returns the content of a systemd unit file for the
// mitosis daemon. The unit uses the given dataDir to locate the config file
// and environment file.
func GenerateSystemdUnit(dataDir string) string {
	envFile := filepath.Join(dataDir, "mitosis.env")
	configFile := filepath.Join(dataDir, "server.yaml")

	return fmt.Sprintf(`[Unit]
Description=Mitosis Database Branching Daemon
After=network.target docker.service
Wants=docker.service

[Service]
Type=simple
EnvironmentFile=-%s
ExecStart=/usr/local/bin/mitosis admin daemon --config %s
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
`, envFile, configFile)
}
