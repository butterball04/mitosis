package sync_test

import (
	"strings"
	"testing"

	mitosync "github.com/butterball04/mitosis/internal/sync"
)

func TestParseMydumperMetadata(t *testing.T) {
	metadata := `Started dump at: 2026-04-06 14:00:00
SHOW MASTER STATUS:
	Log: mysql-bin-changelog.000123
	Pos: 456789
	GTID:

Finished dump at: 2026-04-06 14:05:00
`
	binlogFile, binlogPos, err := mitosync.ParseMydumperMetadata(metadata)
	if err != nil {
		t.Fatalf("ParseMydumperMetadata() error: %v", err)
	}
	if binlogFile != "mysql-bin-changelog.000123" {
		t.Errorf("binlogFile = %q, want %q", binlogFile, "mysql-bin-changelog.000123")
	}
	if binlogPos != 456789 {
		t.Errorf("binlogPos = %d, want 456789", binlogPos)
	}
}

func TestParseMydumperMetadataError(t *testing.T) {
	_, _, err := mitosync.ParseMydumperMetadata("no metadata here")
	if err == nil {
		t.Fatal("expected error for missing metadata, got nil")
	}
}

func TestMydumperCommand(t *testing.T) {
	args := mitosync.MydumperArgs(mitosync.DumpConfig{
		Host:      "mydb.rds.amazonaws.com",
		Port:      3306,
		User:      "mitosis",
		Password:  "secret",
		Threads:   4,
		OutputDir: "/mitosis/dump",
	})

	// --ssl is required for Aurora MySQL (caching_sha2_password).
	// --routines and --events are intentionally omitted: they require
	// privileges that RDS/Aurora refuses to grant to non-admin users.
	want := []string{
		"-h", "mydb.rds.amazonaws.com",
		"-P", "3306",
		"-u", "mitosis",
		"-t", "4",
		"--ssl",
		"--triggers",
		"--long-query-guard", "300",
		"--no-locks",
		"--trx-consistency-only",
		"--regex", `^(?!(mysql|information_schema|performance_schema|sys)\.)`,
		"-o", "/mitosis/dump",
	}
	for _, arg := range args {
		if strings.Contains(arg, "secret") {
			t.Fatalf("password leaked into mydumper argument %q", arg)
		}
	}

	if len(args) != len(want) {
		t.Fatalf("args length = %d, want %d\ngot:  %v\nwant: %v", len(args), len(want), args, want)
	}
	for i, arg := range args {
		if arg != want[i] {
			t.Errorf("args[%d] = %q, want %q", i, arg, want[i])
		}
	}
}

func TestMyloaderCommand(t *testing.T) {
	args := mitosync.MyloaderArgs(mitosync.LoadConfig{
		Host:     "127.0.0.1",
		Port:     3307,
		User:     "root",
		Threads:  4,
		InputDir: "/mitosis/dump",
	})

	want := []string{
		"-h", "127.0.0.1",
		"-P", "3307",
		"-u", "root",
		"-t", "4",
		"-d", "/mitosis/dump",
		"--overwrite-tables",
	}

	if len(args) != len(want) {
		t.Fatalf("args length = %d, want %d\ngot:  %v\nwant: %v", len(args), len(want), args, want)
	}
	for i, arg := range args {
		if arg != want[i] {
			t.Errorf("args[%d] = %q, want %q", i, arg, want[i])
		}
	}
}

func TestReplicationSQL(t *testing.T) {
	sql := mitosync.ChangeReplicationSourceSQL(mitosync.ReplicationConfig{
		Host:       "mydb.rds.amazonaws.com",
		Port:       3306,
		User:       "mitosis",
		Password:   "secret",
		BinlogFile: "mysql-bin-changelog.000123",
		BinlogPos:  456789,
	})

	// Should contain the key clauses
	if len(sql) == 0 {
		t.Fatal("expected non-empty SQL")
	}
	for _, want := range []string{
		"CHANGE REPLICATION SOURCE TO",
		"SOURCE_HOST",
		"mydb.rds.amazonaws.com",
		"SOURCE_SSL = 1",
		"SOURCE_LOG_FILE",
		"mysql-bin-changelog.000123",
		"SOURCE_LOG_POS",
		"456789",
	} {
		found := false
		for _, s := range []string{sql} {
			if containsStr(s, want) {
				found = true
			}
		}
		if !found {
			t.Errorf("SQL missing %q", want)
		}
	}
}

func containsStr(s, substr string) bool {
	return len(s) >= len(substr) && searchStr(s, substr)
}

func searchStr(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

func TestParseReplicaStatus(t *testing.T) {
	// Simulate the output from SHOW REPLICA STATUS parsed into a map
	status := map[string]string{
		"Replica_IO_Running":    "Yes",
		"Replica_SQL_Running":   "Yes",
		"Source_Log_File":       "mysql-bin-changelog.000127",
		"Exec_Source_Log_Pos":   "891234",
		"Seconds_Behind_Source": "0",
		"Last_SQL_Error":        "",
	}

	rs := mitosync.ParseReplicaStatus(status)
	if !rs.Running {
		t.Error("Running should be true when both IO and SQL threads are running")
	}
	if rs.BinlogFile != "mysql-bin-changelog.000127" {
		t.Errorf("BinlogFile = %q", rs.BinlogFile)
	}
	if rs.BinlogPos != 891234 {
		t.Errorf("BinlogPos = %d, want 891234", rs.BinlogPos)
	}
	if rs.SecondsBehind == nil || *rs.SecondsBehind != 0 {
		t.Errorf("SecondsBehind = %v, want 0", rs.SecondsBehind)
	}
}
