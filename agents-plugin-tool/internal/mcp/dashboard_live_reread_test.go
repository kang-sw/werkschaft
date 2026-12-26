package mcp

import (
	"crypto/sha256"
	"io"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// parsedLive is snap as the daemon hands it to a LiveSnapshotHolder.
func parsedLive(tb testing.TB, snap wslive.Snapshot) wsdashboard.LiveSnapshot {
	tb.Helper()
	live, err := wsdashboard.NewLiveSnapshot(snap)
	if err != nil {
		tb.Fatal(err)
	}
	return live
}

// TestDashboardSourceStoresSharedLiveSnapshot: the source serves the parse the
// daemon hands it, through repeated hand-offs and heartbeats, until cleared.
func TestDashboardSourceStoresSharedLiveSnapshot(t *testing.T) {
	src := NewDashboardSessionSource()
	dir, reply := t.TempDir(), "sharedlive"
	now := time.UnixMilli(1_700_000_000_000)
	snap := wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: now.UnixMilli(), HeartbeatMs: 30000}
	read := func() (string, time.Time) {
		h := sha256.New()
		updatedAt, _ := src.snapshots.HashLiveStoresClock(h, dir, reply, now)
		return string(h.Sum(nil)), updatedAt
	}

	live := parsedLive(t, snap)
	src.SetLiveSnapshot(dir, reply, live)
	firstPrint, firstAt := read()
	first := src.snapshots.Snapshot(dir, reply)
	if first == nil || first.Adapter != "pi" || !firstAt.Equal(now) {
		t.Fatalf("first copy = %+v at %v", first, firstAt)
	}
	src.SetLiveSnapshot(dir, reply, live)
	if print, at := read(); print != firstPrint || !at.Equal(now) {
		t.Fatalf("the same copy handed twice moved the fingerprint or updatedAt (%v)", at)
	}

	snap.UpdatedAt += 10_000
	src.SetLiveSnapshot(dir, reply, parsedLive(t, snap))
	if print, at := read(); print != firstPrint || at.UnixMilli() != snap.UpdatedAt {
		t.Fatalf("heartbeat: fingerprint moved = %t, updatedAt = %v", print != firstPrint, at)
	}
	if got := src.snapshots.Snapshot(dir, reply); got == nil || got.UpdatedAt != snap.UpdatedAt {
		t.Fatalf("heartbeat served %+v", got)
	}
	if first.UpdatedAt != now.UnixMilli() {
		t.Fatalf("an earlier reader's snapshot moved to %d", first.UpdatedAt)
	}

	src.ClearLiveSnapshot(dir, reply)
	if got := src.snapshots.Snapshot(dir, reply); got != nil {
		t.Fatalf("cleared copy still served: %+v", got)
	}
	if updatedAt, _ := src.snapshots.HashLiveStoresClock(io.Discard, dir, reply, now); !updatedAt.IsZero() {
		t.Fatalf("cleared copy still dated %v", updatedAt)
	}
}

func TestDashboardRunnerReadSkipsNonLiveStoresButNudgeRefreshesThem(t *testing.T) {
	f := newWhiteboardFixture(t)
	f.update(t, `<wb:topic name="t"><wb:add class="technical"><wb:title>question</wb:title></wb:add></wb:topic>`)
	caches, src := bindDashboardSourceFixture(t, f)
	dir, err := src.stateDir()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root,
		RegisteredAt: now.Format(time.RFC3339Nano), HeartbeatAt: now.Format(time.RFC3339Nano)}
	if err := wsdashboard.WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	src.nonLiveRead = func(part string) { counts[part]++ }
	src.SetLiveSnapshot(dir, reg.ReplyID, parsedLive(t, wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: now.UnixMilli(), HeartbeatMs: 30000}))
	idx := wsdashboard.NewIndex(wsdashboard.IndexOptions{Dir: dir, Source: src})
	idx.Refresh()
	before, ok := idx.Session(reg.ReplyID)
	if !ok {
		t.Fatal("missing initial session")
	}
	initialCounts := map[string]int64{}
	caches.identityCounters(initialCounts)
	if initialCounts["record_cache_entries"] != 1 || initialCounts["record_cache_misses"] == 0 {
		t.Fatalf("initial bound identity counters = %+v, want entries=1 misses>0", initialCounts)
	}
	assertCounts := func(want int) {
		t.Helper()
		for _, part := range []string{"record", "board", "tickets", "mailbox-history"} {
			if counts[part] != want {
				t.Fatalf("%s refresh groups = %d, want %d", part, counts[part], want)
			}
		}
	}
	assertCounts(1)
	clear(counts)
	// Change both halves. The live write must update the snapshot while
	// leaving the new record/board/ticket/history evidence for a full nudge.
	f.update(t, `<wb:topic name="t"><wb:add class="check"><wb:title>second question</wb:title></wb:add></wb:topic>`)
	writeTicket(t, f.root, "todo", "261117-feat-live-test", "Ticket changed")
	if _, err := appendMailboxHistory("", f.key, []mailboxHistoryEntry{{Direction: mailboxHistorySent, Counterparty: "id:peer", Body: "new mail"}}); err != nil {
		t.Fatal(err)
	}
	src.SetLiveSnapshot(dir, reg.ReplyID, parsedLive(t, wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: now.UnixMilli(), HeartbeatMs: 30000,
		Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying}, Reply: &wslive.Reply{Text: "runner output"}}}))
	beforeLive := map[string]int64{}
	caches.identityCounters(beforeLive)
	beforeIO := wsstate.FileIOCounters()
	idx.RereadLive(reg.ReplyID)
	idx.Settle()
	assertCounts(0)
	afterLive := map[string]int64{}
	caches.identityCounters(afterLive)
	if afterLive["record_cache_hits"] != beforeLive["record_cache_hits"] ||
		afterLive["record_cache_misses"] != beforeLive["record_cache_misses"] ||
		afterLive["record_cache_invalidations"] != beforeLive["record_cache_invalidations"] {
		t.Fatalf("live write touched bound identity cache: before=%+v after=%+v", beforeLive, afterLive)
	}
	if delta := legacySessionIODelta(beforeIO); delta != 0 {
		t.Fatalf("live write touched legacy session files: delta=%d", delta)
	}
	live, _ := idx.Session(reg.ReplyID)
	if live.Rev != before.Rev+1 || live.CountPolicy != before.CountPolicy {
		t.Fatalf("live read did not preserve board evidence: before=%+v after=%+v", before, live)
	}
	if !idx.Nudge(reg.ReplyID, reg.Project) {
		t.Fatal("nudge refused")
	}
	idx.Settle()
	assertCounts(1)
	afterNudge := map[string]int64{}
	caches.identityCounters(afterNudge)
	if afterNudge["record_cache_misses"] != afterLive["record_cache_misses"] ||
		afterNudge["record_cache_hits"] <= afterLive["record_cache_hits"] {
		t.Fatalf("nudge bound identity counters = %+v, before=%+v", afterNudge, afterLive)
	}
	full, _ := idx.Session(reg.ReplyID)
	if full.Rev != live.Rev+1 || full.CountPolicy != before.CountPolicy+1 {
		t.Fatalf("nudge did not apply pending board change: %+v", full)
	}
	idx.Reread(reg.ReplyID) // full board poke
	idx.Settle()
	assertCounts(2)
	idx.Refresh()
	assertCounts(3)
	if delta := legacySessionIODelta(beforeIO); delta != 0 {
		t.Fatalf("nudge/refresh touched legacy session files: delta=%d", delta)
	}
	t.Log("per warm runner read: record/board/ticket/history refresh groups 1/1/1/1 -> 0/0/0/0; Nudge, board poke and Refresh retain 1/1/1/1")
}
