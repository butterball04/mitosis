package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/butterball04/mitosis/internal/config"
	"github.com/butterball04/mitosis/internal/secret"
	"github.com/spf13/cobra"
)

type sourcePreflightReport struct {
	Ready           bool   `json:"ready"`
	Source          string `json:"source"`
	TLSMode         string `json:"tls_mode"`
	Version         string `json:"version"`
	ReadOnly        bool   `json:"read_only"`
	LogBin          bool   `json:"log_bin"`
	BinlogFormat    string `json:"binlog_format"`
	GTIDMode        string `json:"gtid_mode"`
	Role            string `json:"role"`
	PrivilegesReady bool   `json:"privileges_ready"`
}

func sourceCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "source",
		Short: "Prepare and validate a production source safely",
		Example: strings.TrimSpace(`
  mitosis admin source preflight --source-host db.internal --source-user mitosis_dump --password-env MITOSIS_DUMP_PASSWORD
`),
	}
	cmd.AddCommand(sourcePreflightCmd())
	cmd.AddCommand(sourceGrantsCmd())
	cmd.AddCommand(sourceConfigureCmd())
	return cmd
}

func sourceConfigureCmd() *cobra.Command {
	var host, dumpUser, replUser, sslCA string
	var dumpEnv, dumpFile, dumpSSM string
	var replEnv, replFile, replSSM string
	var apiTokenEnv, apiTokenFile, apiTokenSSM string
	var port int

	cmd := &cobra.Command{
		Use:   "configure",
		Short: "Configure existing source users without provisioning them",
		Example: strings.TrimSpace(`
  mitosis admin source configure --config /var/lib/mitosis/server.yaml --source-host prod-replica.internal --dump-password-aws-ssm /mitosis/prod/dump-password --replication-password-aws-ssm /mitosis/prod/repl-password
`),
		RunE: func(cmd *cobra.Command, args []string) error {
			if host == "" {
				return fmt.Errorf("--source-host is required")
			}
			if sslCA == "" {
				return fmt.Errorf("--ssl-ca is required for production source identity verification")
			}
			if _, err := os.Stat(sslCA); err != nil {
				return fmt.Errorf("read source CA certificate: %w", err)
			}
			dumpRef, err := sourceSecretRef(dumpEnv, dumpFile, dumpSSM)
			if err != nil {
				return fmt.Errorf("dump password: %w", err)
			}
			replRef, err := sourceSecretRef(replEnv, replFile, replSSM)
			if err != nil {
				return fmt.Errorf("replication password: %w", err)
			}

			path := config.ResolveServerConfigPath(cfgPath)
			serverCfg, err := config.LoadServerConfig(path)
			if err != nil {
				return fmt.Errorf("load server config %s: %w (run `mitosis init --server` first)", path, err)
			}
			serverCfg.Source.Host = host
			serverCfg.Source.Port = port
			serverCfg.Source.DumpUser = dumpUser
			serverCfg.Source.DumpPassword = dumpRef
			serverCfg.Source.ReplicationUser = replUser
			serverCfg.Source.ReplicationPassword = replRef
			serverCfg.Source.TLS = config.SourceTLSConfig{Mode: "VERIFY_IDENTITY", CAFile: sslCA}
			if apiTokenEnv != "" || apiTokenFile != "" || apiTokenSSM != "" {
				apiTokenRef, err := sourceSecretRef(apiTokenEnv, apiTokenFile, apiTokenSSM)
				if err != nil {
					return fmt.Errorf("API token: %w", err)
				}
				serverCfg.API.Token = apiTokenRef
			}
			if err := config.WriteServerConfig(path, serverCfg); err != nil {
				return err
			}

			result := map[string]any{
				"configured":        true,
				"config_file":       path,
				"source":            fmt.Sprintf("%s:%d", host, port),
				"dump_user":         dumpUser,
				"replication_user":  replUser,
				"provisioned_users": false,
			}
			if jsonOut {
				return emitJSON(cmd.OutOrStdout(), result)
			}
			if !quietOut {
				fmt.Fprintf(cmd.OutOrStdout(), "Configured existing source users in %s\n", path)
				fmt.Fprintln(cmd.OutOrStdout(), "Provisioned users: false")
				fmt.Fprintln(cmd.OutOrStdout(), "No source database statements were executed.")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&host, "source-host", "", "source database hostname")
	cmd.Flags().IntVar(&port, "source-port", 3306, "source database port")
	cmd.Flags().StringVar(&dumpUser, "dump-user", "mitosis_dump", "existing dump user")
	cmd.Flags().StringVar(&dumpEnv, "dump-password-env", "", "environment variable containing the dump password")
	cmd.Flags().StringVar(&dumpFile, "dump-password-file", "", "file containing the dump password")
	cmd.Flags().StringVar(&dumpSSM, "dump-password-aws-ssm", "", "AWS SSM SecureString parameter containing the dump password")
	cmd.Flags().StringVar(&replUser, "replication-user", "mitosis_repl", "existing replication user")
	cmd.Flags().StringVar(&replEnv, "replication-password-env", "", "environment variable containing the replication password")
	cmd.Flags().StringVar(&replFile, "replication-password-file", "", "file containing the replication password")
	cmd.Flags().StringVar(&replSSM, "replication-password-aws-ssm", "", "AWS SSM SecureString parameter containing the replication password")
	cmd.Flags().StringVar(&sslCA, "ssl-ca", "", "CA certificate used to verify the production source identity")
	cmd.Flags().StringVar(&apiTokenEnv, "api-token-env", "", "environment variable containing the daemon API token")
	cmd.Flags().StringVar(&apiTokenFile, "api-token-file", "", "file containing the daemon API token")
	cmd.Flags().StringVar(&apiTokenSSM, "api-token-aws-ssm", "", "AWS SSM SecureString parameter containing the daemon API token")
	return cmd
}

func sourceSecretRef(env, file, awsSSM string) (secret.SecretRef, error) {
	set := 0
	for _, value := range []string{env, file, awsSSM} {
		if value != "" {
			set++
		}
	}
	if set != 1 {
		return secret.SecretRef{}, fmt.Errorf("exactly one env, file, or aws_ssm secret reference is required")
	}
	return secret.SecretRef{Env: env, File: file, AWSSSM: awsSSM}, nil
}

func sourceGrantsCmd() *cobra.Command {
	var hostPattern string
	cmd := &cobra.Command{
		Use:   "grants",
		Short: "Print DBA-reviewable SQL for least-privilege source users",
		Example: strings.TrimSpace(`
  mitosis admin source grants --host-pattern '10.42.%' > mitosis-grants.sql
`),
		RunE: func(cmd *cobra.Command, args []string) error {
			if hostPattern == "" {
				return fmt.Errorf("--host-pattern is required; scope it to the branch host address or subnet")
			}
			if !regexp.MustCompile(`^[A-Za-z0-9._:%-]+$`).MatchString(hostPattern) {
				return fmt.Errorf("invalid --host-pattern %q", hostPattern)
			}
			statements := []string{
				fmt.Sprintf("CREATE USER IF NOT EXISTS 'mitosis_dump'@'%s' IDENTIFIED WITH caching_sha2_password BY '<DUMP_PASSWORD>';", hostPattern),
				fmt.Sprintf("GRANT SELECT, SHOW DATABASES, SHOW VIEW, PROCESS, RELOAD, LOCK TABLES, REPLICATION CLIENT ON *.* TO 'mitosis_dump'@'%s';", hostPattern),
				fmt.Sprintf("CREATE USER IF NOT EXISTS 'mitosis_repl'@'%s' IDENTIFIED WITH caching_sha2_password BY '<REPLICATION_PASSWORD>';", hostPattern),
				fmt.Sprintf("GRANT REPLICATION SLAVE, REPLICATION CLIENT ON *.* TO 'mitosis_repl'@'%s';", hostPattern),
			}
			if jsonOut {
				return emitJSON(cmd.OutOrStdout(), map[string]any{
					"executed":     false,
					"host_pattern": hostPattern,
					"statements":   statements,
				})
			}
			if quietOut {
				return nil
			}
			fmt.Fprintln(cmd.OutOrStdout(), "-- Review and replace password placeholders before DBA execution.")
			fmt.Fprintln(cmd.OutOrStdout(), "-- Mitosis did not execute these statements.")
			for _, statement := range statements {
				fmt.Fprintln(cmd.OutOrStdout(), statement)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&hostPattern, "host-pattern", "", "MySQL account host scope for the branch host (required)")
	return cmd
}

func sourcePreflightCmd() *cobra.Command {
	var host, user, passwordEnv, passwordFile, passwordSSM, sslMode, sslCA, role string
	var port int
	var allowWriter bool

	cmd := &cobra.Command{
		Use:   "preflight",
		Short: "Run read-only source database safety checks",
		Example: strings.TrimSpace(`
  mitosis admin source preflight --source-host prod-replica.internal --source-user mitosis_dump --password-env MITOSIS_DUMP_PASSWORD
`),
		RunE: func(cmd *cobra.Command, args []string) error {
			if host == "" || user == "" {
				return fmt.Errorf("--source-host and --source-user are required")
			}
			if strings.ToUpper(sslMode) != "VERIFY_IDENTITY" || sslCA == "" {
				return fmt.Errorf("production preflight requires --ssl-mode VERIFY_IDENTITY and --ssl-ca")
			}
			if _, err := os.Stat(sslCA); err != nil {
				return fmt.Errorf("read source CA certificate: %w", err)
			}
			sslMode = "VERIFY_IDENTITY"
			password, _, err := (secret.SecretRef{Env: passwordEnv, File: passwordFile, AWSSSM: passwordSSM}).Resolve()
			if err != nil {
				return fmt.Errorf("resolve source password: %w", err)
			}

			ctx, cancel := context.WithTimeout(cmd.Context(), 15*time.Second)
			defer cancel()
			mysqlArgs := []string{
				"--connect-timeout=5", "--ssl-mode=" + sslMode,
				"-h", host, "-P", strconv.Itoa(port), "-u", user,
				"--batch", "--skip-column-names",
			}
			if sslCA != "" {
				mysqlArgs = append(mysqlArgs, "--ssl-ca="+sslCA)
			}
			if role != "dump" && role != "replication" {
				return fmt.Errorf("--role must be dump or replication")
			}
			output, err := runSourceMySQL(ctx, mysqlArgs, password, "SELECT @@version, @@global.read_only, @@global.log_bin, @@global.binlog_format, @@global.gtid_mode")
			if err != nil {
				return fmt.Errorf("read-only source preflight failed: %w: %s", err, strings.TrimSpace(output))
			}
			fields := strings.Fields(strings.TrimSpace(output))
			if len(fields) != 5 {
				return fmt.Errorf("unexpected preflight response: expected 5 fields, got %d", len(fields))
			}

			grants, err := runSourceMySQL(ctx, mysqlArgs, password, "SHOW GRANTS FOR CURRENT_USER")
			if err != nil {
				return fmt.Errorf("inspect source grants: %w: %s", err, strings.TrimSpace(grants))
			}
			report := sourcePreflightReport{
				Source:          fmt.Sprintf("%s:%d", host, port),
				TLSMode:         sslMode,
				Version:         fields[0],
				ReadOnly:        mysqlBool(fields[1]),
				LogBin:          mysqlBool(fields[2]),
				BinlogFormat:    strings.ToUpper(fields[3]),
				GTIDMode:        strings.ToUpper(fields[4]),
				Role:            role,
				PrivilegesReady: sourcePrivilegesReady(role, grants),
			}
			report.Ready = (report.ReadOnly || allowWriter) && report.LogBin && report.BinlogFormat == "ROW" && report.GTIDMode == "ON" && report.PrivilegesReady

			if jsonOut {
				if err := emitJSON(cmd.OutOrStdout(), report); err != nil {
					return err
				}
			} else if !quietOut {
				fmt.Fprintf(cmd.OutOrStdout(), "Source:         %s\n", report.Source)
				fmt.Fprintf(cmd.OutOrStdout(), "TLS:            %s\n", report.TLSMode)
				fmt.Fprintf(cmd.OutOrStdout(), "MySQL:          %s\n", report.Version)
				fmt.Fprintf(cmd.OutOrStdout(), "Read-only:      %t\n", report.ReadOnly)
				fmt.Fprintf(cmd.OutOrStdout(), "Binary log:     %t\n", report.LogBin)
				fmt.Fprintf(cmd.OutOrStdout(), "Binlog format:  %s\n", report.BinlogFormat)
				fmt.Fprintf(cmd.OutOrStdout(), "GTID mode:      %s\n", report.GTIDMode)
				fmt.Fprintf(cmd.OutOrStdout(), "Role:           %s\n", report.Role)
				fmt.Fprintf(cmd.OutOrStdout(), "Privileges:     %t\n", report.PrivilegesReady)
				fmt.Fprintf(cmd.OutOrStdout(), "Ready:          %t\n", report.Ready)
			}
			if !report.Ready {
				return &cliError{Message: "source failed the production safety gate", Hint: "use an approved read-only source with binary logging, ROW format, and GTID mode ON; pass --allow-writer only with explicit DBA approval"}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&host, "source-host", "", "source database hostname")
	cmd.Flags().IntVar(&port, "source-port", 3306, "source database port")
	cmd.Flags().StringVar(&user, "source-user", "", "existing least-privilege source user")
	cmd.Flags().StringVar(&passwordEnv, "password-env", "", "environment variable containing the source password")
	cmd.Flags().StringVar(&passwordFile, "password-file", "", "file containing the source password")
	cmd.Flags().StringVar(&passwordSSM, "password-aws-ssm", "", "AWS SSM SecureString parameter containing the source password")
	cmd.Flags().StringVar(&sslMode, "ssl-mode", "VERIFY_IDENTITY", "MySQL TLS mode (production requires VERIFY_IDENTITY)")
	cmd.Flags().StringVar(&sslCA, "ssl-ca", "", "CA certificate for VERIFY_CA or VERIFY_IDENTITY")
	cmd.Flags().StringVar(&role, "role", "dump", "source user role to validate: dump or replication")
	cmd.Flags().BoolVar(&allowWriter, "allow-writer", false, "allow a writable source after explicit DBA approval")
	return cmd
}

func runSourceMySQL(ctx context.Context, baseArgs []string, password, query string) (string, error) {
	args := append(append([]string{}, baseArgs...), "-e", query)
	mysqlCmd := exec.CommandContext(ctx, "mysql", args...)
	mysqlCmd.Env = environmentWithSecret("MYSQL_PWD", password)
	output, err := mysqlCmd.CombinedOutput()
	return string(output), err
}

func sourcePrivilegesReady(role, grants string) bool {
	upper := strings.ToUpper(grants)
	if strings.Contains(upper, "ALL PRIVILEGES") {
		return true
	}
	required := []string{"REPLICATION CLIENT"}
	if role == "replication" {
		if !strings.Contains(upper, "REPLICATION SLAVE") && !strings.Contains(upper, "REPLICATION REPLICA") {
			return false
		}
	} else {
		required = append(required, "SELECT", "SHOW DATABASES", "SHOW VIEW", "PROCESS", "RELOAD", "LOCK TABLES")
	}
	for _, privilege := range required {
		if !strings.Contains(upper, privilege) {
			return false
		}
	}
	return true
}

func environmentWithSecret(name, value string) []string {
	prefix := name + "="
	env := make([]string, 0, len(os.Environ())+1)
	for _, item := range os.Environ() {
		if !strings.HasPrefix(item, prefix) {
			env = append(env, item)
		}
	}
	return append(env, prefix+value)
}

func mysqlBool(value string) bool {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "1", "ON", "TRUE", "YES":
		return true
	default:
		return false
	}
}
