package main

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/butterball04/mitosis/internal/client"
	"github.com/butterball04/mitosis/internal/diff"
	"github.com/spf13/cobra"
)

func diffCmd() *cobra.Command {
	var (
		tables     string
		schemaOnly bool
	)

	cmd := &cobra.Command{
		Use:   "diff <name>",
		Short: "Compare a branch to its base snapshot",
		Example: strings.TrimSpace(`
  mitosis diff dev-feature
  mitosis diff dev-feature --tables users,orders
  mitosis diff dev-feature --schema-only
`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := getClient()
			if err != nil {
				return err
			}

			result, err := c.DiffBranch(args[0], splitCommaList(tables), schemaOnly)
			if err != nil {
				return err
			}

			if jsonOut {
				return emitJSON(cmd.OutOrStdout(), result)
			}
			if quietOut {
				return nil
			}

			renderDiffResult(cmd.OutOrStdout(), result, diffFreshnessWarning(c, result), schemaOnly)
			return nil
		},
	}
	cmd.Flags().StringVar(&tables, "tables", "", "limit diff to specific tables (comma-separated)")
	cmd.Flags().BoolVar(&schemaOnly, "schema-only", false, "skip row count deltas")
	return cmd
}

func splitCommaList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		name := strings.TrimSpace(part)
		if name != "" {
			result = append(result, name)
		}
	}
	return result
}

func diffFreshnessWarning(c *client.Client, result *diff.Result) string {
	if c == nil || result == nil || result.SnapshotAgeSeconds <= 0 {
		return ""
	}

	thresholdMinutes := 30.0
	status, err := c.GetStatus()
	if err == nil {
		if value, ok := numberValue(status["snapshot_interval_minutes"]); ok && value > 0 {
			thresholdMinutes = value
		}
	}

	if result.SnapshotAgeSeconds > int64(thresholdMinutes*60*3) {
		return fmt.Sprintf("Snapshot is %s old. Diff may not reflect recent production changes.", formatAgeSeconds(result.SnapshotAgeSeconds))
	}
	return ""
}

func renderDiffResult(out io.Writer, result *diff.Result, freshnessWarning string, schemaOnly bool) {
	if result == nil {
		fmt.Fprintln(out, "No diff result returned.")
		return
	}

	fmt.Fprintf(out, "Branch %q vs %s\n", result.Branch, firstNonEmpty(result.BaseSnapshot, "unknown"))
	if freshnessWarning != "" {
		fmt.Fprintf(out, "\nWarning: %s\n", freshnessWarning)
	}

	fmt.Fprintln(out, "\nSchema changes:")
	renderSchemaChanges(out, result.SchemaChanges, "  ")

	if !schemaOnly {
		fmt.Fprintln(out, "\nRow deltas:")
		renderRowDeltas(out, result.RowDeltas, "  ", true)
	}

	if result.SnapshotAgeSeconds > 0 {
		fmt.Fprintf(out, "\nSnapshot age: %s (%s)\n", formatAgeSeconds(result.SnapshotAgeSeconds), firstNonEmpty(result.BaseSnapshot, "unknown"))
	} else {
		fmt.Fprintf(out, "\nSnapshot age: unknown (%s)\n", firstNonEmpty(result.BaseSnapshot, "unknown"))
	}
}

func renderSchemaChanges(out io.Writer, changes []diff.TableDiff, indent string) {
	if len(changes) == 0 {
		fmt.Fprintf(out, "%s(no changes)\n", indent)
		return
	}

	for i, tableChange := range changes {
		fmt.Fprintf(out, "%s%s\n", indent, tableChange.Table)
		if len(tableChange.Changes) == 0 {
			fmt.Fprintf(out, "%s  (no changes)\n", indent)
		} else {
			for _, change := range tableChange.Changes {
				fmt.Fprintf(out, "%s  %s %s\n", indent, schemaChangeMarker(change.Type), renderSchemaChange(change))
			}
		}
		if i < len(changes)-1 {
			fmt.Fprintln(out)
		}
	}
}

func renderRowDeltas(out io.Writer, deltas []diff.TableRowDelta, indent string, includeEstimateNote bool) {
	if len(deltas) == 0 {
		fmt.Fprintf(out, "%s(no row changes detected)\n", indent)
		if includeEstimateNote {
			fmt.Fprintf(out, "\n%sNote: Row counts are approximate InnoDB estimates (TABLE_ROWS).\n", indent)
		}
		return
	}

	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "%sTABLE\tINSERTS\tUPDATES\tDELETES\n", indent)
	for _, delta := range deltas {
		fmt.Fprintf(w, "%s%s\t%d\t%d\t%d\n", indent, delta.Table, delta.Inserts, delta.Updates, delta.Deletes)
	}
	_ = w.Flush()

	if includeEstimateNote {
		fmt.Fprintf(out, "\n%sNote: Row counts are approximate InnoDB estimates (TABLE_ROWS).\n", indent)
	}
}

func schemaChangeMarker(changeType string) string {
	switch {
	case strings.HasPrefix(changeType, "drop_"):
		return "-"
	default:
		return "+"
	}
}

func renderSchemaChange(change diff.SchemaChange) string {
	switch change.Type {
	case "add_column":
		return fmt.Sprintf("ADD COLUMN %s %s", change.Column, strings.TrimSpace(change.Definition))
	case "drop_column":
		return fmt.Sprintf("DROP COLUMN %s", change.Column)
	case "modify_column":
		description := fmt.Sprintf("MODIFY COLUMN %s %s", change.Column, strings.TrimSpace(change.Definition))
		if strings.TrimSpace(change.OldDef) != "" {
			description += fmt.Sprintf(" (was %s)", strings.TrimSpace(change.OldDef))
		}
		return description
	case "add_index":
		return fmt.Sprintf("ADD INDEX %s %s", change.Index, compactIndexDefinition(change.Definition))
	case "drop_index":
		return fmt.Sprintf("DROP INDEX %s", change.Index)
	case "add_constraint":
		return fmt.Sprintf("ADD CONSTRAINT %s", strings.TrimSpace(change.Definition))
	case "drop_constraint":
		return fmt.Sprintf("DROP CONSTRAINT %s", change.Constraint)
	default:
		return strings.TrimSpace(firstNonEmpty(change.Definition, change.OldDef, change.Type))
	}
}

func compactIndexDefinition(definition string) string {
	definition = strings.TrimSpace(definition)
	if definition == "" {
		return ""
	}
	if idx := strings.Index(definition, "("); idx >= 0 {
		return definition[idx:]
	}
	return definition
}
