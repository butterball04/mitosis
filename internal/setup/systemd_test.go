package setup

import (
	"strings"
	"testing"
)

func TestGenerateSystemdUnit_ContainsDirectives(t *testing.T) {
	unit := GenerateSystemdUnit("/var/lib/mitosis")

	required := []string{
		"[Unit]",
		"[Service]",
		"[Install]",
		"Description=Mitosis Database Branching Daemon",
		"After=network.target docker.service",
		"Wants=docker.service",
		"Type=simple",
		"Restart=on-failure",
		"RestartSec=5",
		"WantedBy=multi-user.target",
	}

	for _, directive := range required {
		if !strings.Contains(unit, directive) {
			t.Errorf("systemd unit missing directive: %s", directive)
		}
	}
}

func TestGenerateSystemdUnit_DataDirEmbedded(t *testing.T) {
	dataDir := "/opt/custom/mitosis"
	unit := GenerateSystemdUnit(dataDir)

	if !strings.Contains(unit, "EnvironmentFile=-/opt/custom/mitosis/mitosis.env") {
		t.Error("systemd unit missing correct EnvironmentFile path")
	}
	if !strings.Contains(unit, "ExecStart=/usr/local/bin/mitosis admin daemon --config /opt/custom/mitosis/server.yaml") {
		t.Error("systemd unit missing correct ExecStart path")
	}
}

func TestGenerateSystemdUnit_DefaultDataDir(t *testing.T) {
	unit := GenerateSystemdUnit("/var/lib/mitosis")

	if !strings.Contains(unit, "EnvironmentFile=-/var/lib/mitosis/mitosis.env") {
		t.Error("systemd unit missing default EnvironmentFile path")
	}
	if !strings.Contains(unit, "--config /var/lib/mitosis/server.yaml") {
		t.Error("systemd unit missing default config path")
	}
}
