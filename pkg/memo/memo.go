// Package memo is a small in-memory cache with a fixed time-to-live, used for
// catalog lists and metadata that upstream APIs change at most daily.
package memo

import (
	"sync"
	"time"
)

// Cache maps keys to values loaded on first use and reloaded after ttl.
// Failed loads are not cached. Concurrent misses may load twice; that is
// harmless for idempotent GETs and keeps the lock out of network calls.
type Cache[K comparable, V any] struct {
	ttl time.Duration
	now func() time.Time

	mu sync.Mutex
	m  map[K]entry[V]
}

type entry[V any] struct {
	v  V
	at time.Time
}

// New creates a cache whose entries expire after ttl.
func New[K comparable, V any](ttl time.Duration) *Cache[K, V] {
	return &Cache[K, V]{ttl: ttl, now: time.Now, m: make(map[K]entry[V])}
}

// Get returns the cached value for key, calling load when it is missing or stale.
func (c *Cache[K, V]) Get(key K, load func() (V, error)) (V, error) {
	c.mu.Lock()
	e, ok := c.m[key]
	c.mu.Unlock()
	if ok && c.now().Sub(e.at) < c.ttl {
		return e.v, nil
	}
	v, err := load()
	if err != nil {
		var zero V
		return zero, err
	}
	c.mu.Lock()
	c.m[key] = entry[V]{v, c.now()}
	c.mu.Unlock()
	return v, nil
}
