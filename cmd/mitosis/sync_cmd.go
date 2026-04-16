package main

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/butterball04/mitosis/internal/client"
	"github.com/spf13/cobra"
)

type syncAPI interface {
	SyncInit(force bool, background bool) error
	SyncStatus() (*client.SyncStatusResponse, error)
	SyncSnapshot() error
	SyncRepair() error
	ListSnapshots() ([]client.SnapshotInfo, error)
}

var (
	newSyncClient    = func() (syncAPI, error) { return getClient() }
	syncNow          = time.Now
	syncSleep        = time.Sleep
	syncPollInterval = 200 * time.Millisecond
)

func syncCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Manage sync from source database",
		Example: strings.TrimSpace(`
  mitosis sync status
  mitosis sync init --background
`),
	}
	cmd.AddCommand(syncInitCmd())
	cmd.AddCommand(syncStatusCmd())
	cmd.AddCommand(syncSnapshotCmd())
	cmd.AddCommand(syncRepairCmd())
	cmd.AddCommand(syncSnapshotsListCmd())
	return cmd
}

func syncInitCmd() *cobra.Command {
	var (
		force      bool
		background bool
	)
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Start initial sync from source database",
		Example: strings.TrimSpace(`
  mitosis sync init
  mitosis sync init --force
  mitosis sync init --background
`),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := newSyncClient()
			if err != nil {
				return err
			}

			if jsonOut {
				return runSyncInitJSON(cmd.OutOrStdout(), c, force, background)
			}
			return runSyncInit(cmd.OutOrStdout(), c, force, background)
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "force re-initialization from scratch")
	cmd.Flags().BoolVar(&background, "background", false, "start sync in the background and return immediately")
	return cmd
}

func syncStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show current sync status",
		Example: strings.TrimSpace(`
  mitosis sync status
  mitosis sync status --json
`),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := newSyncClient()
			if err != nil {
				return err
			}

			status, err := c.SyncStatus()
			if err != nil {
				return err
			}

			if jsonOut {
				return emitJSON(cmd.OutOrStdout(), status)
			}
			if quietOut {
				return nil
			}
			fmt.Fprint(cmd.OutOrStdout(), renderSyncStatus(status, syncNow()))
			return nil
		},
	}
}

func syncSnapshotCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "snapshot",
		Short: "Take a point-in-time snapshot",
		Example: strings.TrimSpace(`
  mitosis sync snapshot
`),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := newSyncClient()
			if err != nil {
				return err
			}

			if err := c.SyncSnapshot(); err != nil {
				return fmt.Errorf("snapshot failed: %w", err)
			}

			if jsonOut {
				return emitJSON(cmd.OutOrStdout(), map[string]any{"snapshotted": true})
			}
			if quietOut {
				return nil
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Snapshot completed successfully.")
			return nil
		},
	}
}

func syncRepairCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "repair",
		Short: "Reconnect MySQL replication",
		Example: strings.TrimSpace(`
  mitosis sync repair
`),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := newSyncClient()
			if err != nil {
				return err
			}

			if err := c.SyncRepair(); err != nil {
				return fmt.Errorf("repair failed: %w", err)
			}

			if jsonOut {
				return emitJSON(cmd.OutOrStdout(), map[string]any{"repaired": true})
			}
			if quietOut {
				return nil
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Repair completed successfully.")
			return nil
		},
	}
}

func syncSnapshotsListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "snapshots",
		Short: "List available snapshots",
		Example: strings.TrimSpace(`
  mitosis sync snapshots
  mitosis sync snapshots --json
`),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := newSyncClient()
			if err != nil {
				return err
			}

			snaps, err := c.ListSnapshots()
			if err != nil {
				return err
			}

			if jsonOut {
				return emitJSON(cmd.OutOrStdout(), snaps)
			}
			if quietOut {
				return nil
			}
			if len(snaps) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No snapshots.")
				return nil
			}

			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "NAME\tCREATED\tSIZE")
			for _, s := range snaps {
				fmt.Fprintf(w, "%s\t%s\t%s\n",
					s.Name, s.CreatedAt, formatBytes(float64(s.UsedBytes)))
			}
			w.Flush()
			return nil
		},
	}
}

func runSyncInit(out io.Writer, c syncAPI, force, background bool) error {
	if background {
		if err := c.SyncInit(force, true); err != nil {
			return fmt.Errorf("sync init failed: %w", err)
		}
		if quietOut {
			return nil
		}
		fmt.Fprintln(out, "Sync started in background.")
		fmt.Fprintln(out, "Check progress with: mitosis admin sync status")
		return nil
	}

	if !quietOut {
		fmt.Fprintln(out, "Starting sync init...")
	}
	if err := c.SyncInit(force, true); err != nil {
		return fmt.Errorf("sync init failed: %w", err)
	}

	return waitForSyncCompletion(out, c)
}

func waitForSyncCompletion(out io.Writer, c syncAPI) error {
	lastRendered := ""
	for {
		status, err := c.SyncStatus()
		if err != nil {
			return fmt.Errorf("sync status failed: %w", err)
		}

		rendered := renderSyncStatus(status, syncNow())
		switch {
		case quietOut:
			// Suppress non-essential output while still polling for completion.
		case shouldUseScreenControl(out):
			fmt.Fprint(out, "\033[H\033[2J")
			fmt.Fprint(out, rendered)
		case rendered != lastRendered:
			fmt.Fprint(out, rendered)
			if !strings.HasSuffix(rendered, "\n\n") {
				fmt.Fprintln(out)
			}
			lastRendered = rendered
		}

		switch status.Phase {
		case "ready":
			if !quietOut {
				fmt.Fprint(out, renderSyncSummary(status))
			}
			return nil
		case "error":
			return syncFailureError(status)
		}

		syncSleep(syncPollInterval)
	}
}

func runSyncInitJSON(out io.Writer, c syncAPI, force, background bool) error {
	if err := c.SyncInit(force, true); err != nil {
		return fmt.Errorf("sync init failed: %w", err)
	}

	if background {
		return emitJSON(out, map[string]any{
			"started":    true,
			"background": true,
			"phase":      "starting",
		})
	}

	for {
		status, err := c.SyncStatus()
		if err != nil {
			return fmt.Errorf("sync status failed: %w", err)
		}

		switch status.Phase {
		case "ready":
			return emitJSON(out, status)
		case "error":
			return syncFailureError(status)
		}

		syncSleep(syncPollInterval)
	}
}

func renderSyncStatus(status *client.SyncStatusResponse, now time.Time) string {
	var startedAt time.Time
	if status.StartedAt != "" {
		parsed, err := time.Parse(time.RFC3339, status.StartedAt)
		if err == nil {
			startedAt = parsed
		}
	}

	var b []byte
	b = append(b, fmt.Sprintf("Phase:      %s\n", status.Phase)...)
	b = append(b, fmt.Sprintf("Phases:     %s\n", renderSyncPhaseMarkers(status))...)
	if !startedAt.IsZero() {
		b = append(b, fmt.Sprintf("Elapsed:    %s\n", now.Sub(startedAt).Round(time.Second))...)
	}
	if status.TablesTotal > 0 {
		b = append(b, fmt.Sprintf("Tables:     %d/%d\n", status.TablesCompleted, status.TablesTotal)...)
	}
	if status.BytesTotal > 0 || status.BytesTransferred > 0 {
		b = append(b, fmt.Sprintf("Bytes:      %s / %s\n", formatBytes(float64(status.BytesTransferred)), formatBytes(float64(status.BytesTotal)))...)
	}
	if status.ThroughputBytesPerSec > 0 {
		b = append(b, fmt.Sprintf("Throughput: %s/s\n", formatBytes(status.ThroughputBytesPerSec))...)
	}
	if status.EstimatedRemainingSeconds > 0 {
		b = append(b, fmt.Sprintf("ETA:        ~%s\n", (time.Duration(status.EstimatedRemainingSeconds)*time.Second).Round(time.Second))...)
	}
	if status.ErrorClass != "" {
		b = append(b, fmt.Sprintf("Error:      %s\n", status.ErrorClass)...)
	}
	if status.ErrorDetail != "" {
		b = append(b, fmt.Sprintf("Detail:     %s\n", status.ErrorDetail)...)
	}
	if status.LastSnapshotName != "" {
		b = append(b, fmt.Sprintf("Snapshot:   %s\n", status.LastSnapshotName)...)
	}
	return string(b)
}

func renderSyncPhaseMarkers(status *client.SyncStatusResponse) string {
	steps := []struct {
		label string
		key   string
	}{
		{label: "dump", key: "dump"},
		{label: "load", key: "load"},
		{label: "replication", key: "replication"},
		{label: "snapshot", key: "snapshot"},
	}

	active := firstNonEmpty(status.ErrorClass, phaseKey(status.Phase))
	completed := completedSyncSteps(status)

	parts := make([]string, 0, len(steps))
	for _, step := range steps {
		marker := "[ ]"
		switch {
		case completed[step.key]:
			marker = "[x]"
		case status.Phase == "error" && active == step.key:
			marker = "[!]"
		case active == step.key:
			marker = "[>]"
		}
		parts = append(parts, fmt.Sprintf("%s %s", marker, step.label))
	}
	return strings.Join(parts, "  ")
}

func phaseKey(phase string) string {
	switch phase {
	case "dumping":
		return "dump"
	case "loading":
		return "load"
	case "replicating":
		return "replication"
	case "ready":
		return "snapshot"
	default:
		return phase
	}
}

func completedSyncSteps(status *client.SyncStatusResponse) map[string]bool {
	completed := map[string]bool{}
	switch status.Phase {
	case "loading":
		completed["dump"] = true
	case "replicating":
		completed["dump"] = true
		completed["load"] = true
	case "ready":
		completed["dump"] = true
		completed["load"] = true
		completed["replication"] = true
		completed["snapshot"] = true
	case "error":
		switch status.ErrorClass {
		case "load":
			completed["dump"] = true
		case "replication":
			completed["dump"] = true
			completed["load"] = true
		}
	}
	if status.LastSnapshotName != "" {
		completed["snapshot"] = status.Phase == "ready"
	}
	return completed
}

func renderSyncSummary(status *client.SyncStatusResponse) string {
	duration := "unknown"
	if status.StartedAt != "" && status.CompletedAt != "" {
		startedAt, startErr := time.Parse(time.RFC3339, status.StartedAt)
		completedAt, completeErr := time.Parse(time.RFC3339, status.CompletedAt)
		if startErr == nil && completeErr == nil {
			duration = completedAt.Sub(startedAt).Round(time.Second).String()
		}
	}

	return fmt.Sprintf(
		"\n+-----------------------------+\n| Sync Complete               |\n| Duration: %-17s |\n| Snapshot: %-17s |\n+-----------------------------+\nNext: mitosis create <name>\n",
		duration,
		firstNonEmpty(status.LastSnapshotName, "latest"),
	)
}

func renderSyncFailure(status *client.SyncStatusResponse) string {
	recovery := "mitosis admin sync init --force"
	if status.ErrorClass == "replication" {
		recovery = "mitosis admin sync repair"
	}
	failedPhase := firstNonEmpty(status.ErrorClass, status.Phase)
	return fmt.Sprintf(
		"sync failed during phase %s: %s\nRecovery: %s",
		failedPhase,
		firstNonEmpty(status.ErrorDetail, "unknown error"),
		recovery,
	)
}

func syncFailureError(status *client.SyncStatusResponse) error {
	recovery := "mitosis admin sync init --force"
	if status.ErrorClass == "replication" {
		recovery = "mitosis admin sync repair"
	}

	return &cliError{
		Message:     fmt.Sprintf("sync failed during phase %s", firstNonEmpty(status.ErrorClass, status.Phase)),
		LikelyCause: firstNonEmpty(status.ErrorDetail, "unknown error"),
		Hint:        "run `" + recovery + "` to recover",
		Code:        "sync_failed",
	}
}
