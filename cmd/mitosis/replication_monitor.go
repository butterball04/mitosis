package main

import (
	"context"
	"time"

	"github.com/rs/zerolog/log"
)

type replicationRefresher interface {
	RefreshReplication() error
}

func runReplicationMonitor(ctx context.Context, ticks <-chan time.Time, refresher replicationRefresher) {
	refresh := func() {
		if err := refresher.RefreshReplication(); err != nil {
			log.Warn().Err(err).Msg("replication health refresh failed")
		}
	}

	refresh()
	for {
		select {
		case _, ok := <-ticks:
			if !ok {
				return
			}
			refresh()
		case <-ctx.Done():
			return
		}
	}
}
