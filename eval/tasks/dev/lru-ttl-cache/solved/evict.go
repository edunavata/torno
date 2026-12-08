package cache

import "time"

// Clock is the source of time of a Cache. A nil Clock means the real clock.
type Clock interface {
	// Now returns the current time.
	Now() time.Time
}

// EvictionReason explains why an entry left a Cache.
type EvictionReason string

// The reasons why an entry may leave a Cache.
const (
	// ReasonCapacity: the cache was over its capacity.
	ReasonCapacity EvictionReason = "capacity"

	// ReasonExpired: the time to live of the entry had passed.
	ReasonExpired EvictionReason = "expired"

	// ReasonReplaced: a Set stored a new entry under the same key.
	ReasonReplaced EvictionReason = "replaced"

	// ReasonDeleted: Delete removed the entry.
	ReasonDeleted EvictionReason = "deleted"
)

// Eviction describes an entry that left a Cache.
type Eviction[K comparable, V any] struct {
	// Key is the key of the entry.
	Key K

	// Value is the value the entry held when it left the cache. When Set
	// replaced it, this is the old value.
	Value V

	// Reason is why the entry left the cache.
	Reason EvictionReason
}
