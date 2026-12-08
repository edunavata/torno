// Package cache is a small in-memory cache of values of type V keyed by
// comparable values of type K.
package cache

import (
	"sync"
	"time"
)

// Cache is an in-memory cache of values of type V keyed by values of type K.
//
// TODO(T212): the cache is a plain map today. It holds every entry for ever
// whatever its time to live, it grows without bound, it has no order of
// recency, and it never calls OnEvict.
type Cache[K comparable, V any] struct {
	// Capacity is the greatest number of live entries the cache may hold.
	// Zero or negative means no bound.
	Capacity int

	// Clock is the source of time of the cache. A nil Clock means the real
	// clock.
	Clock Clock

	// OnEvict, when it is not nil, is called for every entry that leaves the
	// cache, with the reason why. It is called outside the lock, so it may use
	// the cache.
	OnEvict func(Eviction[K, V])

	mu    sync.Mutex
	items map[K]V
}

// Get returns the value stored under k, and reports whether the cache holds a
// live entry under k.
func (c *Cache[K, V]) Get(k K) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	v, ok := c.items[k]
	return v, ok
}

// Set stores v under k for the given time to live. A ttl of zero or less means
// the entry never expires.
func (c *Cache[K, V]) Set(k K, v V, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.items == nil {
		c.items = make(map[K]V)
	}
	c.items[k] = v
}

// Len returns the number of live entries in the cache.
func (c *Cache[K, V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return len(c.items)
}

// Delete removes the entry stored under k, when the cache holds one.
func (c *Cache[K, V]) Delete(k K) {
	c.mu.Lock()
	defer c.mu.Unlock()

	delete(c.items, k)
}
