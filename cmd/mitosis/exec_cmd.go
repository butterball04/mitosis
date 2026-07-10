package main

import (
	"fmt"
	"os"
	"os/exec"

	"github.com/spf13/cobra"
)

func execCmd() *cobra.Command {
	var envName string
	var forceTunnel bool
	var deleteOnExit bool

	cmd := &cobra.Command{
		Use:   "exec <branch> -- <command> [args...]",
		Short: "Run a command with a branch database URL",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if jsonOut || urlOnly {
				return &cliError{
					Message: "exec cannot be combined with --json or --url",
					Hint:    "run `mitosis exec <branch> -- <command>` without output flags",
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
			useTunnel := forceTunnel || (clientCfg != nil && clientCfg.Connect.Tunnel.Enabled)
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
				if err := tun.Start(); err != nil {
					return fmt.Errorf("start tunnel: %w", err)
				}
				defer tun.Stop()
				localHost, localPort := tun.LocalEndpoint()
				info.Host = localHost
				info.Port = float64(localPort)
				info.ConnectionString = fmt.Sprintf("mysql://%s:%s@%s:%d", info.Username, info.Password, localHost, localPort)
				info.DSN = info.ConnectionString
			} else if clientCfg != nil && clientCfg.Connect.Host != "" {
				info.Host = clientCfg.Connect.Host
				info.ConnectionString = fmt.Sprintf("mysql://%s:%s@%s:%.0f", info.Username, info.Password, info.Host, info.Port)
				info.DSN = info.ConnectionString
			}

			child := exec.CommandContext(cmd.Context(), args[1], args[2:]...)
			child.Env = replaceEnvironment(os.Environ(), envName, preferredDSN(info.DSN, info.ConnectionString))
			child.Stdin = cmd.InOrStdin()
			child.Stdout = cmd.OutOrStdout()
			child.Stderr = cmd.ErrOrStderr()
			runErr := child.Run()

			if deleteOnExit {
				if _, deleteErr := c.DeleteBranch(args[0]); deleteErr != nil && runErr == nil {
					return fmt.Errorf("delete branch on exit: %w", deleteErr)
				}
			}
			return runErr
		},
	}
	cmd.Flags().StringVar(&envName, "env", "DATABASE_URL", "environment variable to inject")
	cmd.Flags().BoolVar(&forceTunnel, "tunnel", false, "use the configured SSH tunnel")
	cmd.Flags().BoolVar(&deleteOnExit, "delete-on-exit", false, "delete the branch after the command exits")
	return cmd
}

func replaceEnvironment(environ []string, name, value string) []string {
	prefix := name + "="
	result := make([]string, 0, len(environ)+1)
	for _, entry := range environ {
		if len(entry) >= len(prefix) && entry[:len(prefix)] == prefix {
			continue
		}
		result = append(result, entry)
	}
	return append(result, prefix+value)
}
