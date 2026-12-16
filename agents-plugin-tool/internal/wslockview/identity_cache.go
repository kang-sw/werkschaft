package wslockview

import (
	"container/list"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"

	"github.com/kang-sw/devenv/internal/wssqlite"
	_ "modernc.org/sqlite"
)

// Reconstructible type-2 metadata, separate from job/history stores. Limits
// cover startup bodies, desired records and coalesced pending writes.
const (
	identityCacheName     = "lock-identity.db"
	identityCacheEntries  = 256
	identityCacheBytes    = 1 << 20
	identityCacheRowBytes = 16 << 10
)

type identityCacheEntry struct {
	name string
	body []byte
}

// IdentityCacheStats provides count/byte evidence without touching SQLite.
// Pending includes the in-flight transaction, so zero is a causal drain barrier.
type IdentityCacheStats struct {
	StartupRows  uint64
	StartupBytes uint64
	Commits      uint64
	WrittenBytes uint64
	Entries      int
	Bytes        int
	Pending      int
	Error        string
}

type identityCache struct {
	mu       sync.Mutex
	db       *sql.DB
	records  map[string]*list.Element
	order    list.List
	bytes    int
	pending  map[string][]byte
	wake     chan struct{}
	done     chan struct{}
	stopping bool
	inflight int
	stats    IdentityCacheStats
	err      error
}

// OpenIdentityCache opens optional reconstructible evidence before publication.
// Failure leaves live projection available. Restored rows stay private until a
// full SetProfileFingerprints reconciliation. Close owns the writer and handle.
func (p *Projector) OpenIdentityCache(dir string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return os.ErrClosed
	}
	if p.identityCache != nil {
		return errors.New("identity cache already open")
	}
	c, restored, err := openIdentityCache(dir)
	if err != nil {
		return err
	}
	p.identityCache = c
	p.identityRestore = restored
	// Support callers which already supplied the complete configuration.
	if p.profileFingerprints != nil {
		for name, record := range restored {
			if p.profileFingerprints[name] == record.Fingerprint {
				p.installRemoteIdentity(name, record.QueueID, record.Lanes, false)
			} else {
				c.enqueue(name, nil)
			}
		}
		p.identityRestore = nil
		p.publishRemoteIdentity()
		p.publishHUD()
	}
	return nil
}

// IdentityCacheStats reads synchronized counters only.
func (p *Projector) IdentityCacheStats() IdentityCacheStats {
	p.mu.Lock()
	c := p.identityCache
	p.mu.Unlock()
	if c == nil {
		return IdentityCacheStats{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.stats
	s.Entries, s.Bytes, s.Pending = len(c.records), c.bytes, len(c.pending)+c.inflight
	if c.err != nil {
		s.Error = c.err.Error()
	}
	return s
}

func openIdentityCache(dir string) (*identityCache, map[string]identityRecord, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, nil, err
	}
	path := filepath.Join(dir, identityCacheName)
	if info, err := os.Stat(path); err == nil && info.Size() > 8<<20 {
		return nil, nil, errors.New("identity cache exceeds recovery byte limit")
	}
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		return nil, nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	fail := func(err error) (*identityCache, map[string]identityRecord, error) {
		_ = db.Close()
		return nil, nil, err
	}
	// Shield all admitted initialization SQL from cancellation in the driver.
	ctx, err := wssqlite.DriverContext(context.Background())
	if err != nil {
		return fail(err)
	}
	for _, stmt := range []string{
		"PRAGMA busy_timeout=100",
		"PRAGMA journal_mode=WAL",
		"PRAGMA synchronous=NORMAL",
		"PRAGMA max_page_count=1024",
		"PRAGMA journal_size_limit=1048576",
		"CREATE TABLE IF NOT EXISTS identity (profile TEXT PRIMARY KEY, body BLOB NOT NULL)",
		// SQL bounds recovery before any payload reaches Go. Oversized/corrupt
		// rows are disposable; old binaries neither read nor write this store.
		"DELETE FROM identity WHERE length(body)>16384 OR length(profile)>1024",
		"DELETE FROM identity WHERE rowid NOT IN (SELECT rowid FROM identity ORDER BY rowid DESC LIMIT 256)",
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return fail(err)
		}
	}
	c := &identityCache{db: db, records: map[string]*list.Element{}, pending: map[string][]byte{}, wake: make(chan struct{}, 1), done: make(chan struct{})}
	restored := map[string]identityRecord{}
	rows, err := db.QueryContext(ctx, "SELECT profile, body FROM identity ORDER BY rowid DESC LIMIT 256")
	if err != nil {
		return fail(err)
	}
	for rows.Next() {
		var name string
		var body []byte
		if err = rows.Scan(&name, &body); err != nil {
			break
		}
		c.stats.StartupRows++
		c.stats.StartupBytes += uint64(len(name) + len(body))
		var record identityRecord
		valid := name != "" && json.Unmarshal(body, &record) == nil && record.Fingerprint != "" && record.QueueID != ""
		if valid {
			normalized := normalizeIdentityLanes(record.Lanes, nil)
			valid = reflect.DeepEqual(normalized, record.Lanes)
		}
		if !valid || c.bytes+len(name)+len(body) > identityCacheBytes {
			c.pending[name] = nil
			continue
		}
		restored[name] = record
		c.records[name] = c.order.PushFront(identityCacheEntry{name: name, body: body})
		c.bytes += len(name) + len(body)
	}
	err = errors.Join(err, rows.Err(), rows.Close())
	if err != nil {
		return fail(err)
	}
	if len(c.pending) > 0 {
		c.wake <- struct{}{}
	}
	go c.run()
	return c, restored, nil
}

// enqueue coalesces by profile under a short RAM mutex. The single writer
// serializes transactions, so a stale upsert can never follow a later delete.
func (c *identityCache) enqueue(name string, record *identityRecord) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopping || c.err != nil {
		return
	}
	var body []byte
	if record != nil && len(name) <= 1024 {
		body, _ = json.Marshal(record)
		if len(body) > identityCacheRowBytes {
			body = nil
		}
	}
	old := c.records[name]
	if old == nil && body == nil {
		// A startup-invalid row can already have a pending tombstone.
		return
	}
	if old == nil && len(c.pending) >= 2*identityCacheEntries {
		return
	}
	if old != nil {
		entry := old.Value.(identityCacheEntry)
		if string(entry.body) == string(body) {
			return
		}
		c.bytes -= len(name) + len(entry.body)
		delete(c.records, name)
		c.order.Remove(old)
	}
	if body != nil {
		// Evict only as many oldest records as needed, with O(1) accounting.
		for len(c.records) >= identityCacheEntries || c.bytes+len(name)+len(body) > identityCacheBytes {
			e := c.order.Front()
			entry := e.Value.(identityCacheEntry)
			delete(c.records, entry.name)
			c.bytes -= len(entry.name) + len(entry.body)
			c.order.Remove(e)
			c.pending[entry.name] = nil
		}
		c.records[name] = c.order.PushBack(identityCacheEntry{name: name, body: body})
		c.bytes += len(name) + len(body)
	}
	c.pending[name] = body
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *identityCache) run() {
	defer close(c.done)
	defer c.db.Close()
	for {
		c.mu.Lock()
		var name string
		var body []byte
		found := false
		for name, body = range c.pending {
			found = true
			break
		}
		if !found {
			stop := c.stopping
			c.mu.Unlock()
			if stop {
				return
			}
			<-c.wake
			continue
		}
		delete(c.pending, name)
		c.inflight = 1
		c.mu.Unlock()
		tx, err := c.db.Begin()
		if err == nil {
			if body == nil {
				_, err = tx.Exec("DELETE FROM identity WHERE profile=?", name)
			} else {
				_, err = tx.Exec("INSERT INTO identity(profile,body) VALUES(?,?) ON CONFLICT(profile) DO UPDATE SET body=excluded.body", name, body)
			}
			if err == nil {
				err = tx.Commit()
			} else {
				_ = tx.Rollback()
			}
		}
		c.mu.Lock()
		c.inflight = 0
		if err != nil {
			c.err = err
			clear(c.pending)
			c.mu.Unlock()
			return // fail open; RAM verification remains available
		}
		c.stats.Commits++
		c.stats.WrittenBytes += uint64(len(name) + len(body))
		c.mu.Unlock()
	}
}

func (c *identityCache) close() error {
	c.mu.Lock()
	c.stopping = true
	select {
	case c.wake <- struct{}{}:
	default:
	}
	c.mu.Unlock()
	<-c.done
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}
