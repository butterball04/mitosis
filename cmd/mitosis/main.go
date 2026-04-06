package main

import (
	"fmt"
	"math/rand"
	"os"
	"text/tabwriter"

	"github.com/butterball04/mitosis/internal/client"
	"github.com/butterball04/mitosis/internal/config"
	"github.com/spf13/cobra"
)

var (
	cfgPath   string
	apiURL    string
	jsonOut   bool
	urlOnly   bool
)

func main() {
	root := &cobra.Command{
		Use:   "mitosis",
		Short: "Instant, isolated database branches for development",
	}

	root.PersistentFlags().StringVar(&cfgPath, "config", "", "config file (default: ~/.mitosis/config.yaml)")
	root.PersistentFlags().StringVar(&apiURL, "api", "", "API endpoint override")
	root.PersistentFlags().BoolVar(&jsonOut, "json", false, "output as JSON")
	root.PersistentFlags().BoolVar(&urlOnly, "url", false, "output only the connection string")

	root.AddCommand(branchCmd())
	root.AddCommand(syncCmd())
	root.AddCommand(statusCmd())
	root.AddCommand(daemonCmd())

	if err := root.Execute(); err != nil {
		os.Exit(1)
	}
}

func getClient() (*client.Client, error) {
	path := cfgPath
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		path = home + "/.mitosis/config.yaml"
	}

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

	return client.New(url, cfg.API.Token), nil
}

func branchCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "branch",
		Short: "Manage database branches",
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
	cmd := &cobra.Command{
		Use:   "create [name]",
		Short: "Create a new database branch",
		Args:  cobra.MaximumNArgs(1),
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

			b, err := c.CreateBranch(name, fromSnapshot)
			if err != nil {
				return err
			}

			if urlOnly {
				fmt.Println(b.ConnectionString)
				return nil
			}

			fmt.Fprintf(os.Stdout, "✓ Branch %q created\n\n", b.Name)
			fmt.Fprintf(os.Stdout, "  Host:  %s\n", b.Host)
			fmt.Fprintf(os.Stdout, "  Port:  %.0f\n", b.Port)
			fmt.Fprintf(os.Stdout, "  User:  %s\n\n", b.User)
			fmt.Fprintf(os.Stdout, "  mysql -h %s -P %.0f -u %s\n", b.Host, b.Port, b.User)
			fmt.Fprintf(os.Stdout, "  %s\n\n", b.ConnectionString)
			fmt.Fprintf(os.Stdout, "  Delete when done:\n")
			fmt.Fprintf(os.Stdout, "    mitosis branch delete %s\n", b.Name)
			return nil
		},
	}
	cmd.Flags().StringVar(&fromSnapshot, "from", "", "create from specific snapshot")
	return cmd
}

func branchListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List all branches",
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := getClient()
			if err != nil {
				return err
			}

			branches, err := c.ListBranches()
			if err != nil {
				return err
			}

			if len(branches) == 0 {
				fmt.Println("No branches.")
				return nil
			}

			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "NAME\tPORT\tSTATUS\tDISK DELTA")
			for _, b := range branches {
				fmt.Fprintf(w, "%s\t%.0f\t%s\t%s\n",
					b.Name, b.Port, b.Status, formatBytes(b.DiskUsageBytes))
			}
			w.Flush()
			return nil
		},
	}
}

func branchConnectCmd() *cobra.Command {
	var shell bool
	cmd := &cobra.Command{
		Use:   "connect <name>",
		Short: "Show connection details for a branch",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := getClient()
			if err != nil {
				return err
			}

			b, err := c.GetBranch(args[0])
			if err != nil {
				return err
			}

			if shell {
				mysqlCmd := fmt.Sprintf("mysql -h %s -P %.0f -u %s", b.Host, b.Port, b.User)
				fmt.Println(mysqlCmd)
				// In a real implementation, this would exec into mysql
				return nil
			}

			fmt.Fprintf(os.Stdout, "  Host:  %s\n", b.Host)
			fmt.Fprintf(os.Stdout, "  Port:  %.0f\n", b.Port)
			fmt.Fprintf(os.Stdout, "  User:  %s\n\n", b.User)
			fmt.Fprintf(os.Stdout, "  mysql -h %s -P %.0f -u %s\n", b.Host, b.Port, b.User)
			fmt.Fprintf(os.Stdout, "  %s\n", b.ConnectionString)
			return nil
		},
	}
	cmd.Flags().BoolVar(&shell, "shell", false, "open mysql CLI directly")
	return cmd
}

func branchDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a branch",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := getClient()
			if err != nil {
				return err
			}
			if err := c.DeleteBranch(args[0]); err != nil {
				return err
			}
			fmt.Fprintf(os.Stdout, "✓ Branch %q deleted\n", args[0])
			return nil
		},
	}
}

func branchSuspendCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "suspend <name>",
		Short: "Suspend a branch (keeps data, stops MySQL)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := getClient()
			if err != nil {
				return err
			}
			if err := c.SuspendBranch(args[0]); err != nil {
				return err
			}
			fmt.Fprintf(os.Stdout, "✓ Branch %q suspended. Resume with: mitosis branch resume %s\n", args[0], args[0])
			return nil
		},
	}
}

func branchResumeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "resume <name>",
		Short: "Resume a suspended branch",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := getClient()
			if err != nil {
				return err
			}
			b, err := c.ResumeBranch(args[0])
			if err != nil {
				return err
			}
			fmt.Fprintf(os.Stdout, "✓ Branch %q resumed\n\n", args[0])
			fmt.Fprintf(os.Stdout, "  Host:  %s\n", b.Host)
			fmt.Fprintf(os.Stdout, "  Port:  %.0f\n", b.Port)
			fmt.Fprintf(os.Stdout, "  User:  %s\n\n", b.User)
			fmt.Fprintf(os.Stdout, "  mysql -h %s -P %.0f -u %s\n", b.Host, b.Port, b.User)
			return nil
		},
	}
}

func statusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show system status",
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := getClient()
			if err != nil {
				return err
			}
			status, err := c.GetStatus()
			if err != nil {
				return err
			}
			active, _ := status["branches_active"]
			suspended, _ := status["branches_suspended"]
			maxB, _ := status["max_branches"]
			addr, _ := status["advertise_address"]
			fmt.Fprintf(os.Stdout, "Branches:  %.0f running, %.0f suspended (max %.0f)\n", active, suspended, maxB)
			fmt.Fprintf(os.Stdout, "Host:      %v\n", addr)
			return nil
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
