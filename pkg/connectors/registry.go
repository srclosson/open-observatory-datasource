package connectors

import (
	"fmt"
	"sort"
	"sync"
)

// --- Global registry ---

var (
	mu       sync.RWMutex
	byID     = make(map[string]Connector)
)

// Register registers a connector in the global registry. It panics on
// duplicate ID; the message names c.ID() and the existing registrant.
func Register(c Connector) {
	if err := RegisterErr(c); err != nil {
		panic(err)
	}
}

// RegisterErr registers a connector in the global registry. It returns an error if
// the ID is already registered.
func RegisterErr(c Connector) error {
	id := c.ID()
	mu.Lock()
	defer mu.Unlock()
	if existing, exists := byID[id]; exists {
		return fmt.Errorf("duplicate connector id %q (already registered by %q)", id, existing.ID())
	}
	byID[id] = c
	return nil
}

// Get retrieves a connector by its ID. Returns (connector, true) if found,
// (nil, false) otherwise.
func Get(id string) (Connector, bool) {
	mu.RLock()
	defer mu.RUnlock()
	c, ok := byID[id]
	return c, ok
}

// All returns all registered connectors, sorted by ID.
func All() []Connector {
	mu.RLock()
	defer mu.RUnlock()
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	result := make([]Connector, 0, len(ids))
	for _, id := range ids {
		result = append(result, byID[id])
	}
	return result
}

// Reset clears the registry. Intended for tests only.
func Reset() {
	mu.Lock()
	defer mu.Unlock()
	byID = make(map[string]Connector)
}
