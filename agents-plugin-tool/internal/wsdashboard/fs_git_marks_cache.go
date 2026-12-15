package wsdashboard

import (
	"container/list"
	"context"
	"errors"
	"sync"
	"time"
)

const (
	fsGitMarksMaxWorkers   = 4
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

var errFSGitMarksInvalidated = errors.New("Git marks directory invalidated")

// Zero value is ready for use and remains scoped to its daemon.
type fsGitMarksCache struct {
	mu         sync.Mutex
	now        func() time.Time
	entries    map[fsGitMarksKey]*list.Element
	lru        list.List
	bytes      int
	flights    map[fsGitMarksKey]*fsGitMarksFlight
	generation uint64

	// Unlike flights, these span all generations, including detached reads.
	active   int
	capacity chan struct{}
	lifetime context.Context
	cancel   context.CancelFunc
	drained  chan struct{} // non-nil once admission is closed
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
	c.wakeWaiters()
}

func (c *fsGitMarksCache) currentGeneration() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.generation
}

// Called under mu. All waiting handlers must recheck the key because one
// available slot can satisfy several readers with a single flight.
func (c *fsGitMarksCache) wakeWaiters() {
	if c.capacity != nil {
		close(c.capacity)
		c.capacity = nil
	}
}

func (c *fsGitMarksCache) beginClose() <-chan struct{} {
	c.mu.Lock()
	if c.drained == nil {
		c.drained = make(chan struct{})
		if c.active == 0 {
			close(c.drained)
		}
		c.wakeWaiters()
	}
	cancel, drained := c.cancel, c.drained
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return drained
}

func (c *fsGitMarksCache) lookupLocked(key fsGitMarksKey, now time.Time) (fsGitMarksItem, bool) {
	if e := c.entries[key]; e != nil {
		item := e.Value.(fsGitMarksItem)
		if now.Before(item.expires) {
			c.lru.MoveToFront(e)
			return item, true
		}
		c.remove(e)
	}
	return fsGitMarksItem{}, false
}

// Exactly one of load and discard runs. Only the winning loader owns its
// checked directory beyond this call, even if the first waiter cancels.
func (c *fsGitMarksCache) getChecked(ctx context.Context, key fsGitMarksKey, generation uint64, load func(context.Context) ([]byte, bool, error), discard func()) ([]byte, error) {
	for {
		c.mu.Lock()
		err := ctx.Err()
		if c.drained != nil {
			err = context.Canceled
		} else if err == nil && generation != c.generation {
			err = errFSGitMarksInvalidated
		}
		if err != nil {
			c.mu.Unlock()
			discard()
			return nil, err
		}
		now := c.clock()
		item, hit := c.lookupLocked(key, now)
		flight := c.flights[key]
		if !hit && flight == nil && c.active >= fsGitMarksMaxWorkers {
			// Only the requesting handler waits. Reserve no flight or worker.
			if c.capacity == nil {
				c.capacity = make(chan struct{})
			}
			ready := c.capacity
			c.mu.Unlock()
			select {
			case <-ctx.Done():
				discard()
				return nil, ctx.Err()
			case <-ready:
				continue
			}
		}
		start := flight == nil && c.active < fsGitMarksMaxWorkers && (!hit || !now.Before(item.refresh))
		if start {
			if c.lifetime == nil {
				c.lifetime, c.cancel = context.WithCancel(context.Background())
			}
			if c.flights == nil {
				c.flights = make(map[fsGitMarksKey]*fsGitMarksFlight)
			}
			flight = &fsGitMarksFlight{done: make(chan struct{}), generation: generation}
			c.flights[key] = flight
			c.active++
			go c.run(key, flight, load)
		} else if !hit {
			flight.waiters++
		}
		c.mu.Unlock()
		if !start {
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
}

func (c *fsGitMarksCache) run(key fsGitMarksKey, flight *fsGitMarksFlight, load func(context.Context) ([]byte, bool, error)) {
	raw, repo, err := load(c.lifetime)
	c.mu.Lock()
	defer c.mu.Unlock()
	defer func() {
		c.active--
		c.wakeWaiters()
		if c.active == 0 && c.drained != nil {
			close(c.drained)
		}
	}()
	if c.drained != nil {
		raw, err = nil, context.Canceled
	}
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
