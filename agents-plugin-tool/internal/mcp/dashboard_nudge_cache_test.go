package mcp

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDashboardSingleNudgeRefreshesCachedScopeContact(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	hf := newHistoryFixture(t, now)
	caches := NewSessionRecordCaches()
	wstestutil.CloseBeforeTempDir(t, caches.Close)
	if err := caches.BindSessions(os.Getenv("WS_CACHE_HOME")); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}
	hf.serverB.sessions.records = caches
	hf.serverB.sessions.boards.ShareSessionRecords(caches)

	mustSend(t, hf.serverB, 50, hf.keyB, "alice@worktree", "hello")
	record, err := hf.serverB.sessions.readStateWithError(hf.keyB, partAll)
	if err != nil {
		t.Fatalf("readStateWithError: %v", err)
	}
	src := dashboardPageSource(t, nil, hf.serverB.sessions.boards)
	src.ShareSessionRecords(caches)
	dir, err := src.stateDir()
	if err != nil {
		t.Fatal(err)
	}
	reg := wsdashboard.Registration{ReplyID: wsmailbox.ReplyID(hf.keyB), Project: record.Root,
		RegisteredAt: now.Format(time.RFC3339Nano), HeartbeatAt: now.Format(time.RFC3339Nano)}
	if err := wsdashboard.WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	idx := wsdashboard.NewIndex(wsdashboard.IndexOptions{Dir: dir, Source: src})
	idx.Refresh()
	warmCounts := map[string]int64{}
	caches.identityCounters(warmCounts)
	if warmCounts["record_cache_entries"] != 1 || warmCounts["record_cache_misses"] == 0 || warmCounts["record_cache_hits"] == 0 {
		t.Fatalf("warm bound identity counters = %+v", warmCounts)
	}
	contacts, _ := src.ReadContacts(reg)
	if len(contacts) != 1 || contacts[0].ReplyID != wsmailbox.ReplyID(hf.keyA) {
		t.Fatalf("warm contacts: %+v", contacts)
	}
	before, ok := idx.Session(reg.ReplyID)
	if !ok {
		t.Fatal("missing warm index row")
	}
	path, err := wsmailbox.PathForScope(wsmailbox.ScopeWorktree, reg.Project)
	if err != nil {
		t.Fatal(err)
	}
	if err := (wsmailbox.Paths{}).Store().WithLock(path, func(store *wsmailbox.StoreFile) error {
		p := store.Presence["alice"]
		p.Owner, p.Cwd = "rebound-owner", "rebound-cwd"
		store.Presence["alice"] = p
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	beforeNudge := map[string]int64{}
	caches.identityCounters(beforeNudge)
	beforeIO := wsstate.FileIOCounters()
	if !idx.Nudge(reg.ReplyID, reg.Project) {
		t.Fatal("normal nudge refused")
	}
	idx.Settle()
	after, _ := idx.Session(reg.ReplyID)
	contacts, _ = src.ReadContacts(reg)
	if after.Rev != before.Rev+1 || len(contacts) != 1 || contacts[0].ReplyID != wsmailbox.ReplyID("rebound-owner") || contacts[0].Cwd != "rebound-cwd" {
		t.Fatalf("single scope nudge: revision %d -> %d, contacts %+v", before.Rev, after.Rev, contacts)
	}
	afterNudge := map[string]int64{}
	caches.identityCounters(afterNudge)
	if afterNudge["record_cache_misses"] != beforeNudge["record_cache_misses"] || afterNudge["record_cache_hits"] <= beforeNudge["record_cache_hits"] {
		t.Fatalf("scope nudge bound identity counters: before=%+v after=%+v", beforeNudge, afterNudge)
	}
	if delta := legacySessionIODelta(beforeIO); delta != 0 {
		t.Fatalf("scope nudge touched legacy session files: delta=%d", delta)
	}
}

func TestDashboardSingleNudgeRefreshesCachedSnapshotAndRecordPart(t *testing.T) {
	f := newWhiteboardFixture(t)
	caches, src := bindDashboardSourceFixture(t, f)
	dir, err := src.stateDir()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root, Harness: "pi",
		RegisteredAt: now.Format(time.RFC3339Nano), HeartbeatAt: now.Format(time.RFC3339Nano)}
	if err := wsdashboard.WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	if err := f.s.sessions.mutateTodos(f.key, func([]todoItem) ([]todoItem, error) {
		return []todoItem{{Key: "cached", Title: "before"}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	write := func(text string) {
		t.Helper()
		raw, err := json.Marshal(wslive.Snapshot{
			SchemaVersion: 1, Adapter: "pi", UpdatedAt: now.UnixMilli(), HeartbeatMs: 30000,
			Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying}, Reply: &wslive.Reply{Text: text}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(wslive.SnapshotPath(wsdashboard.SessionDir(dir, reg.ReplyID)), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("before")
	idx := wsdashboard.NewIndex(wsdashboard.IndexOptions{Dir: dir, Source: src})
	idx.Refresh() // actual source, bound sessions.db identity cache and SnapshotCache owner
	before, ok := idx.Session(reg.ReplyID)
	if !ok {
		t.Fatal("missing warm index row")
	}
	warmCounts := map[string]int64{}
	caches.identityCounters(warmCounts)
	if warmCounts["record_cache_entries"] != 1 || warmCounts["record_cache_misses"] == 0 || warmCounts["record_cache_hits"] == 0 {
		t.Fatalf("warm bound identity counters = %+v", warmCounts)
	}
	// Warm presentation reads immediately before each external change. No
	// manual invalidation, second nudge, clock advancement or Refresh follows.
	for _, change := range []string{"snapshot", "record part"} {
		t.Run(change, func(t *testing.T) {
			if snap := src.snapshots.Snapshot(dir, reg.ReplyID); snap == nil {
				t.Fatal("missing warm snapshot")
			}
			if _, _, record, ok, err := src.lookupRecord(reg); err != nil || !ok || len(record.Todos) != 1 || record.Todos[0].Title != "before" {
				t.Fatalf("warm record: %+v, %v", record, err)
			}
			switch change {
			case "snapshot":
				write("snapshot changed inside TTL")
			case "record part":
				if err := f.s.sessions.mutateTodos(f.key, func(items []todoItem) ([]todoItem, error) {
					items[0].Title = "record part changed inside TTL"
					return items, nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			if !idx.Nudge(reg.ReplyID, reg.Project) {
				t.Fatal("normal nudge refused")
			}
			idx.Settle()
			after, ok := idx.Session(reg.ReplyID)
			if !ok || after.Rev != before.Rev+1 {
				t.Fatalf("single %s nudge kept revision: %d -> %d", change, before.Rev, after.Rev)
			}
			before = after
		})
	}
	if snap := src.snapshots.Snapshot(dir, reg.ReplyID); snap == nil || snap.Lead.Reply == nil || snap.Lead.Reply.Text != "snapshot changed inside TTL" {
		t.Fatalf("source snapshot remained stale: %+v", snap)
	}
	_, _, record, ok, err := src.lookupRecord(reg)
	if !ok || err != nil || len(record.Todos) != 1 || record.Todos[0].Title != "record part changed inside TTL" {
		t.Fatalf("source record part remained stale: %+v, %v", record, err)
	}
	row := sessionTestRow(t, f.s.sessions, f.key)
	if !row.todos.Valid || !strings.Contains(row.todos.String, "record part changed inside TTL") {
		t.Fatalf("authoritative sessions.db todos row = %+v", row.todos)
	}
	// Identity lookups share the bound sessions.db identity cache across
	// presentation reads without SQLite identity misses or legacy file I/O.
	beforeLookup := map[string]int64{}
	caches.identityCounters(beforeLookup)
	beforeIO := wsstate.FileIOCounters()
	for range 16 {
		if _, _, rec, ok, err := src.lookupRecord(reg); !ok || err != nil || len(rec.Todos) != 1 || rec.Todos[0].Title != "record part changed inside TTL" {
			t.Fatalf("authoritative lookup: ok=%v err=%v rec=%+v", ok, err, rec)
		}
	}
	afterLookup := map[string]int64{}
	caches.identityCounters(afterLookup)
	if afterLookup["record_cache_misses"] != beforeLookup["record_cache_misses"] ||
		afterLookup["record_cache_hits"] <= beforeLookup["record_cache_hits"] ||
		afterLookup["record_cache_invalidations"] != beforeLookup["record_cache_invalidations"] {
		t.Fatalf("presentation lookups missed or invalidated bound identity cache: before=%+v after=%+v", beforeLookup, afterLookup)
	}
	if delta := legacySessionIODelta(beforeIO); delta != 0 {
		t.Fatalf("presentation lookups touched legacy session files: delta=%d", delta)
	}
}
