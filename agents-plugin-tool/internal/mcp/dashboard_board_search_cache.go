package mcp

import (
	"container/list"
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
	lru  *list.Element
}
type boardSearchCacheSession struct {
	instance, revision uint64
	keys               map[boardSearchCacheKey]struct{}
}
type boardSearchCache struct {
	mu       sync.Mutex
	entries  map[boardSearchCacheKey]*boardSearchCacheEntry
	sessions map[string]*boardSearchCacheSession
	lru      list.List // oldest use first; idle expiry has the same ordering
	bytes    int
	timer    *time.Timer
	timerDue time.Time
	closed   bool
	observe  func(string)
}

// All index maintenance runs under mu. Removal touches only the affected entry.
func (c *boardSearchCache) remove(k boardSearchCacheKey) {
	v := c.entries[k]
	c.bytes -= v.size
	c.lru.Remove(v.lru)
	delete(c.entries, k)
	session := c.sessions[k.replyID]
	delete(session.keys, k)
	if len(session.keys) == 0 {
		delete(c.sessions, k.replyID)
	}
}
func (c *boardSearchCache) expire(now time.Time) {
	for e := c.lru.Front(); e != nil; e = c.lru.Front() {
		k := e.Value.(boardSearchCacheKey)
		if now.Sub(c.entries[k].used) < boardSearchCacheIdle {
			break
		}
		c.remove(k)
	}
}

// Unchanged sessions cost O(1); invalidation visits only that session's answers.
func (c *boardSearchCache) invalidate(k boardSearchCacheKey) {
	session := c.sessions[k.replyID]
	if session == nil || session.instance == k.instance && session.revision == k.revision {
		return
	}
	for old := range session.keys {
		c.remove(old)
	}
}

// schedule is called under mu. The LRU head is also the next idle deadline.
func (c *boardSearchCache) schedule(now time.Time) {
	if c.closed || c.lru.Len() == 0 {
		if c.timer != nil {
			c.timer.Stop()
		}
		c.timerDue = time.Time{}
		return
	}
	next := c.entries[c.lru.Front().Value.(boardSearchCacheKey)].used.Add(boardSearchCacheIdle)
	if next.Equal(c.timerDue) {
		return
	}
	c.timerDue = next
	delay := max(0, next.Sub(now))
	if c.timer == nil {
		c.timer = time.AfterFunc(delay, func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.timerDue = time.Time{}
			now := time.Now()
			c.expire(now)
			c.schedule(now)
		})
	} else {
		c.timer.Stop()
		c.timer.Reset(delay)
	}
}
func (c *boardSearchCache) lookup(k boardSearchCacheKey) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	c.expire(now)
	c.invalidate(k)
	var raw []byte
	if v := c.entries[k]; v != nil {
		v.used = now
		c.lru.MoveToBack(v.lru)
		raw = v.raw
	}
	c.schedule(now)
	return raw
}
func (c *boardSearchCache) store(k boardSearchCacheKey, raw []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	now := time.Now()
	c.expire(now)
	c.invalidate(k)
	size := cap(raw) + len(k.replyID) + len(k.mode) + len(k.query) + 256
	if size > boardSearchCacheBytes {
		c.schedule(now)
		return
	}
	if c.entries == nil {
		c.entries = make(map[boardSearchCacheKey]*boardSearchCacheEntry)
		c.sessions = make(map[string]*boardSearchCacheSession)
	}
	if c.entries[k] != nil {
		c.remove(k)
	}
	for len(c.entries) >= boardSearchCacheEntries || c.bytes+size > boardSearchCacheBytes {
		c.remove(c.lru.Front().Value.(boardSearchCacheKey))
	}
	session := c.sessions[k.replyID]
	if session == nil {
		session = &boardSearchCacheSession{instance: k.instance, revision: k.revision, keys: make(map[boardSearchCacheKey]struct{})}
		c.sessions[k.replyID] = session
	}
	session.keys[k] = struct{}{}
	c.entries[k] = &boardSearchCacheEntry{raw: raw, used: now, size: size, lru: c.lru.PushBack(k)}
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
	c.timerDue = time.Time{}
	c.entries = nil
	c.sessions = nil
	c.lru.Init()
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
