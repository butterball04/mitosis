package main

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/butterball04/mitosis/internal/doctor"
	"github.com/spf13/cobra"
)

func doctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check system dependencies and configuration",
		Long:  "Runs diagnostic checks for Docker, ZFS, mydumper, myloader, and server config. Reports pass/fail with actionable messages. Always exits 0.",
		Example: strings.TrimSpace(`
  mitosis doctor
  mitosis doctor --config /var/lib/mitosis/server.yaml
`),
		RunE: func(cmd *cobra.Command, args []string) error {
			run := execCommand
			result := doctor.RunChecks(run, cfgPath)

			if jsonOut {
				return emitJSON(cmd.OutOrStdout(), result)
			}
			if quietOut {
				return nil
			}

			fmt.Fprintln(cmd.OutOrStdout(), "mitosis doctor")
			fmt.Fprintln(cmd.OutOrStdout(), strings.Repeat("-", 40))

			for _, c := range result.Checks {
				icon := "PASS"
				if c.Status == doctor.StatusFail {
					icon = "FAIL"
				}
				fmt.Fprintf(cmd.OutOrStdout(), "  [%s] %s: %s\n", icon, c.Name, c.Message)
			}

			fmt.Fprintln(cmd.OutOrStdout())
			passCount := 0
			for _, c := range result.Checks {
				if c.Status == doctor.StatusPass {
					passCount++
				}
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%d/%d checks passed\n", passCount, len(result.Checks))

			// Always exit 0 — doctor is a diagnostic tool, not a gate
			return nil
		},
	}
}

// execCommand runs a system command and returns its combined output.
func execCommand(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}
