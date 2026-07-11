package main

import (
	"fmt"
	"testing"

	"github.com/butterball04/mitosis/internal/client"
	"github.com/butterball04/mitosis/internal/config"
)

func TestResolveTunnelConfig_NilClientConfig(t *testing.T) {
	_, err := resolveTunnelConfig(nil)
	if err == nil {
		t.Fatal("resolveTunnelConfig(nil) expected error, got nil")
	}
}

func TestResolveTunnelConfig_MissingSSHUser(t *testing.T) {
	cfg := &config.ClientConfig{
		Connect: config.ConnectConfig{
			Tunnel: config.TunnelConfig{
				SSHHost:   "bastion.example.internal",
				LocalHost: "127.0.0.1",
			},
		},
	}
	_, err := resolveTunnelConfig(cfg)
	if err == nil {
		t.Fatal("resolveTunnelConfig() expected error for missing ssh_user, got nil")
	}
}

func TestResolveTunnelConfig_MissingSSHHost(t *testing.T) {
	cfg := &config.ClientConfig{
		Connect: config.ConnectConfig{
			Tunnel: config.TunnelConfig{
				SSHUser:   "ubuntu",
				LocalHost: "127.0.0.1",
			},
		},
	}
	_, err := resolveTunnelConfig(cfg)
	if err == nil {
		t.Fatal("resolveTunnelConfig() expected error for missing ssh_host, got nil")
	}
}

func TestResolveTunnelConfig_Valid(t *testing.T) {
	cfg := &config.ClientConfig{
		Connect: config.ConnectConfig{
			Tunnel: config.TunnelConfig{
				Enabled:   true,
				SSHUser:   "ubuntu",
				SSHHost:   "bastion.example.internal",
				LocalHost: "127.0.0.1",
			},
		},
	}
	tc, err := resolveTunnelConfig(cfg)
	if err != nil {
		t.Fatalf("resolveTunnelConfig() error: %v", err)
	}
	if tc.SSHUser != "ubuntu" {
		t.Errorf("SSHUser = %q, want %q", tc.SSHUser, "ubuntu")
	}
	if tc.SSHHost != "bastion.example.internal" {
		t.Errorf("SSHHost = %q, want %q", tc.SSHHost, "bastion.example.internal")
	}
	if tc.LocalHost != "127.0.0.1" {
		t.Errorf("LocalHost = %q, want %q", tc.LocalHost, "127.0.0.1")
	}
}

func TestResolveTunnelConfig_ValidSSM(t *testing.T) {
	cfg := &config.ClientConfig{
		Connect: config.ConnectConfig{
			Tunnel: config.TunnelConfig{
				Enabled:    true,
				Transport:  "ssm",
				InstanceID: "i-0123456789abcdef0",
				AWSRegion:  "us-east-1",
				LocalHost:  "127.0.0.1",
			},
		},
	}

	got, err := resolveTunnelConfig(cfg)
	if err != nil {
		t.Fatalf("resolveTunnelConfig() error: %v", err)
	}
	if got.InstanceID != "i-0123456789abcdef0" {
		t.Fatalf("InstanceID = %q", got.InstanceID)
	}
}

func TestConnectHostOverride(t *testing.T) {
	// Simulate what branchConnectCmd does when connect.host is set
	info := &client.ConnectInfo{
		Name:             "feat-1",
		Host:             "10.0.1.50",
		Port:             4001,
		Username:         "root",
		Password:         "s3cret",
		ConnectionString: "mysql://root:s3cret@10.0.1.50:4001",
	}

	// When connect.host is set, it should override the host
	clientCfg := &config.ClientConfig{
		Connect: config.ConnectConfig{
			Host: "127.0.0.1",
		},
	}

	if clientCfg != nil && clientCfg.Connect.Host != "" {
		info.Host = clientCfg.Connect.Host
		info.ConnectionString = fmt.Sprintf("mysql://%s:%s@%s:%.0f",
			info.Username, info.Password, info.Host, info.Port)
	}

	if info.Host != "127.0.0.1" {
		t.Errorf("Host = %q, want %q", info.Host, "127.0.0.1")
	}
	if info.ConnectionString != "mysql://root:s3cret@127.0.0.1:4001" {
		t.Errorf("ConnectionString = %q, want %q", info.ConnectionString, "mysql://root:s3cret@127.0.0.1:4001")
	}
}

func TestConnectHostOverride_NoConfig(t *testing.T) {
	// When no client config, host should stay as-is
	info := &client.ConnectInfo{
		Name:             "feat-1",
		Host:             "10.0.1.50",
		Port:             4001,
		Username:         "root",
		Password:         "s3cret",
		ConnectionString: "mysql://root:s3cret@10.0.1.50:4001",
	}

	var clientCfg *config.ClientConfig // nil

	if clientCfg != nil && clientCfg.Connect.Host != "" {
		info.Host = clientCfg.Connect.Host
		info.ConnectionString = fmt.Sprintf("mysql://%s:%s@%s:%.0f",
			info.Username, info.Password, info.Host, info.Port)
	}

	if info.Host != "10.0.1.50" {
		t.Errorf("Host = %q, want %q (should be unchanged)", info.Host, "10.0.1.50")
	}
	if info.ConnectionString != "mysql://root:s3cret@10.0.1.50:4001" {
		t.Errorf("ConnectionString = %q, want original", info.ConnectionString)
	}
}

func TestConnectHostOverride_EmptyHost(t *testing.T) {
	// When connect.host is empty, host should stay as-is
	info := &client.ConnectInfo{
		Name:             "feat-1",
		Host:             "10.0.1.50",
		Port:             4001,
		Username:         "root",
		Password:         "s3cret",
		ConnectionString: "mysql://root:s3cret@10.0.1.50:4001",
	}

	clientCfg := &config.ClientConfig{
		Connect: config.ConnectConfig{
			Host: "", // empty
		},
	}

	if clientCfg != nil && clientCfg.Connect.Host != "" {
		info.Host = clientCfg.Connect.Host
		info.ConnectionString = fmt.Sprintf("mysql://%s:%s@%s:%.0f",
			info.Username, info.Password, info.Host, info.Port)
	}

	if info.Host != "10.0.1.50" {
		t.Errorf("Host = %q, want %q (should be unchanged)", info.Host, "10.0.1.50")
	}
}

func TestMaskPassword(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"s3cret-pass", "s3cr*******"},
		{"abcd", "****"},
		{"ab", "**"},
		{"", ""},
		{"12345", "1234*"},
	}
	for _, tt := range tests {
		got := maskPassword(tt.input)
		if got != tt.want {
			t.Errorf("maskPassword(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}
