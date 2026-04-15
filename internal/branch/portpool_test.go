package branch_test

import (
	"strings"
	"testing"

	"github.com/butterball04/mitosis/internal/branch"
)

// alwaysAvailable is a port checker that considers all ports available.
func alwaysAvailable(port int) bool { return true }

func TestPortPoolAllocatesFromRange(t *testing.T) {
	pool := branch.NewPortPoolWithChecker(4001, 4003, alwaysAvailable)

	port, err := pool.Allocate()
	if err != nil {
		t.Fatalf("Allocate() error: %v", err)
	}
	if port != 4001 {
		t.Errorf("first Allocate() = %d, want 4001", port)
	}

	port, err = pool.Allocate()
	if err != nil {
		t.Fatalf("Allocate() error: %v", err)
	}
	if port != 4002 {
		t.Errorf("second Allocate() = %d, want 4002", port)
	}
}

func TestPortPoolErrorsWhenExhausted(t *testing.T) {
	pool := branch.NewPortPoolWithChecker(4001, 4002, alwaysAvailable)

	pool.Allocate()
	pool.Allocate()

	_, err := pool.Allocate()
	if err == nil {
		t.Fatal("Allocate() expected error when pool exhausted, got nil")
	}
}

func TestPortPoolExhaustedErrorIncludesDetails(t *testing.T) {
	pool := branch.NewPortPoolWithChecker(4001, 4002, alwaysAvailable)

	pool.Allocate()
	pool.Allocate()

	_, err := pool.Allocate()
	if err == nil {
		t.Fatal("expected error when pool exhausted")
	}

	msg := err.Error()
	if !strings.Contains(msg, "2/2") {
		t.Errorf("error message should contain branch count info, got: %s", msg)
	}
	if !strings.Contains(msg, "4001-4002") {
		t.Errorf("error message should contain port range, got: %s", msg)
	}
}

func TestPortPoolReleaseAllowsReuse(t *testing.T) {
	pool := branch.NewPortPoolWithChecker(4001, 4002, alwaysAvailable)

	port1, _ := pool.Allocate()
	pool.Allocate()

	pool.Release(port1)

	port, err := pool.Allocate()
	if err != nil {
		t.Fatalf("Allocate() after Release() error: %v", err)
	}
	if port != port1 {
		t.Errorf("Allocate() after Release() = %d, want %d", port, port1)
	}
}

func TestPortPoolMarkUsed(t *testing.T) {
	pool := branch.NewPortPoolWithChecker(4001, 4005, alwaysAvailable)

	// Mark some ports as already in use (e.g., loaded from state)
	pool.MarkUsed(4001)
	pool.MarkUsed(4003)

	port, err := pool.Allocate()
	if err != nil {
		t.Fatalf("Allocate() error: %v", err)
	}
	if port != 4002 {
		t.Errorf("Allocate() = %d, want 4002 (skipping used 4001)", port)
	}
}

func TestPortPoolSkipsTimeWaitPorts(t *testing.T) {
	// Simulate port 4001 being in TIME_WAIT
	checker := func(port int) bool {
		return port != 4001
	}
	pool := branch.NewPortPoolWithChecker(4001, 4005, checker)

	port, err := pool.Allocate()
	if err != nil {
		t.Fatalf("Allocate() error: %v", err)
	}
	if port != 4002 {
		t.Errorf("Allocate() = %d, want 4002 (4001 in TIME_WAIT)", port)
	}
}

func TestPortPoolAllPortsInTimeWait(t *testing.T) {
	// All ports are in TIME_WAIT
	checker := func(port int) bool { return false }
	pool := branch.NewPortPoolWithChecker(4001, 4002, checker)

	_, err := pool.Allocate()
	if err == nil {
		t.Fatal("expected error when all ports in TIME_WAIT")
	}
	if !strings.Contains(err.Error(), "no available ports") {
		t.Errorf("unexpected error message: %v", err)
	}
}
