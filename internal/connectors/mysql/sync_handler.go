package mysql

import "github.com/butterball04/mitosis/internal/branch"

// SyncHandlerAdapter adapts a SyncManager to the api.SyncHandler interface.
// This is needed because SyncManager.Snapshot returns (*SnapshotResult, error)
// while the API interface expects Snapshot() error.
type SyncHandlerAdapter struct {
	SM *SyncManager
}

func (a *SyncHandlerAdapter) Init(force bool, background bool) error {
	return a.SM.Init(force, background)
}

func (a *SyncHandlerAdapter) Snapshot() error {
	_, err := a.SM.Snapshot()
	return err
}

func (a *SyncHandlerAdapter) Repair() error {
	return a.SM.Repair()
}

func (a *SyncHandlerAdapter) Status() branch.SyncState {
	return a.SM.Status()
}
