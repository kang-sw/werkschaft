package wslockview

import (
	"container/list"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wssqlite"
)

func identitySeed(t *testing.T, dir string, rows map[string][]byte) {
	t.Helper()
	db, err := sql.Open("sqlite", wssqlite.FileURI(filepath.Join(dir, identityCacheName)))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TABLE identity (profile TEXT PRIMARY KEY, body BLOB NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	for name, body := range rows {
		if _, err = db.Exec("INSERT INTO identity VALUES (?,?)", name, body); err != nil {
			t.Fatal(err)
		}
	}
}

func identityBody(t *testing.T, r identityRecord) []byte {
	t.Helper()
	body, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestIdentityCacheCorruptRowsSelfHeal(t *testing.T) {
	for _, bad := range []struct {
		name string
		body []byte
		read bool
	}{
		{"invalid-json", []byte("{"), true},
		{"missing-identity", []byte(`{"fingerprint":"fp"}`), true},
		{"invalid-lane", []byte(`{"fingerprint":"fp","queue_id":"bad","declared_lanes":{"../bad":{"capacity":2}}}`), true},
		{"oversized", []byte(strings.Repeat("x", identityCacheRowBytes+1)), false},
	} {
		t.Run(bad.name, func(t *testing.T) {
			dir := t.TempDir()
			good := identityBody(t, identityRecord{Fingerprint: "good-fp", QueueID: "good-pool"})
			identitySeed(t, dir, map[string][]byte{"builder": bad.body, "good": good})
			p := identityProjector(t, dir, map[string]string{"builder": "fp", "good": "good-fp"})
			s := identityDrain(t, p, "corrupt startup")
			rows := uint64(1)
			bytes := uint64(len("good") + len(good))
			commits := uint64(0)
			if bad.read {
				rows++
				bytes += uint64(len("builder") + len(bad.body))
				commits++
			}
			if s.StartupRows != rows || s.StartupBytes != bytes || s.Commits != commits || s.Entries != 1 || s.Bytes != len("good")+len(good) {
				t.Fatal(s)
			}
			if identityRemote(t, p, "builder").QueueID != "" || identityRemote(t, p, "good").QueueID != "good-pool" {
				t.Fatal("corrupt row leaked or good row discarded")
			}
			identityAction(t, p, "live self-heal", 1, func() { p.ObserveRemoteIdentity("builder", "fp", "repaired", nil) })
			if err := p.Close(); err != nil {
				t.Fatal(err)
			}
			p = identityProjector(t, dir, map[string]string{"builder": "fp", "good": "good-fp"})
			s = identityDrain(t, p, "repaired restart")
			if s.StartupRows != 2 || s.Commits != 0 || s.Entries != 2 || identityRemote(t, p, "builder").QueueID != "repaired" || identityRemote(t, p, "builder").QueueVerifiedLive {
				t.Fatal(s)
			}
		})
	}
}

func TestIdentityCacheAdmissionLimits(t *testing.T) {
	for _, kind := range []string{"entries", "bytes", "row", "name", "pending"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			p := identityProjector(t, dir, map[string]string{})
			c := p.identityCache
			if kind == "row" || kind == "name" {
				name := "builder"
				queue := "pool"
				if kind == "row" {
					queue = strings.Repeat("q", identityCacheRowBytes)
				}
				if kind == "name" {
					name = strings.Repeat("n", 1025)
				}
				identityAction(t, p, "reject oversized "+kind, 0, func() { c.enqueue(name, &identityRecord{Fingerprint: "fp", QueueID: queue}) })
				if s := p.IdentityCacheStats(); s.Entries != 0 || s.Bytes != 0 {
					t.Fatal(s)
				}
				return
			}
			if kind == "pending" {
				// An independent RAM-only fixture makes the admission boundary causal:
				// there is no writer that can race the pending-limit assertion.
				cache := &identityCache{records: map[string]*list.Element{}, pending: map[string][]byte{}, wake: make(chan struct{}, 1)}
				for i := 0; i < 2*identityCacheEntries; i++ {
					cache.pending[fmt.Sprint(i)] = nil
				}
				cache.enqueue("overflow", &identityRecord{Fingerprint: "fp", QueueID: "pool"})
				if len(cache.records) != 0 || len(cache.pending) != 2*identityCacheEntries {
					t.Fatal("pending admission unbounded")
				}
				return
			}
			count := identityCacheEntries + 1
			queue := "pool"
			if kind == "bytes" {
				count = 100
				queue = strings.Repeat("q", 12000)
			}
			for i := 0; i < count; i++ {
				c.enqueue(fmt.Sprintf("p%03d", i), &identityRecord{Fingerprint: "fp", QueueID: queue})
				identityDrain(t, p, "admit")
			}
			s := identityDrain(t, p, kind+" cap")
			if s.Entries > identityCacheEntries || s.Bytes > identityCacheBytes || s.Entries == 0 {
				t.Fatal(s)
			}
			if kind == "entries" && s.Entries != identityCacheEntries {
				t.Fatal(s)
			}
			if kind == "bytes" && s.Entries >= count {
				t.Fatal("byte cap not exercised", s)
			}
			if err := p.Close(); err != nil {
				t.Fatal(err)
			}
			profiles := map[string]string{}
			for i := 0; i < count; i++ {
				profiles[fmt.Sprintf("p%03d", i)] = "fp"
			}
			p = identityProjector(t, dir, profiles)
			after := identityDrain(t, p, "bounded restart")
			if int(after.StartupRows) != s.Entries || after.Entries != s.Entries || after.Bytes != s.Bytes || after.StartupBytes != uint64(s.Bytes) || after.Commits != 0 {
				t.Fatalf("before=%+v after=%+v", s, after)
			}
		})
	}
}

func TestIdentityCacheStartupAdmissionLimits(t *testing.T) {
	for _, kind := range []string{"entries", "bytes"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			rows := map[string][]byte{}
			profiles := map[string]string{}
			count := identityCacheEntries + 4
			queue := "pool"
			if kind == "bytes" {
				count = 100
				queue = strings.Repeat("q", 12000)
			}
			for i := 0; i < count; i++ {
				name := fmt.Sprintf("p%03d", i)
				profiles[name] = "fp"
				rows[name] = identityBody(t, identityRecord{Fingerprint: "fp", QueueID: queue})
			}
			identitySeed(t, dir, rows)
			p := identityProjector(t, dir, profiles)
			s := identityDrain(t, p, "bounded startup")
			if s.StartupRows > identityCacheEntries || s.Entries > identityCacheEntries || s.Bytes > identityCacheBytes {
				t.Fatal(s)
			}
			if kind == "entries" && (s.StartupRows != identityCacheEntries || s.Entries != identityCacheEntries) {
				t.Fatal(s)
			}
			if kind == "bytes" && (s.Entries >= count || s.Commits != uint64(count-s.Entries)) {
				t.Fatal(s)
			}
		})
	}
}

func TestIdentityCacheUnreadableStoreLiveVerification(t *testing.T) {
	for _, kind := range []string{"corrupt-file", "oversized-file"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, identityCacheName)
			body := []byte("not sqlite")
			if kind == "oversized-file" {
				body = make([]byte, (8<<20)+1)
			}
			if err := os.WriteFile(path, body, 0600); err != nil {
				t.Fatal(err)
			}
			p, err := New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			if err = p.OpenIdentityCache(dir); err == nil {
				t.Fatal("unreadable store admitted")
			}
			p.SetProfileFingerprints(map[string]string{"builder": "fp"})
			if !p.ObserveRemoteIdentity("builder", "fp", "verified", map[string]wslock.DeclaredLane{"default": {Capacity: 3}}) {
				t.Fatal("live path unavailable")
			}
			if got := identityRemote(t, p, "builder"); got.QueueID != "verified" || !got.QueueVerifiedLive || !got.CapacityKnown {
				t.Fatal(got)
			}
		})
	}
}

func TestIdentityCacheConfiguredBeforeOpen(t *testing.T) {
	dir := t.TempDir()
	p := identityProjector(t, dir, map[string]string{"builder": "fp"})
	p.ObserveRemoteIdentity("builder", "fp", "pool", nil)
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	p, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	p.SetProfileFingerprints(map[string]string{"builder": "fp"})
	if err := p.OpenIdentityCache(dir); err != nil {
		t.Fatal(err)
	}
	if got := identityRemote(t, p, "builder"); got.QueueID != "pool" || got.QueueVerifiedLive {
		t.Fatalf("configuration-before-open must publish cached evidence: %+v", got)
	}
}

func TestIdentityCacheUnchangedReadsDoNotReopen(t *testing.T) {
	p := identityProjector(t, t.TempDir(), map[string]string{"builder": "fp"})
	identityAction(t, p, "verify before handle probe", 1, func() { p.ObserveRemoteIdentity("builder", "fp", "pool", nil) })
	before := p.IdentityCacheStats()
	revision := p.Revision()
	handle := p.identityCache.db
	// Shut the cache handle after all writes drain. The RAM-only paths must
	// still work; a reconnect through this sql.DB is impossible after Close.
	if err := handle.Close(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if p.ObserveRemoteIdentity("builder", "fp", "pool", nil) {
			t.Fatal("identical changed")
		}
		if _, err := p.State(); err != nil {
			t.Fatal(err)
		}
		if err := p.Refresh(); err != nil {
			t.Fatal(err)
		}
		p.CachedState()
		p.Watch()
		p.Counts()
		p.CachedStatus("default", "job")
	}
	after := identityDrain(t, p, "reads with unavailable cache handle")
	if after != before || p.Revision() != revision || p.identityCache.db != handle || handle.Stats().OpenConnections != 0 {
		t.Fatalf("reads reopened or mutated cache: before=%+v after=%+v", before, after)
	}
}

func TestIdentityCacheRestoreWaitsForConfiguration(t *testing.T) {
	dir := t.TempDir()
	p := identityProjector(t, dir, map[string]string{"builder": "fp"})
	identityAction(t, p, "seed private restore", 1, func() { p.ObserveRemoteIdentity("builder", "fp", "pool", nil) })
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	p, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	if err := p.OpenIdentityCache(dir); err != nil {
		t.Fatal(err)
	}
	before := identityDrain(t, p, "private restore")
	if len(identityRemote(t, p, "builder").QueueID) != 0 {
		t.Fatal("cache exposed before configuration validation")
	}
	p.SetProfileFingerprints(map[string]string{"builder": "fp"})
	after := identityDrain(t, p, "validated restore")
	if after != before {
		t.Fatalf("validation rewrote cache: before=%+v after=%+v", before, after)
	}
	if got := identityRemote(t, p, "builder"); got.QueueID != "pool" || got.QueueVerifiedLive || got.Connected {
		t.Fatal(got)
	}
}
