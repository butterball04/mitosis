package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/butterball04/mitosis/internal/api"
	"github.com/butterball04/mitosis/internal/auth"
	"github.com/butterball04/mitosis/internal/branch"
	"github.com/butterball04/mitosis/internal/config"
	mysqlconn "github.com/butterball04/mitosis/internal/connectors/mysql"
	"github.com/butterball04/mitosis/internal/diff"
	"github.com/butterball04/mitosis/internal/metrics"
	"github.com/butterball04/mitosis/internal/mysql"
	"github.com/butterball04/mitosis/internal/proxy"
	mitls "github.com/butterball04/mitosis/internal/tls"
	"github.com/butterball04/mitosis/internal/verify"
	"github.com/butterball04/mitosis/internal/zfs"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/spf13/cobra"
)

var reconcileCleanup bool

func daemonCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "daemon",
		Short: "Start the mitosis daemon (API server + monitors)",
		Example: strings.TrimSpace(`
  mitosis daemon
  mitosis daemon --config /var/lib/mitosis/server.yaml
`),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDaemon()
		},
	}
	cmd.Flags().BoolVar(&reconcileCleanup, "reconcile-cleanup", false,
		"enable destructive reconciliation (remove orphan datasets and stale state entries)")
	return cmd
}

func runDaemon() error {
	logOut := io.Writer(os.Stdout)
	if quietOut {
		logOut = io.Discard
	}
	if jsonOut {
		log.Logger = zerolog.New(logOut).With().Timestamp().Logger()
	} else {
		log.Logger = zerolog.New(zerolog.ConsoleWriter{Out: logOut, TimeFormat: time.RFC3339}).
			With().Timestamp().Logger()
	}

	// Load config: try v1 (ServerConfig) first, fall back to v0 (Config)
	path := cfgPath
	if path == "" {
		path = config.ResolveServerConfigPath("")
	}

	var (
		listen             string
		apiToken           string
		tlsMode            string
		tlsCertFile        string
		tlsKeyFile         string
		dataDir            string
		zfsPool            string
		zfsDataset         string
		branchDatasetPfx   string
		branchDir          string
		advertiseAddress   string
		portRangeStart     int
		portRangeEnd       int
		maxBranches        int
		defaultZFSQuota    string
		defaultTTL         time.Duration
		requiredPrefix     string
		idleTimeoutMinutes int
		dockerImage        string
		dockerNetwork      string
		snapIntervalMin    int
		metricsEnabled     bool
		metricsListen      string
		proxyEnabled       bool
		proxyListen        string
		proxyRoutingMode   string
		proxyResumeTimeout time.Duration
		proxyMaxConns      int
	)

	serverCfg, warnings, srvErr := config.LoadServerConfigCompat(path)
	if srvErr == nil {
		// v1 config loaded successfully
		for _, w := range warnings {
			log.Warn().Msg(w)
		}

		token, _, err := serverCfg.API.Token.Resolve()
		if err != nil {
			log.Warn().Err(err).Msg("could not resolve API token")
		}

		listen = serverCfg.API.Listen
		apiToken = token
		tlsMode = serverCfg.API.TLS.Mode
		tlsCertFile = serverCfg.API.TLS.CertFile
		tlsKeyFile = serverCfg.API.TLS.KeyFile
		dataDir = serverCfg.Host.DataDir
		zfsPool = serverCfg.Host.ZFSPool
		zfsDataset = serverCfg.Host.ZFSDataset
		branchDatasetPfx = serverCfg.Host.BranchDatasetPrefix
		branchDir = serverCfg.Host.BranchDir
		advertiseAddress = serverCfg.Host.AdvertiseAddress
		portRangeStart = serverCfg.Branches.PortRangeStart
		portRangeEnd = serverCfg.Branches.PortRangeEnd
		maxBranches = serverCfg.Branches.MaxBranches
		defaultZFSQuota = serverCfg.Branches.DefaultZFSQuota
		if serverCfg.Branches.DefaultTTL != "" {
			parsedTTL, err := time.ParseDuration(serverCfg.Branches.DefaultTTL)
			if err != nil {
				return fmt.Errorf("parse branches.default_ttl: %w", err)
			}
			defaultTTL = parsedTTL
		}
		requiredPrefix = serverCfg.Branches.RequiredPrefix
		idleTimeoutMinutes = serverCfg.Branches.IdleTimeoutMinutes
		dockerImage = serverCfg.Docker.Image
		dockerNetwork = serverCfg.Docker.Network
		snapIntervalMin = serverCfg.Sync.SnapshotIntervalMinutes
		metricsEnabled = serverCfg.Metrics.Enabled
		metricsListen = serverCfg.Metrics.Listen
		proxyEnabled = serverCfg.Proxy.Enabled
		proxyListen = serverCfg.Proxy.Listen
		proxyRoutingMode = serverCfg.Proxy.RoutingMode
		if serverCfg.Proxy.ResumeTimeout != "" {
			parsedResumeTimeout, err := time.ParseDuration(serverCfg.Proxy.ResumeTimeout)
			if err != nil {
				return fmt.Errorf("parse proxy.resume_timeout: %w", err)
			}
			proxyResumeTimeout = parsedResumeTimeout
		}
		proxyMaxConns = serverCfg.Proxy.MaxConns

		log.Info().Str("config", path).Msg("v1 server config loaded")
	} else {
		// Fall back to v0 config
		v0Path := cfgPath
		if v0Path == "" {
			v0Path = "/root/.mitosis/config.yaml"
		}
		cfg, err := config.Load(v0Path)
		if err != nil {
			return fmt.Errorf("load config: %w (v1 attempt: %v)", err, srvErr)
		}

		listen = cfg.API.Listen
		apiToken = cfg.API.Token
		tlsMode = "disabled" // v0 config has no TLS
		zfsPool = cfg.Host.ZFSPool
		zfsDataset = cfg.Host.ZFSDataset
		branchDatasetPfx = cfg.Host.BranchDatasetPrefix
		branchDir = cfg.Host.BranchDir
		advertiseAddress = cfg.Host.AdvertiseAddress
		portRangeStart = cfg.Branches.PortRangeStart
		portRangeEnd = cfg.Branches.PortRangeEnd
		maxBranches = cfg.Branches.MaxBranches
		defaultZFSQuota = cfg.Branches.DefaultZFSQuota
		requiredPrefix = cfg.Branches.RequiredPrefix
		idleTimeoutMinutes = cfg.Branches.IdleTimeoutMinutes
		dockerImage = cfg.Docker.Image
		dockerNetwork = cfg.Docker.Network
		snapIntervalMin = cfg.Sync.SnapshotIntervalMinutes

		log.Info().Str("config", v0Path).Msg("v0 config loaded (v1 config not found)")
	}

	// Bearer token auto-generation: if token resolves to empty, generate one
	if apiToken == "" {
		generated, err := auth.GenerateToken()
		if err != nil {
			return fmt.Errorf("auto-generate API token: %w", err)
		}
		apiToken = generated
		log.Warn().Str("token", apiToken).
			Msg("no API token configured; auto-generated token (set MITOSIS_API_TOKEN to persist)")
	}

	// Initialize ZFS manager
	zfsMgr := zfs.NewManager(
		zfsPool,
		zfsDataset,
		branchDatasetPfx,
		branchDir,
	)

	// Initialize MySQL engine
	mysqlEngine, err := mysql.NewDockerEngine(dockerImage, dockerNetwork)
	if err != nil {
		return fmt.Errorf("docker engine: %w", err)
	}
	log.Info().Msg("docker engine initialized")

	// Wrap MySQL engine as a BranchRuntime
	runtime := mysqlconn.NewBranchRuntime(mysqlEngine)

	// Initialize branch manager
	branchMgr := branch.NewManager(zfsMgr, runtime, branch.ManagerConfig{
		PortRangeStart:     portRangeStart,
		PortRangeEnd:       portRangeEnd,
		MaxBranches:        maxBranches,
		DefaultZFSQuota:    defaultZFSQuota,
		DefaultTTL:         defaultTTL,
		RequiredPrefix:     requiredPrefix,
		AdvertiseAddress:   advertiseAddress,
		StateFile:          "/mitosis/state.json",
		IdleTimeoutMinutes: idleTimeoutMinutes,
	})

	// Load state and reconcile
	log.Info().Msg("loading state")
	if err := branchMgr.LoadState(); err != nil {
		log.Warn().Err(err).Msg("failed to load state, starting fresh")
	}

	reconcileCfg := branch.ReconcileConfig{Cleanup: reconcileCleanup}
	if reconcileCleanup {
		log.Info().Msg("reconciling branch state (cleanup mode)")
	} else {
		log.Info().Msg("reconciling branch state (report mode)")
	}
	if err := branchMgr.ReconcileWithConfig(reconcileCfg); err != nil {
		log.Warn().Err(err).Msg("reconciliation had errors")
	}

	// Create SyncManager if source config is available
	var routerOpts []api.RouterOption
	if serverCfg != nil && serverCfg.Source.Host != "" {
		dumpPass, _, _ := serverCfg.Source.DumpPassword.Resolve()
		replPass, _, _ := serverCfg.Source.ReplicationPassword.Resolve()

		syncer := &mysqlconn.Syncer{
			Source: config.SourceConfig{
				Host:     serverCfg.Source.Host,
				Port:     serverCfg.Source.Port,
				User:     serverCfg.Source.DumpUser,
				Password: dumpPass,
			},
			ZFS:     zfsMgr,
			MySQL:   mysqlEngine,
			DumpDir: "/mitosis/dump",
			Workers: serverCfg.Sync.Parallelism,
		}
		_ = replPass // used for replication config, not for the syncer constructor

		syncMgr := mysqlconn.NewSyncManager(
			syncer,
			branchMgr.SyncStatePtr(),
			branchMgr.PersistState,
		)
		adapter := &mysqlconn.SyncHandlerAdapter{SM: syncMgr}
		routerOpts = append(routerOpts, api.WithSyncHandler(adapter))
		log.Info().Msg("sync manager initialized")
	} else {
		log.Info().Msg("no source config; sync endpoints disabled")
	}

	// Start Prometheus metrics server (if enabled).
	var metricsServer *http.Server
	if metricsEnabled {
		metricsReg := prometheus.NewRegistry()
		metrics.Register(metricsReg)
		metricsServer = metrics.NewServer(metricsListen, metricsReg)
		go func() {
			log.Info().Str("listen", metricsListen).Msg("metrics server listening")
			if err := metricsServer.ListenAndServe(); err != http.ErrServerClosed {
				log.Error().Err(err).Msg("metrics server error")
			}
		}()
	}

	var tcpProxy *proxy.Proxy
	if proxyEnabled {
		tcpProxy = proxy.New(proxy.Config{
			ListenAddr:     proxyListen,
			ReadTimeout:    5 * time.Second,
			ResumeTimeout:  proxyResumeTimeout,
			MaxConnections: proxyMaxConns,
			RoutingMode:    proxyRoutingMode,
		}, proxy.NewManagerResolver(branchMgr))
		routerOpts = append(routerOpts, api.WithProxyStatus(api.ProxyStatus{
			Enabled:     true,
			Listen:      proxyListen,
			RoutingMode: proxyRoutingMode,
			ActiveConnections: func() int64 {
				if tcpProxy == nil {
					return 0
				}
				return tcpProxy.ActiveConnections()
			},
		}))
	}

	diffEngine := diff.NewMySQLEngine(nil)
	routerOpts = append(routerOpts, api.WithDiffConfig(api.DiffConfig{
		Engine:                  diffEngine,
		BaseAddr:                "127.0.0.1:3307",
		SnapshotIntervalMinutes: snapIntervalMin,
	}))
	routerOpts = append(routerOpts, api.WithVerifyRunner(
		verify.NewRunner(branchMgr, diffEngine, verify.WithBaseTarget("127.0.0.1:3307")),
	))

	// Start REST API
	router := api.NewRouter(branchMgr, apiToken, routerOpts...)
	server := &http.Server{
		Addr:    listen,
		Handler: router,
	}

	// Resolve TLS cert file paths
	certFile, keyFile := resolveTLSPaths(tlsMode, tlsCertFile, tlsKeyFile, dataDir, filepath.Dir(path))

	// Check TLS cert expiry (30-day warning)
	if tlsMode == "self_signed" || tlsMode == "provided" {
		if certFile != "" {
			if _, warning, err := mitls.CheckCertExpiry(certFile, 30); err != nil {
				log.Warn().Err(err).Msg("could not check server certificate expiry")
			} else if warning != "" {
				log.Warn().Msg(warning)
			}
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if proxyEnabled {
		go func() {
			log.Info().
				Str("listen", proxyListen).
				Str("routing_mode", proxyRoutingMode).
				Msg("TCP proxy listening")
			if err := tcpProxy.ListenAndServe(ctx); err != nil && ctx.Err() == nil {
				log.Error().Err(err).Msg("TCP proxy error")
			}
		}()
	}

	// Start idle monitor
	go branchMgr.MonitorIdle(ctx)
	log.Info().Int("timeout_min", idleTimeoutMinutes).Msg("idle monitor started")

	// Start snapshot scheduler
	go func() {
		ticker := time.NewTicker(time.Duration(snapIntervalMin) * time.Minute)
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
	log.Info().Int("interval_min", snapIntervalMin).Msg("snapshot scheduler started")

	// Graceful shutdown
	go func() {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		sig := <-sigCh
		log.Info().Str("signal", sig.String()).Msg("shutting down")

		// 1. Cancel context to stop background goroutines
		cancel()

		// 2. Persist state to disk (leave containers running)
		if err := branchMgr.PersistState(); err != nil {
			log.Error().Err(err).Msg("failed to persist state on shutdown")
		}

		// 3. Shutdown HTTP servers with 30-second timeout for in-flight requests
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer shutdownCancel()
		if metricsServer != nil {
			metricsServer.Shutdown(shutdownCtx)
		}
		server.Shutdown(shutdownCtx)
	}()

	// Start server with or without TLS
	switch tlsMode {
	case "self_signed", "provided":
		if certFile == "" || keyFile == "" {
			return fmt.Errorf("TLS mode %q requires cert and key files; run 'mitosis init --server' to generate them", tlsMode)
		}
		if _, err := os.Stat(certFile); os.IsNotExist(err) {
			return fmt.Errorf("TLS certificate not found: %s\nRun 'mitosis init --server' to generate certificates", certFile)
		}
		if _, err := os.Stat(keyFile); os.IsNotExist(err) {
			return fmt.Errorf("TLS key not found: %s\nRun 'mitosis init --server' to generate certificates", keyFile)
		}
		log.Info().Str("listen", listen).Str("tls_mode", tlsMode).Msg("REST API listening (TLS)")
		if err := server.ListenAndServeTLS(certFile, keyFile); err != http.ErrServerClosed {
			return fmt.Errorf("server error: %w", err)
		}
	default:
		// "disabled" or empty (v0 compat)
		log.Info().Str("listen", listen).Msg("REST API listening (plain HTTP)")
		if err := server.ListenAndServe(); err != http.ErrServerClosed {
			return fmt.Errorf("server error: %w", err)
		}
	}

	log.Info().Msg("daemon stopped")
	return nil
}

// resolveTLSPaths returns the cert and key file paths for TLS.
// If explicit paths are set in config, those are used. Otherwise, defaults
// are resolved relative to the data dir or config dir.
func resolveTLSPaths(mode, certFile, keyFile, dataDir, configDir string) (string, string) {
	if mode != "self_signed" && mode != "provided" {
		return "", ""
	}

	// Use explicitly configured paths
	if certFile != "" && keyFile != "" {
		return certFile, keyFile
	}

	// Determine base directory for default TLS paths
	baseDir := configDir
	if dataDir != "" {
		baseDir = dataDir
	}

	if certFile == "" {
		certFile = filepath.Join(baseDir, "tls", "server.crt")
	}
	if keyFile == "" {
		keyFile = filepath.Join(baseDir, "tls", "server.key")
	}

	return certFile, keyFile
}
