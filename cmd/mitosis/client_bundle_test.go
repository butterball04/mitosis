package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/butterball04/mitosis/internal/config"
)

func TestClientBundleRoundTripInstallsConfigCAAndSecretReference(t *testing.T) {
	tmp := t.TempDir()
	caPath := filepath.Join(tmp, "source-ca.pem")
	if err := os.WriteFile(caPath, []byte("-----BEGIN CERTIFICATE-----\ntest-ca\n-----END CERTIFICATE-----\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bundlePath := filepath.Join(tmp, "developer.bundle.yaml")

	stdout, _, err := executeCommand(t,
		"admin", "client", "bundle",
		"--api-url", "https://127.0.0.1:18400",
		"--token-aws-ssm", "/mitosis/prod/client-token",
		"--ca-cert", caPath,
		"--transport", "ssm",
		"--instance-id", "i-0123456789abcdef0",
		"--aws-region", "us-east-1",
		"--output", bundlePath,
		"--json",
	)
	if err != nil {
		t.Fatalf("bundle failed: %v\n%s", err, stdout)
	}

	clientConfigPath := filepath.Join(tmp, "client", "config.yaml")
	stdout, _, err = executeCommand(t,
		"--config", clientConfigPath,
		"configure", "--bundle", bundlePath, "--json",
	)
	if err != nil {
		t.Fatalf("configure failed: %v\n%s", err, stdout)
	}

	clientCfg, err := config.LoadClientConfig(clientConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if clientCfg.API.URL != "https://127.0.0.1:18400" || clientCfg.API.Token.AWSSSM != "/mitosis/prod/client-token" {
		t.Fatalf("unexpected API config: %#v", clientCfg.API)
	}
	if clientCfg.Connect.Tunnel.Transport != "ssm" || clientCfg.Connect.Tunnel.InstanceID != "i-0123456789abcdef0" {
		t.Fatalf("unexpected tunnel config: %#v", clientCfg.Connect.Tunnel)
	}
	installedCA, err := os.ReadFile(clientCfg.API.CACertFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(installedCA), "test-ca") {
		t.Fatalf("installed CA = %q", installedCA)
	}
}
