package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/anuragdhingra/mitosis/internal/api"
	"github.com/anuragdhingra/mitosis/internal/branch"
	"github.com/anuragdhingra/mitosis/internal/config"
	"github.com/anuragdhingra/mitosis/internal/mysql"
	"github.com/anuragdhingra/mitosis/internal/zfs"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/spf13/cobra"
)

func daemonCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "daemon",
		Short: "Start the mitosis daemon (API server + monitors)",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDaemon()
		},
	}
}

func runDaemon() error {
	log.Logger = zerolog.New(zerolog.ConsoleWriter{Out: os.Stdout, TimeFormat: time.RFC3339}).
		With().Timestamp().Logger()

	// Load config
	path := cfgPath
	if path == "" {
		path = "/root/.mitosis/config.yaml"
	}
	cfg, err := config.Load(path)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	log.Info().Str("config", path).Msg("config loaded")

	// Initialize ZFS manager
	zfsMgr := zfs.NewManager(
		cfg.Host.ZFSPool,
		cfg.Host.ZFSDataset,
		cfg.Host.BranchDatasetPrefix,
		cfg.Host.BranchDir,
	)

	// Initialize MySQL engine
	mysqlEngine, err := mysql.NewDockerEngine(cfg.Docker.Image, cfg.Docker.Network)
	if err != nil {
		return fmt.Errorf("docker engine: %w", err)
	}
	log.Info().Msg("docker engine initialized")

	// Initialize branch manager
	branchMgr := branch.NewManager(zfsMgr, mysqlEngine, branch.ManagerConfig{
		PortRangeStart:     cfg.Branches.PortRangeStart,
		PortRangeEnd:       cfg.Branches.PortRangeEnd,
		MaxBranches:        cfg.Branches.MaxBranches,
		DefaultZFSQuota:    cfg.Branches.DefaultZFSQuota,
		AdvertiseAddress:   cfg.Host.AdvertiseAddress,
		StateFile:          "/mitosis/state.json",
		IdleTimeoutMinutes: cfg.Branches.IdleTimeoutMinutes,
	})

	// Load state and reconcile
	log.Info().Msg("loading state")
	if err := branchMgr.LoadState(); err != nil {
		log.Warn().Err(err).Msg("failed to load state, starting fresh")
	}

	log.Info().Msg("reconciling branch state")
	if err := branchMgr.Reconcile(); err != nil {
		log.Warn().Err(err).Msg("reconciliation had errors")
	}

	// Start REST API
	router := api.NewRouter(branchMgr, cfg.API.Token)
	server := &http.Server{
		Addr:    cfg.API.Listen,
		Handler: router,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Start idle monitor
	go branchMgr.MonitorIdle(ctx)
	log.Info().Int("timeout_min", cfg.Branches.IdleTimeoutMinutes).Msg("idle monitor started")

	// Start snapshot scheduler
	go func() {
		ticker := time.NewTicker(time.Duration(cfg.Sync.SnapshotIntervalMinutes) * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				log.Info().Msg("scheduled snapshot triggered")
				// TODO: call syncer.TakeSnapshot() once sync module is wired
			case <-ctx.Done():
				return
			}
		}
	}()
	log.Info().Int("interval_min", cfg.Sync.SnapshotIntervalMinutes).Msg("snapshot scheduler started")

	// Graceful shutdown
	go func() {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		sig := <-sigCh
		log.Info().Str("signal", sig.String()).Msg("shutting down")

		// Persist state, don't suspend branches (containers keep running)
		if err := branchMgr.PersistState(); err != nil {
			log.Error().Err(err).Msg("failed to persist state on shutdown")
		}
		cancel()

		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		server.Shutdown(shutdownCtx)
	}()

	log.Info().Str("listen", cfg.API.Listen).Msg("REST API listening")
	if err := server.ListenAndServe(); err != http.ErrServerClosed {
		return fmt.Errorf("server error: %w", err)
	}

	log.Info().Msg("daemon stopped")
	return nil
}
