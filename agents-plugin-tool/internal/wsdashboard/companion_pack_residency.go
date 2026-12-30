package wsdashboard

import (
	"container/list"
	"crypto/sha256"
	"sync"
	"time"
)

const (
	companionResidentByteCap  = 40 << 20
	companionResidentEntryCap = 4096
	companionResidentIdleTTL  = 5 * time.Minute
)

type companionByteKey struct {
	id, rev, name string
	digest        [sha256.Size]byte
}

type companionResidentFile struct {
	key     companionByteKey
	data    []byte
	lastUse time.Time
}

// Only this cache owns resident local payloads. Published packs own metadata;
// eager validation and write models are temporary and never enter active.
type companionByteResidency struct {
	mu        sync.Mutex
	files     map[companionByteKey]*list.Element
	use       list.List
	bytes     int
	evictions uint64
	now       func() time.Time // nil selects the daemon's wall clock
}

func (c *companionByteResidency) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *companionByteResidency) get(key companionByteKey) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.files[key]
	if e == nil {
		return nil, false
	}
	f := e.Value.(*companionResidentFile)
	if c.clock().Sub(f.lastUse) >= companionResidentIdleTTL {
		c.remove(e)
		return nil, false
	}
	f.lastUse = c.clock()
	c.use.MoveToFront(e)
	return f.data, true
}

func (c *companionByteResidency) put(key companionByteKey, raw []byte) []byte {
	if len(raw) > companionResidentByteCap {
		return raw
	}
	// ReadAll may leave spare backing capacity. Copy to an exact allocation so
	// the byte budget charges everything retained by the cache.
	data := make([]byte, len(raw))
	copy(data, raw)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.files == nil {
		c.files = make(map[companionByteKey]*list.Element)
	}
	if e := c.files[key]; e != nil {
		f := e.Value.(*companionResidentFile)
		f.lastUse = c.clock()
		c.use.MoveToFront(e)
		return f.data
	}
	for c.bytes+len(data) > companionResidentByteCap || len(c.files) >= companionResidentEntryCap {
		c.remove(c.use.Back())
	}
	f := &companionResidentFile{key: key, data: data, lastUse: c.clock()}
	c.files[key] = c.use.PushFront(f)
	c.bytes += len(data)
	return data
}

func (c *companionByteResidency) remove(e *list.Element) {
	f := e.Value.(*companionResidentFile)
	delete(c.files, f.key)
	c.bytes -= len(f.data)
	c.evictions++
	c.use.Remove(e)
}

func (s *CompanionPackStore) sweepBytes(now time.Time) {
	c := &s.resident
	c.mu.Lock()
	defer c.mu.Unlock()
	for e := c.use.Back(); e != nil; e = c.use.Back() {
		if now.Sub(e.Value.(*companionResidentFile).lastUse) < companionResidentIdleTTL {
			break
		}
		c.remove(e)
	}
}
