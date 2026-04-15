package mysql_test

import (
	"fmt"
	"testing"

	mysqlconn "github.com/butterball04/mitosis/internal/connectors/mysql"
)

func TestHasLongRunningQueries_ReturnsTrueWhenExceedsMax(t *testing.T) {
	checker := func() ([]mysqlconn.ProcessInfo, error) {
		return []mysqlconn.ProcessInfo{
			{ID: 1, User: "app", Time: 10, Command: "Query", Info: "SELECT SLEEP(600)"},
			{ID: 2, User: "repl", Time: 500, Command: "Query", Info: "INSERT INTO big_table ..."},
		}, nil
	}

	found, procs := mysqlconn.HasLongRunningQueries(checker, 300)
	if !found {
		t.Fatal("HasLongRunningQueries() = false, want true")
	}
	if len(procs) != 1 {
		t.Fatalf("len(procs) = %d, want 1", len(procs))
	}
	if procs[0].ID != 2 {
		t.Errorf("procs[0].ID = %d, want 2", procs[0].ID)
	}
}

func TestHasLongRunningQueries_ReturnsFalseWhenAllUnder(t *testing.T) {
	checker := func() ([]mysqlconn.ProcessInfo, error) {
		return []mysqlconn.ProcessInfo{
			{ID: 1, User: "app", Time: 10, Command: "Query", Info: "SELECT 1"},
			{ID: 2, User: "app", Time: 50, Command: "Query", Info: "SELECT * FROM users"},
		}, nil
	}

	found, procs := mysqlconn.HasLongRunningQueries(checker, 300)
	if found {
		t.Fatal("HasLongRunningQueries() = true, want false")
	}
	if len(procs) != 0 {
		t.Fatalf("len(procs) = %d, want 0", len(procs))
	}
}

func TestHasLongRunningQueries_ReturnsFalseWhenEmpty(t *testing.T) {
	checker := func() ([]mysqlconn.ProcessInfo, error) {
		return nil, nil
	}

	found, procs := mysqlconn.HasLongRunningQueries(checker, 300)
	if found {
		t.Fatal("HasLongRunningQueries() = true, want false")
	}
	if len(procs) != 0 {
		t.Fatalf("len(procs) = %d, want 0", len(procs))
	}
}

func TestHasLongRunningQueries_ReturnsFalseOnError(t *testing.T) {
	checker := func() ([]mysqlconn.ProcessInfo, error) {
		return nil, fmt.Errorf("connection refused")
	}

	found, procs := mysqlconn.HasLongRunningQueries(checker, 300)
	if found {
		t.Fatal("HasLongRunningQueries() = true on error, want false")
	}
	if procs != nil {
		t.Fatalf("procs should be nil on error, got %v", procs)
	}
}

func TestHasLongRunningQueries_ExactThresholdNotIncluded(t *testing.T) {
	checker := func() ([]mysqlconn.ProcessInfo, error) {
		return []mysqlconn.ProcessInfo{
			{ID: 1, User: "app", Time: 300, Command: "Query", Info: "SELECT ..."},
		}, nil
	}

	found, procs := mysqlconn.HasLongRunningQueries(checker, 300)
	if found {
		t.Fatal("HasLongRunningQueries() = true for query at exact threshold, want false")
	}
	if len(procs) != 0 {
		t.Fatalf("len(procs) = %d, want 0", len(procs))
	}
}

func TestHasLongRunningQueries_MultipleOverThreshold(t *testing.T) {
	checker := func() ([]mysqlconn.ProcessInfo, error) {
		return []mysqlconn.ProcessInfo{
			{ID: 1, User: "app", Time: 301, Command: "Query", Info: "SELECT ..."},
			{ID: 2, User: "batch", Time: 600, Command: "Query", Info: "UPDATE ..."},
			{ID: 3, User: "app", Time: 5, Command: "Query", Info: "SELECT 1"},
		}, nil
	}

	found, procs := mysqlconn.HasLongRunningQueries(checker, 300)
	if !found {
		t.Fatal("HasLongRunningQueries() = false, want true")
	}
	if len(procs) != 2 {
		t.Fatalf("len(procs) = %d, want 2", len(procs))
	}
}
