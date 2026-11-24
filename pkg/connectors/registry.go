package connectors

import (
	"errors"
	"sync"
)

// ErrConnectorNotFound is returned when a connector ID is not registered.
var ErrConnectorNotFound = errors.New("connector not found")

// registry is the global connector registry.
type registry struct {
	mu      sync.RWMutex
	connectors map[string]Connector
}

// NewRegistry creates a new empty connector registry.
func NewRegistry() *registry {
	return &registry{
		connectors: make(map[string]Connector),
	}
}

// Register adds a connector to the registry. It panics if a connector
// with the same ID is already registered, ensuring early failure on
// startup rather than silent misconfiguration.
func (r *registry) Register(c Connector) {
	r.mu.Lock()
	defer r.mu.Unlock()

	id := c.ID()
	if _, exists := r.connectors[id]; exists {
		panic(errors.New("duplicate connector ID: " + id))
	}
	r.connectors[id] = c
}

// Get retrieves a connector by its ID.
func (r *registry) Get(id string) (Connector, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	c, exists := r.connectors[id]
	if !exists {
		return nil, ErrConnectorNotFound
	}
	return c, nil
}

// All returns all registered connectors.
func (r *registry) All() []Connector {
	r.mu.RLock()
	defer r.mu.RUnlock()

	result := make([]Connector, 0, len(r.connectors))
	for _, c := range r.connectors {
		result = append(result, c)
	}
	return result
}

// Register registers a connector with the global singleton registry.
// This is the convenience wrapper for the common case where the global
// registry is used. It panics on duplicate IDs.
var (
	once sync.Once
	g *registry
)

// Register calls the global registry's Register method.
func Register(c Connector) {
	once.Do(func() {
		g = NewRegistry()
	})
	g.Register(c)
}

// Get calls the global registry's Get method.
func Get(id string) (Connector, error) {
	if g == nil {
		return nil, ErrConnectorNotFound
	}
	return g.Get(id)
}

// All calls the global registry's All method.
func All() []Connector {
	if g == nil {
		return nil
	}
	return g.All()
}