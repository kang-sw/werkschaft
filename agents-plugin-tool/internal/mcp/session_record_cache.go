package mcp

import (
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// SessionRecordCaches shares daemon record reads without sharing per-server
// state. External file writers converge through a bounded revalidation window.
type SessionRecordCaches struct {
	mu    sync.Mutex
	roots map[string]*sessionRecordCache
	now   func() time.Time
	ttl   time.Duration
}

func NewSessionRecordCaches() *SessionRecordCaches { return &SessionRecordCaches{} }

func (r *SessionRecordCaches) cache(d sessionDirs) *sessionRecordCache {
	r.mu.Lock()
	defer r.mu.Unlock()
	root := filepath.Dir(d.sessions)
	if c := r.roots[root]; c != nil {
		return c
	}
	ttl := r.ttl
	if ttl == 0 {
		ttl = 3 * time.Second
	}
	if ttl < 2*time.Second {
		ttl = 2 * time.Second
	}
	if ttl > 5*time.Second {
		ttl = 5 * time.Second
	}
	now := r.now
	if now == nil {
		now = time.Now
	}
	c := &sessionRecordCache{
		dirs: d, now: now, ttl: ttl,
		entries: map[string]*sessionRecordEntry{},
		seq:     map[string]uint64{}, loading: map[string]chan struct{}{},
		byReply: map[string]map[string]struct{}{},
	}
	if r.roots == nil {
		r.roots = map[string]*sessionRecordCache{}
	}
	r.roots[root] = c
	return c
}

func (s *sessionStore) recordCache(d sessionDirs) *sessionRecordCache {
	if s.records == nil {
		return nil
	}
	return s.records.cache(d)
}

type sessionRecordEntry struct {
	data     []byte
	missing  bool
	loadedAt time.Time
	seq      uint64
	shared   any
}

type sessionTouchGuard struct {
	touchMu     sync.Mutex
	lastTouched map[string]time.Time
}

type sessionRecordCache struct {
	dirs    sessionDirs
	now     func() time.Time
	ttl     time.Duration
	mu      sync.Mutex
	entries map[string]*sessionRecordEntry
	// Per-path generation fences concurrent loads and discovery; forgotten paths
	// are deleted and compare against seqFloor to bound memory without ABA.
	seq      map[string]uint64
	seqGen   uint64
	seqFloor uint64
	loading  map[string]chan struct{}
	byReply  map[string]map[string]struct{}
	sessionTouchGuard
	hits, misses atomic.Int64
	// readFile is a test seam for deterministic load/write ordering.
	readFile func(string) ([]byte, error)
}

func (c *sessionRecordCache) seqLocked(path string) uint64 {
	if seq, ok := c.seq[path]; ok {
		return seq
	}
	return c.seqFloor
}

func (c *sessionRecordCache) advanceFloorLocked() {
	c.seqGen++
	c.seqFloor = c.seqGen
}

func (c *sessionRecordCache) dropPathLocked(path string) {
	delete(c.entries, path)
	if _, hadSeq := c.seq[path]; hadSeq {
		delete(c.seq, path)
		c.advanceFloorLocked()
	}
}

func (c *sessionRecordCache) keyForPath(path string) string {
	if filepath.Dir(path) == c.dirs.legacy {
		return strings.TrimSuffix(filepath.Base(path), ".json")
	}
	dir := filepath.Dir(path)
	if filepath.Dir(dir) == c.dirs.sessions {
		return filepath.Base(dir)
	}
	return ""
}

func (c *sessionRecordCache) indexPath(path string) {
	key := c.keyForPath(path)
	if key == "" {
		return
	}
	reply := wsmailbox.ReplyID(key)
	if c.byReply[reply] == nil {
		c.byReply[reply] = map[string]struct{}{}
	}
	c.byReply[reply][key] = struct{}{}
}

func (c *sessionRecordCache) read(path string, newValue func() any) ([]byte, any, error) {
	data, _, err := c.readShared(path, newValue)
	if err != nil {
		return nil, nil, err
	}
	value := newValue()
	if err := json.Unmarshal(data, value); err != nil {
		return nil, nil, err
	}
	return data, value, nil
}

func (c *sessionRecordCache) readShared(path string, newValue func() any) ([]byte, any, error) {
	for {
		c.mu.Lock()
		if e := c.entries[path]; e != nil {
			elapsed := c.now().Sub(e.loadedAt)
			if elapsed >= 0 && elapsed < c.ttl {
				if e.missing {
					c.hits.Add(1)
					c.mu.Unlock()
					return nil, nil, fs.ErrNotExist
				}
				v := newValue()
				if e.shared == nil || reflect.TypeOf(e.shared) != reflect.TypeOf(v) {
					if err := json.Unmarshal(e.data, v); err != nil {
						c.dropPathLocked(path)
						c.mu.Unlock()
						return nil, nil, err
					}
					e.shared = v
				}
				c.hits.Add(1)
				data, v := e.data, e.shared
				c.mu.Unlock()
				return data, v, nil
			}
		}
		if done := c.loading[path]; done != nil {
			c.mu.Unlock()
			<-done
			continue
		}
		done := make(chan struct{})
		c.loading[path] = done
		// A wake must fence this load before the source has discovered its key.
		// Missing and failed loads may leave an eviction hint; it grants no reads.
		c.indexPath(path)
		seq := c.seqLocked(path)
		c.misses.Add(1)
		c.mu.Unlock()

		read := c.readFile
		if read == nil {
			read = wsstate.ReadFile
		}
		data, err := read(path)
		var value any
		missing := errors.Is(err, fs.ErrNotExist)
		if err == nil {
			value = newValue()
			err = json.Unmarshal(data, value)
		}
		c.mu.Lock()
		changed := c.seqLocked(path) != seq
		if !changed {
			if err == nil || missing {
				c.entries[path] = &sessionRecordEntry{data: data, missing: missing, loadedAt: c.now(), seq: seq, shared: value}
				c.seq[path] = seq
			} else {
				// An expired value cannot hide a transient read or decode failure.
				c.dropPathLocked(path)
			}
		}
		delete(c.loading, path)
		close(done)
		c.mu.Unlock()
		if changed {
			continue
		}
		return data, value, err
	}
}

func (c *sessionRecordCache) put(path string, data []byte) {
	c.install(path, data, false)
}

func (c *sessionRecordCache) putMissing(path string) { c.install(path, nil, true) }

func (c *sessionRecordCache) install(path string, data []byte, missing bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seqGen++
	seq := c.seqGen
	c.seq[path] = seq
	c.entries[path] = &sessionRecordEntry{data: append([]byte(nil), data...), missing: missing, loadedAt: c.now(), seq: seq}
	c.indexPath(path)
}

// seqOf fences discovery evidence before its metadata checks or file read.
func (c *sessionRecordCache) seqOf(path string) uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.seqLocked(path)
}

// installIfUnchanged cannot replace a newer write-through or undo a forget.
// Advancing the sequence also fences a read-through already in flight.
func (c *sessionRecordCache) installIfUnchanged(path string, data []byte, missing bool, seq uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seqLocked(path) != seq {
		return
	}
	c.seqGen++
	next := c.seqGen
	c.seq[path] = next
	c.entries[path] = &sessionRecordEntry{data: append([]byte(nil), data...), missing: missing, loadedAt: c.now(), seq: next}
	c.indexPath(path)
}

func (c *sessionRecordCache) renewIfUnchanged(path string, seq uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.entries[path]; e != nil && c.seqLocked(path) == seq {
		e.loadedAt = c.now()
	}
}

func (c *sessionRecordCache) forgetIfUnchanged(path string, seq uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seqLocked(path) != seq {
		return
	}
	delete(c.entries, path)
	delete(c.seq, path)
	c.advanceFloorLocked()
}

func (c *sessionRecordCache) forgetKeyLocked(key string) {
	for _, part := range recordParts {
		path := c.dirs.partPath(key, part)
		delete(c.entries, path)
		delete(c.seq, path)
	}
	legacy := c.dirs.legacyPath(key)
	delete(c.entries, legacy)
	delete(c.seq, legacy)
	c.advanceFloorLocked()
	reply := wsmailbox.ReplyID(key)
	delete(c.byReply[reply], key)
	if len(c.byReply[reply]) == 0 {
		delete(c.byReply, reply)
	}
}

func (c *sessionRecordCache) forgetKey(key string) {
	c.mu.Lock()
	c.forgetKeyLocked(key)
	c.mu.Unlock()
}

func (c *sessionRecordCache) forgetReply(replyID string) {
	c.mu.Lock()
	for key := range c.byReply[replyID] {
		c.forgetKeyLocked(key)
	}
	c.mu.Unlock()
}

func (c *sessionRecordCache) keysForReply(replyID string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	keys := make([]string, 0, len(c.byReply[replyID]))
	for key := range c.byReply[replyID] {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func (s *sessionStore) touchGuard(d sessionDirs) *sessionTouchGuard {
	if c := s.recordCache(d); c != nil {
		return &c.sessionTouchGuard
	}
	return &s.sessionTouchGuard
}

func (s *sessionStore) touchState() *sessionTouchGuard {
	if s.records != nil {
		if d, err := s.dirs(); err == nil {
			return s.touchGuard(d)
		}
	}
	return &s.sessionTouchGuard
}
