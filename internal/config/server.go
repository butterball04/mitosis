package config

import (
	"fmt"
	"os"

	"github.com/butterball04/mitosis/internal/secret"
	"gopkg.in/yaml.v3"
)

// ServerConfig is the server-side configuration for the mitosis daemon.
type ServerConfig struct {
	Connector    ConnectorConfig    `yaml:"connector"`
	Source       ServerSourceConfig `yaml:"source"`
	Host         HostConfig         `yaml:"host"`
	Branches     BranchConfig       `yaml:"branches"`
	Docker       DockerConfig       `yaml:"docker"`
	API          ServerAPIConfig    `yaml:"api"`
	Sync         SyncConfig         `yaml:"sync"`
	Metrics      MetricsConfig      `yaml:"metrics"`
	Proxy        ProxyConfig        `yaml:"proxy"`
	TeamDefaults TeamDefaultsConfig `yaml:"team_defaults,omitempty"`
}

type TeamDefaultsConfig struct {
	ConnectMode string `yaml:"connect_mode,omitempty"`
	ConnectHost string `yaml:"connect_host,omitempty"`
	SSHUser     string `yaml:"ssh_user,omitempty"`
	SSHHost     string `yaml:"ssh_host,omitempty"`
}

// MetricsConfig controls the Prometheus metrics endpoint.
type MetricsConfig struct {
	Enabled bool   `yaml:"enabled"`
	Listen  string `yaml:"listen"`
}

// ConnectorConfig identifies which database connector to use.
type ConnectorConfig struct {
	Type string `yaml:"type"`
}

// ServerSourceConfig holds the upstream database connection details.
// Passwords use SecretRef so they can be resolved from environment variables.
type ServerSourceConfig struct {
	Host                string           `yaml:"host"`
	Port                int              `yaml:"port"`
	Version             string           `yaml:"version"`
	DumpUser            string           `yaml:"dump_user"`
	DumpPassword        secret.SecretRef `yaml:"dump_password"`
	ReplicationUser     string           `yaml:"replication_user"`
	ReplicationPassword secret.SecretRef `yaml:"replication_password"`
	TLS                 SourceTLSConfig  `yaml:"tls"`
}

// SourceTLSConfig requires identity verification for production source reads.
type SourceTLSConfig struct {
	Mode   string `yaml:"mode"`
	CAFile string `yaml:"ca_file"`
}

// ServerAPIConfig holds the API listener configuration for the server.
type ServerAPIConfig struct {
	Listen string           `yaml:"listen"`
	Token  secret.SecretRef `yaml:"token"`
	TLS    TLSConfig        `yaml:"tls"`
}

// TLSConfig controls TLS behavior for the API listener.
type TLSConfig struct {
	Mode     string `yaml:"mode"` // "self_signed", "provided", "disabled"
	CertFile string `yaml:"cert_file"`
	KeyFile  string `yaml:"key_file"`
}

// ProxyConfig controls the optional TCP proxy listener.
type ProxyConfig struct {
	Enabled       bool   `yaml:"enabled"`
	Listen        string `yaml:"listen"`
	RoutingMode   string `yaml:"routing_mode"`
	ResumeTimeout string `yaml:"resume_timeout"`
	MaxConns      int    `yaml:"max_connections"`
}

// LoadServerConfig reads a YAML file into a ServerConfig, applies defaults,
// and validates required fields.
func LoadServerConfig(path string) (*ServerConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var cfg ServerConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}

	applyServerDefaults(&cfg)

	if err := validateServerConfig(&cfg); err != nil {
		return nil, err
	}

	return &cfg, nil
}

func applyServerDefaults(cfg *ServerConfig) {
	if cfg.Source.Port == 0 {
		cfg.Source.Port = 3306
	}
	if cfg.Branches.MaxBranches == 0 {
		cfg.Branches.MaxBranches = 20
	}
	if cfg.Branches.PortRangeStart == 0 {
		cfg.Branches.PortRangeStart = 4001
	}
	if cfg.Branches.PortRangeEnd == 0 {
		cfg.Branches.PortRangeEnd = 4050
	}
	if cfg.Branches.IdleTimeoutMinutes == 0 {
		cfg.Branches.IdleTimeoutMinutes = 60
	}
	if cfg.Branches.DefaultZFSQuota == "" {
		cfg.Branches.DefaultZFSQuota = "10G"
	}
	if cfg.Sync.Parallelism == 0 {
		cfg.Sync.Parallelism = 4
	}
	if cfg.Sync.SnapshotIntervalMinutes == 0 {
		cfg.Sync.SnapshotIntervalMinutes = 30
	}
	if cfg.Sync.SnapshotRetention == 0 {
		cfg.Sync.SnapshotRetention = 5
	}
	if cfg.Sync.LongQueryGuardSeconds == 0 {
		cfg.Sync.LongQueryGuardSeconds = 300
	}
	if cfg.API.Listen == "" {
		cfg.API.Listen = "0.0.0.0:8400"
	}
	if cfg.API.TLS.Mode == "" {
		cfg.API.TLS.Mode = "self_signed"
	}
	if cfg.Docker.Image == "" {
		cfg.Docker.Image = "mysql:8.0"
	}
	if cfg.Docker.Network == "" {
		cfg.Docker.Network = "mitosis-net"
	}
	if cfg.Metrics.Listen == "" {
		cfg.Metrics.Listen = "127.0.0.1:9100"
	}
	if cfg.Proxy.Listen == "" {
		cfg.Proxy.Listen = "0.0.0.0:3306"
	}
	if cfg.Proxy.RoutingMode == "" {
		cfg.Proxy.RoutingMode = "user"
	}
	if cfg.Proxy.ResumeTimeout == "" {
		cfg.Proxy.ResumeTimeout = "30s"
	}
	if cfg.Proxy.MaxConns == 0 {
		cfg.Proxy.MaxConns = 200
	}
}

func validateServerConfig(cfg *ServerConfig) error {
	if cfg.Connector.Type == "" {
		return fmt.Errorf("connector.type is required")
	}
	return nil
}
