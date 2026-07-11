package main

import (
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/spf13/cobra"
)

var (
	deprecationWarningsMu   sync.Mutex
	deprecationWarningsSeen = map[string]bool{}
)

func resetDeprecationWarnings() {
	deprecationWarningsMu.Lock()
	defer deprecationWarningsMu.Unlock()
	deprecationWarningsSeen = map[string]bool{}
}

func adminCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "admin",
		Short: "Admin and operator workflows",
		Example: strings.TrimSpace(`
  mitosis admin connector add
  mitosis admin sync init
  mitosis admin health
`),
	}
	cmd.AddCommand(connectorCmd())
	cmd.AddCommand(sourceCmd())
	cmd.AddCommand(adminClientCmd())
	cmd.AddCommand(adminHostCmd())
	cmd.AddCommand(adminSyncCmd())
	cmd.AddCommand(policyCmd())
	cmd.AddCommand(healthCmd())
	cmd.AddCommand(adminDaemonCmd())
	cmd.AddCommand(adminSuspendCmd())
	return cmd
}

func connectorCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "connector",
		Short: "Manage database connectors",
		Example: strings.TrimSpace(`
  mitosis admin connector add
  mitosis admin connector list
`),
	}
	cmd.AddCommand(connectorAddCmd())
	cmd.AddCommand(connectorListCmd())
	return cmd
}

func connectorAddCmd() *cobra.Command {
	cmd := setupCmd()
	cmd.Use = "add"
	cmd.Short = "Add and configure a connector"
	cmd.Example = strings.TrimSpace(`
  mitosis admin connector add
  mitosis admin connector add --non-interactive --source-host db.example --admin-user admin --admin-password secret
`)
	return cmd
}

func connectorListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List configured connectors",
		Example: strings.TrimSpace(`
  mitosis admin connector list
  mitosis admin connector list --json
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

			connectors := []map[string]any{}
			if connectorType := policyValue(status["connector_type"], ""); connectorType != "" {
				connectors = append(connectors, map[string]any{
					"type":   connectorType,
					"health": policyValue(status["system_health"], "unknown"),
				})
			}

			if jsonOut {
				return emitJSON(cmd.OutOrStdout(), connectors)
			}
			if quietOut {
				return nil
			}
			if len(connectors) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No connectors configured.")
				return nil
			}

			fmt.Fprintln(cmd.OutOrStdout(), "TYPE\tHEALTH")
			for _, connector := range connectors {
				fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\n", connector["type"], connector["health"])
			}
			return nil
		},
	}
}

func adminSyncCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Manage sync from the source database",
		Example: strings.TrimSpace(`
  mitosis admin sync status
  mitosis admin sync init --background
`),
	}
	cmd.AddCommand(syncInitCmd())
	cmd.AddCommand(syncPlanCmd())
	cmd.AddCommand(syncStatusCmd())
	cmd.AddCommand(syncSnapshotCmd())
	cmd.AddCommand(syncRepairCmd())
	return cmd
}

func policyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "policy",
		Short: "Inspect or update branch policies",
		Example: strings.TrimSpace(`
  mitosis admin policy show
  mitosis admin policy set required_prefix dev-
`),
	}
	cmd.AddCommand(policyShowCmd())
	cmd.AddCommand(policySetCmd())
	return cmd
}

func policyShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show",
		Short: "Show active branch policies",
		Example: strings.TrimSpace(`
  mitosis admin policy show
  mitosis admin policy show --json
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

			policies := map[string]any{
				"default_ttl":          status["default_ttl"],
				"required_prefix":      status["required_prefix"],
				"idle_timeout_minutes": status["idle_timeout_minutes"],
				"max_branches":         status["max_branches"],
			}

			if jsonOut {
				return emitJSON(cmd.OutOrStdout(), policies)
			}
			if quietOut {
				return nil
			}

			fmt.Fprintf(cmd.OutOrStdout(), "Default TTL:      %s\n", policyValue(policies["default_ttl"], "none"))
			fmt.Fprintf(cmd.OutOrStdout(), "Required prefix:  %s\n", policyValue(policies["required_prefix"], "(none)"))
			fmt.Fprintf(cmd.OutOrStdout(), "Idle timeout:     %s minutes\n", policyValue(policies["idle_timeout_minutes"], "0"))
			fmt.Fprintf(cmd.OutOrStdout(), "Max branches:     %s\n", policyValue(policies["max_branches"], "0"))
			return nil
		},
	}
}

func policySetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set <key> <value>",
		Short: "Update a branch policy",
		Example: strings.TrimSpace(`
  mitosis admin policy set required_prefix dev-
`),
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return &cliError{
				Message: "policy updates are not yet implemented via the CLI",
				Hint:    "edit the server config and restart the daemon, or inspect current values with `mitosis admin policy show`",
			}
		},
	}
}

func healthCmd() *cobra.Command {
	cmd := doctorCmd()
	cmd.Use = "health"
	cmd.Short = "Run health checks"
	cmd.Example = strings.TrimSpace(`
  mitosis admin health
  mitosis admin health --config /var/lib/mitosis/server.yaml
`)
	return cmd
}

func adminDaemonCmd() *cobra.Command {
	cmd := daemonCmd()
	cmd.Use = "daemon"
	cmd.Short = "Start the mitosis daemon"
	cmd.Example = strings.TrimSpace(`
  mitosis admin daemon
  mitosis admin daemon --config /var/lib/mitosis/server.yaml
`)
	return cmd
}

func adminSuspendCmd() *cobra.Command {
	cmd := branchSuspendCmd()
	cmd.Use = "suspend <name>"
	cmd.Short = "Suspend a branch"
	cmd.Example = strings.TrimSpace(`
  mitosis admin suspend dev-feature
`)
	return cmd
}

func createCmd() *cobra.Command {
	cmd := branchCreateCmd()
	cmd.Use = "create [name]"
	cmd.Short = "Create a new database branch"
	cmd.Example = strings.TrimSpace(`
  mitosis create dev-feature
  mitosis create dev-feature --ttl 24h
  mitosis create debug-prod --from snap-20260411-120000
`)
	return cmd
}

func listCmd() *cobra.Command {
	cmd := branchListCmd()
	cmd.Use = "list"
	cmd.Short = "List branches"
	cmd.Example = strings.TrimSpace(`
  mitosis list
  mitosis list --json
`)
	return cmd
}

func connectCmd() *cobra.Command {
	cmd := branchConnectCmd()
	cmd.Use = "connect <name>"
	cmd.Short = "Connect to a branch"
	cmd.Example = strings.TrimSpace(`
  mitosis connect dev-feature
  mitosis connect dev-feature --shell
  mitosis connect dev-feature --tunnel
`)
	return cmd
}

func deleteCmd() *cobra.Command {
	cmd := branchDeleteCmd()
	cmd.Use = "delete <name>"
	cmd.Short = "Delete a branch"
	cmd.Example = strings.TrimSpace(`
  mitosis delete dev-feature
`)
	return cmd
}

func branchAliasCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:    "branch",
		Short:  "Manage database branches",
		Hidden: true,
		Example: strings.TrimSpace(`
  mitosis branch create dev-feature
  mitosis branch connect dev-feature --shell
`),
	}
	cmd.AddCommand(deprecatedAlias("branch create", "create", branchCreateCmd()))
	cmd.AddCommand(deprecatedAlias("branch list", "list", branchListCmd()))
	cmd.AddCommand(deprecatedAlias("branch connect", "connect", branchConnectCmd()))
	cmd.AddCommand(deprecatedAlias("branch delete", "delete", branchDeleteCmd()))
	cmd.AddCommand(deprecatedAlias("branch suspend", "admin suspend", branchSuspendCmd()))
	cmd.AddCommand(deprecatedAlias("branch resume", "connect", branchResumeCmd()))
	return cmd
}

func syncAliasCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:    "sync",
		Short:  "Manage sync from source database",
		Hidden: true,
		Example: strings.TrimSpace(`
  mitosis sync status
  mitosis sync init --background
`),
	}
	cmd.AddCommand(deprecatedAlias("sync init", "admin sync init", syncInitCmd()))
	cmd.AddCommand(deprecatedAlias("sync status", "admin sync status", syncStatusCmd()))
	cmd.AddCommand(deprecatedAlias("sync snapshot", "admin sync snapshot", syncSnapshotCmd()))
	cmd.AddCommand(deprecatedAlias("sync repair", "admin sync repair", syncRepairCmd()))
	cmd.AddCommand(deprecatedAlias("sync snapshots", "admin sync snapshot", syncSnapshotsListCmd()))
	return cmd
}

func deprecatedAlias(aliasPath, replacement string, cmd *cobra.Command) *cobra.Command {
	cmd.Hidden = true
	originalPreRunE := cmd.PreRunE
	originalPreRun := cmd.PreRun

	cmd.PreRunE = func(c *cobra.Command, args []string) error {
		printDeprecationWarning(c.ErrOrStderr(), aliasPath, replacement, args)
		if originalPreRun != nil {
			originalPreRun(c, args)
		}
		if originalPreRunE != nil {
			return originalPreRunE(c, args)
		}
		return nil
	}

	return cmd
}

func printDeprecationWarning(w io.Writer, aliasPath, replacement string, args []string) {
	deprecationWarningsMu.Lock()
	if deprecationWarningsSeen[aliasPath] {
		deprecationWarningsMu.Unlock()
		return
	}
	deprecationWarningsSeen[aliasPath] = true
	deprecationWarningsMu.Unlock()

	replacementCommand := replacement
	if len(args) > 0 {
		replacementCommand = replacementCommand + " " + strings.Join(args, " ")
	}

	fmt.Fprintf(
		w,
		"Warning: `mitosis %s` is deprecated; use `mitosis %s` instead. This alias will be removed in v3.\n",
		aliasPath,
		replacementCommand,
	)
}
