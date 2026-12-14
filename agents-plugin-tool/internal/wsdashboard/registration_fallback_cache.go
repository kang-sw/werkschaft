package wsdashboard

import (
	"container/list"
	"path/filepath"
	"sync"
)

const (
	registrationFallbackMaxEntries = 4096
	registrationFallbackMaxBytes   = 8 << 20
)

// registrationFallbacks bounds catalog lookup and negative miss entries across
// archive fallback readers. Its leaf mutex never wraps I/O, callbacks, or other locks.
var registrationFallbacks registrationFallbackCache

type registrationFallbackCache struct {
	mu      sync.Mutex
	epoch   uint64
	entries map[registrationFallbackKey]*registrationFallbackItem
	lru     list.List
	bytes   int
}

type registrationFallbackItem struct {
	key      registrationFallbackKey
	entry    registrationFallbackEntry
	identity *byte
	bytes    int
	elem     *list.Element
}

func (c *registrationFallbackCache) get(key registrationFallbackKey, a *sessionArchive) (registrationFallbackEntry, uint64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	epoch := c.epoch
	token := registrationArchiveTokenLocked(a)
	item, ok := c.entries[key]
	if !ok {
		return registrationFallbackEntry{}, epoch, false
	}
	if item.identity != token {
		c.removeItemLocked(item)
		return registrationFallbackEntry{}, epoch, false
	}
	c.lru.MoveToFront(item.elem)
	return item.entry, epoch, true
}

func (c *registrationFallbackCache) store(key registrationFallbackKey, a *sessionArchive, epoch uint64, entry registrationFallbackEntry) {
	size := registrationFallbackEntryBytes(key, entry)
	c.mu.Lock()
	defer c.mu.Unlock()
	if epoch != c.epoch {
		return
	}
	if size > registrationFallbackMaxBytes {
		c.deleteLocked(key)
		return
	}
	token := registrationArchiveTokenLocked(a)
	if existing, ok := c.entries[key]; ok {
		c.bytes -= existing.bytes
		existing.entry = entry
		existing.identity = token
		existing.bytes = size
		c.bytes += size
		c.lru.MoveToFront(existing.elem)
	} else {
		if c.entries == nil {
			c.entries = make(map[registrationFallbackKey]*registrationFallbackItem)
		}
		item := &registrationFallbackItem{
			key:      key,
			entry:    entry,
			identity: token,
			bytes:    size,
		}
		item.elem = c.lru.PushFront(item)
		c.entries[key] = item
		c.bytes += size
	}
	for len(c.entries) > registrationFallbackMaxEntries || c.bytes > registrationFallbackMaxBytes {
		tail := c.lru.Back()
		if tail == nil {
			break
		}
		c.removeItemLocked(tail.Value.(*registrationFallbackItem))
	}
}

func (c *registrationFallbackCache) invalidate(dir, id string) {
	key := registrationFallbackKey{dir: filepath.Clean(dir), id: id}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	c.deleteLocked(key)
}

func registrationArchiveTokenLocked(a *sessionArchive) *byte {
	if a == nil {
		return nil
	}
	if a.registrationIdentity == nil {
		a.registrationIdentity = new(byte)
	}
	return a.registrationIdentity
}

func registrationFallbackEntryBytes(key registrationFallbackKey, entry registrationFallbackEntry) int {
	return len(key.dir) + len(key.id) + cap(entry.rowJSON)
}

func (c *registrationFallbackCache) deleteLocked(key registrationFallbackKey) {
	if item, ok := c.entries[key]; ok {
		c.removeItemLocked(item)
	}
}

func (c *registrationFallbackCache) removeItemLocked(item *registrationFallbackItem) {
	delete(c.entries, item.key)
	if item.elem != nil {
		c.lru.Remove(item.elem)
	}
	c.bytes -= item.bytes
}
