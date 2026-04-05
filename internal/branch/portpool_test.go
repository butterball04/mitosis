package branch_test

import (
	"testing"

	"github.com/anuragdhingra/mitosis/internal/branch"
)

func TestPortPoolAllocatesFromRange(t *testing.T) {
	pool := branch.NewPortPool(4001, 4003)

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
	pool := branch.NewPortPool(4001, 4002)

	pool.Allocate()
	pool.Allocate()

	_, err := pool.Allocate()
	if err == nil {
		t.Fatal("Allocate() expected error when pool exhausted, got nil")
	}
}

func TestPortPoolReleaseAllowsReuse(t *testing.T) {
	pool := branch.NewPortPool(4001, 4002)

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
	pool := branch.NewPortPool(4001, 4005)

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
