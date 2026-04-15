package mysql

import "time"

type BranchInstance struct {
	Name        string
	ContainerID string
	Port        int
	DataDir     string
	Status      string
	CreatedAt   time.Time
}

type ContainerInfo struct {
	Name        string
	ContainerID string
	Running     bool
}

type Engine interface {
	StartBranch(branchName string, dataDir string, port int, password string) (*BranchInstance, error)
	StopBranch(branchName string) error
	IsReady(branchName string) bool
	GetActiveConnections(branchName string, port int) (int, error)
	ListContainers(prefix string) ([]ContainerInfo, error)
}
