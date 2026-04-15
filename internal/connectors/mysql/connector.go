package mysql

import (
	"context"
	"fmt"

	"github.com/butterball04/mitosis/internal/config"
	"github.com/butterball04/mitosis/internal/connector"
)

// MySQLConnector implements the connector.Connector interface for MySQL.
type MySQLConnector struct{}

// NewConnector creates a new MySQL connector.
func NewConnector() *MySQLConnector {
	return &MySQLConnector{}
}

func (c *MySQLConnector) Type() connector.Type {
	return connector.TypeMySQL
}

func (c *MySQLConnector) DisplayName() string {
	return "MySQL"
}

func (c *MySQLConnector) ValidateServerConfig(_ context.Context, cfg *config.ServerConfig) error {
	if cfg.Source.Host == "" {
		return fmt.Errorf("source.host is required")
	}
	if cfg.Source.Port <= 0 || cfg.Source.Port > 65535 {
		return fmt.Errorf("source.port must be between 1 and 65535")
	}
	return nil
}
