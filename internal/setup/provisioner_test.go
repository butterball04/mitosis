package setup

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProvisionerRunSQLKeepsPasswordOutOfArguments(t *testing.T) {
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "args")
	mysql := filepath.Join(binDir, "mysql")
	script := `#!/bin/sh
printf '%s\n' "$@" > "$MITOSIS_TEST_ARGS_FILE"
test "$MYSQL_PWD" = "admin-secret"
`
	if err := os.WriteFile(mysql, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("MITOSIS_TEST_ARGS_FILE", argsFile)

	p := &Provisioner{Host: "db.internal", Port: 3306, User: "admin", Password: "admin-secret"}
	if _, err := p.RunSQL("SELECT 1"); err != nil {
		t.Fatal(err)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(args), "admin-secret") || strings.Contains(string(args), "-p") {
		t.Fatalf("password leaked through mysql arguments: %s", args)
	}
}

func TestGeneratePassword_Length(t *testing.T) {
	pw, err := GeneratePassword()
	if err != nil {
		t.Fatalf("GeneratePassword failed: %v", err)
	}

	// Decode to verify raw byte length is 16. We deliberately cap the
	// generated password at 16 random bytes (≈22 base64 chars, 128 bits of
	// entropy) because MySQL's CHANGE REPLICATION SOURCE TO statement
	// rejects passwords longer than 32 characters.
	raw, err := base64.RawURLEncoding.DecodeString(pw)
	if err != nil {
		t.Fatalf("failed to decode password: %v", err)
	}

	if len(raw) != 16 {
		t.Errorf("expected exactly 16 raw bytes, got %d", len(raw))
	}

	if len(pw) > 32 {
		t.Errorf("encoded password must be ≤ 32 chars (MySQL replication limit); got %d", len(pw))
	}
}

func TestGeneratePassword_Uniqueness(t *testing.T) {
	pw1, err := GeneratePassword()
	if err != nil {
		t.Fatalf("GeneratePassword failed: %v", err)
	}

	pw2, err := GeneratePassword()
	if err != nil {
		t.Fatalf("GeneratePassword failed: %v", err)
	}

	if pw1 == pw2 {
		t.Error("two generated passwords should not be identical")
	}
}

func TestDumpUserSQL_Grants(t *testing.T) {
	stmts := DumpUserSQL("mitosis_dump", "testpass123")

	if len(stmts) != 3 {
		t.Fatalf("expected 3 SQL statements, got %d", len(stmts))
	}

	// CREATE USER statement
	create := stmts[0]
	if !strings.Contains(create, "CREATE USER 'mitosis_dump'@'%'") {
		t.Errorf("CREATE USER missing expected username: %s", create)
	}
	if !strings.Contains(create, "caching_sha2_password") {
		t.Errorf("CREATE USER missing caching_sha2_password: %s", create)
	}
	if !strings.Contains(create, "testpass123") {
		t.Errorf("CREATE USER missing password: %s", create)
	}

	// GRANT statement
	grant := stmts[1]
	for _, priv := range []string{"SELECT", "SHOW DATABASES", "RELOAD", "LOCK TABLES", "REPLICATION CLIENT"} {
		if !strings.Contains(grant, priv) {
			t.Errorf("GRANT missing privilege %q: %s", priv, grant)
		}
	}
	if !strings.Contains(grant, "ON *.*") {
		t.Errorf("GRANT missing ON *.*: %s", grant)
	}

	// FLUSH PRIVILEGES
	if stmts[2] != "FLUSH PRIVILEGES" {
		t.Errorf("expected FLUSH PRIVILEGES, got: %s", stmts[2])
	}
}

func TestReplUserSQL_Grants(t *testing.T) {
	stmts := ReplUserSQL("mitosis_repl", "replpass456")

	if len(stmts) != 3 {
		t.Fatalf("expected 3 SQL statements, got %d", len(stmts))
	}

	// CREATE USER statement
	create := stmts[0]
	if !strings.Contains(create, "CREATE USER 'mitosis_repl'@'%'") {
		t.Errorf("CREATE USER missing expected username: %s", create)
	}
	if !strings.Contains(create, "caching_sha2_password") {
		t.Errorf("CREATE USER missing caching_sha2_password: %s", create)
	}

	// GRANT statement
	grant := stmts[1]
	for _, priv := range []string{"REPLICATION SLAVE", "REPLICATION CLIENT"} {
		if !strings.Contains(grant, priv) {
			t.Errorf("GRANT missing privilege %q: %s", priv, grant)
		}
	}
	if !strings.Contains(grant, "ON *.*") {
		t.Errorf("GRANT missing ON *.*: %s", grant)
	}
}

func TestDropUserSQL(t *testing.T) {
	sql := DropUserSQL("mitosis_dump")
	if !strings.Contains(sql, "DROP USER IF EXISTS 'mitosis_dump'@'%'") {
		t.Errorf("unexpected DROP USER SQL: %s", sql)
	}
}

func TestCheckUserExistsSQL(t *testing.T) {
	sql := CheckUserExistsSQL("mitosis_dump")
	if !strings.Contains(sql, "mysql.user") {
		t.Errorf("expected query against mysql.user: %s", sql)
	}
	if !strings.Contains(sql, "mitosis_dump") {
		t.Errorf("expected username in query: %s", sql)
	}
}

func TestEscapeSQLString(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"simple", "simple"},
		{"it's", `it\'s`},
		{`back\slash`, `back\\slash`},
		{`both'and\`, `both\'and\\`},
	}

	for _, tt := range tests {
		got := escapeSQLString(tt.input)
		if got != tt.expected {
			t.Errorf("escapeSQLString(%q) = %q, want %q", tt.input, got, tt.expected)
		}
	}
}
