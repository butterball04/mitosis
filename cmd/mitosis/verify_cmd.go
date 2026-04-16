package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/butterball04/mitosis/internal/verify"
	"github.com/spf13/cobra"
)

func verifyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "verify",
		Short: "Verification workflows",
		Example: strings.TrimSpace(`
  mitosis verify migration ./002_add_email_verified.sql
`),
	}
	cmd.AddCommand(verifyMigrationCmd())
	return cmd
}

func verifyMigrationCmd() *cobra.Command {
	var (
		migrationTool string
		keep          bool
	)

	cmd := &cobra.Command{
		Use:   "migration <file>",
		Short: "Verify a migration on an ephemeral branch",
		Example: strings.TrimSpace(`
  mitosis verify migration ./002_add_email_verified.sql
  mitosis verify migration - < migration.sql
`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !supportedMigrationTool(migrationTool) {
				return &cliError{
					Message: fmt.Sprintf("unsupported migration tool %q", migrationTool),
					Hint:    "use one of: raw, flyway, liquibase, goose",
				}
			}

			sql, displayName, err := readMigrationSQL(cmd, args[0])
			if err != nil {
				return err
			}

			c, err := getClient()
			if err != nil {
				return err
			}

			result, err := c.VerifyMigration(verify.MigrationRequest{
				SQL:  sql,
				Tool: migrationTool,
				Keep: keep,
				File: displayName,
			})
			if err != nil {
				return err
			}

			if jsonOut {
				if err := emitJSON(cmd.OutOrStdout(), result); err != nil {
					return err
				}
				return verifyExitError(result)
			}
			if quietOut {
				return verifyExitError(result)
			}

			renderMigrationResult(cmd.OutOrStdout(), displayName, result, keep)
			return verifyExitError(result)
		},
	}
	cmd.Flags().StringVar(&migrationTool, "migration-tool", "raw", "migration tool format: raw, flyway, liquibase, goose")
	cmd.Flags().BoolVar(&keep, "keep", false, "keep the ephemeral branch after verification")
	return cmd
}

func supportedMigrationTool(tool string) bool {
	switch tool {
	case "", "raw", "flyway", "liquibase", "goose":
		return true
	default:
		return false
	}
}

func readMigrationSQL(cmd *cobra.Command, path string) (sql string, displayName string, err error) {
	if path == "-" {
		data, readErr := io.ReadAll(cmd.InOrStdin())
		if readErr != nil {
			return "", "", &cliError{
				Message: "failed to read migration SQL from stdin",
				Hint:    "pipe SQL into the command or provide a file path",
				Err:     readErr,
			}
		}
		sql = string(data)
		displayName = "stdin"
	} else {
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return "", "", &cliError{
				Message: fmt.Sprintf("failed to read migration file %q", path),
				Hint:    "check the file path and permissions, then retry",
				Err:     readErr,
			}
		}
		sql = string(data)
		displayName = filepath.Base(path)
	}

	if strings.TrimSpace(sql) == "" {
		return "", "", &cliError{
			Message: "migration SQL is empty",
			Hint:    "provide a file or stdin input containing at least one SQL statement",
		}
	}

	return sql, displayName, nil
}

func renderMigrationResult(out io.Writer, displayName string, result *verify.MigrationResult, keep bool) {
	fmt.Fprintf(out, "Verifying migration: %s\n\n", displayName)
	fmt.Fprintln(out, "  Creating ephemeral branch... done")
	if result != nil && result.Error != "" && result.SchemaDiff == nil {
		fmt.Fprintln(out, "  Applying migration...       failed")
		fmt.Fprintln(out, "  Analyzing changes...        skipped")
	} else {
		fmt.Fprintln(out, "  Applying migration...       done")
		fmt.Fprintln(out, "  Analyzing changes...        done")
	}

	fmt.Fprintf(out, "\nResult: %s\n", verifyResultLabel(result))
	if result == nil {
		return
	}

	fmt.Fprintf(out, "\n  Duration:    %s\n", formatDurationMS(result.DurationMS))
	fmt.Fprintf(out, "  Statements:  %d\n", result.Statements)
	if strings.TrimSpace(result.Error) != "" {
		fmt.Fprintf(out, "  Error:       %s\n", result.Error)
	}

	if result.SchemaDiff != nil {
		fmt.Fprintln(out, "\n  Schema diff:")
		renderSchemaChanges(out, result.SchemaDiff.SchemaChanges, "    ")
		if len(result.SchemaDiff.RowDeltas) > 0 {
			fmt.Fprintln(out, "\n  Row deltas:")
			renderRowDeltas(out, result.SchemaDiff.RowDeltas, "    ", false)
		}
	}

	if len(result.Risks) > 0 {
		fmt.Fprintln(out, "\n  Risk analysis:")
		for _, risk := range result.Risks {
			fmt.Fprintf(out, "    %s -> %s (%s)\n", risk.Statement, strings.ToUpper(risk.Risk), risk.Reason)
		}
	}

	if len(result.Warnings) > 0 {
		fmt.Fprintln(out, "\n  Warnings:")
		for _, warning := range result.Warnings {
			fmt.Fprintf(out, "    %s\n", warning)
		}
	}

	renderPerformanceCaveat(out, firstNonEmpty(strings.TrimSpace(result.Caveat), verify.PerformanceCaveat))

	if keep {
		fmt.Fprintln(out, "\n  Keeping ephemeral branch for debugging.")
	} else {
		fmt.Fprintln(out, "\n  Cleaning up ephemeral branch... done")
	}
}

func verifyResultLabel(result *verify.MigrationResult) string {
	if result == nil {
		return "FAIL"
	}
	switch result.Result {
	case "pass_with_warnings":
		return "PASS WITH WARNINGS"
	case "fail":
		return "FAIL"
	default:
		return "PASS"
	}
}

func renderPerformanceCaveat(out io.Writer, caveat string) {
	const splitMarker = ". "
	if caveat == "" {
		return
	}

	parts := strings.SplitN(caveat, splitMarker, 2)
	if len(parts) == 2 {
		fmt.Fprintf(out, "\n  Note: %s.\n", strings.TrimSuffix(parts[0], "."))
		fmt.Fprintf(out, "  %s\n", parts[1])
		return
	}

	fmt.Fprintf(out, "\n  Note: %s\n", caveat)
}

func formatDurationMS(durationMS int64) string {
	if durationMS <= 0 {
		return "0s"
	}
	return (time.Duration(durationMS) * time.Millisecond).Round(100 * time.Millisecond).String()
}

func verifyExitError(result *verify.MigrationResult) error {
	code := verifyResultExitCode(result)
	if code == 0 {
		return nil
	}
	return &exitCodeError{Code: code, Silent: true}
}

func verifyResultExitCode(result *verify.MigrationResult) int {
	if result == nil {
		return 1
	}
	if result.Result == "fail" || result.RiskSummary == verify.RiskDanger {
		return 1
	}
	if result.Result == "pass_with_warnings" || result.RiskSummary == verify.RiskCaution {
		return 2
	}
	return 0
}
