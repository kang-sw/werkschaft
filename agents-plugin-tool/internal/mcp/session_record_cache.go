package mcp

import (
	"container/list"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// SessionRecordCaches shares daemon record reads without sharing per-server
// state. External file writers converge through a bounded revalidation window.
type SessionRecordCaches struct {
	mu            sync.Mutex
	roots         map[string]*sessionRecordCache
	now           func() time.Time
	ttl           time.Duration
	maxEntries    int
	maxBytes      int64
	maxSeqEntries int

	sessionMu     sync.Mutex
	sessionClosed bool
	sessionBound  bool
	boundRoot     string
	sessionDB     *sessionDB
	bindCh        chan struct{}
	activeDBOps   sync.WaitGroup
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
	maxEntries, maxBytes, maxSeqEntries := r.maxEntries, r.maxBytes, r.maxSeqEntries
	if maxEntries <= 0 {
		maxEntries = 2048
	}
	if maxBytes <= 0 {
		maxBytes = 16 << 20
	}
	if maxSeqEntries <= 0 {
		maxSeqEntries = 2 * maxEntries
	}
	c := &sessionRecordCache{
		maxEntries: maxEntries, maxBytes: maxBytes, maxSeqEntries: maxSeqEntries,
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

func (s *sessionStore) withSessionDB(d sessionDirs, fn func(db *sessionDB) error) error {
	var records *SessionRecordCaches
	if s != nil {
		records = s.records
	}
	return records.withSessionDB(d, fn)
}

type sessionRecordEntry struct {
	data     []byte
	missing  bool
	loadedAt time.Time
	seq      uint64
	shared   any
	info     os.FileInfo
	racy     bool
	lru      *list.Element
}

type sessionTouchGuard struct {
	touchMu     sync.Mutex
	lastTouched map[string]time.Time
}

type sessionRecordCache struct {
	dirs       sessionDirs
	now        func() time.Time
	ttl        time.Duration
	mu         sync.Mutex
	entries    map[string]*sessionRecordEntry
	lru        list.List
	maxEntries int
	// maxBytes counts raw data only, excluding decoded shared values. It bounds
	// payload residency, not total heap. One oversized entry can remain resident.
	maxBytes                              int64
	bytes                                 int64
	maxSeqEntries                         int
	revalidated, evictions, invalidations int64
	// Per-path generation fences concurrent loads and discovery; forgotten paths
	// compare against seqFloor after explicit invalidation or a tombstone trim.
	seq      map[string]uint64
	seqGen   uint64
	seqFloor uint64
	loading  map[string]chan struct{}
	byReply  map[string]map[string]struct{}
	sessionTouchGuard
	hits, misses atomic.Int64
	// readFile is a test seam for deterministic load/write ordering.
	readFile func(string) ([]byte, error)
	stat     func(string) (os.FileInfo, error)
	// lineage is this root's daemon-shared lineage index, created on first
	// use (lineageIndex) and closed by SessionRecordCaches.Close.
	lineage *sessionLineage
}

// lineageIndex returns this root's persistent lineage, creating it unloaded on
// first use (no I/O).
func (c *sessionRecordCache) lineageIndex() *sessionLineage {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lineage == nil {
		c.lineage = newSessionLineage(c.dirs, true)
	}
	return c.lineage
}

// BindSessions opens and pins the daemon's exclusive sessions.db for
// cacheRoot. It refuses to reopen a closed registry or rebind a different root.
func (r *SessionRecordCaches) BindSessions(cacheRoot string) error {
	if r == nil {
		return errors.New("session record caches is nil")
	}
	root, err := canonicalSessionCacheRoot(cacheRoot)
	if err != nil {
		return err
	}
	r.sessionMu.Lock()
	defer r.sessionMu.Unlock()

	r.mu.Lock()
	if r.sessionClosed {
		r.mu.Unlock()
		return errSessionDBClosed
	}
	if r.sessionBound {
		bound := r.boundRoot
		r.mu.Unlock()
		if bound != root {
			return fmt.Errorf("session store already bound to %q, cannot bind %q", bound, root)
		}
		return nil
	}
	bindCh := make(chan struct{})
	r.bindCh = bindCh
	r.mu.Unlock()

	defer func() {
		r.mu.Lock()
		r.bindCh = nil
		r.mu.Unlock()
		close(bindCh)
	}()

	r.activeDBOps.Wait()

	d := sessionDirs{
		sessions: filepath.Join(root, sessionsDirName),
		legacy:   filepath.Join(root, legacyKeysDirName),
	}
	db, err := openSessionDB(d, true)
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.sessionBound = true
	r.boundRoot = root
	r.sessionDB = db
	r.mu.Unlock()
	return nil
}

func (r *SessionRecordCaches) withSessionDB(d sessionDirs, fn func(db *sessionDB) error) error {
	if fn == nil {
		return nil
	}
	root, err := canonicalSessionDirsRoot(d)
	if err != nil {
		return err
	}
	if r == nil {
		return withUnboundSessionDB(d, root, fn)
	}
	for {
		r.mu.Lock()
		if r.sessionClosed {
			r.mu.Unlock()
			return errSessionDBClosed
		}
		if ch := r.bindCh; ch != nil {
			r.mu.Unlock()
			<-ch
			continue
		}
		if r.sessionBound {
			if r.boundRoot != root {
				bound := r.boundRoot
				r.mu.Unlock()
				return fmt.Errorf("session store bound to %q, cannot access %q", bound, root)
			}
			db := r.sessionDB
			if db == nil {
				r.mu.Unlock()
				return errSessionDBClosed
			}
			r.activeDBOps.Add(1)
			r.mu.Unlock()
			defer r.activeDBOps.Done()
			return fn(db)
		}
		r.activeDBOps.Add(1)
		r.mu.Unlock()
		defer r.activeDBOps.Done()
		return withUnboundSessionDB(d, root, fn)
	}
}

const unboundSessionDBShards = 64

var unboundSessionDBMu [unboundSessionDBShards]sync.Mutex

func lockUnboundSessionDBRoot(root string) func() {
	h := fnv.New32a()
	_, _ = h.Write([]byte(root))
	mu := &unboundSessionDBMu[h.Sum32()%unboundSessionDBShards]
	mu.Lock()
	return mu.Unlock
}

func withUnboundSessionDB(d sessionDirs, root string, fn func(db *sessionDB) error) (retErr error) {
	unlock := lockUnboundSessionDBRoot(root)
	defer unlock()
	db, err := openSessionDB(d, false)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := db.close(); closeErr != nil {
			if retErr == nil {
				retErr = closeErr
			} else {
				retErr = errors.Join(retErr, closeErr)
			}
		}
	}()
	return fn(db)
}

// Close releases the bound sessions.db handle and every root's lineage index
// handle (flushing queued index writes best-effort and joining compaction).
// The daemon calls it before releasing its singleton lock; closed registries
// never reopen sessions.db.
func (r *SessionRecordCaches) Close() error {
	if r == nil {
		return nil
	}
	r.sessionMu.Lock()
	defer r.sessionMu.Unlock()

	r.mu.Lock()
	r.sessionClosed = true
	db := r.sessionDB
	r.sessionDB = nil
	caches := make([]*sessionRecordCache, 0, len(r.roots))
	for _, c := range r.roots {
		caches = append(caches, c)
	}
	r.mu.Unlock()

	r.activeDBOps.Wait()

	var errs []error
	if db != nil {
		if err := db.close(); err != nil {
			errs = append(errs, err)
		}
	}
	for _, c := range caches {
		c.mu.Lock()
		l := c.lineage
		c.mu.Unlock()
		if l != nil {
			if err := l.close(); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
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
	c.removeEntryLocked(path)
	c.pruneReplyLocked(path)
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

// hitLocked serves an immutable resident value, decoding only for a type change.
func (c *sessionRecordCache) hitLocked(path string, e *sessionRecordEntry, newValue func() any) ([]byte, any, error) {
	c.lru.MoveToFront(e.lru)
	if e.missing {
		c.hits.Add(1)
		return nil, nil, fs.ErrNotExist
	}
	v := newValue()
	if e.shared == nil || reflect.TypeOf(e.shared) != reflect.TypeOf(v) {
		if err := json.Unmarshal(e.data, v); err != nil {
			c.dropPathLocked(path)
			return nil, nil, err
		}
		e.shared = v
	}
	c.hits.Add(1)
	return e.data, e.shared, nil
}

func (c *sessionRecordCache) readShared(path string, newValue func() any) ([]byte, any, error) {
	for {
		c.mu.Lock()
		e := c.entries[path]
		if e != nil && !e.loadedAt.IsZero() {
			elapsed := c.now().Sub(e.loadedAt)
			if elapsed >= 0 && elapsed < c.ttl {
				data, v, err := c.hitLocked(path, e, newValue)
				c.mu.Unlock()
				return data, v, err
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
		c.indexPath(path)
		seq := c.seqLocked(path)
		c.mu.Unlock()

		stat := c.stat
		if stat == nil {
			stat = wsstate.Stat
		}
		pre, preErr := stat(path)
		c.mu.Lock()
		if e != nil && c.entries[path] == e && c.seqLocked(path) == seq &&
			((e.missing && errors.Is(preErr, fs.ErrNotExist)) ||
				(!e.missing && e.info != nil && !e.racy && preErr == nil && wsstate.SameFileMetadata(e.info, pre))) {
			e.loadedAt = c.now()
			c.revalidated++
			delete(c.loading, path)
			close(done)
			data, v, err := c.hitLocked(path, e, newValue)
			c.mu.Unlock()
			return data, v, err
		}
		c.misses.Add(1)
		c.mu.Unlock()

		var data []byte
		var err error
		if c.readFile == nil && errors.Is(preErr, fs.ErrNotExist) {
			// A missing path costs one stat in production, matching the old failed open.
			err = fs.ErrNotExist
		} else {
			read := c.readFile
			if read == nil {
				read = wsstate.ReadFile
			}
			// Read even if pre-stat reports missing when callers supply a read seam.
			data, err = read(path)
		}
		// Failed pre-stat/read cannot provide verified metadata; avoid a useless
		// second stat (notably on negative-cache loads).
		var after os.FileInfo
		var afterErr error
		if preErr == nil && err == nil {
			after, afterErr = stat(path)
		}
		var info os.FileInfo
		if after != nil && afterErr == nil && wsstate.SameFileMetadata(pre, after) {
			info = after
		}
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
				loadedAt := c.now()
				racy := after != nil && afterErr == nil && loadedAt.Sub(after.ModTime()) < wsdashboard.FileCacheRacyWindow
				c.seq[path] = seq
				c.insertLocked(path, &sessionRecordEntry{data: data, missing: missing, loadedAt: loadedAt, seq: seq, shared: value, info: info, racy: racy})
			} else {
				// An expired value cannot hide a transient read or decode failure.
				c.dropPathLocked(path)
			}
		}
		delete(c.loading, path)
		c.pruneReplyLocked(path)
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
	c.insertLocked(path, &sessionRecordEntry{data: append([]byte(nil), data...), missing: missing, loadedAt: c.now(), seq: seq})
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
	c.insertLocked(path, &sessionRecordEntry{data: append([]byte(nil), data...), missing: missing, loadedAt: c.now(), seq: next})
}

func (c *sessionRecordCache) renewIfUnchanged(path string, seq uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.entries[path]; e != nil && c.seqLocked(path) == seq && !e.loadedAt.IsZero() {
		e.loadedAt = c.now()
	}
}

func (c *sessionRecordCache) forgetIfUnchanged(path string, seq uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seqLocked(path) != seq {
		return
	}
	if c.removeEntryLocked(path) {
		c.invalidations++
	}
	c.pruneReplyLocked(path)
	delete(c.seq, path)
	c.advanceFloorLocked()
}

func (c *sessionRecordCache) forgetKeyLocked(key string) {
	for _, part := range recordParts {
		path := c.dirs.partPath(key, part)
		if c.removeEntryLocked(path) {
			c.invalidations++
		}
		delete(c.seq, path)
	}
	legacy := c.dirs.legacyPath(key)
	if c.removeEntryLocked(legacy) {
		c.invalidations++
	}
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

func (c *sessionRecordCache) removeEntryLocked(path string) bool {
	e := c.entries[path]
	if e == nil {
		return false
	}
	c.bytes -= int64(len(e.data))
	c.lru.Remove(e.lru)
	delete(c.entries, path)
	return true
}

// insertLocked is the only residency insertion path. Capacity eviction retains
// sequence tombstones and never advances the floor: unrelated loads stay valid.
func (c *sessionRecordCache) insertLocked(path string, e *sessionRecordEntry) {
	c.removeEntryLocked(path)
	e.lru = c.lru.PushFront(path)
	c.entries[path] = e
	c.bytes += int64(len(e.data))
	c.indexPath(path)
	for len(c.entries) > 1 && (len(c.entries) > c.maxEntries || c.bytes > c.maxBytes) {
		cold := c.lru.Back().Value.(string)
		c.removeEntryLocked(cold)
		c.evictions++
		c.pruneReplyLocked(cold)
	}
	c.trimSeqLocked()
}

func (c *sessionRecordCache) trimSeqLocked() {
	if len(c.seq) <= c.maxSeqEntries {
		return
	}
	trimmed := false
	for path := range c.seq {
		if c.entries[path] == nil {
			delete(c.seq, path)
			trimmed = true
		}
	}
	// Deleting tombstones without this batch fence could admit stale discovery.
	if trimmed {
		c.advanceFloorLocked()
	}
}

func (c *sessionRecordCache) pruneReplyLocked(path string) {
	key := c.keyForPath(path)
	if key == "" {
		return
	}
	for _, part := range recordParts {
		p := c.dirs.partPath(key, part)
		if c.entries[p] != nil || c.loading[p] != nil {
			return
		}
	}
	legacy := c.dirs.legacyPath(key)
	if c.entries[legacy] != nil || c.loading[legacy] != nil {
		return
	}
	reply := wsmailbox.ReplyID(key)
	delete(c.byReply[reply], key)
	if len(c.byReply[reply]) == 0 {
		delete(c.byReply, reply)
	}
}

func (c *sessionRecordCache) expireKeyLocked(key string) {
	expire := func(path string) {
		if e := c.entries[path]; e != nil {
			e.loadedAt = time.Time{}
		}
		if c.loading[path] != nil {
			// Preserve expiry across a read that captured bytes before the mark.
			c.seqGen++
			c.seq[path] = c.seqGen
		}
	}
	for _, part := range recordParts {
		expire(c.dirs.partPath(key, part))
	}
	expire(c.dirs.legacyPath(key))
}

func (c *sessionRecordCache) expireKey(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expireKeyLocked(key)
}

func (c *sessionRecordCache) expireReply(replyID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key := range c.byReply[replyID] {
		c.expireKeyLocked(key)
	}
}

type sessionRecordCacheStats struct {
	entries, bytes, revalidated, evictions, invalidations int64
}

func (c *sessionRecordCache) stats() sessionRecordCacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return sessionRecordCacheStats{entries: int64(len(c.entries)), bytes: c.bytes, revalidated: c.revalidated, evictions: c.evictions, invalidations: c.invalidations}
}
