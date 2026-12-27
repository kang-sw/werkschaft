package mcp

import (
	"encoding/json"
	"io"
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

func bindDashboardSourceFixture(t *testing.T, f *whiteboardFixture) (*SessionRecordCaches, *DashboardSessionSource) {
	t.Helper()
	caches := NewSessionRecordCaches()
	wstestutil.CloseBeforeTempDir(t, caches.Close)
	if err := caches.BindSessions(os.Getenv("WS_CACHE_HOME")); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}
	f.s.sessions.records = caches
	f.s.sessions.boards.ShareSessionRecords(caches)
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	src.ShareSessionRecords(caches)
	return caches, src
}

func legacySessionIODelta(before map[string]int64) int64 {
	after := wsstate.FileIOCounters()
	var total int64
	for site, n := range after {
		if !strings.HasPrefix(site, "file_io_site:") {
			continue
		}
		if strings.Contains(site, "session_db_legacy.go:") ||
			strings.Contains(site, "session_layout.go:") ||
			strings.Contains(site, "session_record_cache.go:") ||
			strings.Contains(site, "session_db_keys.go:") {
			total += n - before[site]
		}
	}
	return total
}

// TestDashboardRecordCacheServesUnchangedParts pins the bound sessions.db
// identity cache behind DashboardSessionSource: re-reads of an unchanged
// record hit the bound identity cache with zero legacy file reads, mutations to
// sessions.db parts or board state propagate to ReadSession/ReadPage, deleting
// the row invalidates the identity entry, and ForgetSession drops source
// memos/snapshots while serving cache counters.
func TestDashboardRecordCacheServesUnchangedParts(t *testing.T) {
	f := newWhiteboardFixture(t)
	caches, src := bindDashboardSourceFixture(t, f)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	f.update(t, `<wb:topic name="t"><wb:add class="technical"><wb:title>q one</wb:title></wb:add></wb:topic>`)

	stateDir, err := src.stateDir()
	if err != nil {
		t.Fatal(err)
	}
	snapDir := wsdashboard.SessionDir(stateDir, reg.ReplyID)
	if err := os.MkdirAll(snapDir, 0o700); err != nil {
		t.Fatal(err)
	}
	snapPath := wslive.SnapshotPath(snapDir)
	snapBytes, err := json.Marshal(wslive.Snapshot{SchemaVersion: 1, UpdatedAt: time.Now().Add(-time.Hour).UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(snapPath, snapBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	aged := time.Now().Add(-time.Hour)
	if err := os.Chtimes(snapPath, aged, aged); err != nil {
		t.Fatal(err)
	}

	d, err := src.store.dirs()
	if err != nil {
		t.Fatal(err)
	}
	for _, legacyDir := range []string{d.sessions, d.legacy} {
		if _, err := os.Stat(legacyDir); !os.IsNotExist(err) {
			t.Fatalf("expected absent legacy dir %s, stat err=%v", legacyDir, err)
		}
	}

	beforeIO := wsstate.FileIOCounters()
	first := readFingerprint(t, src, reg)
	initialCounts := map[string]int64{}
	caches.identityCounters(initialCounts)
	misses := initialCounts["record_cache_misses"]
	if misses == 0 || initialCounts["record_cache_entries"] != 1 {
		t.Fatalf("initial bound identity counters = %+v, want misses>0 entries=1", initialCounts)
	}

	if again := readFingerprint(t, src, reg); again != first {
		t.Fatalf("unchanged fingerprint moved: %q -> %q", first, again)
	}
	readPageOK(t, src, reg)
	afterCounts := map[string]int64{}
	caches.identityCounters(afterCounts)
	if afterCounts["record_cache_misses"] != misses || afterCounts["record_cache_hits"] <= initialCounts["record_cache_hits"] {
		t.Fatalf("unchanged re-reads missed or failed to hit bound identity cache: before=%+v after=%+v", initialCounts, afterCounts)
	}
	if delta := legacySessionIODelta(beforeIO); delta != 0 {
		t.Fatalf("bound reads touched legacy session files: delta=%d", delta)
	}

	// Board mutation updates fingerprint and rendered page.
	f.update(t, `<wb:topic name="t"><wb:add class="technical"><wb:title>q two</wb:title></wb:add></wb:topic>`)
	second := readFingerprint(t, src, reg)
	if second == first {
		t.Fatal("a rewritten board kept the fingerprint")
	}
	if !strings.Contains(string(pageBoardHTML(readPageOK(t, src, reg))), "q two") {
		t.Fatal("the page does not show the rewritten board")
	}

	// Direct sessions.db part mutation updates fingerprint while keeping identity cached.
	beforeMutate := map[string]int64{}
	caches.identityCounters(beforeMutate)
	if err := f.s.sessions.setAgenda(f.key, "plan", json.RawMessage(`{"step":2}`)); err != nil {
		t.Fatal(err)
	}
	if third := readFingerprint(t, src, reg); third == second {
		t.Fatal("sessions.db agenda mutation kept the fingerprint")
	}
	readPageOK(t, src, reg)
	afterMutate := map[string]int64{}
	caches.identityCounters(afterMutate)
	if afterMutate["record_cache_misses"] != beforeMutate["record_cache_misses"] || afterMutate["record_cache_hits"] <= beforeMutate["record_cache_hits"] {
		t.Fatalf("sessions.db part mutation caused unexpected identity miss: before=%+v after=%+v", beforeMutate, afterMutate)
	}

	// ForgetSession drops the source's memoized board render and snapshot cache.
	beforeRenders := boardRenders(src)
	readPageOK(t, src, reg)
	if boardRenders(src) != beforeRenders {
		t.Fatal("unchanged ReadPage re-rendered the board before ForgetSession")
	}
	snapCounters := src.Counters()
	if snapCounters["source_snapshot_cache_hits"] == 0 || snapCounters["source_snapshot_cache_misses"] == 0 {
		t.Fatalf("expected snapshot cache hit and miss before ForgetSession: %+v", snapCounters)
	}
	beforeForgetSnapMisses := snapCounters["source_snapshot_cache_misses"]
	src.ForgetSession(reg.ReplyID)
	readFingerprint(t, src, reg)
	if src.Counters()["source_snapshot_cache_misses"] <= beforeForgetSnapMisses {
		t.Fatal("ForgetSession did not drop cached snapshot")
	}
	readPageOK(t, src, reg)
	if boardRenders(src) <= beforeRenders {
		t.Fatal("ForgetSession did not drop memoized board render")
	}

	// Deleting the session row invalidates the bound identity cache and turns subsequent reads into absence.
	sessionTestDelete(t, f.s.sessions, f.key)
	afterDelete := map[string]int64{}
	caches.identityCounters(afterDelete)
	if afterDelete["record_cache_entries"] != 0 || afterDelete["record_cache_invalidations"] == 0 {
		t.Fatalf("sessionTestDelete did not invalidate bound identity cache: %+v", afterDelete)
	}
	if _, found, err := src.ReadSession(reg); found || err != nil {
		t.Fatalf("deleted session ReadSession = (found=%v, err=%v), want (false, nil)", found, err)
	}
	if delta := legacySessionIODelta(beforeIO); delta != 0 {
		t.Fatalf("bound lifecycle touched legacy session files: delta=%d", delta)
	}

	c := src.Counters()
	for _, kind := range []string{"record", "source_snapshot"} {
		for _, k := range []string{kind + "_cache_hits", kind + "_cache_misses"} {
			if _, ok := c[k]; !ok {
				t.Errorf("Counters lacks %s: %v", k, c)
			}
		}
	}
	if c["source_snapshot_cache_hits"] == 0 || c["source_snapshot_cache_misses"] == 0 {
		t.Errorf("source snapshot counters did not advance: %v", c)
	}
}

// TestDashboardSessionSourceLiveSnapshotHits: reads served from a hosted
// session's in-memory copy count as live hits, not file-cache hits or misses.
func TestDashboardSessionSourceLiveSnapshotHits(t *testing.T) {
	f := newWhiteboardFixture(t)
	_, src := bindDashboardSourceFixture(t, f)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	stateDir, err := src.stateDir()
	if err != nil {
		t.Fatal(err)
	}
	live, err := wsdashboard.NewLiveSnapshot(wslive.Snapshot{SchemaVersion: 1, UpdatedAt: time.Now().UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}
	src.SetLiveSnapshot(stateDir, reg.ReplyID, live)

	before := src.Counters()
	if _, ok := before["source_snapshot_cache_live_hits"]; !ok {
		t.Fatalf("Counters lacks source_snapshot_cache_live_hits: %v", before)
	}
	advanced := func(name string, read func()) {
		t.Helper()
		previous := src.Counters()["source_snapshot_cache_live_hits"]
		read()
		if got := src.Counters()["source_snapshot_cache_live_hits"]; got <= previous {
			t.Fatalf("%s did not count a live hit: %d -> %d", name, previous, got)
		}
	}
	advanced("ReadSession", func() { readFingerprint(t, src, reg) })
	advanced("HashLiveStores", func() { src.snapshots.HashLiveStores(io.Discard, stateDir, reg.ReplyID, time.Now()) })
	advanced("FreshSnapshot", func() {
		if src.snapshots.FreshSnapshot(stateDir, reg.ReplyID) == nil {
			t.Fatal("no live snapshot")
		}
	})
	after := src.Counters()
	for _, k := range []string{"source_snapshot_cache_hits", "source_snapshot_cache_misses"} {
		if after[k] != before[k] {
			t.Fatalf("%s moved on live reads: %d -> %d", k, before[k], after[k])
		}
	}
}

// TestDashboardReplyRegistryKeysTheBoardByWhatItShows: a reply-registry
// rewrite that changes only another session's entry, or this session's
// LastSeen, rebuilds no board and keeps the page's mail print, while a new
// message queued for this session's reply-id, or a new contact, rebuilds
// the board (its unread count) and moves the print. The print follows only
// this session's own entry; a contact's own entry is the contacts stamp's.
func TestDashboardReplyRegistryKeysTheBoardByWhatItShows(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	hf := newHistoryFixture(t, time.Date(2026, 11, 6, 9, 0, 0, 0, time.UTC))
	hf.serverB = newTestBoardOwner(t, hf.root, "test")

	caches := NewSessionRecordCaches()
	wstestutil.CloseBeforeTempDir(t, caches.Close)
	if err := caches.BindSessions(os.Getenv("WS_CACHE_HOME")); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}
	hf.serverB.sessions.records = caches
	hf.serverB.sessions.boards.ShareSessionRecords(caches)

	if out := callToolWithKey(t, hf.serverB, 40, hf.keyB, "whiteboard.update", map[string]any{"commands": `<wb:topic name="t"><wb:add class="technical"><wb:title>q</wb:title></wb:add></wb:topic>`}); strings.Contains(out, "error") {
		t.Fatalf("whiteboard.update: %s", out)
	}
	replyB := wsmailbox.ReplyID(hf.keyB)
	mustSend(t, hf.serverB, 50, hf.keyB, wsmailbox.ReplyIDPrefix+wsmailbox.ReplyID(hf.keyA), "hello")
	recB, ok := hf.serverB.sessions.readState(hf.keyB, partAll)
	if !ok {
		t.Fatal("no record for B")
	}
	reg := wsdashboard.Registration{ReplyID: replyB, Project: recB.Root}
	src := dashboardPageSource(t, nil, hf.serverB.sessions.boards)
	src.ShareSessionRecords(caches)

	edit := func(fn func(st *wsmailbox.ReplyStore)) {
		t.Helper()
		if err := (wsmailbox.Paths{}).Store().WithReplyLock(func(st *wsmailbox.ReplyStore) error {
			fn(st)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	print := func() string {
		t.Helper()
		p, ok := src.MailPrint(reg)
		if !ok {
			t.Fatal("no mail print")
		}
		return p
	}
	beforeIO := wsstate.FileIOCounters()
	readPageOK(t, src, reg)
	readPageOK(t, src, reg)
	last := print()
	step := func(name string, rebuilds bool, fn func(st *wsmailbox.ReplyStore)) {
		t.Helper()
		edit(fn)
		// A raw registry edit does not signal this standalone source. Check
		// semantic memo invalidation after the permitted one-second TTL.
		waitForDashboardValidation(t)
		before := boardRenders(src)
		readPageOK(t, src, reg)
		if got := boardRenders(src) != before; got != rebuilds {
			t.Fatalf("%s: board rebuilt = %t, want %t", name, got, rebuilds)
		}
		next := print()
		if moved := next != last; moved != rebuilds {
			t.Fatalf("%s: mail print moved = %t, want %t", name, moved, rebuilds)
		}
		last = next
	}
	step("another session's entry", false, func(st *wsmailbox.ReplyStore) {
		st.Entries["unrelatedsession"] = wsmailbox.ReplyEntry{LastSeen: time.Now().UTC().Format(time.RFC3339)}
	})
	step("this session's LastSeen", false, func(st *wsmailbox.ReplyStore) {
		e := st.Entries[replyB]
		e.LastSeen = time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
		st.Entries[replyB] = e
	})
	step("a message for this session", true, func(st *wsmailbox.ReplyStore) {
		st.Queues[replyB] = append(st.Queues[replyB], wsmailbox.Envelope{From: "x@machine", Content: "hi"})
	})
	step("a new contact", true, func(st *wsmailbox.ReplyStore) {
		e := st.Entries[replyB]
		if e.Contacts == nil {
			e.Contacts = map[string]wsmailbox.Contact{}
		}
		e.Contacts["new@machine"] = wsmailbox.Contact{LastExchange: time.Now().UTC().Format(time.RFC3339)}
		st.Entries[replyB] = e
	})
	if delta := legacySessionIODelta(beforeIO); delta != 0 {
		t.Fatalf("reply registry steps touched legacy session files: delta=%d", delta)
	}
}
