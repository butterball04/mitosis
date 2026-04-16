package proxy

import (
	"context"
	"fmt"

	"github.com/butterball04/mitosis/internal/branch"
)

// ManagerResolver adapts branch.Manager to the BranchResolver interface.
type ManagerResolver struct {
	mgr *branch.Manager
}

// NewManagerResolver creates a resolver backed by branch.Manager.
func NewManagerResolver(mgr *branch.Manager) *ManagerResolver {
	return &ManagerResolver{mgr: mgr}
}

func (r *ManagerResolver) ResolveBranch(ctx context.Context, name string) (string, error) {
	_ = ctx
	b, err := r.mgr.Get(name)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("127.0.0.1:%d", b.Port), nil
}

func (r *ManagerResolver) ResumeBranchIfSuspended(ctx context.Context, name string) error {
	_ = ctx
	b, err := r.mgr.Get(name)
	if err != nil {
		return err
	}
	if b.ActualStatus == "suspended" || b.DesiredStatus == "suspended" {
		return r.mgr.Resume(name)
	}
	return nil
}

func (r *ManagerResolver) IsBranchReady(ctx context.Context, name string) bool {
	return r.mgr.IsBranchReady(ctx, name)
}
