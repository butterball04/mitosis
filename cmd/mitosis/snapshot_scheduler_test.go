package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

type fakeAutoSnapshotter struct {
	ready bool
	calls atomic.Int32
}

func (f *fakeAutoSnapshotter) ShouldAutoSnapshot() bool { return f.ready }

func (f *fakeAutoSnapshotter) SnapshotNoResult() error {
	f.calls.Add(1)
	return nil
}

func TestRunSnapshotSchedulerSnapshotsOnTickWhenReady(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ticks := make(chan time.Time)
	snapshotter := &fakeAutoSnapshotter{ready: true}
	done := make(chan struct{})

	go func() {
		runSnapshotScheduler(ctx, ticks, snapshotter)
		close(done)
	}()

	ticks <- time.Now()
	deadline := time.Now().Add(time.Second)
	for snapshotter.calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done

	if got := snapshotter.calls.Load(); got != 1 {
		t.Fatalf("snapshot calls = %d, want 1", got)
	}
}
