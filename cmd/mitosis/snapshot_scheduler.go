package main

import (
	"context"
	"time"

	"github.com/rs/zerolog/log"
)

type autoSnapshotter interface {
	ShouldAutoSnapshot() bool
	SnapshotNoResult() error
}

func runSnapshotScheduler(ctx context.Context, ticks <-chan time.Time, snapshotter autoSnapshotter) {
	for {
		select {
		case _, ok := <-ticks:
			if !ok {
				return
			}
			if !snapshotter.ShouldAutoSnapshot() {
				log.Debug().Msg("scheduled snapshot skipped because sync is not ready")
				continue
			}
			log.Info().Msg("scheduled snapshot triggered")
			if err := snapshotter.SnapshotNoResult(); err != nil {
				log.Error().Err(err).Msg("scheduled snapshot failed")
			}
		case <-ctx.Done():
			return
		}
	}
}
