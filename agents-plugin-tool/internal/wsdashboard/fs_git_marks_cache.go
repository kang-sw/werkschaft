package wsdashboard

import (
	"container/list"
	"context"
	"sync"
	"time"
)

const (
	fsGitMarksMaxEntries   = 64
	fsGitMarksMaxBytes     = 4 << 20
	fsGitMarksRefreshAfter = time.Second
	fsGitMarksTTL          = 3 * time.Second
	fsGitMarksNegativeTTL  = time.Second
)

type fsGitMarksKey struct {
	full           string
	local, session bool
}
type fsGitMarksItem struct {
	key              fsGitMarksKey
	raw              []byte
	refresh, expires time.Time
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
	return c.getWithDiscard(ctx, key, load, func() {})
}

// Exactly one of load and discard runs. Only the winning loader owns its
// checked directory beyond this call, even if the first waiter cancels.
func (c *fsGitMarksCache) getWithDiscard(ctx context.Context, key fsGitMarksKey, load func() ([]byte, bool, error), discard func()) ([]byte, error) {
	c.mu.Lock()
	if err := ctx.Err(); err != nil {
		c.mu.Unlock()
		discard()
		return nil, err
	}
	now := c.clock()
	var item fsGitMarksItem
	var hit bool
	if e := c.entries[key]; e != nil {
		item = e.Value.(fsGitMarksItem)
		hit = now.Before(item.expires)
		if hit {
			c.lru.MoveToFront(e)
		} else {
			c.remove(e)
		}
	}
	flight := c.flights[key]
	start := flight == nil && (!hit || !now.Before(item.refresh))
	if start {
		if c.flights == nil {
			c.flights = make(map[fsGitMarksKey]*fsGitMarksFlight)
		}
		flight = &fsGitMarksFlight{done: make(chan struct{}), generation: c.generation}
		c.flights[key] = flight
	} else if !hit {
		flight.waiters++
	}
	c.mu.Unlock()

	if start {
		go c.run(key, flight, load)
	} else {
		discard()
	}
	if hit {
		return item.raw, nil
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-flight.done:
		return flight.raw, flight.err
	}
}

func (c *fsGitMarksCache) run(key fsGitMarksKey, flight *fsGitMarksFlight, load func() ([]byte, bool, error)) {
	raw, repo, err := load()
	c.mu.Lock()
	defer c.mu.Unlock()
	flight.raw, flight.err = raw, err
	defer close(flight.done)

	// Old readers may finish their snapshot. They must never replace
	// another generation's entry or detach its flight.
	if flight.generation != c.generation {
		return
	}
	delete(c.flights, key)
	if err != nil {
		return
	}
	if e := c.entries[key]; e != nil {
		c.remove(e)
	}
	if len(raw) > fsGitMarksMaxBytes {
		return
	}
	now := c.clock()
	expires := now.Add(fsGitMarksTTL)
	refresh := now.Add(fsGitMarksRefreshAfter)
	if !repo {
		expires = now.Add(fsGitMarksNegativeTTL)
		refresh = expires
	}
	if c.entries == nil {
		c.entries = make(map[fsGitMarksKey]*list.Element)
	}
	c.entries[key] = c.lru.PushFront(fsGitMarksItem{key, raw, refresh, expires})
	c.bytes += len(raw)
	for c.lru.Len() > fsGitMarksMaxEntries || c.bytes > fsGitMarksMaxBytes {
		c.remove(c.lru.Back())
	}
}
