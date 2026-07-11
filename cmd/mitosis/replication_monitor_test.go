package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

type fakeReplicationRefresher struct {
	calls atomic.Int32
}

func (f *fakeReplicationRefresher) RefreshReplication() error {
	f.calls.Add(1)
	return nil
}

func TestRunReplicationMonitorRefreshesImmediatelyAndOnTick(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ticks := make(chan time.Time)
	refresher := &fakeReplicationRefresher{}
	done := make(chan struct{})

	go func() {
		runReplicationMonitor(ctx, ticks, refresher)
		close(done)
	}()

	deadline := time.Now().Add(time.Second)
	for refresher.calls.Load() < 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	ticks <- time.Now()
	deadline = time.Now().Add(time.Second)
	for refresher.calls.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done

	if got := refresher.calls.Load(); got != 2 {
		t.Fatalf("refresh calls = %d, want 2", got)
	}
}
