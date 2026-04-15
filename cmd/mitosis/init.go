package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/butterball04/mitosis/internal/config"
	mitls "github.com/butterball04/mitosis/internal/tls"
	"github.com/spf13/cobra"
)

func initCmd() *cobra.Command {
	var (
		server  bool
		force   bool
		dataDir string
		initAPI string
		caCert  string
	)

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Initialize a mitosis configuration file",
		Long: `Write a starter configuration file for mitosis.

By default, writes a client config to ~/.mitosis/config.yaml.
With --server, writes a server config to /var/lib/mitosis/server.yaml (or --data-dir override).

Existing files are not overwritten unless --force is passed.`,
		Example: strings.TrimSpace(`
  mitosis init
  mitosis init --server
  mitosis init --server --data-dir /var/lib/mitosis --force
`),
		RunE: func(cmd *cobra.Command, args []string) error {
			var (
				result *initResult
				err    error
			)
			if server {
				result, err = runInitServer(dataDir, force)
			} else {
				result, err = runInitClient(initAPI, caCert, force)
			}
			if err != nil {
				return err
			}

			if jsonOut {
				return emitJSON(cmd.OutOrStdout(), result)
			}
			if quietOut {
				return nil
			}

			printInitResult(cmd.OutOrStdout(), result)
			return nil
		},
	}

	cmd.Flags().BoolVar(&server, "server", false, "write server config instead of client config")
	cmd.Flags().BoolVar(&force, "force", false, "overwrite existing config file")
	cmd.Flags().StringVar(&dataDir, "data-dir", "", "server data directory (default: /var/lib/mitosis)")
	cmd.Flags().StringVar(&initAPI, "api-url", "", "API URL for client config (default: https://localhost:8400)")
	cmd.Flags().StringVar(&caCert, "ca-cert", "", "path to CA certificate for TLS verification")

	return cmd
}

type initResult struct {
	Mode          string              `json:"mode"`
	ConfigPath    string              `json:"config_path"`
	TLSDir        string              `json:"tls_dir,omitempty"`
	CACert        string              `json:"ca_cert,omitempty"`
	NextSteps     []string            `json:"next_steps"`
	Prerequisites []prerequisiteCheck `json:"prerequisites,omitempty"`
}

type prerequisiteCheck struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

func runInitClient(apiURL, caCert string, force bool) (*initResult, error) {
	path := config.ResolveClientConfigPath("")

	if !force {
		if fileExists(path) {
			return nil, fmt.Errorf("config file already exists: %s\nUse --force to overwrite", path)
		}
	}

	if err := config.WriteClientConfigTemplate(path, apiURL, caCert); err != nil {
		return nil, fmt.Errorf("write client config: %w", err)
	}

	return &initResult{
		Mode:       "client",
		ConfigPath: path,
		NextSteps: []string{
			"Set MITOSIS_API_TOKEN in your environment",
			fmt.Sprintf("Edit %s to set the API URL", path),
			"Run: mitosis status",
		},
	}, nil
}

func runInitServer(dataDir string, force bool) (*initResult, error) {
	var path string
	if dataDir != "" {
		path = filepath.Join(dataDir, "server.yaml")
	} else {
		path = config.ResolveServerConfigPath("")
	}

	if !force {
		if fileExists(path) {
			return nil, fmt.Errorf("config file already exists: %s\nUse --force to overwrite", path)
		}
	}

	if err := config.WriteServerConfigTemplate(path); err != nil {
		return nil, fmt.Errorf("write server config: %w", err)
	}

	// Generate self-signed TLS certificates (default mode is self_signed)
	tlsDir := filepath.Join(filepath.Dir(path), "tls")
	if err := mitls.GenerateSelfSignedCerts(tlsDir); err != nil {
		return nil, fmt.Errorf("generate TLS certificates: %w", err)
	}

	// Run validation checks as warnings only
	checks := runPrerequisiteChecks()

	return &initResult{
		Mode:          "server",
		ConfigPath:    path,
		TLSDir:        tlsDir,
		CACert:        filepath.Join(tlsDir, "ca.pem"),
		Prerequisites: checks,
		NextSteps: []string{
			fmt.Sprintf("Edit %s with your source database details", path),
			"Set environment variables: MITOSIS_DUMP_PASSWORD, MITOSIS_REPL_PASSWORD, MITOSIS_API_TOKEN",
			"Run: mitosis daemon",
		},
	}, nil
}

// runPrerequisiteChecks runs non-blocking validation checks.
func runPrerequisiteChecks() []prerequisiteCheck {
	checks := []struct {
		name    string
		checkFn func() bool
	}{
		{"Docker", checkDocker},
		{"ZFS", checkZFS},
		{"mysqldump", checkCommand("mysqldump")},
		{"mysql client", checkCommand("mysql")},
	}

	results := make([]prerequisiteCheck, 0, len(checks))
	for _, c := range checks {
		if c.checkFn() {
			results = append(results, prerequisiteCheck{Name: c.name, Status: "ok", Message: "available"})
		} else {
			results = append(results, prerequisiteCheck{Name: c.name, Status: "warn", Message: "not found"})
		}
	}
	return results
}

func checkDocker() bool {
	cmd := exec.Command("docker", "info")
	cmd.Stdout = nil
	cmd.Stderr = nil
	return cmd.Run() == nil
}

func checkZFS() bool {
	cmd := exec.Command("zfs", "version")
	cmd.Stdout = nil
	cmd.Stderr = nil
	return cmd.Run() == nil
}

func checkCommand(name string) func() bool {
	return func() bool {
		_, err := exec.LookPath(name)
		return err == nil
	}
}

func printInitResult(out io.Writer, result *initResult) {
	switch result.Mode {
	case "client":
		fmt.Fprintf(out, "Client config written to %s\n\n", result.ConfigPath)
	case "server":
		fmt.Fprintf(out, "Server config written to %s\n", result.ConfigPath)
		fmt.Fprintf(out, "TLS certificates generated in %s\n", result.TLSDir)
		fmt.Fprintf(out, "  CA certificate: %s\n", result.CACert)
		fmt.Fprintln(out, "  Copy ca.pem to client machines for TLS verification.")
		fmt.Fprintln(out)
		fmt.Fprintln(out, "Checking prerequisites...")
		for _, check := range result.Prerequisites {
			label := "[ok]"
			if check.Status != "ok" {
				label = "[warn]"
			}
			fmt.Fprintf(out, "  %s %s (%s)\n", label, check.Name, check.Message)
		}
		fmt.Fprintln(out)
	}

	fmt.Fprintln(out, "Next steps:")
	for i, step := range result.NextSteps {
		fmt.Fprintf(out, "  %d. %s\n", i+1, step)
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
