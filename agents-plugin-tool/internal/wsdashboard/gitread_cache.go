package wsdashboard

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// gitReadCache shares bounded detached reads. Request cancellation only ends
// that wait; the existing readGitChanges/readGitLog timeout bounds the worker.
type gitReadCache struct {
	mu      sync.Mutex
	entries map[string]*gitReadEntry
}
type gitReadEntry struct {
	done    chan struct{}
	value   any
	err     error
	expires time.Time
	invalid bool
}

const gitReadCacheMax = 64
const gitReadCacheTTL = 3 * time.Second

func (c *gitReadCache) get(ctx context.Context, key string, read func() (any, error)) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[string]*gitReadEntry)
	}
	now := time.Now()
	for k, e := range c.entries {
		if !e.expires.IsZero() && !now.Before(e.expires) {
			delete(c.entries, k)
		}
	}
	e := c.entries[key]
	if e == nil {
		if len(c.entries) >= gitReadCacheMax {
			for k, old := range c.entries {
				if !old.expires.IsZero() {
					delete(c.entries, k)
					break
				}
			}
		}
		if len(c.entries) >= gitReadCacheMax {
			c.mu.Unlock()
			return nil, fmt.Errorf("too many concurrent git reads")
		}
		e = &gitReadEntry{done: make(chan struct{})}
		c.entries[key] = e
		go func() {
			value, err := read()
			c.mu.Lock()
			e.value, e.err = value, err
			e.expires = time.Now().Add(gitReadCacheTTL)
			if err != nil || e.invalid {
				delete(c.entries, key)
			}
			close(e.done)
			c.mu.Unlock()
		}()
	}
	c.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-e.done:
		return e.value, e.err
	}
}

// Keep active calls joinable, but never retain a result begun before refresh.
// Logs include other worktrees and shared refs, so invalidate every log key.
func (c *gitReadCache) invalidate(root string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, e := range c.entries {
		if strings.HasPrefix(key, gitKey(root)+"\x00") || strings.Contains(key, "\x00log:") {
			if e.expires.IsZero() {
				e.invalid = true
			} else {
				delete(c.entries, key)
			}
		}
	}
}
