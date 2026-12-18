package mcp

import (
	"errors"
	"fmt"
	"hash/fnv"
	"path/filepath"
	"sync"
	"time"
)

// SessionRecordCaches shares the daemon's bound sessions.db handle and per-root
// touch throttle across servers without sharing per-server state.
type SessionRecordCaches struct {
	mu          sync.Mutex
	touchGuards map[string]*sessionTouchGuard
	now         func() time.Time

	sessionMu     sync.Mutex
	sessionClosed bool
	sessionBound  bool
	boundRoot     string
	sessionDB     *sessionDB
	bindCh        chan struct{}
	activeDBOps   sync.WaitGroup

	sidecar boardSidecarCache
}

// boardSidecarCacheEntry caches only definitive marker classifications.
// Missing publication and transient read errors are never stored.
type boardSidecarCacheEntry struct {
	generation uint64
	boardKey   string
	marked     bool
}

const boardSidecarCacheLimit = 256

type boardSidecarCache struct {
	mu      sync.Mutex
	entries map[string]boardSidecarCacheEntry
}

func sidecarCacheKey(root, key string) string { return root + "\x00" + key }

func (c *boardSidecarCache) load(key string, generation uint64) (boardSidecarCacheEntry, bool) {
	if c == nil {
		return boardSidecarCacheEntry{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok || entry.generation != generation {
		return boardSidecarCacheEntry{}, false
	}
	return entry, true
}

func (c *boardSidecarCache) store(key string, entry boardSidecarCacheEntry) {
	if c == nil || len(key)+len(entry.boardKey) > 1024 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]boardSidecarCacheEntry)
	}
	if _, exists := c.entries[key]; !exists && len(c.entries) >= boardSidecarCacheLimit {
		for old := range c.entries {
			delete(c.entries, old)
			break
		}
	}
	c.entries[key] = entry
}

func (c *boardSidecarCache) delete(key string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
}

func (c *boardSidecarCache) clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = nil
}

func NewSessionRecordCaches() *SessionRecordCaches { return &SessionRecordCaches{} }

func (r *SessionRecordCaches) touchGuard(d sessionDirs) *sessionTouchGuard {
	if r == nil {
		return nil
	}
	root, err := canonicalSessionDirsRoot(d)
	if err != nil {
		root = filepath.Dir(d.sessions)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if g := r.touchGuards[root]; g != nil {
		return g
	}
	g := &sessionTouchGuard{}
	if r.touchGuards == nil {
		r.touchGuards = map[string]*sessionTouchGuard{}
	}
	r.touchGuards[root] = g
	return g
}

func (s *sessionStore) withSessionDB(d sessionDirs, fn func(db *sessionDB) error) error {
	if s != nil && s.records == nil {
		root, err := canonicalSessionDirsRoot(d)
		if err != nil {
			return err
		}
		return withUnboundSessionDB(d, root, &s.boardSidecar, fn)
	}
	var records *SessionRecordCaches
	if s != nil {
		records = s.records
	}
	return records.withSessionDB(d, fn)
}

type sessionTouchGuard struct {
	touchMu     sync.Mutex
	lastTouched map[string]time.Time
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
	db.sidecarCache = &r.sidecar
	db.clearSidecarOnClose = true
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
		return withUnboundSessionDB(d, root, nil, fn)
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
		return withUnboundSessionDB(d, root, &r.sidecar, fn)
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

func withUnboundSessionDB(d sessionDirs, root string, sidecar *boardSidecarCache, fn func(db *sessionDB) error) (retErr error) {
	unlock := lockUnboundSessionDBRoot(root)
	defer unlock()
	db, err := openSessionDB(d, false)
	if err != nil {
		return err
	}
	db.sidecarCache = sidecar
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

// Close releases the bound sessions.db handle. The daemon calls it before
// releasing its singleton lock; closed registries never reopen sessions.db.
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
	r.mu.Unlock()

	r.activeDBOps.Wait()
	r.sidecar.clear()

	if db != nil {
		return db.close()
	}
	return nil
}

func (s *sessionStore) touchGuard(d sessionDirs) *sessionTouchGuard {
	if g := s.records.touchGuard(d); g != nil {
		return g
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
