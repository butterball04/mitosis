package connector

import (
	"context"

	"github.com/butterball04/mitosis/internal/config"
)

// Type identifies a database connector.
type Type string

const (
	TypeMySQL Type = "mysql"
)

// Connector defines the minimum interface every database connector must implement.
type Connector interface {
	Type() Type
	DisplayName() string
	ValidateServerConfig(ctx context.Context, cfg *config.ServerConfig) error
}
