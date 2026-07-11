package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/butterball04/mitosis/internal/setup"
	"github.com/spf13/cobra"
)

func adminHostCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "host",
		Short: "Initialize the private branch host",
		Example: strings.TrimSpace(`
  mitosis admin host init
  mitosis admin host install-service
`),
	}
	cmd.AddCommand(hostInitCmd(), hostInstallServiceCmd())
	return cmd
}

func hostInitCmd() *cobra.Command {
	var dataDir string
	var force bool
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Generate host configuration and API TLS certificates",
		Example: strings.TrimSpace(`
  sudo mitosis admin host init --data-dir /var/lib/mitosis
`),
		RunE: func(cmd *cobra.Command, args []string) error {
			result, err := runInitServer(dataDir, force)
			if err != nil {
				return err
			}
			result.NextSteps = []string{
				"Run: mitosis admin source grants --host-pattern <approved-host-scope>",
				"Run read-only preflight for the dump and replication identities",
				fmt.Sprintf("Configure secret references: mitosis --config %s admin source configure ...", result.ConfigPath),
			}
			if jsonOut {
				return emitJSON(cmd.OutOrStdout(), result)
			}
			if !quietOut {
				printInitResult(cmd.OutOrStdout(), result)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&dataDir, "data-dir", "/var/lib/mitosis", "host configuration directory")
	cmd.Flags().BoolVar(&force, "force", false, "replace an existing host configuration template")
	return cmd
}

func hostInstallServiceCmd() *cobra.Command {
	var dataDir, unitPath string
	cmd := &cobra.Command{
		Use:   "install-service",
		Short: "Install the Mitosis systemd unit without starting it",
		Example: strings.TrimSpace(`
  sudo mitosis admin host install-service --data-dir /var/lib/mitosis
  sudo systemctl daemon-reload && sudo systemctl enable --now mitosis
`),
		RunE: func(cmd *cobra.Command, args []string) error {
			if dataDir == "" || unitPath == "" {
				return fmt.Errorf("--data-dir and --unit-path are required")
			}
			if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
				return fmt.Errorf("create systemd directory: %w", err)
			}
			if err := os.WriteFile(unitPath, []byte(setup.GenerateSystemdUnit(dataDir)), 0o644); err != nil {
				return fmt.Errorf("write systemd unit: %w", err)
			}
			result := map[string]any{"installed": true, "started": false, "unit_path": unitPath}
			if jsonOut {
				return emitJSON(cmd.OutOrStdout(), result)
			}
			if !quietOut {
				fmt.Fprintf(cmd.OutOrStdout(), "Systemd unit written to %s\n", unitPath)
				fmt.Fprintln(cmd.OutOrStdout(), "Not started. Review the config, then run:")
				fmt.Fprintln(cmd.OutOrStdout(), "  sudo systemctl daemon-reload")
				fmt.Fprintln(cmd.OutOrStdout(), "  sudo systemctl enable --now mitosis")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&dataDir, "data-dir", "/var/lib/mitosis", "host configuration directory")
	cmd.Flags().StringVar(&unitPath, "unit-path", "/etc/systemd/system/mitosis.service", "systemd unit output path")
	return cmd
}
