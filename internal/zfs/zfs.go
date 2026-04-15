package zfs

import "time"

type Snapshot struct {
	Name      string
	Created   time.Time
	UsedBytes uint64
}

type Manager interface {
	CreateSnapshot(name string) (string, error)
	ListSnapshots() ([]Snapshot, error)
	CreateBranch(snapshotName string, branchName string) (string, error)
	DestroyBranch(branchName string) error
	GetLatestSnapshot() (string, error)
	GetBranchDiskUsage(branchName string) (uint64, error)
	PruneSnapshots(keep int) error
	SetQuota(branchName string, quota string) error
	ListBranchDatasets() ([]string, error)
	GetDatasetCreationTime(branchName string) (time.Time, error)
}
