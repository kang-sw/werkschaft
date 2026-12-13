package wsdashboard

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"
)

const coldReadEntries = 64
const coldReadBytes = 16 << 20
const coldReadIdle = 5 * time.Minute

type coldReadKey struct {
	id, path, kind string
	stamp          int64
}
type coldReadValue struct {
	body []byte
	used time.Time
}

// Historical file bodies are loaded only on explicit reads. Encoded values
// bound retained memory and give renderers independent mutable copies.
// No ring handles, leases, runner records or hot cache entries are retained.
type coldReadCache struct {
	mu     sync.Mutex
	values map[coldReadKey]coldReadValue
	bytes  int
	loads  uint64 // successful disk fills, for operation-count regression tests
}

func (c *coldReadCache) drop(k coldReadKey) { c.bytes -= len(c.values[k].body); delete(c.values, k) }
func (c *coldReadCache) pruneLocked(now time.Time) {
	for k, v := range c.values {
		if now.Sub(v.used) >= coldReadIdle {
			c.drop(k)
		}
	}
}
func (c *coldReadCache) prune(now time.Time) { c.mu.Lock(); defer c.mu.Unlock(); c.pruneLocked(now) }
func (c *coldReadCache) forget(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.values {
		if k.id == id {
			c.drop(k)
		}
	}
}
func (c *coldReadCache) read(k coldReadKey, now time.Time, out any, load func() (any, error)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneLocked(now)
	if v, ok := c.values[k]; ok {
		v.used = now
		c.values[k] = v
		return json.Unmarshal(v.body, out)
	}
	value, err := load()
	if err != nil {
		return err
	}
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	c.loads++
	if len(body) <= coldReadBytes {
		for len(c.values) >= coldReadEntries || c.bytes+len(body) > coldReadBytes {
			var oldest coldReadKey
			var at time.Time
			for key, v := range c.values {
				if at.IsZero() || v.used.Before(at) {
					oldest, at = key, v.used
				}
			}
			c.drop(oldest)
		}
		if c.values == nil {
			c.values = make(map[coldReadKey]coldReadValue)
		}
		c.values[k] = coldReadValue{body, now}
		c.bytes += len(body)
	}
	return json.Unmarshal(body, out)
}
func (r pageReader) coldRead(id, kind string, out any, load func() (any, error)) error {
	path := r.sessionDirFor(id)
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	// The resolved path contains both archive location and UTC bucket. The
	// directory stamp separates replacements at the same catalog location.
	key := coldReadKey{id, path, kind, info.ModTime().UnixNano()}
	if r.archive == nil {
		return fmt.Errorf("archive reader unavailable")
	}
	return r.archive.coldReads.read(key, r.clock(), out, load)
}
