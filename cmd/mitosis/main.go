package main

import (
	"fmt"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/butterball04/mitosis/internal/client"
	"github.com/butterball04/mitosis/internal/config"
	"github.com/butterball04/mitosis/internal/tunnel"
	"github.com/spf13/cobra"
)

var (
	// version info — injected at build time via ldflags
	version = "dev"
	commit  = "unknown"
	date    = "unknown"
)

var (
	cfgPath               string
	apiURL                string
	jsonOut               bool
	urlOnly               bool
	insecureSkipTLSVerify bool
)

func main() {
	root := buildRootCmd()
	if err := root.Execute(); err != nil {
		if shouldRenderCommandError(err) {
			renderCommandError(root.ErrOrStderr(), err)
		}
		os.Exit(commandExitCode(err))
	}
}

// buildRootCmd constructs the full cobra command tree.
// Extracted so tests can inspect the registered commands without executing them.
func buildRootCmd() *cobra.Command {
	cobra.EnableCommandSorting = false

	root := &cobra.Command{
		Use:   "mitosis",
		Short: "Prove your database change is safe before merge",
		Example: strings.TrimSpace(`
  mitosis status
  mitosis create dev-feature
  mitosis connect dev-feature --shell
  mitosis diff dev-feature
`),
		// Run on bare `mitosis` (no subcommand, no --help): print the
		// banner then fall through to the default help output. Every
		// subcommand has its own Run/RunE, so this only fires when the
		// user invokes the binary with no args.
		Run: func(cmd *cobra.Command, args []string) {
			if !quietOut && !jsonOut {
				PrintBanner(cmd.OutOrStdout(), !noColor)
			}
			_ = cmd.Help()
		},
	}
	root.SilenceUsage = true
	root.SilenceErrors = true

	root.PersistentFlags().StringVar(&cfgPath, "config", "", "config file (default: ~/.mitosis/config.yaml)")
	root.PersistentFlags().StringVar(&apiURL, "api", "", "API endpoint override")
	root.PersistentFlags().BoolVar(&jsonOut, "json", false, "output as JSON")
	root.PersistentFlags().BoolVar(&quietOut, "quiet", false, "suppress non-essential output")
	root.PersistentFlags().BoolVar(&urlOnly, "url", false, "output only the connection string")
	root.PersistentFlags().BoolVar(&noColor, "no-color", false, "disable ANSI color output")
	root.PersistentFlags().BoolVar(&insecureSkipTLSVerify, "insecure-skip-tls-verify", false, "skip TLS certificate verification (development only)")

	root.AddCommand(createCmd())
	root.AddCommand(connectCmd())
	root.AddCommand(execCmd())
	root.AddCommand(diffCmd())
	root.AddCommand(verifyCmd())
	root.AddCommand(deleteCmd())
	root.AddCommand(listCmd())
	root.AddCommand(statusCmd())
	root.AddCommand(configureCmd())
	root.AddCommand(versionCmd())
	root.AddCommand(adminCmd())

	root.AddCommand(branchAliasCmd())
	root.AddCommand(syncAliasCmd())
	root.AddCommand(deprecatedAlias("daemon", "admin daemon", daemonCmd()))
	root.AddCommand(deprecatedAlias("setup", "admin connector add", setupCmd()))
	root.AddCommand(deprecatedAlias("doctor", "admin health", doctorCmd()))
	root.AddCommand(deprecatedAlias("init", "admin connector add", initCmd()))

	return root
}

func getClient() (*client.Client, error) {
	path := config.ResolveClientConfigPath(cfgPath)

	// Try v1 client config first
	clientCfg, err := config.LoadClientConfig(path)
	if err == nil {
		return getClientFromClientConfig(clientCfg)
	}

	// Fall back to v0 config
	cfg, err := config.Load(path)
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}

	url := apiURL
	if url == "" {
		url = cfg.API.URL
		if url == "" {
			url = "http://localhost:" + "8400"
		}
	}

	var opts []client.ClientOption
	if insecureSkipTLSVerify {
		opts = append(opts, client.WithInsecureSkipVerify())
	}

	return client.New(url, cfg.API.Token, opts...), nil
}

func getClientFromClientConfig(clientCfg *config.ClientConfig) (*client.Client, error) {
	url := apiURL
	if url == "" {
		url = clientCfg.API.URL
		if url == "" {
			url = "https://localhost:8400"
		}
	}

	token, _, err := clientCfg.API.Token.Resolve()
	if err != nil {
		return nil, fmt.Errorf("resolve API token: %w", err)
	}

	var opts []client.ClientOption
	if clientCfg.API.CACertFile != "" {
		opts = append(opts, client.WithCACert(clientCfg.API.CACertFile))
	}
	if insecureSkipTLSVerify {
		opts = append(opts, client.WithInsecureSkipVerify())
	}

	return client.New(url, token, opts...), nil
}

// getClientConfig returns the v1 ClientConfig if available, or nil for v0 configs.
func getClientConfig() *config.ClientConfig {
	path := config.ResolveClientConfigPath(cfgPath)
	clientCfg, err := config.LoadClientConfig(path)
	if err != nil {
		return nil
	}
	return clientCfg
}

type branchTunnel interface {
	Start() error
	Stop() error
	LocalEndpoint() (string, int)
}

func newBranchTunnel(tc *config.TunnelConfig, remotePort int) (branchTunnel, error) {
	remoteHost := tc.RemoteHost
	if remoteHost == "" {
		remoteHost = "127.0.0.1"
	}
	if tc.Transport == "ssm" {
		return tunnel.NewSSMTunnel(
			tc.LocalHost,
			remoteHost,
			remotePort,
			tc.InstanceID,
			tc.AWSRegion,
			tc.AWSProfile,
		)
	}
	tun, err := tunnel.NewTunnel(
		tc.LocalHost,
		remoteHost,
		remotePort,
		tc.SSHUser,
		tc.SSHHost,
	)
	if err != nil {
		return nil, err
	}
	tun.IdentityFile = tc.IdentityFile
	return tun, nil
}

func branchCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "branch",
		Short: "Manage database branches",
		Example: strings.TrimSpace(`
  mitosis branch list
  mitosis branch create dev-feature
`),
	}
	cmd.AddCommand(branchCreateCmd())
	cmd.AddCommand(branchListCmd())
	cmd.AddCommand(branchConnectCmd())
	cmd.AddCommand(branchDeleteCmd())
	cmd.AddCommand(branchSuspendCmd())
	cmd.AddCommand(branchResumeCmd())
	return cmd
}

func branchCreateCmd() *cobra.Command {
	var fromSnapshot string
	var ttl string
	var allowStale bool
	cmd := &cobra.Command{
		Use:   "create [name]",
		Short: "Create a new database branch",
		Example: strings.TrimSpace(`
  mitosis branch create dev-feature
  mitosis branch create dev-feature --ttl 24h
  mitosis branch create debug-prod --from snap-20260411-120000
`),
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := getClient()
			if err != nil {
				return err
			}

			name := ""
			if len(args) > 0 {
				name = args[0]
			} else {
				name = fmt.Sprintf("branch-%04x", rand.Intn(0xFFFF))
			}

			b, err := c.CreateBranchWithOptions(name, fromSnapshot, client.CreateBranchOptions{
				TTL:        ttl,
				AllowStale: allowStale,
			})
			if err != nil {
				return err
			}

			if jsonOut {
				if urlOnly {
					return emitJSON(cmd.OutOrStdout(), map[string]any{"connection_string": preferredDSN(b.DSN, b.ConnectionString)})
				}
				return emitJSON(cmd.OutOrStdout(), b)
			}
			if quietOut {
				return nil
			}
			if urlOnly {
				fmt.Fprintln(cmd.OutOrStdout(), preferredDSN(b.DSN, b.ConnectionString))
				return nil
			}

			fmt.Fprintf(cmd.OutOrStdout(), "Branch %q created\n\n", b.Name)
			fmt.Fprintf(cmd.OutOrStdout(), "  DSN:        %s\n", redactDSN(preferredDSN(b.DSN, b.ConnectionString)))
			fmt.Fprintf(cmd.OutOrStdout(), "  Snapshot:   %s", firstNonEmpty(b.Snapshot, "unknown"))
			if b.SnapshotAgeSeconds > 0 {
				fmt.Fprintf(cmd.OutOrStdout(), " (%s old)", formatAgeSeconds(b.SnapshotAgeSeconds))
			}
			fmt.Fprintln(cmd.OutOrStdout())
			if b.ExpiresAt != "" {
				fmt.Fprintf(cmd.OutOrStdout(), "  Expires:    %s remaining\n", formatTTLRemaining(b.TTLRemainingSeconds))
			}
			fmt.Fprintln(cmd.OutOrStdout())
			fmt.Fprintf(cmd.OutOrStdout(), "  Connect:    mitosis connect %s --shell\n", b.Name)
			fmt.Fprintf(cmd.OutOrStdout(), "  Delete:     mitosis delete %s\n", b.Name)
			return nil
		},
	}
	cmd.Flags().StringVar(&fromSnapshot, "from", "", "create from specific snapshot")
	cmd.Flags().StringVar(&ttl, "ttl", "", "set a TTL for the branch (for example: 24h); use 0 to exempt it from the default TTL")
	cmd.Flags().BoolVar(&allowStale, "allow-stale", false, "allow creation from a snapshot outside the freshness policy")
	return cmd
}

func branchListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List all branches",
		Example: strings.TrimSpace(`
  mitosis branch list
  mitosis branch list --json
`),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := getClient()
			if err != nil {
				return err
			}

			branches, err := c.ListBranches()
			if err != nil {
				return err
			}
			branches = visibleBranches(branches)

			sort.Slice(branches, func(i, j int) bool {
				return branches[i].Name < branches[j].Name
			})

			if jsonOut {
				return emitJSON(cmd.OutOrStdout(), branches)
			}
			if quietOut {
				return nil
			}
			if len(branches) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No branches.")
				return nil
			}

			now := time.Now()
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "NAME\tSTATUS\tPORT\tTTL\tAGE\tDISK DELTA")
			for _, b := range branches {
				fmt.Fprintf(w, "%s\t%s\t%.0f\t%s\t%s\t%s\n",
					b.Name,
					statusText(cmd.OutOrStdout(), b.Status),
					b.Port,
					renderTTLForDisplay(cmd.OutOrStdout(), formatTTLRemainingForBranch(b)),
					formatAge(b.CreatedAt, now),
					formatBytes(b.DiskUsageBytes))
			}
			w.Flush()
			return nil
		},
	}
}

func branchConnectCmd() *cobra.Command {
	var shell bool
	var useTunnel bool
	cmd := &cobra.Command{
		Use:   "connect <name>",
		Short: "Show connection details for a branch",
		Example: strings.TrimSpace(`
  mitosis branch connect dev-feature
  mitosis branch connect dev-feature --shell
  mitosis branch connect dev-feature --tunnel
`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if shell && (jsonOut || urlOnly) {
				return &cliError{
					Message: "branch connect --shell cannot be combined with --json or --url",
					Hint:    "run `mitosis connect <name> --shell` by itself",
				}
			}
			if useTunnel && jsonOut {
				return &cliError{
					Message: "branch connect --tunnel cannot be combined with --json",
					Hint:    "run the tunneled command without --json, or omit --tunnel for JSON output",
				}
			}

			c, err := getClient()
			if err != nil {
				return err
			}

			info, err := c.ConnectBranch(args[0])
			if err != nil {
				return err
			}

			clientCfg := getClientConfig()
			useTunnel = useTunnel || (clientCfg != nil && clientCfg.Connect.Tunnel.Enabled)
			if useTunnel && urlOnly {
				return &cliError{
					Message: "connect --url cannot return a temporary tunneled URL",
					Hint:    "use `mitosis exec <branch> -- <command>` so the tunnel lives for the child process",
				}
			}

			// Apply connect.host override if configured
			if clientCfg != nil && clientCfg.Connect.Host != "" {
				info.Host = clientCfg.Connect.Host
				info.ConnectionString = fmt.Sprintf("mysql://%s:%s@%s:%.0f",
					info.Username, info.Password, info.Host, info.Port)
				info.DSN = info.ConnectionString
			}

			// --tunnel: start SSH tunnel and rewrite host/port
			var tun branchTunnel
			if useTunnel {
				tunCfg, err := resolveTunnelConfig(clientCfg)
				if err != nil {
					return err
				}

				tun, err = newBranchTunnel(tunCfg, int(info.Port))
				if err != nil {
					return fmt.Errorf("create tunnel: %w", err)
				}

				if !quietOut && !jsonOut {
					fmt.Fprintf(cmd.ErrOrStderr(), "Starting %s tunnel to branch %s ...\n", tunCfg.Transport, info.Name)
				}

				if err := tun.Start(); err != nil {
					return fmt.Errorf("start tunnel: %w", err)
				}
				defer tun.Stop()

				// Rewrite info to use the tunnel's local endpoint
				localHost, localPort := tun.LocalEndpoint()
				info.Host = localHost
				info.Port = float64(localPort)
				info.ConnectionString = fmt.Sprintf("mysql://%s:%s@%s:%d",
					info.Username, info.Password, localHost, localPort)
				info.DSN = info.ConnectionString
			}

			if jsonOut {
				if urlOnly {
					return emitJSON(cmd.OutOrStdout(), map[string]any{"connection_string": preferredDSN(info.DSN, info.ConnectionString)})
				}
				return emitJSON(cmd.OutOrStdout(), info)
			}

			// --url: print DSN only
			if urlOnly {
				if !quietOut {
					fmt.Fprintln(cmd.OutOrStdout(), preferredDSN(info.DSN, info.ConnectionString))
				}
				return nil
			}

			if info.Resumed && !quietOut {
				fmt.Fprintln(cmd.OutOrStdout(), "Resuming branch...")
			}

			// --shell: exec into mysql with credentials via defaults-extra-file
			if shell {
				return execMySQLShell(info)
			}

			// Default: show masked connection summary
			if quietOut {
				if tun != nil {
					select {}
				}
				return nil
			}
			maskedPassword := maskPassword(info.Password)
			fmt.Fprintf(cmd.OutOrStdout(), "  DSN:       %s\n", redactDSN(preferredDSN(info.DSN, info.ConnectionString)))
			fmt.Fprintf(cmd.OutOrStdout(), "  Username:  %s\n", info.Username)
			fmt.Fprintf(cmd.OutOrStdout(), "  Password:  %s\n\n", maskedPassword)
			fmt.Fprintf(cmd.OutOrStdout(), "  Reveal password:  mitosis connect %s --url\n", args[0])
			fmt.Fprintf(cmd.OutOrStdout(), "  Open shell:       mitosis connect %s --shell\n", args[0])

			if tun != nil {
				fmt.Fprintf(cmd.OutOrStdout(), "\n  Tunnel active. Press Ctrl+C to close.\n")
				// Block until interrupted so the tunnel stays open
				select {}
			}

			return nil
		},
	}
	cmd.Flags().BoolVar(&shell, "shell", false, "open mysql CLI directly via --defaults-extra-file")
	cmd.Flags().BoolVar(&useTunnel, "tunnel", false, "establish SSH tunnel to branch port")
	return cmd
}

// resolveTunnelConfig extracts the tunnel configuration from the client config.
// If no client config exists or tunnel settings are missing, it returns an error.
func resolveTunnelConfig(clientCfg *config.ClientConfig) (*config.TunnelConfig, error) {
	if clientCfg == nil {
		return nil, fmt.Errorf("--tunnel requires a v1 client config with connect.tunnel settings")
	}
	tc := &clientCfg.Connect.Tunnel
	if tc.Transport == "ssm" {
		if tc.InstanceID == "" {
			return nil, fmt.Errorf("SSM tunnel requires connect.tunnel.instance_id in client config")
		}
		return tc, nil
	}
	if tc.Transport != "" && tc.Transport != "ssh" {
		return nil, fmt.Errorf("unsupported tunnel transport %q", tc.Transport)
	}
	if tc.SSHUser == "" || tc.SSHHost == "" {
		return nil, fmt.Errorf("--tunnel requires connect.tunnel.ssh_user and connect.tunnel.ssh_host in client config")
	}
	return tc, nil
}

// maskPassword returns the first 4 characters of the password followed by asterisks.
func maskPassword(password string) string {
	if len(password) <= 4 {
		return strings.Repeat("*", len(password))
	}
	return password[:4] + strings.Repeat("*", len(password)-4)
}

func redactDSN(dsn string) string {
	schemeEnd := strings.Index(dsn, "://")
	if schemeEnd < 0 {
		return dsn
	}
	userinfoStart := schemeEnd + 3
	at := strings.LastIndex(dsn[userinfoStart:], "@")
	if at < 0 {
		return dsn
	}
	at += userinfoStart
	colon := strings.Index(dsn[userinfoStart:at], ":")
	if colon < 0 {
		return dsn
	}
	colon += userinfoStart
	return dsn[:colon+1] + "****" + dsn[at:]
}

// execMySQLShell creates a temporary defaults file with credentials and execs into mysql.
func execMySQLShell(info *client.ConnectInfo) error {
	// Create temp defaults file with restrictive permissions
	tmpDir := os.TempDir()
	tmpFile := filepath.Join(tmpDir, fmt.Sprintf("mitosis-%s.cnf", info.Name))

	content := fmt.Sprintf("[client]\nhost=%s\nport=%.0f\nuser=%s\npassword=%s\n",
		info.Host, info.Port, info.Username, info.Password)

	if err := os.WriteFile(tmpFile, []byte(content), 0600); err != nil {
		return fmt.Errorf("write defaults file: %w", err)
	}
	defer os.Remove(tmpFile)

	mysqlBin, err := exec.LookPath("mysql")
	if err != nil {
		// Clean up before returning
		return fmt.Errorf("mysql client not found in PATH: %w", err)
	}

	mysqlCmd := exec.Command(mysqlBin, fmt.Sprintf("--defaults-extra-file=%s", tmpFile))
	mysqlCmd.Stdin = os.Stdin
	mysqlCmd.Stdout = os.Stdout
	mysqlCmd.Stderr = os.Stderr

	return mysqlCmd.Run()
}

func branchDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a branch",
		Example: strings.TrimSpace(`
  mitosis branch delete dev-feature
`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := getClient()
			if err != nil {
				return err
			}
			result, err := c.DeleteBranch(args[0])
			if err != nil {
				return err
			}
			if jsonOut {
				return emitJSON(cmd.OutOrStdout(), result)
			}
			if quietOut {
				return nil
			}
			if result.Deleted {
				fmt.Fprintf(cmd.OutOrStdout(), "Branch %q deleted\n", args[0])
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "Branch %q did not exist. Nothing to delete.\n", args[0])
			}
			return nil
		},
	}
}

func branchSuspendCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "suspend <name>",
		Short: "Suspend a branch (keeps data, stops MySQL)",
		Example: strings.TrimSpace(`
  mitosis branch suspend dev-feature
`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := getClient()
			if err != nil {
				return err
			}
			if err := c.SuspendBranch(args[0]); err != nil {
				return err
			}
			if jsonOut {
				return emitJSON(cmd.OutOrStdout(), map[string]any{"name": args[0], "status": "suspended"})
			}
			if quietOut {
				return nil
			}
			fmt.Fprintf(cmd.OutOrStdout(), "✓ Branch %q suspended. Resume by reconnecting with: mitosis connect %s\n", args[0], args[0])
			return nil
		},
	}
}

func branchResumeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "resume <name>",
		Short: "Resume a suspended branch",
		Example: strings.TrimSpace(`
  mitosis branch resume dev-feature
`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := getClient()
			if err != nil {
				return err
			}
			b, err := c.ResumeBranch(args[0])
			if err != nil {
				return err
			}
			if jsonOut {
				return emitJSON(cmd.OutOrStdout(), b)
			}
			if quietOut {
				return nil
			}
			fmt.Fprintf(cmd.OutOrStdout(), "✓ Branch %q resumed\n\n", args[0])
			fmt.Fprintf(cmd.OutOrStdout(), "  Host:  %s\n", b.Host)
			fmt.Fprintf(cmd.OutOrStdout(), "  Port:  %.0f\n", b.Port)
			fmt.Fprintf(cmd.OutOrStdout(), "  User:  %s\n\n", b.User)
			fmt.Fprintf(cmd.OutOrStdout(), "  mysql -h %s -P %.0f -u %s\n", b.Host, b.Port, b.User)
			return nil
		},
	}
}

func statusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show system status",
		Example: strings.TrimSpace(`
  mitosis status
  mitosis status --json
`),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := getClient()
			if err != nil {
				return err
			}
			status, err := c.GetStatus()
			if err != nil {
				return err
			}

			branches, branchErr := c.ListBranches()
			if branchErr == nil {
				status["disk_usage_bytes"] = totalBranchDiskUsage(branches)
			}
			if syncStatus, syncErr := c.SyncStatus(); syncErr == nil {
				status["sync"] = syncStatus
				status["sync_phase"] = syncStatus.Phase
			}
			if _, ok := status["replication_lag_seconds"]; !ok {
				if lag, ok := status["seconds_behind"]; ok {
					status["replication_lag_seconds"] = lag
				}
			}
			status["system_health"] = deriveSystemHealth(status)

			if jsonOut {
				return emitJSON(cmd.OutOrStdout(), status)
			}
			if quietOut {
				return nil
			}

			fmt.Fprint(cmd.OutOrStdout(), renderSystemStatus(cmd.OutOrStdout(), status))
			return nil
		},
	}
}

func versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version of mitosis",
		Example: strings.TrimSpace(`
  mitosis version
`),
		Run: func(cmd *cobra.Command, args []string) {
			if jsonOut {
				_ = emitJSON(cmd.OutOrStdout(), map[string]string{
					"version": version,
					"commit":  commit,
					"date":    date,
				})
				return
			}
			if quietOut {
				return
			}
			fmt.Fprintf(cmd.OutOrStdout(), "mitosis version %s (commit: %s, built: %s)\n", version, commit, date)
		},
	}
}

func formatBytes(b float64) string {
	switch {
	case b >= 1024*1024*1024:
		return fmt.Sprintf("%.1f GB", b/(1024*1024*1024))
	case b >= 1024*1024:
		return fmt.Sprintf("%.1f MB", b/(1024*1024))
	case b >= 1024:
		return fmt.Sprintf("%.1f KB", b/1024)
	default:
		return fmt.Sprintf("%.0f B", b)
	}
}

func formatTTLRemainingForBranch(b client.BranchInfo) string {
	if b.ExpiresAt == "" {
		return "none"
	}
	return formatTTLRemaining(b.TTLRemainingSeconds)
}

func formatTTLRemaining(seconds int64) string {
	if seconds <= 0 {
		return "expired"
	}

	d := (time.Duration(seconds) * time.Second).Round(time.Minute)
	if d < time.Hour {
		return "! " + d.String()
	}
	return d.String()
}

func policyValue(v any, fallback string) string {
	if v == nil {
		return fallback
	}
	switch value := v.(type) {
	case string:
		if value == "" {
			return fallback
		}
		return value
	default:
		return fmt.Sprintf("%v", v)
	}
}

func renderTTLForDisplay(w io.Writer, ttl string) string {
	switch {
	case ttl == "expired":
		return statusText(w, ttl)
	case strings.HasPrefix(ttl, "! "):
		return styleText(w, "yellow", ttl)
	default:
		return ttl
	}
}

func totalBranchDiskUsage(branches []client.BranchInfo) float64 {
	total := 0.0
	for _, branch := range branches {
		total += branch.DiskUsageBytes
	}
	return total
}

func visibleBranches(branches []client.BranchInfo) []client.BranchInfo {
	filtered := make([]client.BranchInfo, 0, len(branches))
	for _, branch := range branches {
		if strings.HasPrefix(branch.Name, "verify-") {
			continue
		}
		filtered = append(filtered, branch)
	}
	return filtered
}

func preferredDSN(dsn, connectionString string) string {
	return firstNonEmpty(dsn, connectionString)
}

func formatAgeSeconds(seconds int64) string {
	if seconds <= 0 {
		return "0s"
	}
	return (time.Duration(seconds) * time.Second).Round(time.Minute).String()
}

func deriveSystemHealth(status map[string]any) string {
	if running, ok := status["replication_running"].(bool); ok && !running {
		return "unhealthy"
	}
	if stale, ok := status["snapshot_stale"].(bool); ok && stale {
		return "unhealthy"
	}

	switch phase := stringValue(status["sync_phase"]); phase {
	case "error":
		return "unhealthy"
	case "dumping", "loading", "replicating":
		return "syncing"
	default:
		return "healthy"
	}
}

func renderSystemStatus(out io.Writer, status map[string]any) string {
	active, _ := numberValue(status["branches_active"])
	suspended, _ := numberValue(status["branches_suspended"])
	total, _ := numberValue(status["branches_total"])
	maxBranches, _ := numberValue(status["max_branches"])
	idleTimeout, _ := numberValue(status["idle_timeout_minutes"])
	diskUsage, _ := numberValue(status["disk_usage_bytes"])
	health := stringValue(status["system_health"])
	connector := policyValue(status["connector_type"], "unknown")
	host := policyValue(status["advertise_address"], "unknown")
	policies := fmt.Sprintf(
		"idle timeout %.0f min, default TTL %v, prefix %v",
		idleTimeout,
		policyValue(status["default_ttl"], "none"),
		policyValue(status["required_prefix"], "none"),
	)

	rows := []struct {
		label string
		value string
	}{
		{"System Health:", statusText(out, health)},
		{"Sync State:", renderStatusSyncValue(out, status)},
		{"Snapshot:", renderSnapshotFreshness(status)},
		{"Proxy:", renderProxyStatus(out, status)},
		{"Replication Lag:", renderReplicationLag(out, status)},
		{"Branches:", fmt.Sprintf("%.0f running, %.0f suspended, %.0f total (max %.0f)", active, suspended, total, maxBranches)},
		{"Policies:", policies},
		{"Disk Usage:", formatBytes(diskUsage)},
		{"Host:", host},
		{"Connector:", styleText(out, "dim", connector)},
	}

	var b strings.Builder
	for _, row := range rows {
		fmt.Fprintf(&b, "%-17s %s\n", row.label, row.value)
	}
	return b.String()
}

func renderStatusSyncValue(out io.Writer, status map[string]any) string {
	if sync, ok := status["sync"].(*client.SyncStatusResponse); ok && sync != nil {
		summary := statusText(out, sync.Phase)
		progress := make([]string, 0, 3)
		if sync.TablesTotal > 0 {
			progress = append(progress, fmt.Sprintf("%d/%d tables", sync.TablesCompleted, sync.TablesTotal))
		}
		if sync.BytesTotal > 0 || sync.BytesTransferred > 0 {
			progress = append(progress, fmt.Sprintf("%s / %s", formatBytes(float64(sync.BytesTransferred)), formatBytes(float64(sync.BytesTotal))))
		}
		if sync.EstimatedRemainingSeconds > 0 {
			progress = append(progress, fmt.Sprintf("ETA ~%s", (time.Duration(sync.EstimatedRemainingSeconds)*time.Second).Round(time.Second)))
		}
		if len(progress) == 0 {
			return summary
		}
		return summary + " (" + strings.Join(progress, ", ") + ")"
	}

	return statusText(out, policyValue(status["sync_phase"], "unknown"))
}

func renderReplicationLag(out io.Writer, status map[string]any) string {
	if lag, ok := numberValue(status["replication_lag_seconds"]); ok {
		switch {
		case lag <= 5:
			return styleText(out, "green", fmt.Sprintf("%.0fs", lag))
		case lag <= 30:
			return styleText(out, "yellow", fmt.Sprintf("%.0fs", lag))
		default:
			return styleText(out, "red", fmt.Sprintf("%.0fs", lag))
		}
	}

	if running, ok := status["replication_running"].(bool); ok && !running {
		return styleText(out, "red", "stopped")
	}

	return styleText(out, "dim", "unknown")
}

func renderProxyStatus(out io.Writer, status map[string]any) string {
	proxyObj, ok := status["proxy"].(map[string]any)
	if !ok || proxyObj == nil {
		return styleText(out, "dim", "disabled")
	}

	listen := policyValue(proxyObj["listen"], "unknown")
	routingMode := policyValue(proxyObj["routing_mode"], "unknown")
	activeConnections, _ := numberValue(proxyObj["active_connections"])
	return fmt.Sprintf("%s (%s, %.0f active)", listen, routingMode, activeConnections)
}

func renderSnapshotFreshness(status map[string]any) string {
	snapshot := policyValue(status["last_snapshot_name"], "unknown")
	ageSeconds, ok := numberValue(status["snapshot_age_seconds"])
	if !ok || ageSeconds <= 0 {
		return snapshot
	}
	return fmt.Sprintf("%s (%s old)", snapshot, formatAgeSeconds(int64(ageSeconds)))
}
