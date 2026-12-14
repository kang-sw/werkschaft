package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func seedSessionDBRows(t *testing.T, caches *SessionRecordCaches, d sessionDirs, count int, notePad string) []string {
	t.Helper()
	keys := make([]string, count)
	nowNS := time.Now().UnixNano()
	if err := caches.withSessionDB(d, func(db *sessionDB) error {
		db.mu.Lock()
		defer db.mu.Unlock()
		tx, err := db.db.BeginTx(context.Background(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		stmt, err := tx.PrepareContext(context.Background(), insertClaimedSessionSQL)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for i := range count {
			key := fmt.Sprintf("bound-cap-%04d", i)
			keys[i] = key
			payload, err := json.Marshal(sessionKeyRecord{
				SchemaVersion: sessionRecordSchemaVersion,
				Root:          "/work",
				Scope:         string(roleLead),
				Note:          notePad,
			})
			if err != nil {
				return err
			}
			if _, err := stmt.ExecContext(context.Background(), key, wsmailbox.ReplyID(key), "", "", string(roleLead), "/work", nowNS, payload); err != nil {
				return err
			}
		}
		return tx.Commit()
	}); err != nil {
		t.Fatalf("seedSessionDBRows: %v", err)
	}
	return keys
}

func TestSessionRecordCacheIdentityBoundsAndEviction(t *testing.T) {
	t.Run("entries_bound_via_bound_reads", func(t *testing.T) {
		_, caches, store, d, _ := boundSessionFixture(t)
		const total = sessionDBIdentityMaxEntries + 20
		keys := seedSessionDBRows(t, caches, d, total, "")

		if err := caches.withSessionDB(d, func(db *sessionDB) error {
			for _, key := range keys {
				if _, err := db.readParts(key, partKey, nil); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatalf("readParts sweep: %v", err)
		}

		counts := map[string]int64{}
		caches.identityCounters(counts)
		if counts["record_cache_entries"] > sessionDBIdentityMaxEntries {
			t.Fatalf("entries = %d, want <= %d", counts["record_cache_entries"], sessionDBIdentityMaxEntries)
		}
		if counts["record_cache_bytes"] > sessionDBIdentityMaxBytes {
			t.Fatalf("bytes = %d, want <= %d", counts["record_cache_bytes"], sessionDBIdentityMaxBytes)
		}
		if counts["record_cache_evictions"] < 20 {
			t.Fatalf("evictions = %d, want >= 20", counts["record_cache_evictions"])
		}
		if counts["record_cache_misses"] != total {
			t.Fatalf("misses = %d, want %d", counts["record_cache_misses"], total)
		}

		// Evicted keys remain readable from sessions.db on demand.
		for _, key := range []string{keys[0], keys[total-1]} {
			if got, ok := store.lookup(key); !ok || got.root != "/work" {
				t.Fatalf("lookup(%s) after eviction = (%+v, %v)", key, got, ok)
			}
		}
	})

	t.Run("bytes_bound_and_oversized_bypass", func(t *testing.T) {
		_, caches, store, d, _ := boundSessionFixture(t)
		// ~64 KiB identity blobs exceed sessionDBIdentityMaxBytes (4 MiB) around 65 entries.
		pad := strings.Repeat("x", 64<<10)
		keys := seedSessionDBRows(t, caches, d, 72, pad)

		for _, key := range keys {
			if got, ok := store.lookup(key); !ok || got.root != "/work" {
				t.Fatalf("lookup(%s) = (%+v, %v)", key, got, ok)
			}
		}

		counts := map[string]int64{}
		caches.identityCounters(counts)
		if counts["record_cache_bytes"] > sessionDBIdentityMaxBytes {
			t.Fatalf("bytes = %d, want <= %d", counts["record_cache_bytes"], sessionDBIdentityMaxBytes)
		}
		if counts["record_cache_evictions"] == 0 {
			t.Fatalf("expected byte-cap evictions, got %+v", counts)
		}

		// An oversized identity payload (> sessionDBIdentityMaxBytes) bypasses the
		// identity cache without evicting existing entries and remains readable.
		hugeKey := "oversized-identity-key"
		hugePayload, err := json.Marshal(sessionKeyRecord{
			SchemaVersion: sessionRecordSchemaVersion,
			Root:          "/huge",
			Scope:         string(roleLead),
			Note:          strings.Repeat("y", sessionDBIdentityMaxBytes),
		})
		if err != nil {
			t.Fatal(err)
		}
		claimed, err := store.claimKey(d, hugeKey, hugePayload)
		if err != nil || !claimed {
			t.Fatalf("claimKey oversized = (%v, %v)", claimed, err)
		}
		afterClaim := map[string]int64{}
		caches.identityCounters(afterClaim)
		if afterClaim["record_cache_entries"] != counts["record_cache_entries"] ||
			afterClaim["record_cache_evictions"] != counts["record_cache_evictions"] {
			t.Fatalf("oversized claim altered resident entries/evictions: before=%+v after=%+v", counts, afterClaim)
		}
		if got, ok := store.lookup(hugeKey); !ok || got.root != "/huge" {
			t.Fatalf("oversized lookup = (%+v, %v), want /huge", got, ok)
		}
		afterLookup := map[string]int64{}
		caches.identityCounters(afterLookup)
		if afterLookup["record_cache_entries"] != counts["record_cache_entries"] ||
			afterLookup["record_cache_evictions"] != counts["record_cache_evictions"] {
			t.Fatalf("oversized lookup evicted residents or cached huge blob: before=%+v after=%+v", counts, afterLookup)
		}
	})
}

func TestSessionRecordCacheCounters(t *testing.T) {
	t.Run("nil_unbound_and_closed_return_zeros_with_no_io", func(t *testing.T) {
		out := map[string]int64{"record_cache_hits": 99}

		beforeIO := wsstate.FileIOCounters()
		var nilCaches *SessionRecordCaches
		nilCaches.identityCounters(out)
		for _, k := range []string{
			"record_cache_hits",
			"record_cache_misses",
			"record_cache_revalidated",
			"record_cache_entries",
			"record_cache_bytes",
			"record_cache_evictions",
			"record_cache_invalidations",
		} {
			if v, ok := out[k]; !ok || v != 0 {
				t.Fatalf("nil %s = %d (present=%v), want 0", k, v, ok)
			}
		}

		unbound := NewSessionRecordCaches()
		unbound.identityCounters(out)
		if out["record_cache_entries"] != 0 || out["record_cache_hits"] != 0 || out["record_cache_misses"] != 0 {
			t.Fatalf("unbound counters = %+v, want zeros", out)
		}
		if got := recordIODelta(beforeIO, ""); got != 0 {
			t.Fatalf("nil/unbound identityCounters touched files: %d", got)
		}

		root := wstestutil.CanonicalTempDir(t)
		bound := NewSessionRecordCaches()
		wstestutil.CloseBeforeTempDir(t, bound.Close)
		if err := bound.BindSessions(root); err != nil {
			t.Fatalf("BindSessions: %v", err)
		}
		if err := bound.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		beforeClosedIO := wsstate.FileIOCounters()
		bound.identityCounters(out)
		if out["record_cache_entries"] != 0 || out["record_cache_bytes"] != 0 {
			t.Fatalf("closed counters = %+v, want zeros", out)
		}
		if got := recordIODelta(beforeClosedIO, ""); got != 0 {
			t.Fatalf("closed identityCounters touched files: %d", got)
		}
	})

	t.Run("bound_accounting_lifecycle", func(t *testing.T) {
		_, caches, store, d, _ := boundSessionFixture(t)
		keys := seedSessionDBRows(t, caches, d, 1, "")
		key := keys[0]

		counts := map[string]int64{}
		caches.identityCounters(counts)
		if counts["record_cache_entries"] != 0 || counts["record_cache_hits"] != 0 || counts["record_cache_misses"] != 0 {
			t.Fatalf("initial counters = %+v, want zeros", counts)
		}

		// Cold read misses once and populates db.identity.
		if _, ok := store.lookup(key); !ok {
			t.Fatal("cold lookup failed")
		}
		caches.identityCounters(counts)
		if counts["record_cache_misses"] != 1 || counts["record_cache_hits"] != 0 ||
			counts["record_cache_entries"] != 1 || counts["record_cache_bytes"] == 0 ||
			counts["record_cache_revalidated"] != 0 || counts["record_cache_invalidations"] != 0 {
			t.Fatalf("after cold lookup = %+v", counts)
		}

		// Warm single-part and multi-part reads count one hit each (no double count).
		if _, ok := store.lookup(key); !ok {
			t.Fatal("warm lookup failed")
		}
		if _, err := store.readStateWithError(key, partKey|partAgenda); err != nil {
			t.Fatalf("warm multi-part read: %v", err)
		}
		caches.identityCounters(counts)
		if counts["record_cache_hits"] != 2 || counts["record_cache_misses"] != 1 {
			t.Fatalf("after warm reads = %+v, want hits=2 misses=1", counts)
		}

		// Write-through partKey update reads the cached identity once (hit 3) and
		// replaces cached bytes without inflating invalidations.
		prevBytes := counts["record_cache_bytes"]
		if err := store.setOverride(key, "accounting", "write-through-value"); err != nil {
			t.Fatal(err)
		}
		caches.identityCounters(counts)
		if counts["record_cache_entries"] != 1 || counts["record_cache_bytes"] <= prevBytes ||
			counts["record_cache_invalidations"] != 0 || counts["record_cache_hits"] != 3 {
			t.Fatalf("after write-through = %+v (prevBytes=%d)", counts, prevBytes)
		}
		if rec, err := store.readStateWithError(key, partKey); err != nil || rec.Overrides["accounting"] != "write-through-value" {
			t.Fatalf("post write-through read = (%+v, %v)", rec, err)
		}
		caches.identityCounters(counts)
		if counts["record_cache_hits"] != 4 || counts["record_cache_misses"] != 1 {
			t.Fatalf("after post-write hit = %+v", counts)
		}

		// Owner delete invalidates cached entry and increments invalidations once.
		sessionTestDelete(t, store, key)
		caches.identityCounters(counts)
		if counts["record_cache_entries"] != 0 || counts["record_cache_bytes"] != 0 ||
			counts["record_cache_invalidations"] != 1 {
			t.Fatalf("after delete = %+v", counts)
		}

		// Missing lookup misses without caching a negative entry.
		if _, ok := store.lookup(key); ok {
			t.Fatal("deleted key still present")
		}
		caches.identityCounters(counts)
		if counts["record_cache_misses"] != 2 || counts["record_cache_entries"] != 0 {
			t.Fatalf("after missing lookup = %+v", counts)
		}
	})
}

func TestSessionRecordCacheIdentityInvalidationCoherence(t *testing.T) {
	_, caches, store, d, _ := boundSessionFixture(t)
	key, err := store.mint("/work/initial", roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := store.lookup(key); !ok || got.root != "/work/initial" {
		t.Fatalf("warm lookup = (%+v, %v)", got, ok)
	}

	// Simulate an uncached SQL delete (without manually calling invalidateLocked):
	// multi-part read and activity mark check must observe sql.ErrNoRows and drop
	// the stale identity cache entry.
	if err := caches.withSessionDB(d, func(db *sessionDB) error {
		db.mu.Lock()
		defer db.mu.Unlock()
		_, err := db.db.ExecContext(context.Background(), `DELETE FROM sessions WHERE key = ?`, key)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := store.readStateWithError(key, partKey|partAgenda); !errors.Is(err, errSessionNotFound) {
		t.Fatalf("multi-part read after raw delete = %v, want errSessionNotFound", err)
	}
	counts := map[string]int64{}
	caches.identityCounters(counts)
	if counts["record_cache_entries"] != 0 || counts["record_cache_invalidations"] != 1 {
		t.Fatalf("post raw-delete multi-part invalidation = %+v", counts)
	}
	if _, ok := store.lookup(key); ok {
		t.Fatal("lookup after raw-delete invalidation still hit cache")
	}

	// Re-seed and warm, then verify readActivityMark(..., validateIdentity=true) also invalidates on raw delete.
	key2, err := store.mint("/work/second", roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := store.lookup(key2); !ok {
		t.Fatal("warm lookup key2 failed")
	}
	if err := caches.withSessionDB(d, func(db *sessionDB) error {
		db.mu.Lock()
		defer db.mu.Unlock()
		_, err := db.db.ExecContext(context.Background(), `DELETE FROM sessions WHERE key = ?`, key2)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, present, ok := store.readActivityMark(d, key2, true); !ok || present {
		t.Fatalf("readActivityMark after raw delete = (present=%v, ok=%v), want (false, true)", present, ok)
	}
	if _, ok := store.lookup(key2); ok {
		t.Fatal("lookup after readActivityMark invalidation still hit cache")
	}
	_ = sql.ErrNoRows
}
