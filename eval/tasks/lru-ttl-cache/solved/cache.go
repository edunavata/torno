// Package cache is a small in-memory cache of values of type V keyed by
// comparable values of type K.
package cache

import (
	"container/list"
	"sync"
	"time"
)

// entry is a stored value with its deadline. A zero expires means the entry
// never expires.
type entry[K comparable, V any] struct {
	key     K
	value   V
	expires time.Time
}

// expired reports whether the entry has reached its deadline at now.
func (e *entry[K, V]) expired(now time.Time) bool {
	return !e.expires.IsZero() && !now.Before(e.expires)
}

// Cache is an in-memory cache of values of type V keyed by values of type K.
// It is bounded by Capacity entries, ordered by recency of use, and every
// entry may carry a time to live.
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
	items map[K]*list.Element
	order *list.List // front is the most recently used entry.
}

// now returns the time of the clock of the cache.
func (c *Cache[K, V]) now() time.Time {
	if c.Clock == nil {
		return time.Now()
	}
	return c.Clock.Now()
}

// Get returns the value stored under k, and reports whether the cache holds a
// live entry under k.
func (c *Cache[K, V]) Get(k K) (V, bool) {
	var zero V

	c.mu.Lock()
	el, ok := c.items[k]
	if !ok {
		c.mu.Unlock()
		return zero, false
	}
	e := el.Value.(*entry[K, V])
	if e.expired(c.now()) {
		c.unlink(el)
		cb := c.OnEvict
		c.mu.Unlock()
		emit(cb, Eviction[K, V]{Key: e.key, Value: e.value, Reason: ReasonExpired})
		return zero, false
	}
	c.order.MoveToFront(el)
	v := e.value
	c.mu.Unlock()
	return v, true
}

// Set stores v under k for the given time to live. A ttl of zero or less means
// the entry never expires.
func (c *Cache[K, V]) Set(k K, v V, ttl time.Duration) {
	c.mu.Lock()
	if c.items == nil {
		c.items = make(map[K]*list.Element)
		c.order = list.New()
	}
	now := c.now()
	var expires time.Time
	if ttl > 0 {
		expires = now.Add(ttl)
	}

	var evicted []Eviction[K, V]
	if el, ok := c.items[k]; ok {
		old := el.Value.(*entry[K, V])
		evicted = append(evicted, Eviction[K, V]{Key: k, Value: old.value, Reason: ReasonReplaced})
		old.value = v
		old.expires = expires
		c.order.MoveToFront(el)
	} else {
		el := c.order.PushFront(&entry[K, V]{key: k, value: v, expires: expires})
		c.items[k] = el
	}

	if c.Capacity > 0 {
		live := c.liveLocked(now)
		for live > c.Capacity {
			el := c.leastRecentlyUsedLiveLocked(now)
			if el == nil {
				break
			}
			e := el.Value.(*entry[K, V])
			evicted = append(evicted, Eviction[K, V]{Key: e.key, Value: e.value, Reason: ReasonCapacity})
			c.unlink(el)
			live--
		}
	}
	cb := c.OnEvict
	c.mu.Unlock()

	for _, ev := range evicted {
		emit(cb, ev)
	}
}

// Len returns the number of live entries in the cache.
func (c *Cache[K, V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.liveLocked(c.now())
}

// Delete removes the entry stored under k, when the cache holds one.
func (c *Cache[K, V]) Delete(k K) {
	c.mu.Lock()
	el, ok := c.items[k]
	if !ok {
		c.mu.Unlock()
		return
	}
	e := el.Value.(*entry[K, V])
	c.unlink(el)
	cb := c.OnEvict
	c.mu.Unlock()

	emit(cb, Eviction[K, V]{Key: e.key, Value: e.value, Reason: ReasonDeleted})
}

// liveLocked returns the number of entries of the cache that have not expired
// at now. The lock must be held.
func (c *Cache[K, V]) liveLocked(now time.Time) int {
	live := 0
	for _, el := range c.items {
		if !el.Value.(*entry[K, V]).expired(now) {
			live++
		}
	}
	return live
}

// leastRecentlyUsedLiveLocked returns the element of the least recently used
// live entry, or nil when every entry has expired. The lock must be held.
func (c *Cache[K, V]) leastRecentlyUsedLiveLocked(now time.Time) *list.Element {
	for el := c.order.Back(); el != nil; el = el.Prev() {
		if !el.Value.(*entry[K, V]).expired(now) {
			return el
		}
	}
	return nil
}

// unlink removes the element from the order and from the map. The lock must be
// held.
func (c *Cache[K, V]) unlink(el *list.Element) {
	e := el.Value.(*entry[K, V])
	delete(c.items, e.key)
	c.order.Remove(el)
}

// emit calls cb when it is not nil.
func emit[K comparable, V any](cb func(Eviction[K, V]), ev Eviction[K, V]) {
	if cb != nil {
		cb(ev)
	}
}
