package config

import (
	"os"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Source   SourceConfig `yaml:"source"`
	Host     HostConfig   `yaml:"host"`
	Branches BranchConfig `yaml:"branches"`
	Docker   DockerConfig `yaml:"docker"`
	API      APIConfig    `yaml:"api"`
	Sync     SyncConfig   `yaml:"sync"`
}

type SourceConfig struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	User     string `yaml:"user"`
	Password string `yaml:"password"`
	Database string `yaml:"database"`
	Version  string `yaml:"version"`
}

type HostConfig struct {
	ZFSPool             string `yaml:"zfs_pool"`
	ZFSDataset          string `yaml:"zfs_dataset"`
	BranchDatasetPrefix string `yaml:"branch_dataset_prefix"`
	DataDir             string `yaml:"data_dir"`
	BranchDir           string `yaml:"branch_dir"`
	DumpDir             string `yaml:"dump_dir"`
	AdvertiseAddress    string `yaml:"advertise_address"`
}

type BranchConfig struct {
	PortRangeStart     int    `yaml:"port_range_start"`
	PortRangeEnd       int    `yaml:"port_range_end"`
	IdleTimeoutMinutes int    `yaml:"idle_timeout_minutes"`
	MaxBranches        int    `yaml:"max_branches"`
	DefaultZFSQuota    string `yaml:"default_zfs_quota"`
	DefaultTTL         string `yaml:"default_ttl"`
	RequiredPrefix     string `yaml:"required_prefix"`
}

type DockerConfig struct {
	Image   string `yaml:"image"`
	Network string `yaml:"network"`
}

type APIConfig struct {
	Listen string `yaml:"listen"`
	URL    string `yaml:"url"`
	Token  string `yaml:"token"`
}

type SyncConfig struct {
	Parallelism             int `yaml:"parallelism"`
	SnapshotIntervalMinutes int `yaml:"snapshot_interval_minutes"`
	SnapshotRetention       int `yaml:"snapshot_retention"`
	LongQueryGuardSeconds   int `yaml:"long_query_guard_seconds"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}

	applyDefaults(&cfg)

	return &cfg, nil
}

func applyDefaults(cfg *Config) {
	if cfg.Source.Port == 0 {
		cfg.Source.Port = 3306
	}
	if cfg.Branches.MaxBranches == 0 {
		cfg.Branches.MaxBranches = 10
	}
	if cfg.Branches.PortRangeStart == 0 {
		cfg.Branches.PortRangeStart = 4001
	}
	if cfg.Branches.PortRangeEnd == 0 {
		cfg.Branches.PortRangeEnd = 4010
	}
	if cfg.Branches.IdleTimeoutMinutes == 0 {
		cfg.Branches.IdleTimeoutMinutes = 60
	}
	if cfg.Branches.DefaultZFSQuota == "" {
		cfg.Branches.DefaultZFSQuota = "10G"
	}
	if cfg.Sync.SnapshotIntervalMinutes == 0 {
		cfg.Sync.SnapshotIntervalMinutes = 30
	}
	if cfg.Sync.SnapshotRetention == 0 {
		cfg.Sync.SnapshotRetention = 5
	}
	if cfg.Sync.Parallelism == 0 {
		cfg.Sync.Parallelism = 4
	}
	if cfg.API.Listen == "" {
		cfg.API.Listen = "0.0.0.0:8400"
	}
	if cfg.Docker.Image == "" {
		cfg.Docker.Image = "mitosis/mysql:8.0"
	}
	if cfg.Docker.Network == "" {
		cfg.Docker.Network = "mitosis-net"
	}
}
