package mysql

import (
	"context"

	"github.com/butterball04/mitosis/internal/connector"
	"github.com/butterball04/mitosis/internal/mysql"
)

// BranchRuntime adapts the existing mysql.Engine to the connector.BranchRuntime interface.
type BranchRuntime struct {
	engine mysql.Engine
}

// NewBranchRuntime creates a BranchRuntime backed by the given mysql.Engine.
func NewBranchRuntime(engine mysql.Engine) *BranchRuntime {
	return &BranchRuntime{engine: engine}
}

func (r *BranchRuntime) CreateBranch(_ context.Context, req connector.CreateBranchRequest) (*connector.BranchRuntimeInstance, error) {
	instance, err := r.engine.StartBranch(req.BranchName, req.DataDir, req.Port, req.Password)
	if err != nil {
		return nil, err
	}
	return &connector.BranchRuntimeInstance{ContainerID: instance.ContainerID}, nil
}

func (r *BranchRuntime) DeleteBranch(_ context.Context, branchName string) error {
	return r.engine.StopBranch(branchName)
}

func (r *BranchRuntime) SuspendBranch(_ context.Context, branchName string) error {
	return r.engine.StopBranch(branchName)
}

func (r *BranchRuntime) ResumeBranch(_ context.Context, req connector.CreateBranchRequest) (*connector.BranchRuntimeInstance, error) {
	instance, err := r.engine.StartBranch(req.BranchName, req.DataDir, req.Port, req.Password)
	if err != nil {
		return nil, err
	}
	return &connector.BranchRuntimeInstance{ContainerID: instance.ContainerID}, nil
}

func (r *BranchRuntime) IsBranchReady(_ context.Context, branchName string) bool {
	return r.engine.IsReady(branchName)
}

func (r *BranchRuntime) GetActiveConnections(_ context.Context, branchName string, port int) (int, error) {
	return r.engine.GetActiveConnections(branchName, port)
}
