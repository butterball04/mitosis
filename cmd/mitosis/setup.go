package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/butterball04/mitosis/internal/auth"
	"github.com/butterball04/mitosis/internal/setup"
	mitls "github.com/butterball04/mitosis/internal/tls"
	"github.com/spf13/cobra"
)

var (
	setupStdout io.Writer = os.Stdout
	setupStderr io.Writer = os.Stderr
)

type setupResult struct {
	ConfigFile         string              `json:"config_file"`
	APIURL             string              `json:"api_url"`
	APIToken           string              `json:"api_token"`
	CACert             string              `json:"ca_cert"`
	EnvFile            string              `json:"env_file"`
	SystemdUnitPath    string              `json:"systemd_unit_path,omitempty"`
	SystemdUnitWritten bool                `json:"systemd_unit_written"`
	TeamConnection     setupConnectionInfo `json:"team_connection"`
	NextStep           string              `json:"next_step"`
}

type setupConnectionInfo struct {
	Mode    string `json:"mode"`
	Host    string `json:"host,omitempty"`
	SSHUser string `json:"ssh_user,omitempty"`
	SSHHost string `json:"ssh_host,omitempty"`
}

func setupCmd() *cobra.Command {
	var (
		nonInteractive       bool
		sourceHost           string
		sourcePort           int
		adminUser            string
		adminPassword        string
		advertiseAddr        string
		zfsPool              string
		apiPort              int
		portRangeStart       int
		portRangeEnd         int
		dataDir              string
		connectMode          string
		sshUser              string
		sshHost              string
		provisionSourceUsers bool
	)

	cmd := &cobra.Command{
		Use:   "setup",
		Short: "Guided server setup for mitosis",
		Long: `Interactive setup wizard that provisions source database users,
validates prerequisites, generates config, TLS certificates, and API tokens.

Use --non-interactive with flags for scripted/automated setup.`,
		Example: strings.TrimSpace(`
  mitosis setup
  mitosis setup --non-interactive --source-host db.example --admin-user admin --admin-password secret
`),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !provisionSourceUsers {
				return &cliError{
					Message: "legacy source-user provisioning requires --provision-source-users",
					Hint:    "recommended: use `mitosis admin source grants` for DBA review, then `mitosis admin source configure` with existing secret references",
				}
			}
			if (jsonOut || quietOut) && !nonInteractive {
				return &cliError{
					Message: "setup requires --non-interactive when used with --json or --quiet",
					Hint:    "re-run `mitosis setup --non-interactive` and pass the required flags explicitly",
				}
			}

			out := cmd.OutOrStdout()
			errOut := cmd.ErrOrStderr()
			if jsonOut || quietOut {
				out = io.Discard
				errOut = io.Discard
			}
			prevOut, prevErr := setupStdout, setupStderr
			setupStdout, setupStderr = out, errOut
			defer func() {
				setupStdout, setupStderr = prevOut, prevErr
			}()

			scanner := bufio.NewScanner(os.Stdin)

			fmt.Fprintln(setupStdout, "=== Mitosis Server Setup ===")
			fmt.Fprintln(setupStdout)

			// --- Source database ---
			fmt.Fprintln(setupStdout, "-- Source Database --")
			if !nonInteractive {
				sourceHost = promptString(scanner, "Source DB host", sourceHost)
				sourcePort = promptInt(scanner, "Source DB port", sourcePort, 3306)
				adminUser = promptString(scanner, "Admin user (for provisioning)", firstNonEmpty(adminUser, "admin"))
				adminPassword = promptPassword(scanner, "Admin password")
			}
			if sourceHost == "" {
				return fmt.Errorf("source host is required")
			}
			if adminPassword == "" {
				return fmt.Errorf("admin password is required")
			}
			if sourcePort == 0 {
				sourcePort = 3306
			}
			if adminUser == "" {
				adminUser = "admin"
			}
			fmt.Fprintln(setupStdout)

			// --- Host settings ---
			fmt.Fprintln(setupStdout, "-- Host Settings --")
			if !nonInteractive {
				defaultAddr := detectHostname()
				advertiseAddr = promptString(scanner, "Advertise address", firstNonEmpty(advertiseAddr, defaultAddr))
				detectedPool := detectZFSPool()
				zfsPool = promptString(scanner, "ZFS pool name", firstNonEmpty(zfsPool, detectedPool))
				apiPort = promptInt(scanner, "API port", apiPort, 8400)
				portRangeStart = promptInt(scanner, "Branch port range start", portRangeStart, 4001)
				portRangeEnd = promptInt(scanner, "Branch port range end", portRangeEnd, 4050)
				dataDir = promptString(scanner, "Data directory", firstNonEmpty(dataDir, "/var/lib/mitosis"))
			} else {
				if advertiseAddr == "" {
					advertiseAddr = detectHostname()
				}
				if zfsPool == "" {
					zfsPool = detectZFSPool()
				}
				if apiPort == 0 {
					apiPort = 8400
				}
				if portRangeStart == 0 {
					portRangeStart = 4001
				}
				if portRangeEnd == 0 {
					portRangeEnd = 4050
				}
				if dataDir == "" {
					dataDir = "/var/lib/mitosis"
				}
			}

			if zfsPool == "" {
				return fmt.Errorf("ZFS pool name is required (none detected; install ZFS and create a pool first)")
			}
			fmt.Fprintln(setupStdout)

			// --- Prerequisite checks ---
			fmt.Fprintln(setupStdout, "-- Checking Prerequisites --")
			prereqFailed := false

			if !checkPrereq("Docker", "docker", "info") {
				fmt.Fprintln(setupStderr, "  Fix: Install Docker - https://docs.docker.com/get-docker/")
				prereqFailed = true
			}
			if !checkPrereq("ZFS", "zfs", "version") {
				fmt.Fprintln(setupStderr, "  Fix: Install ZFS - https://openzfs.github.io/openzfs-docs/Getting%20Started/index.html")
				prereqFailed = true
			}
			if !checkPrereqWhich("mydumper") {
				fmt.Fprintln(setupStderr, "  Fix: Install mydumper - https://github.com/mydumper/mydumper")
				prereqFailed = true
			}
			if !checkPrereqDial(sourceHost, sourcePort) {
				fmt.Fprintf(setupStderr, "  [FAIL] Cannot reach source DB at %s:%d\n", sourceHost, sourcePort)
				fmt.Fprintln(setupStderr, "  Fix: Check host, port, firewall rules, and security groups")
				prereqFailed = true
			} else {
				fmt.Fprintf(setupStdout, "  [OK]   Source DB reachable at %s:%d\n", sourceHost, sourcePort)
			}

			if prereqFailed {
				return fmt.Errorf("prerequisite checks failed; fix the issues above and re-run mitosis setup")
			}
			fmt.Fprintln(setupStdout)

			// --- Provision source database users ---
			fmt.Fprintln(setupStdout, "-- Provisioning Source Database Users --")
			provisioner := &setup.Provisioner{
				Host:     sourceHost,
				Port:     sourcePort,
				User:     adminUser,
				Password: adminPassword,
				Output:   setupStderr,
			}

			// Check if users already exist
			recreateDump := false
			recreateRepl := false

			dumpExists, err := provisioner.CheckUserExists("mitosis_dump")
			if err != nil {
				return fmt.Errorf("check dump user: %w", err)
			}
			replExists, err := provisioner.CheckUserExists("mitosis_repl")
			if err != nil {
				return fmt.Errorf("check repl user: %w", err)
			}

			if dumpExists || replExists {
				if dumpExists {
					fmt.Fprintln(setupStdout, "  User 'mitosis_dump' already exists.")
				}
				if replExists {
					fmt.Fprintln(setupStdout, "  User 'mitosis_repl' already exists.")
				}

				if !nonInteractive {
					answer := promptString(scanner, "Recreate existing users? (y/N)", "N")
					if strings.ToLower(answer) == "y" || strings.ToLower(answer) == "yes" {
						recreateDump = dumpExists
						recreateRepl = replExists
					} else {
						return fmt.Errorf("existing users found; pass credentials via flags or recreate")
					}
				} else {
					// In non-interactive mode, recreate by default
					recreateDump = dumpExists
					recreateRepl = replExists
				}
			}

			// If either needs recreation, we recreate both for consistency
			recreate := recreateDump || recreateRepl
			result, err := provisioner.ProvisionUsers(recreate)
			if err != nil {
				return fmt.Errorf("provision users: %w", err)
			}
			fmt.Fprintf(setupStdout, "  Created user: %s\n", result.DumpUser)
			fmt.Fprintf(setupStdout, "  Created user: %s\n", result.ReplUser)
			fmt.Fprintln(setupStdout)

			// --- Team defaults ---
			fmt.Fprintln(setupStdout, "-- Team Connection Defaults --")
			if !nonInteractive {
				fmt.Fprintln(setupStdout, "How will developers connect to branches?")
				fmt.Fprintln(setupStdout, "  a) Directly (VPC/VPN)")
				fmt.Fprintln(setupStdout, "  b) Via SSH tunnel")
				choice := promptString(scanner, "Choose [a/b]", "a")
				if strings.ToLower(choice) == "b" {
					connectMode = "tunnel"
					sshUser = promptString(scanner, "SSH bastion user", sshUser)
					sshHost = promptString(scanner, "SSH bastion host", sshHost)
				} else {
					connectMode = "direct"
				}
			} else {
				if connectMode == "" {
					connectMode = "direct"
				}
			}
			fmt.Fprintln(setupStdout)

			// --- Generate API token ---
			fmt.Fprintln(setupStdout, "-- Generating Credentials --")
			apiToken, err := auth.GenerateToken()
			if err != nil {
				return fmt.Errorf("generate API token: %w", err)
			}
			fmt.Fprintln(setupStdout, "  API token generated")

			// --- Generate TLS certificates ---
			tlsDir := filepath.Join(dataDir, "tls")
			if err := mitls.GenerateSelfSignedCerts(tlsDir, advertiseAddr); err != nil {
				return fmt.Errorf("generate TLS certificates: %w", err)
			}
			fmt.Fprintf(setupStdout, "  TLS certificates generated in %s\n", tlsDir)

			// --- Write env file ---
			envFile := filepath.Join(dataDir, "mitosis.env")
			envContent := fmt.Sprintf("MITOSIS_DUMP_PASSWORD=%s\nMITOSIS_REPL_PASSWORD=%s\nMITOSIS_API_TOKEN=%s\n",
				result.DumpPassword, result.ReplPassword, apiToken)

			if err := os.MkdirAll(dataDir, 0755); err != nil {
				return fmt.Errorf("create data directory: %w", err)
			}
			if err := os.WriteFile(envFile, []byte(envContent), 0600); err != nil {
				return fmt.Errorf("write env file: %w", err)
			}
			fmt.Fprintf(setupStdout, "  Secrets written to %s\n", envFile)

			// --- Write server config ---
			configFile := filepath.Join(dataDir, "server.yaml")
			configContent := generateServerConfig(
				sourceHost, sourcePort, advertiseAddr, zfsPool,
				apiPort, portRangeStart, portRangeEnd, dataDir,
				connectMode, sshUser, sshHost,
			)
			if err := os.WriteFile(configFile, []byte(configContent), 0600); err != nil {
				return fmt.Errorf("write server config: %w", err)
			}
			fmt.Fprintf(setupStdout, "  Config written to %s\n", configFile)
			fmt.Fprintln(setupStdout)

			// --- Systemd unit ---
			fmt.Fprintln(setupStdout, "-- Systemd Service --")
			unitContent := setup.GenerateSystemdUnit(dataDir)
			unitPath := "/etc/systemd/system/mitosis.service"
			wroteUnit := false

			writeUnit := false
			if !nonInteractive {
				answer := promptString(scanner, fmt.Sprintf("Write systemd unit to %s? (y/N)", unitPath), "y")
				writeUnit = strings.ToLower(answer) == "y" || strings.ToLower(answer) == "yes"
			} else {
				writeUnit = true
			}

			if writeUnit {
				if err := os.WriteFile(unitPath, []byte(unitContent), 0644); err != nil {
					fmt.Fprintf(setupStderr, "  Warning: could not write %s: %v\n", unitPath, err)
					fmt.Fprintf(setupStderr, "  You can manually create it with the following content:\n\n%s\n", unitContent)
				} else {
					wroteUnit = true
					fmt.Fprintf(setupStdout, "  Systemd unit written to %s\n", unitPath)
					fmt.Fprintln(setupStdout, "  Enable and start with:")
					fmt.Fprintln(setupStdout, "    sudo systemctl daemon-reload")
					fmt.Fprintln(setupStdout, "    sudo systemctl enable --now mitosis")
				}
			} else {
				fmt.Fprintln(setupStdout, "  Skipped. You can start the daemon manually with:")
				fmt.Fprintf(setupStdout, "    mitosis daemon --config %s\n", configFile)
			}
			fmt.Fprintln(setupStdout)

			// --- Summary ---
			caCertPath := filepath.Join(tlsDir, "ca.pem")
			fmt.Fprintln(setupStdout, "=== Setup Complete ===")
			fmt.Fprintln(setupStdout)
			fmt.Fprintf(setupStdout, "  Config file:   %s\n", configFile)
			fmt.Fprintf(setupStdout, "  API URL:       https://%s:%d\n", advertiseAddr, apiPort)
			fmt.Fprintf(setupStdout, "  API token:     %s\n", apiToken)
			fmt.Fprintf(setupStdout, "  CA cert:       %s\n", caCertPath)
			fmt.Fprintln(setupStdout)
			fmt.Fprintln(setupStdout, "  Team connection:")
			if connectMode == "tunnel" {
				fmt.Fprintln(setupStdout, "    Mode:     tunnel")
				fmt.Fprintf(setupStdout, "    SSH user: %s\n", sshUser)
				fmt.Fprintf(setupStdout, "    SSH host: %s\n", sshHost)
			} else {
				fmt.Fprintln(setupStdout, "    Mode: direct")
				fmt.Fprintf(setupStdout, "    Host: %s\n", advertiseAddr)
			}
			fmt.Fprintln(setupStdout)
			fmt.Fprintln(setupStdout, "  Next step:")
			fmt.Fprintln(setupStdout, "    mitosis sync init")

			if jsonOut {
				summary := &setupResult{
					ConfigFile:         configFile,
					APIURL:             fmt.Sprintf("https://%s:%d", advertiseAddr, apiPort),
					APIToken:           apiToken,
					CACert:             caCertPath,
					EnvFile:            envFile,
					SystemdUnitPath:    unitPath,
					SystemdUnitWritten: wroteUnit,
					NextStep:           "mitosis sync init",
					TeamConnection: setupConnectionInfo{
						Mode:    connectMode,
						Host:    advertiseAddr,
						SSHUser: sshUser,
						SSHHost: sshHost,
					},
				}
				if connectMode != "tunnel" {
					summary.TeamConnection.SSHUser = ""
					summary.TeamConnection.SSHHost = ""
				}
				return emitJSON(cmd.OutOrStdout(), summary)
			}
			if quietOut {
				return nil
			}

			return nil
		},
	}

	cmd.Flags().BoolVar(&nonInteractive, "non-interactive", false, "skip interactive prompts (use flags for all values)")
	cmd.Flags().StringVar(&sourceHost, "source-host", "", "source database host")
	cmd.Flags().IntVar(&sourcePort, "source-port", 0, "source database port (default: 3306)")
	cmd.Flags().StringVar(&adminUser, "admin-user", "", "admin user for provisioning (default: admin)")
	cmd.Flags().StringVar(&adminPassword, "admin-password", "", "admin password for provisioning")
	cmd.Flags().StringVar(&advertiseAddr, "advertise-address", "", "address advertised to clients (auto-detected if empty)")
	cmd.Flags().StringVar(&zfsPool, "zfs-pool", "", "ZFS pool name (auto-detected if single pool)")
	cmd.Flags().IntVar(&apiPort, "api-port", 0, "API port (default: 8400)")
	cmd.Flags().IntVar(&portRangeStart, "port-range-start", 0, "branch port range start (default: 4001)")
	cmd.Flags().IntVar(&portRangeEnd, "port-range-end", 0, "branch port range end (default: 4050)")
	cmd.Flags().StringVar(&dataDir, "data-dir", "", "data directory (default: /var/lib/mitosis)")
	cmd.Flags().StringVar(&connectMode, "connect-mode", "", "team connect mode: direct or tunnel (default: direct)")
	cmd.Flags().StringVar(&sshUser, "ssh-user", "", "SSH bastion user (for tunnel mode)")
	cmd.Flags().StringVar(&sshHost, "ssh-host", "", "SSH bastion host (for tunnel mode)")
	cmd.Flags().BoolVar(&provisionSourceUsers, "provision-source-users", false, "explicitly allow the legacy wizard to create or recreate source users")

	return cmd
}

// promptString displays a prompt with an optional default and reads a line from
// the scanner. If the user presses Enter without typing, the default is used.
func promptString(scanner *bufio.Scanner, label, defaultVal string) string {
	if defaultVal != "" {
		fmt.Fprintf(setupStdout, "  %s [%s]: ", label, defaultVal)
	} else {
		fmt.Fprintf(setupStdout, "  %s: ", label)
	}
	if scanner.Scan() {
		val := strings.TrimSpace(scanner.Text())
		if val != "" {
			return val
		}
	}
	return defaultVal
}

// promptInt is like promptString but for integer values.
func promptInt(scanner *bufio.Scanner, label string, flagVal, defaultVal int) int {
	effective := defaultVal
	if flagVal != 0 {
		effective = flagVal
	}
	fmt.Fprintf(setupStdout, "  %s [%d]: ", label, effective)
	if scanner.Scan() {
		val := strings.TrimSpace(scanner.Text())
		if val != "" {
			if n, err := strconv.Atoi(val); err == nil {
				return n
			}
		}
	}
	return effective
}

// promptPassword reads a password without echoing (best-effort: we just print
// a note; full terminal raw mode would require a dependency).
func promptPassword(scanner *bufio.Scanner, label string) string {
	fmt.Fprintf(setupStdout, "  %s (input will be visible): ", label)
	if scanner.Scan() {
		return strings.TrimSpace(scanner.Text())
	}
	return ""
}

// firstNonEmpty returns the first non-empty string from the arguments.
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// detectHostname attempts to detect the hostname of the current machine.
func detectHostname() string {
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	return h
}

// detectZFSPool attempts to detect a ZFS pool by running `zpool list -Ho name`.
// If exactly one pool is found, it returns that name. Otherwise returns "".
func detectZFSPool() string {
	cmd := exec.Command("zpool", "list", "-Ho", "name")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 1 && lines[0] != "" {
		return strings.TrimSpace(lines[0])
	}
	return ""
}

// checkPrereq runs a command and prints pass/fail.
func checkPrereq(name, bin string, args ...string) bool {
	cmd := exec.Command(bin, args...)
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(setupStderr, "  [FAIL] %s\n", name)
		return false
	}
	fmt.Fprintf(setupStdout, "  [OK]   %s\n", name)
	return true
}

// checkPrereqWhich checks if a binary is in PATH.
func checkPrereqWhich(name string) bool {
	_, err := exec.LookPath(name)
	if err != nil {
		fmt.Fprintf(setupStderr, "  [FAIL] %s not found in PATH\n", name)
		return false
	}
	fmt.Fprintf(setupStdout, "  [OK]   %s\n", name)
	return true
}

// checkPrereqDial tests TCP connectivity to host:port with a 5s timeout.
func checkPrereqDial(host string, port int) bool {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// generateServerConfig produces a complete server.yaml with real values.
// Secrets are referenced via env: directives pointing to the mitosis.env file.
func generateServerConfig(
	sourceHost string, sourcePort int,
	advertiseAddr, zfsPool string,
	apiPort, portStart, portEnd int,
	dataDir, connectMode, sshUser, sshHost string,
) string {
	var b strings.Builder

	b.WriteString("# mitosis server configuration\n")
	b.WriteString("# Generated by: mitosis setup\n")
	b.WriteString("\n")

	b.WriteString("connector:\n")
	b.WriteString("  type: \"mysql\"\n")
	b.WriteString("\n")

	b.WriteString("source:\n")
	b.WriteString(fmt.Sprintf("  host: %q\n", sourceHost))
	b.WriteString(fmt.Sprintf("  port: %d\n", sourcePort))
	b.WriteString("  version: \"8.0\"\n")
	b.WriteString("  dump_user: \"mitosis_dump\"\n")
	b.WriteString("  dump_password:\n")
	b.WriteString("    env: \"MITOSIS_DUMP_PASSWORD\"\n")
	b.WriteString("  replication_user: \"mitosis_repl\"\n")
	b.WriteString("  replication_password:\n")
	b.WriteString("    env: \"MITOSIS_REPL_PASSWORD\"\n")
	b.WriteString("\n")

	b.WriteString("host:\n")
	b.WriteString(fmt.Sprintf("  zfs_pool: %q\n", zfsPool))
	b.WriteString(fmt.Sprintf("  zfs_dataset: %q\n", zfsPool+"/base"))
	b.WriteString(fmt.Sprintf("  branch_dataset_prefix: %q\n", zfsPool+"/branches"))
	b.WriteString(fmt.Sprintf("  data_dir: %q\n", filepath.Join(dataDir, "base")))
	b.WriteString(fmt.Sprintf("  branch_dir: %q\n", filepath.Join(dataDir, "branches")))
	b.WriteString(fmt.Sprintf("  dump_dir: %q\n", filepath.Join(dataDir, "dump")))
	b.WriteString(fmt.Sprintf("  advertise_address: %q\n", advertiseAddr))
	b.WriteString("\n")

	b.WriteString("branches:\n")
	b.WriteString(fmt.Sprintf("  port_range_start: %d\n", portStart))
	b.WriteString(fmt.Sprintf("  port_range_end: %d\n", portEnd))
	b.WriteString("  idle_timeout_minutes: 60\n")
	b.WriteString("  max_branches: 20\n")
	b.WriteString("  default_zfs_quota: \"10G\"\n")
	b.WriteString("\n")

	b.WriteString("docker:\n")
	b.WriteString("  image: \"mysql:8.0\"\n")
	b.WriteString("  network: \"mitosis-net\"\n")
	b.WriteString("\n")

	b.WriteString("api:\n")
	b.WriteString(fmt.Sprintf("  listen: \"0.0.0.0:%d\"\n", apiPort))
	b.WriteString("  token:\n")
	b.WriteString("    env: \"MITOSIS_API_TOKEN\"\n")
	b.WriteString("  tls:\n")
	b.WriteString("    mode: \"self_signed\"\n")
	b.WriteString(fmt.Sprintf("    cert_file: %q\n", filepath.Join(dataDir, "tls", "server.crt")))
	b.WriteString(fmt.Sprintf("    key_file: %q\n", filepath.Join(dataDir, "tls", "server.key")))
	b.WriteString("\n")

	b.WriteString("sync:\n")
	b.WriteString("  parallelism: 4\n")
	b.WriteString("  snapshot_interval_minutes: 30\n")
	b.WriteString("  snapshot_retention: 5\n")
	b.WriteString("  long_query_guard_seconds: 300\n")
	b.WriteString("\n")

	b.WriteString("metrics:\n")
	b.WriteString("  enabled: true\n")
	b.WriteString("  listen: \"127.0.0.1:9100\"\n")
	b.WriteString("\n")

	b.WriteString("team_defaults:\n")
	b.WriteString(fmt.Sprintf("  connect_mode: %q\n", connectMode))
	if connectMode == "tunnel" {
		b.WriteString(fmt.Sprintf("  connect_host: %q\n", advertiseAddr))
		b.WriteString(fmt.Sprintf("  ssh_user: %q\n", sshUser))
		b.WriteString(fmt.Sprintf("  ssh_host: %q\n", sshHost))
	} else {
		b.WriteString(fmt.Sprintf("  connect_host: %q\n", advertiseAddr))
	}

	return b.String()
}
