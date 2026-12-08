// Package cache caches backend responses in memory.
package cache

import "example.com/rename/internal/config"

// Cache is an in-memory response cache.
type Cache struct {
	opts config.ClientOptions
}

// New returns a Cache configured with opts.
func New(opts config.ClientOptions) *Cache {
	return &Cache{opts: opts}
}

// Retries returns the configured retry count.
func (c *Cache) Retries() int {
	return c.opts.Retries
}
