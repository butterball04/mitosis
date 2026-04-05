package main

import (
	"fmt"
	"os"

	"github.com/anuragdhingra/mitosis/internal/config"
	"github.com/anuragdhingra/mitosis/internal/mysql"
	mitosync "github.com/anuragdhingra/mitosis/internal/sync"
	"github.com/anuragdhingra/mitosis/internal/zfs"
	"github.com/spf13/cobra"
)

func syncCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Sync data from RDS to branch host",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSync()
		},
	}
	return cmd
}

func runSync() error {
	path := cfgPath
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			path = "/root/.mitosis/config.yaml"
		} else {
			path = home + "/.mitosis/config.yaml"
		}
	}

	cfg, err := config.Load(path)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	zfsMgr := zfs.NewManager(
		cfg.Host.ZFSPool,
		cfg.Host.ZFSDataset,
		cfg.Host.BranchDatasetPrefix,
		cfg.Host.BranchDir,
	)

	mysqlEngine, err := mysql.NewDockerEngine(cfg.Docker.Image, cfg.Docker.Network)
	if err != nil {
		return fmt.Errorf("docker engine: %w", err)
	}

	syncer := &mitosync.Syncer{
		Source:  cfg.Source,
		ZFS:     zfsMgr,
		MySQL:   mysqlEngine,
		DumpDir: cfg.Host.DumpDir,
		Workers: cfg.Sync.Parallelism,
	}

	return syncer.InitialSync()
}
