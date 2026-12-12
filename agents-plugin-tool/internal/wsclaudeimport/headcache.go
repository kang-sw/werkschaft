package wsclaudeimport

import (
	"container/list"
	"strings"
	"sync"
	"time"
)

type CacheStats struct {
	Hits, Misses, Evictions, CapacityEvictions, BytesEvictions, IdleEvictions uint64
	Entries                                                                   int
	Bytes                                                                     int64
}
type headKey struct {
	path        string
	size, mtime int64
}
type head struct{ prompt, id, cwd string }
type cacheEntry struct {
	key     headKey
	value   head
	touched time.Time
	bytes   int64
}
type headCache struct {
	mu         sync.Mutex
	order      *list.List
	entries    map[headKey]*list.Element
	maxEntries int
	maxBytes   int64
	ttl        time.Duration
	now        func() time.Time
	stats      CacheStats
}

func (c *headCache) remove(e *list.Element, reason string) {
	v := e.Value.(cacheEntry)
	delete(c.entries, v.key)
	c.order.Remove(e)
	c.stats.Bytes -= v.bytes
	c.stats.Evictions++
	switch reason {
	case "idle":
		c.stats.IdleEvictions++
	case "bytes":
		c.stats.BytesEvictions++
	default:
		c.stats.CapacityEvictions++
	}
}
func (c *headCache) expire(now time.Time) {
	for e := c.order.Back(); e != nil; {
		prev := e.Prev()
		if now.Sub(e.Value.(cacheEntry).touched) >= c.ttl {
			c.remove(e, "idle")
		}
		e = prev
	}
}
func (c *headCache) get(k headKey) (head, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	c.expire(now)
	if e := c.entries[k]; e != nil {
		v := e.Value.(cacheEntry)
		v.touched = now
		e.Value = v
		c.order.MoveToFront(e)
		c.stats.Hits++
		return v.value, true
	}
	c.stats.Misses++
	return head{}, false
}
func (c *headCache) put(k headKey, h head) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries[k] != nil {
		return
	}
	// Clone on ownership transfer to avoid retaining sliced backing buffers.
	k.path = strings.Clone(k.path)
	h = head{strings.Clone(h.prompt), strings.Clone(h.id), strings.Clone(h.cwd)}
	n := int64(len(k.path) + len(h.prompt) + len(h.id) + len(h.cwd) + 160)
	e := c.order.PushFront(cacheEntry{k, h, c.now(), n})
	c.entries[k] = e
	c.stats.Bytes += n
	for c.order.Len() > c.maxEntries {
		c.remove(c.order.Back(), "capacity")
	}
	for c.stats.Bytes > c.maxBytes {
		c.remove(c.order.Back(), "bytes")
	}
}
func (c *headCache) Stats() CacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expire(c.now())
	s := c.stats
	s.Entries = c.order.Len()
	return s
}
