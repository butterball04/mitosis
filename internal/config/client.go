package config

import (
	"os"

	"github.com/butterball04/mitosis/internal/secret"
	"gopkg.in/yaml.v3"
)

// ClientConfig is the client-side configuration used by CLI commands
// that talk to a remote mitosis server.
type ClientConfig struct {
	API     ClientAPIConfig `yaml:"api"`
	Connect ConnectConfig   `yaml:"connect"`
}

// ClientAPIConfig holds the API endpoint and auth details for the client.
type ClientAPIConfig struct {
	URL        string           `yaml:"url"`
	Token      secret.SecretRef `yaml:"token"`
	CACertFile string           `yaml:"ca_cert_file"`
}

// ConnectConfig controls how the client reaches branch MySQL instances.
type ConnectConfig struct {
	Host   string       `yaml:"host"`
	Tunnel TunnelConfig `yaml:"tunnel"`
}

// TunnelConfig controls SSH tunnel behavior for reaching branch ports.
type TunnelConfig struct {
	Enabled      bool   `yaml:"enabled"`
	Transport    string `yaml:"transport"`
	SSHUser      string `yaml:"ssh_user"`
	SSHHost      string `yaml:"ssh_host"`
	IdentityFile string `yaml:"identity_file"`
	InstanceID   string `yaml:"instance_id"`
	AWSRegion    string `yaml:"aws_region"`
	AWSProfile   string `yaml:"aws_profile"`
	RemoteHost   string `yaml:"remote_host"`
	LocalHost    string `yaml:"local_host"`
}

// LoadClientConfig reads a YAML file into a ClientConfig and applies defaults.
func LoadClientConfig(path string) (*ClientConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var cfg ClientConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}

	applyClientDefaults(&cfg)

	return &cfg, nil
}

func applyClientDefaults(cfg *ClientConfig) {
	if cfg.Connect.Tunnel.Transport == "" {
		cfg.Connect.Tunnel.Transport = "ssh"
	}
	if cfg.Connect.Tunnel.LocalHost == "" {
		cfg.Connect.Tunnel.LocalHost = "127.0.0.1"
	}
	if cfg.Connect.Tunnel.RemoteHost == "" {
		cfg.Connect.Tunnel.RemoteHost = "127.0.0.1"
	}
}
