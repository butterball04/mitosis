package connector

import (
	"fmt"
	"sync"
)

// Registry holds registered connectors indexed by type.
type Registry struct {
	mu         sync.RWMutex
	connectors map[Type]Connector
}

// NewRegistry creates an empty connector registry.
func NewRegistry() *Registry {
	return &Registry{
		connectors: make(map[Type]Connector),
	}
}

// Register adds a connector to the registry.
func (r *Registry) Register(c Connector) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	t := c.Type()
	if _, exists := r.connectors[t]; exists {
		return fmt.Errorf("connector %q already registered", t)
	}
	r.connectors[t] = c
	return nil
}

// Get returns the connector for the given type.
func (r *Registry) Get(t Type) (Connector, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	c, ok := r.connectors[t]
	if !ok {
		return nil, fmt.Errorf("unknown connector type %q", t)
	}
	return c, nil
}

// List returns all registered connectors.
func (r *Registry) List() []Connector {
	r.mu.RLock()
	defer r.mu.RUnlock()

	result := make([]Connector, 0, len(r.connectors))
	for _, c := range r.connectors {
		result = append(result, c)
	}
	return result
}
