package wscompact

import (
	"context"
	"strings"
	"sync"
)

const (
	maxFoldWindow     = 200_000
	maxWindowEntries  = 256
	maxWindowKeyBytes = 1024
)

// WindowKey identifies a model independently of the session, account and effort.
type WindowKey struct {
	Harness, Provider, Model string
}

func (k WindowKey) trimmed() WindowKey {
	return WindowKey{strings.TrimSpace(k.Harness), strings.TrimSpace(k.Provider), strings.TrimSpace(k.Model)}
}

// DefaultFoldWindow uses the lower end of the expected range for small
// OpenAI models and unrecognized routes until the runtime reports a window.
func DefaultFoldWindow(key WindowKey) int {
	switch strings.TrimSpace(key.Harness) {
	case "claude", "agy":
		return maxFoldWindow
	default:
		return 128_000
	}
}

type windowEntry struct {
	window  int
	pending chan struct{}
}

// WindowCache shares one discovery per model over the daemon pool's lifetime.
// Its zero value is ready for use. Even failed attempts retain their entry.
// At capacity new keys use defaults so we never evict and re-probe a model.
type WindowCache struct {
	mu      sync.Mutex
	entries map[WindowKey]*windowEntry
}

// admit runs under mu. Clone trimmed keys to avoid retaining large source strings.
func (c *WindowCache) admit(key WindowKey) *windowEntry {
	if len(c.entries) >= maxWindowEntries ||
		len(key.Harness)+len(key.Provider)+len(key.Model) > maxWindowKeyBytes {
		return nil
	}
	if c.entries == nil {
		c.entries = make(map[WindowKey]*windowEntry)
	}
	entry := new(windowEntry)
	c.entries[WindowKey{strings.Clone(key.Harness), strings.Clone(key.Provider), strings.Clone(key.Model)}] = entry
	return entry
}

// Observe records a positive live window. Use the lowest known bound so a
// later status event or a racing probe cannot undo overflow learning.
func (c *WindowCache) Observe(key WindowKey, window int64) {
	if window <= 0 {
		return
	}
	key = key.trimmed()
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.entries[key]
	if entry == nil {
		entry = c.admit(key)
	}
	if entry != nil && (entry.window == 0 || window < int64(entry.window)) {
		entry.window = int(min(window, maxFoldWindow))
	}
}

// Tighten lowers the effective window after overflow, including on fallback.
func (c *WindowCache) Tighten(key WindowKey, limitTokens int) {
	if limitTokens <= 0 {
		return
	}
	key = key.trimmed()
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.entries[key]
	if entry == nil {
		entry = c.admit(key)
	}
	if entry != nil {
		entry.window = min(entry.effective(key), limitTokens)
	}
}

func (e *windowEntry) effective(key WindowKey) int {
	if e != nil && e.window > 0 {
		return e.window
	}
	return DefaultFoldWindow(key)
}

// Resolve returns the cached window or joins one cold probe within ctx's
// budget. A nil probe reads immediately without consuming the cold attempt.
func (c *WindowCache) Resolve(ctx context.Context, key WindowKey, probe func(context.Context) (int64, error)) int {
	key = key.trimmed()
	c.mu.Lock()
	entry := c.entries[key]
	if probe == nil || ctx.Err() != nil || (entry != nil && entry.pending == nil) {
		defer c.mu.Unlock()
		return entry.effective(key)
	}
	leader := entry == nil
	if leader {
		entry = c.admit(key)
		if entry == nil {
			c.mu.Unlock()
			return DefaultFoldWindow(key)
		}
		entry.pending = make(chan struct{})
	}
	done := entry.pending
	c.mu.Unlock()

	if leader {
		// Startup or credential lookup may outlive cancellation. Unblock all
		// waiters at the leader's deadline and discard a late probe result.
		result := make(chan int64, 1)
		go func() {
			if ctx.Err() != nil {
				return
			}
			window, err := probe(ctx)
			if err != nil {
				window = 0
			}
			result <- window
		}()
		select {
		case window := <-result:
			if ctx.Err() == nil {
				c.Observe(key, window)
			}
		case <-ctx.Done():
		}
		c.mu.Lock()
		entry.pending = nil
		close(done)
	} else {
		select {
		case <-done:
		case <-ctx.Done():
		}
		c.mu.Lock()
	}
	defer c.mu.Unlock()
	return entry.effective(key)
}
