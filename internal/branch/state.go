package branch

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/rs/zerolog/log"
)

// stateFile is the legacy v1 on-disk state schema. Retained only for migration.
type stateFile struct {
	Version  int                `json:"version"`
	Branches map[string]*Branch `json:"branches"`
}

// currentStateVersion is the latest supported state file version.
const currentStateVersion = 2

func (mgr *Manager) PersistState() error {
	if mgr.config.StateFile == "" {
		return nil
	}

	mgr.mu.RLock()
	state := StateFileV2{
		Version:   currentStateVersion,
		Connector: "mysql",
		Sync:      mgr.sync,
		Branches:  mgr.branches,
	}
	mgr.mu.RUnlock()

	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal state: %w", err)
	}

	tmpFile := mgr.config.StateFile + ".tmp"
	if err := os.MkdirAll(filepath.Dir(mgr.config.StateFile), 0755); err != nil {
		return fmt.Errorf("create state dir: %w", err)
	}
	if err := os.WriteFile(tmpFile, data, 0600); err != nil {
		return fmt.Errorf("write state tmp: %w", err)
	}
	if err := os.Rename(tmpFile, mgr.config.StateFile); err != nil {
		return fmt.Errorf("rename state file: %w", err)
	}
	// Ensure final file has 0600 permissions (rename preserves tmp perms,
	// but be explicit in case the file already existed with different perms).
	if err := os.Chmod(mgr.config.StateFile, 0600); err != nil {
		return fmt.Errorf("chmod state file: %w", err)
	}

	return nil
}

func (mgr *Manager) LoadState() error {
	if mgr.config.StateFile == "" {
		return nil
	}

	data, err := os.ReadFile(mgr.config.StateFile)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read state: %w", err)
	}

	// Step 1: peek at the version field to decide how to unmarshal.
	var versionProbe struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(data, &versionProbe); err != nil {
		return fmt.Errorf("unmarshal state version: %w", err)
	}

	version := versionProbe.Version
	if version == 0 {
		// Missing version field — treat as v1.
		version = 1
	}

	if version > currentStateVersion {
		return fmt.Errorf(
			"state file version %d is newer than supported version %d; upgrade mitosis to read this state file",
			version, currentStateVersion,
		)
	}

	var state StateFileV2

	switch version {
	case 1:
		// Migrate v1 → v2
		var v1 stateFile
		if err := json.Unmarshal(data, &v1); err != nil {
			return fmt.Errorf("unmarshal v1 state: %w", err)
		}
		state = StateFileV2{
			Version:   currentStateVersion,
			Connector: "mysql",
			Sync:      SyncState{Phase: SyncPhaseIdle},
			Branches:  v1.Branches,
		}
		// Mark all existing branches as credentials_pending
		for _, b := range state.Branches {
			b.CredentialsPending = true
		}

	case 2:
		if err := json.Unmarshal(data, &state); err != nil {
			return fmt.Errorf("unmarshal v2 state: %w", err)
		}
	}

	mgr.mu.Lock()
	defer mgr.mu.Unlock()

	mgr.branches = state.Branches
	if mgr.branches == nil {
		mgr.branches = make(map[string]*Branch)
	}
	mgr.sync = state.Sync
	if mgr.sync.Phase == "" {
		// Treat missing/empty phase as idle — older state files or partially
		// initialized daemons may not set an explicit phase.
		mgr.sync.Phase = SyncPhaseIdle
	}

	// Rebuild port pool from loaded state
	for _, b := range mgr.branches {
		mgr.portPool.MarkUsed(b.Port)
	}

	return nil
}

// ReconcileConfig controls reconciliation behavior.
type ReconcileConfig struct {
	// Cleanup enables destructive actions. When false (report mode, default),
	// inconsistencies are logged as warnings but no datasets or state entries
	// are removed. When true (cleanup mode), orphan datasets and stale state
	// entries are actually deleted.
	Cleanup bool
}

// orphanAgeGuard is the minimum age a dataset must have before cleanup mode
// will destroy it. This protects against races with in-progress branch creation.
const orphanAgeGuard = 5 * time.Minute

func (mgr *Manager) Reconcile() error {
	return mgr.ReconcileWithConfig(ReconcileConfig{Cleanup: false})
}

func (mgr *Manager) ReconcileWithConfig(cfg ReconcileConfig) error {
	// 1. Orphan detection: ZFS datasets not in state
	datasets, err := mgr.zfs.ListBranchDatasets()
	if err != nil {
		return fmt.Errorf("list branch datasets: %w", err)
	}

	mgr.mu.Lock()
	defer mgr.mu.Unlock()

	knownBranches := make(map[string]bool)
	for name := range mgr.branches {
		knownBranches[name] = true
	}

	now := time.Now()
	for _, ds := range datasets {
		if !knownBranches[ds] {
			if cfg.Cleanup {
				// Age guard: skip datasets created less than 5 minutes ago
				createdAt, err := mgr.zfs.GetDatasetCreationTime(ds)
				if err == nil && now.Sub(createdAt) < orphanAgeGuard {
					log.Warn().Str("dataset", ds).
						Time("created_at", createdAt).
						Msg("reconcile: skipping young orphan dataset (age guard)")
					continue
				}
				log.Warn().Str("dataset", ds).
					Msg("reconcile: destroying orphan ZFS dataset")
				mgr.zfs.DestroyBranch(ds)
			} else {
				log.Warn().Str("dataset", ds).
					Msg("reconcile: orphan ZFS dataset detected (no matching state entry); run with --reconcile-cleanup to remove")
			}
		}
	}

	// 2. Stale state: branches whose ZFS dataset is gone
	datasetSet := make(map[string]bool)
	for _, ds := range datasets {
		datasetSet[ds] = true
	}

	for name, b := range mgr.branches {
		if !datasetSet[name] {
			if cfg.Cleanup {
				log.Warn().Str("branch", name).
					Msg("reconcile: removing stale state entry (ZFS dataset missing)")
				mgr.portPool.Release(b.Port)
				delete(mgr.branches, name)
			} else {
				log.Warn().Str("branch", name).
					Msg("reconcile: stale state entry (ZFS dataset missing); run with --reconcile-cleanup to remove")
			}
			continue
		}

		// 3. Container reconciliation: running but container gone → mark suspended
		//    This is non-destructive and applies in both modes.
		if b.ActualStatus == "running" {
			if !mgr.runtime.IsBranchReady(context.TODO(), name) {
				log.Warn().Str("branch", name).
					Msg("reconcile: container missing, marking branch as suspended")
				b.ActualStatus = "suspended"
			}
		}
	}

	return nil
}
