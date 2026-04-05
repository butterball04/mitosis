package branch

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

type stateFile struct {
	Version  int                `json:"version"`
	Branches map[string]*Branch `json:"branches"`
}

func (mgr *Manager) PersistState() error {
	if mgr.config.StateFile == "" {
		return nil
	}

	mgr.mu.RLock()
	state := stateFile{
		Version:  1,
		Branches: mgr.branches,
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
	if err := os.WriteFile(tmpFile, data, 0644); err != nil {
		return fmt.Errorf("write state tmp: %w", err)
	}
	if err := os.Rename(tmpFile, mgr.config.StateFile); err != nil {
		return fmt.Errorf("rename state file: %w", err)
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

	var state stateFile
	if err := json.Unmarshal(data, &state); err != nil {
		return fmt.Errorf("unmarshal state: %w", err)
	}

	mgr.mu.Lock()
	defer mgr.mu.Unlock()

	mgr.branches = state.Branches
	if mgr.branches == nil {
		mgr.branches = make(map[string]*Branch)
	}

	// Rebuild port pool from loaded state
	for _, b := range mgr.branches {
		mgr.portPool.MarkUsed(b.Port)
	}

	return nil
}

func (mgr *Manager) Reconcile() error {
	// 1. Orphan cleanup: ZFS datasets not in state → destroy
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

	for _, ds := range datasets {
		if !knownBranches[ds] {
			mgr.zfs.DestroyBranch(ds)
		}
	}

	// 2. Stale state: branches whose ZFS dataset is gone → remove from state
	datasetSet := make(map[string]bool)
	for _, ds := range datasets {
		datasetSet[ds] = true
	}

	for name, b := range mgr.branches {
		if !datasetSet[name] {
			mgr.portPool.Release(b.Port)
			delete(mgr.branches, name)
			continue
		}

		// 3. Container reconciliation: running but container gone → mark suspended
		if b.ActualStatus == "running" {
			if !mgr.mysql.IsReady(name) {
				b.ActualStatus = "suspended"
			}
		}
	}

	return nil
}
