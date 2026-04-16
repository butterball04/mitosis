package diff

import (
	"context"
	"fmt"
	"testing"

	"github.com/butterball04/mitosis/internal/mysqlutil"
)

type fakeRunner struct {
	queries map[string]string
	errs    map[string]error
}

func (f *fakeRunner) Query(_ context.Context, target string, sql string) (string, error) {
	key := target + "::" + sql
	if err, ok := f.errs[key]; ok {
		return "", err
	}
	out, ok := f.queries[key]
	if !ok {
		return "", fmt.Errorf("missing query stub for %s", key)
	}
	return out, nil
}

func (f *fakeRunner) Exec(_ context.Context, target string, sql string) error {
	return nil
}

func TestSchemaDiffDetectsAddedColumnAndIndex(t *testing.T) {
	runner := &fakeRunner{
		queries: map[string]string{
			"mysql://root:branch-pass@127.0.0.1:4001::" + listTablesSQL: "app\tusers",
			"mysql://root:@127.0.0.1:3307::" + listTablesSQL:          "app\tusers",
			"mysql://root:branch-pass@127.0.0.1:4001::SHOW CREATE TABLE `app`.`users`": "users\tCREATE TABLE `users` (\n  `id` bigint NOT NULL,\n  `email_verified` tinyint(1) DEFAULT 0,\n  PRIMARY KEY (`id`),\n  KEY `idx_email_verified` (`email_verified`)\n) ENGINE=InnoDB",
			"mysql://root:@127.0.0.1:3307::SHOW CREATE TABLE `app`.`users`":              "users\tCREATE TABLE `users` (\n  `id` bigint NOT NULL,\n  PRIMARY KEY (`id`)\n) ENGINE=InnoDB",
		},
	}

	engine := NewMySQLEngine(runner)
	got, err := engine.SchemaDiff(context.Background(), "mysql://root:branch-pass@127.0.0.1:4001", "mysql://root:@127.0.0.1:3307")
	if err != nil {
		t.Fatalf("SchemaDiff() error: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len(schemaDiff) = %d, want 1", len(got))
	}
	if got[0].Table != "app.users" {
		t.Fatalf("table = %q, want app.users", got[0].Table)
	}
	if len(got[0].Changes) != 2 {
		t.Fatalf("len(changes) = %d, want 2", len(got[0].Changes))
	}
	if got[0].Changes[0].Type != "add_column" || got[0].Changes[0].Column != "email_verified" {
		t.Fatalf("first change = %#v, want add_column email_verified", got[0].Changes[0])
	}
	if got[0].Changes[1].Type != "add_index" || got[0].Changes[1].Index != "idx_email_verified" {
		t.Fatalf("second change = %#v, want add_index idx_email_verified", got[0].Changes[1])
	}
}

func TestSchemaDiffReturnsEmptyWhenIdentical(t *testing.T) {
	createStmt := "users\tCREATE TABLE `users` (\n  `id` bigint NOT NULL,\n  PRIMARY KEY (`id`)\n) ENGINE=InnoDB"
	runner := &fakeRunner{
		queries: map[string]string{
			"branch::" + listTablesSQL:                        "app\tusers",
			"base::" + listTablesSQL:                          "app\tusers",
			"branch::SHOW CREATE TABLE `app`.`users`":         createStmt,
			"base::SHOW CREATE TABLE `app`.`users`":           createStmt,
			"branch::" + tableStatsSQL:                        "app\tusers\t10\t1024",
			"base::" + tableStatsSQL:                          "app\tusers\t10\t1024",
			"branch::CHECKSUM TABLE `app`.`users`":            "app.users\t123",
			"base::CHECKSUM TABLE `app`.`users`":              "app.users\t123",
		},
	}

	engine := NewMySQLEngine(runner)
	schemaDiff, err := engine.SchemaDiff(context.Background(), "branch", "base")
	if err != nil {
		t.Fatalf("SchemaDiff() error: %v", err)
	}
	if len(schemaDiff) != 0 {
		t.Fatalf("schemaDiff = %#v, want empty", schemaDiff)
	}

	rowDeltas, err := engine.RowDeltas(context.Background(), "branch", "base")
	if err != nil {
		t.Fatalf("RowDeltas() error: %v", err)
	}
	if len(rowDeltas) != 0 {
		t.Fatalf("rowDeltas = %#v, want empty", rowDeltas)
	}
}

func TestRowDeltasDetectInsertDeleteAndChecksumUpdates(t *testing.T) {
	runner := &fakeRunner{
		queries: map[string]string{
			"branch::" + tableStatsSQL:             "app\tusers\t12\t1024\napp\torders\t8\t2048\napp\tsessions\t20\t1024",
			"base::" + tableStatsSQL:               "app\tusers\t10\t1024\napp\torders\t10\t2048\napp\tsessions\t20\t1024",
			"branch::CHECKSUM TABLE `app`.`users`": "app.users\t100",
			"base::CHECKSUM TABLE `app`.`users`":   "app.users\t90",
			"branch::CHECKSUM TABLE `app`.`orders`": "app.orders\t80",
			"base::CHECKSUM TABLE `app`.`orders`":   "app.orders\t80",
			"branch::CHECKSUM TABLE `app`.`sessions`": "app.sessions\t77",
			"base::CHECKSUM TABLE `app`.`sessions`":   "app.sessions\t70",
		},
	}

	engine := NewMySQLEngine(runner)
	got, err := engine.RowDeltas(context.Background(), "branch", "base")
	if err != nil {
		t.Fatalf("RowDeltas() error: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("len(rowDeltas) = %d, want 3", len(got))
	}

	assertRowDelta := func(table string, inserts, updates, deletes int64) {
		t.Helper()
		for _, delta := range got {
			if delta.Table == table {
				if delta.Inserts != inserts || delta.Updates != updates || delta.Deletes != deletes {
					t.Fatalf("%s delta = %#v, want inserts=%d updates=%d deletes=%d", table, delta, inserts, updates, deletes)
				}
				return
			}
		}
		t.Fatalf("missing row delta for %s", table)
	}

	assertRowDelta("app.users", 2, 0, 0)
	assertRowDelta("app.orders", 0, 0, 2)
	assertRowDelta("app.sessions", 0, 1, 0)
}

func TestParseConnectionInfoAcceptsDSNAndAddr(t *testing.T) {
	dsnInfo, err := mysqlutil.ParseConnInfo("mysql://root:secret@127.0.0.1:3306")
	if err != nil {
		t.Fatalf("ParseConnInfo(dsn) error: %v", err)
	}
	if dsnInfo.User != "root" || dsnInfo.Password != "secret" || dsnInfo.Port != 3306 {
		t.Fatalf("dsn info = %#v", dsnInfo)
	}

	addrInfo, err := mysqlutil.ParseConnInfo("127.0.0.1:3307")
	if err != nil {
		t.Fatalf("ParseConnInfo(addr) error: %v", err)
	}
	if addrInfo.User != "root" || addrInfo.Port != 3307 {
		t.Fatalf("addr info = %#v", addrInfo)
	}
}
