package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/butterball04/mitosis/internal/config"
)

func TestSourcePreflightUsesTLSAndKeepsSecretOutOfArguments(t *testing.T) {
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "mysql-args")
	mysql := filepath.Join(binDir, "mysql")
	script := `#!/bin/sh
printf '%s\n' "$@" > "$MITOSIS_TEST_ARGS_FILE"
test "$MYSQL_PWD" = "production-secret" || exit 31
case "$*" in
  *"SHOW GRANTS"*) printf 'GRANT SELECT, RELOAD, PROCESS, SHOW DATABASES, LOCK TABLES, REPLICATION CLIENT, SHOW VIEW ON *.* TO mitosis_dump\n' ;;
  *) printf '8.0.45\t1\t1\tROW\tON\n' ;;
esac
`
	if err := os.WriteFile(mysql, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("MITOSIS_TEST_ARGS_FILE", argsFile)
	t.Setenv("PROD_DB_PASSWORD", "production-secret")
	caPath := filepath.Join(t.TempDir(), "rds-ca.pem")
	if err := os.WriteFile(caPath, []byte("test-ca"), 0o600); err != nil {
		t.Fatal(err)
	}

	stdout, _, err := executeCommand(t,
		"admin", "source", "preflight",
		"--source-host", "prod-replica.internal",
		"--source-user", "mitosis_dump",
		"--password-env", "PROD_DB_PASSWORD",
		"--ssl-ca", caPath,
		"--json",
	)
	if err != nil {
		t.Fatalf("preflight failed: %v\nstdout: %s", err, stdout)
	}

	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	if got["ready"] != true || got["privileges_ready"] != true || got["read_only"] != true || got["gtid_mode"] != "ON" {
		t.Fatalf("unexpected report: %#v", got)
	}

	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	argText := string(args)
	for _, want := range []string{"--ssl-mode=VERIFY_IDENTITY", "--ssl-ca=" + caPath, "prod-replica.internal", "mitosis_dump"} {
		if !strings.Contains(argText, want) {
			t.Errorf("mysql args missing %q: %s", want, argText)
		}
	}
	if strings.Contains(argText, "production-secret") || strings.Contains(stdout, "production-secret") {
		t.Fatal("preflight exposed the database password")
	}
}

func TestSourceGrantsEmitsReviewableSQLWithoutExecutingOrDroppingUsers(t *testing.T) {
	stdout, _, err := executeCommand(t,
		"admin", "source", "grants",
		"--host-pattern", "10.42.%",
	)
	if err != nil {
		t.Fatalf("grants failed: %v", err)
	}

	for _, want := range []string{
		"CREATE USER IF NOT EXISTS 'mitosis_dump'@'10.42.%'",
		"<DUMP_PASSWORD>",
		"GRANT SELECT, SHOW DATABASES, SHOW VIEW, PROCESS, RELOAD, LOCK TABLES, REPLICATION CLIENT",
		"CREATE USER IF NOT EXISTS 'mitosis_repl'@'10.42.%'",
		"<REPLICATION_PASSWORD>",
		"GRANT REPLICATION SLAVE, REPLICATION CLIENT",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("grant SQL missing %q:\n%s", want, stdout)
		}
	}
	for _, forbidden := range []string{"DROP USER", "FLUSH PRIVILEGES"} {
		if strings.Contains(stdout, forbidden) {
			t.Errorf("grant SQL contains unsafe/unnecessary statement %q:\n%s", forbidden, stdout)
		}
	}
}

func TestSourceConfigureUsesExistingUsersAndSecretReferences(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "server.yaml")
	if err := config.WriteServerConfigTemplate(configPath); err != nil {
		t.Fatal(err)
	}

	caPath := filepath.Join(t.TempDir(), "rds-ca.pem")
	if err := os.WriteFile(caPath, []byte("test-ca"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, _, err := executeCommand(t,
		"--config", configPath,
		"admin", "source", "configure",
		"--source-host", "prod-replica.internal",
		"--dump-password-aws-ssm", "/mitosis/prod/dump-password",
		"--replication-password-aws-ssm", "/mitosis/prod/repl-password",
		"--api-token-aws-ssm", "/mitosis/prod/api-token",
		"--ssl-ca", caPath,
		"--json",
	)
	if err != nil {
		t.Fatalf("configure failed: %v\n%s", err, stdout)
	}

	configured, err := config.LoadServerConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if configured.Source.Host != "prod-replica.internal" {
		t.Fatalf("source host = %q", configured.Source.Host)
	}
	if configured.Source.DumpPassword.AWSSSM != "/mitosis/prod/dump-password" {
		t.Fatalf("dump secret ref = %#v", configured.Source.DumpPassword)
	}
	if configured.Source.ReplicationPassword.AWSSSM != "/mitosis/prod/repl-password" {
		t.Fatalf("replication secret ref = %#v", configured.Source.ReplicationPassword)
	}
	if configured.Source.TLS.Mode != "VERIFY_IDENTITY" || configured.Source.TLS.CAFile != caPath {
		t.Fatalf("source TLS config = %#v", configured.Source.TLS)
	}
	if configured.API.Token.AWSSSM != "/mitosis/prod/api-token" {
		t.Fatalf("API token ref = %#v", configured.API.Token)
	}

	contents, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"admin_password", "production-secret", "DROP USER"} {
		if strings.Contains(string(contents), forbidden) {
			t.Errorf("server config contains forbidden value %q", forbidden)
		}
	}
	if !strings.Contains(stdout, `"provisioned_users": false`) {
		t.Fatalf("output does not state that users were not provisioned: %s", stdout)
	}
}

func TestLegacyConnectorProvisioningIsFailClosed(t *testing.T) {
	stdout, _, err := executeCommand(t,
		"admin", "connector", "add", "--non-interactive",
		"--source-host", "prod.internal",
		"--admin-password", "must-not-be-used",
	)
	if err == nil || !strings.Contains(err.Error(), "--provision-source-users") {
		t.Fatalf("error = %v, want explicit legacy provisioning opt-in", err)
	}
	if strings.Contains(stdout, "must-not-be-used") {
		t.Fatal("legacy setup exposed the supplied admin password")
	}
}
