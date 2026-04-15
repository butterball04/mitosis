package connector_test

import (
	"context"
	"testing"

	"github.com/butterball04/mitosis/internal/config"
	"github.com/butterball04/mitosis/internal/connector"
)

// stubConnector is a minimal Connector for testing the registry.
type stubConnector struct {
	typ         connector.Type
	displayName string
}

func (s *stubConnector) Type() connector.Type                                              { return s.typ }
func (s *stubConnector) DisplayName() string                                               { return s.displayName }
func (s *stubConnector) ValidateServerConfig(_ context.Context, _ *config.ServerConfig) error { return nil }

func TestRegistry_RegisterAndGet(t *testing.T) {
	reg := connector.NewRegistry()
	stub := &stubConnector{typ: connector.TypeMySQL, displayName: "MySQL"}

	if err := reg.Register(stub); err != nil {
		t.Fatalf("Register() error: %v", err)
	}

	got, err := reg.Get(connector.TypeMySQL)
	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}
	if got.Type() != connector.TypeMySQL {
		t.Errorf("Type() = %q, want %q", got.Type(), connector.TypeMySQL)
	}
	if got.DisplayName() != "MySQL" {
		t.Errorf("DisplayName() = %q, want %q", got.DisplayName(), "MySQL")
	}
}

func TestRegistry_GetUnregisteredReturnsError(t *testing.T) {
	reg := connector.NewRegistry()

	_, err := reg.Get(connector.Type("postgres"))
	if err == nil {
		t.Fatal("Get() expected error for unregistered type, got nil")
	}
	want := `unknown connector type "postgres"`
	if err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
}

func TestRegistry_DoubleRegisterRejects(t *testing.T) {
	reg := connector.NewRegistry()
	stub := &stubConnector{typ: connector.TypeMySQL, displayName: "MySQL"}

	if err := reg.Register(stub); err != nil {
		t.Fatalf("first Register() error: %v", err)
	}

	err := reg.Register(stub)
	if err == nil {
		t.Fatal("second Register() expected error, got nil")
	}
}

func TestRegistry_ListReturnsAll(t *testing.T) {
	reg := connector.NewRegistry()
	reg.Register(&stubConnector{typ: connector.TypeMySQL, displayName: "MySQL"})
	reg.Register(&stubConnector{typ: connector.Type("postgres"), displayName: "PostgreSQL"})

	list := reg.List()
	if len(list) != 2 {
		t.Fatalf("List() returned %d connectors, want 2", len(list))
	}
}
