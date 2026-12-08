package wsdevassets

import "sync"

// Cache shares one build per immutable (generation, content revision) snapshot
// among every caller. Failed revisions are cached too; later publications retry.
// Four completed builds and the last good output are retained, all in RAM.
type Cache[T any] struct {
	mu       sync.Mutex
	entries  map[*Snapshot]*cacheEntry[T]
	order    []*Snapshot
	good     cacheEntry[T]
	goodRoot *Root
	goodGen  uint64
}

type cacheEntry[T any] struct {
	done  chan struct{}
	value T
	err   error
	valid bool
}

// Load returns a last-good value on a failed edit of the same source root.
// report receives the build error even when fallback makes Load successful.
// Different revisions can compile concurrently: an obsolete build never stalls
// requests for the new mount or overwrites its last-good output.
func (c *Cache[T]) Load(snap *Snapshot, build func() (T, error), report func(error)) (T, error) {
	c.mu.Lock()
	if e, ok := c.entries[snap]; ok {
		c.mu.Unlock()
		<-e.done
		return e.value, e.err
	}
	if c.entries == nil {
		c.entries = make(map[*Snapshot]*cacheEntry[T])
	}
	e := &cacheEntry[T]{done: make(chan struct{})}
	c.entries[snap] = e
	c.mu.Unlock()
	value, err := build()
	if report != nil {
		report(err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil && snap.Gen >= c.goodGen {
		c.goodGen = snap.Gen
		c.good = cacheEntry[T]{value: value, valid: true}
		c.goodRoot = snap.Root
	} else if err != nil && c.good.valid && c.goodRoot == snap.Root {
		value, err = c.good.value, nil
	}
	e.value, e.err = value, err
	if len(c.order) == 4 {
		delete(c.entries, c.order[0])
		c.order = c.order[1:]
	}
	c.order = append(c.order, snap)
	close(e.done)
	return value, err
}
