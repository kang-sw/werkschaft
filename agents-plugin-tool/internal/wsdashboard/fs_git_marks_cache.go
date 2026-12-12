package wsdashboard

import (
	"container/list"
	"context"
	"sync"
	"time"
)

const (
	fsGitMarksMaxEntries  = 64
	fsGitMarksMaxBytes    = 4 << 20
	fsGitMarksTTL         = 3 * time.Second
	fsGitMarksNegativeTTL = time.Second
)

type fsGitMarksKey struct {
	full           string
	local, session bool
}
type fsGitMarksItem struct {
	key     fsGitMarksKey
	raw     []byte
	expires time.Time
}
type fsGitMarksFlight struct {
	done       chan struct{}
	raw        []byte
	err        error
	generation uint64
	waiters    int
}

// Zero value is ready for use and remains scoped to its daemon.
type fsGitMarksCache struct {
	mu         sync.Mutex
	now        func() time.Time
	entries    map[fsGitMarksKey]*list.Element
	lru        list.List
	bytes      int
	flights    map[fsGitMarksKey]*fsGitMarksFlight
	generation uint64
}

func (c *fsGitMarksCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}
func (c *fsGitMarksCache) remove(e *list.Element) {
	item := e.Value.(fsGitMarksItem)
	delete(c.entries, item.key)
	c.bytes -= len(item.raw)
	c.lru.Remove(e)
}
func (c *fsGitMarksCache) purge(now time.Time) {
	for e := c.lru.Back(); e != nil; {
		prev := e.Prev()
		if !now.Before(e.Value.(fsGitMarksItem).expires) {
			c.remove(e)
		}
		e = prev
	}
}
func (c *fsGitMarksCache) invalidateAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation++
	c.entries = nil
	c.lru.Init()
	c.bytes = 0
	// Detach old flights: their readers finish, but cannot repopulate the cache.
	c.flights = nil
}
func (c *fsGitMarksCache) get(ctx context.Context, key fsGitMarksKey, load func() ([]byte, bool, error)) ([]byte, error) {
	c.mu.Lock()
	c.purge(c.clock())
	if e := c.entries[key]; e != nil {
		c.lru.MoveToFront(e)
		raw := e.Value.(fsGitMarksItem).raw
		c.mu.Unlock()
		return raw, nil
	}
	if flight := c.flights[key]; flight != nil {
		flight.waiters++
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-flight.done:
		}
		return flight.raw, flight.err
	}
	if c.flights == nil {
		c.flights = make(map[fsGitMarksKey]*fsGitMarksFlight)
	}
	flight := &fsGitMarksFlight{done: make(chan struct{}), generation: c.generation}
	c.flights[key] = flight
	c.mu.Unlock()
	raw, repo, err := load()
	c.mu.Lock()
	flight.raw, flight.err = raw, err
	current := flight.generation == c.generation
	if current {
		delete(c.flights, key)
		now := c.clock()
		c.purge(now)
		if err == nil && len(raw) <= fsGitMarksMaxBytes {
			ttl := fsGitMarksTTL
			if !repo {
				ttl = fsGitMarksNegativeTTL
			}
			if c.entries == nil {
				c.entries = make(map[fsGitMarksKey]*list.Element)
			}
			c.entries[key] = c.lru.PushFront(fsGitMarksItem{key, raw, now.Add(ttl)})
			c.bytes += len(raw)
			for c.lru.Len() > fsGitMarksMaxEntries || c.bytes > fsGitMarksMaxBytes {
				c.remove(c.lru.Back())
			}
		}
	}
	close(flight.done)
	c.mu.Unlock()
	// Existing readers may finish their original snapshot. Never retry
	// an invalidated load with its captured pre-write directory entries:
	// only a new request can read and cache the new generation.
	return raw, err
}
