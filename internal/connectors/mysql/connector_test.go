package mysql_test

import (
	"context"
	"testing"

	"github.com/butterball04/mitosis/internal/config"
	"github.com/butterball04/mitosis/internal/connector"
	mysqlconn "github.com/butterball04/mitosis/internal/connectors/mysql"
)

func TestMySQLConnector_TypeAndDisplayName(t *testing.T) {
	c := mysqlconn.NewConnector()

	if c.Type() != connector.TypeMySQL {
		t.Errorf("Type() = %q, want %q", c.Type(), connector.TypeMySQL)
	}
	if c.DisplayName() != "MySQL" {
		t.Errorf("DisplayName() = %q, want %q", c.DisplayName(), "MySQL")
	}
}

func validServerConfig() *config.ServerConfig {
	return &config.ServerConfig{
		Connector: config.ConnectorConfig{Type: "mysql"},
		Source: config.ServerSourceConfig{
			Host: "mydb.abc123.us-east-1.rds.amazonaws.com",
			Port: 3306,
		},
	}
}

func TestMySQLConnector_ValidateAcceptsValidConfig(t *testing.T) {
	c := mysqlconn.NewConnector()
	err := c.ValidateServerConfig(context.Background(), validServerConfig())
	if err != nil {
		t.Fatalf("ValidateServerConfig() unexpected error: %v", err)
	}
}

func TestMySQLConnector_ValidateRejectsMissingHost(t *testing.T) {
	c := mysqlconn.NewConnector()
	cfg := validServerConfig()
	cfg.Source.Host = ""

	err := c.ValidateServerConfig(context.Background(), cfg)
	if err == nil {
		t.Fatal("ValidateServerConfig() expected error for missing host, got nil")
	}
}

func TestMySQLConnector_ValidateRejectsBadPort(t *testing.T) {
	c := mysqlconn.NewConnector()
	cfg := validServerConfig()
	cfg.Source.Port = -1

	err := c.ValidateServerConfig(context.Background(), cfg)
	if err == nil {
		t.Fatal("ValidateServerConfig() expected error for bad port, got nil")
	}
}
