package connector

import "context"

// CreateBranchRequest contains the parameters needed to create a branch runtime instance.
type CreateBranchRequest struct {
	BranchName string
	DataDir    string
	Port       int
	Password   string // MySQL root password for the branch container
}

// BranchRuntimeInstance is the result of creating or resuming a branch runtime.
type BranchRuntimeInstance struct {
	ContainerID string
}

// BranchRuntime defines the engine-specific operations for managing branch containers.
// This is the proven cross-engine contract: branch create/delete/suspend/resume
// is a real product primitive regardless of database engine.
type BranchRuntime interface {
	CreateBranch(ctx context.Context, req CreateBranchRequest) (*BranchRuntimeInstance, error)
	DeleteBranch(ctx context.Context, branchName string) error
	SuspendBranch(ctx context.Context, branchName string) error
	ResumeBranch(ctx context.Context, req CreateBranchRequest) (*BranchRuntimeInstance, error)
	IsBranchReady(ctx context.Context, branchName string) bool
	GetActiveConnections(ctx context.Context, branchName string, port int) (int, error)
}
