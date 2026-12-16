package mcp

import (
	"sync"
	"time"
)

const boardSearchCacheEntries = 128
const boardSearchCacheBytes = 8 << 20
const boardSearchCacheIdle = 45 * time.Second

type boardSearchCacheKey struct {
	replyID            string
	instance, revision uint64
	mode, query        string
}
type boardSearchCacheEntry struct {
	raw  []byte // immutable after publication
	used time.Time
	size int
}
type boardSearchCache struct {
	mu      sync.Mutex
	entries map[boardSearchCacheKey]boardSearchCacheEntry
	bytes   int
	timer   *time.Timer
	closed  bool
	observe func(string)
}

func (c *boardSearchCache) remove(k boardSearchCacheKey) {
	c.bytes -= c.entries[k].size
	delete(c.entries, k)
}
func (c *boardSearchCache) expire(now time.Time) {
	for k, v := range c.entries {
		if now.Sub(v.used) >= boardSearchCacheIdle {
			c.remove(k)
		}
	}
}

// schedule is called under mu. One timer expires idle data even without traffic.
func (c *boardSearchCache) schedule(now time.Time) {
	if c.timer != nil {
		c.timer.Stop()
	}
	if c.closed || len(c.entries) == 0 {
		return
	}
	next := now.Add(boardSearchCacheIdle)
	for _, v := range c.entries {
		if due := v.used.Add(boardSearchCacheIdle); due.Before(next) {
			next = due
		}
	}
	delay := max(0, next.Sub(now))
	if c.timer == nil {
		c.timer = time.AfterFunc(delay, func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.expire(time.Now())
			c.schedule(time.Now())
		})
	} else {
		c.timer.Reset(delay)
	}
}
func (c *boardSearchCache) lookup(k boardSearchCacheKey) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	c.expire(now)
	// A board incarnation or write invalidates all old answers for this session.
	for old := range c.entries {
		if old.replyID == k.replyID && (old.instance != k.instance || old.revision != k.revision) {
			c.remove(old)
		}
	}
	v, ok := c.entries[k]
	if ok {
		v.used = now
		c.entries[k] = v
	}
	c.schedule(now)
	return v.raw
}
func (c *boardSearchCache) store(k boardSearchCacheKey, raw []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	now := time.Now()
	c.expire(now)
	size := cap(raw) + len(k.replyID) + len(k.mode) + len(k.query) + 256
	if size > boardSearchCacheBytes {
		return
	}
	if c.entries == nil {
		c.entries = make(map[boardSearchCacheKey]boardSearchCacheEntry)
	}
	if _, ok := c.entries[k]; ok {
		c.remove(k)
	}
	for len(c.entries) >= boardSearchCacheEntries || c.bytes+size > boardSearchCacheBytes {
		var victim boardSearchCacheKey
		var oldest time.Time
		for key, v := range c.entries {
			if oldest.IsZero() || v.used.Before(oldest) {
				victim, oldest = key, v.used
			}
		}
		c.remove(victim)
	}
	c.entries[k] = boardSearchCacheEntry{raw: raw, used: now, size: size}
	c.bytes += size
	c.schedule(now)
}
func (c *boardSearchCache) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	if c.timer != nil {
		c.timer.Stop()
	}
	c.entries = nil
	c.bytes = 0
}

// The optional same-package test observer is set before serving.
func (s *WhiteboardStores) observeBoardSearch(stage string) {
	s.search.mu.Lock()
	fn := s.search.observe
	s.search.mu.Unlock()
	if fn != nil {
		fn(stage)
	}
}
