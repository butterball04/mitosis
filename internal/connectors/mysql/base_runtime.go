package mysql

import (
	"github.com/butterball04/mitosis/internal/mysql"
)

// BaseRuntime manages the base MySQL replica container lifecycle.
// The MySQL connector owns base startup — it is not treated as a branch.
type BaseRuntime struct {
	engine  mysql.Engine
	dataDir string
	port    int
}

// NewBaseRuntime creates a BaseRuntime backed by the given mysql.Engine.
func NewBaseRuntime(engine mysql.Engine, dataDir string, port int) *BaseRuntime {
	return &BaseRuntime{engine: engine, dataDir: dataDir, port: port}
}

// BaseStatus represents the health and replication state of the base replica.
type BaseStatus struct {
	Healthy            bool `json:"healthy"`
	ReplicationRunning bool `json:"replication_running"`
	LagSeconds         *int `json:"lag_seconds,omitempty"`
}

// Start starts the base MySQL container via the engine.
func (b *BaseRuntime) Start() error {
	_, err := b.engine.StartBranch("base", b.dataDir, b.port, "")
	return err
}

// Stop stops and removes the base MySQL container.
func (b *BaseRuntime) Stop() error {
	return b.engine.StopBranch("base")
}

// IsHealthy returns true if the base container is running and responsive.
func (b *BaseRuntime) IsHealthy() bool {
	return b.engine.IsReady("base")
}

// Status returns the current health and replication status of the base runtime.
// ReplicationRunning and LagSeconds are populated by the caller that has
// access to replication state; this method provides the container-level health.
func (b *BaseRuntime) Status() BaseStatus {
	return BaseStatus{
		Healthy: b.IsHealthy(),
	}
}
