package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func seedRetentionPayload(rec *Record) {
	rec.SessionID, rec.SessionFile = "native-retained", "/native/session.jsonl"
	rec.AccountSlotID, rec.PendingAccountSlotID = "slot-a", "slot-b"
	rec.Mail = []string{"mail"}
	rec.Queued = []QueuedInput{{Text: "queued"}}
	rec.Reports = []string{"report"}
	rec.Steered = []steeredReport{{Text: "steered"}}
	rec.unknown = map[string]json.RawMessage{"future_retention": json.RawMessage(`{"keep":true}`)}
}

func assertRetentionPayload(t *testing.T, rec Record) {
	t.Helper()
	if rec.ClosedAt == "" || len(rec.Mail)+len(rec.Queued)+len(rec.Reports)+len(rec.Steered) != 0 {
		t.Fatalf("retirement did not close and drain four queues: %+v", rec)
	}
	if rec.SessionID != "native-retained" || rec.SessionFile != "/native/session.jsonl" ||
		rec.AccountSlotID != "slot-a" || rec.PendingAccountSlotID != "slot-b" ||
		!retentionJSONEqual(rec.unknown["future_retention"], json.RawMessage(`{"keep":true}`)) {
		t.Fatalf("retirement lost native identity, slots or unknown data: %+v", rec)
	}
}

func assertRetainedRing(t *testing.T, dir string) {
	t.Helper()
	ring := wslive.RingDir(dir)
	if wslive.RingPinned(ring) {
		t.Fatal("retired ring remains pinned")
	}
	records, err := wslive.ReadRing(ring)
	if err != nil || len(records) == 0 {
		t.Fatalf("retired ring history missing: %v, %v", records, err)
	}
}

func TestClosedRetentionRuntimeAndStartup(t *testing.T) {
	t.Parallel()
	for _, startup := range []bool{false, true} {
		t.Run(fmt.Sprintf("startup=%v", startup), func(t *testing.T) {
			clk := newTestClock()
			h, _ := agentHarness(t, func(o *Options) {
				o.Now = clk.Now
				o.ChildWaitingDays = 2
				// Drive retirement explicitly below so background heartbeat expiry
				// cannot drain the seeded queues between clk.advance and expire.
				o.heartbeat = time.Hour
			})
			a, b := settledPair(t, h)
			if startup {
				h.runner.Close()
			}
			for _, id := range []string{a, b} {
				if startup {
					rec := h.record(id)
					seedRetentionPayload(&rec)
					clearTransientQueues(&rec)
					if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
						t.Fatal(err)
					}
				} else {
					h.runner.conv(id).update(func(rec *Record) {
						seedRetentionPayload(rec)
						// Normal runtime expiry requires an empty Mail queue; leave
						// Queued, Reports, and Steered intact so
						// conv.closeIf must drain them on retirement.
						rec.Mail = nil
					})
				}
				ring := wslive.RingDir(wsdashboard.SessionDir(h.dir, id))
				unpin := wslive.PinRing(ring)
				t.Cleanup(func() { _ = unpin() })
				if err := wslive.AppendRing(ring, []wslive.RingEntry{{Kind: "text", Text: "retained history"}}); err != nil {
					t.Fatal(err)
				}
			}
			clk.advance(3 * day)
			if !startup {
				for _, id := range []string{a, b} {
					rec := h.record(id)
					if len(rec.Queued) == 0 || len(rec.Reports) == 0 || len(rec.Steered) == 0 {
						t.Fatalf("runtime queues empty before expiry for %s: %+v", id, rec)
					}
				}
			}
			if startup {
				h.start()
			} else if !h.runner.expire(a) {
				t.Fatal("quiet subtree did not expire")
			}
			for _, id := range []string{a, b} {
				wstestutil.Wait(t, "retired record", func() (bool, string) {
					expired := retainedExpired(h, id)
					return expired, fmt.Sprintf("id=%s expired=%v", id, expired)
				})
				assertRetentionPayload(t, h.record(id))
				reg, err := wsdashboard.ReadRegistration(h.dir, id)
				if err != nil || reg.EndedAt == "" {
					t.Fatalf("retired registration: %+v, %v", reg, err)
				}
				assertRetainedRing(t, wsdashboard.SessionDir(h.dir, id))
				if _, err := h.runner.Send(id, "must refuse"); err == nil {
					t.Fatal("retired child accepted send")
				}
				if _, err := h.runner.Reopen(id); err == nil {
					t.Fatal("retired child accepted reopen")
				}
			}
		})
	}
}

func TestClosedRetentionStartupWriteFailureProtectsAncestors(t *testing.T) {
	t.Parallel()
	h, clk := expiryHarness(t)
	h.runner.Close()
	write := expiryRecordWriter(h, clk)
	write("ancestor", leadParent, 3*day, false, false)
	write("leaf", ParentRef{Kind: ParentConversation, ReplyID: "ancestor"}, 3*day, false, false)
	ancestor, leaf := h.record("ancestor"), h.record("leaf")
	// A directory at the atomic replacement destination deterministically
	// rejects the leaf write, including when tests run as an administrator.
	path := recordPath(wsdashboard.SessionDir(h.dir, "leaf"))
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(h.config)
	t.Cleanup(r.Close)
	open := r.expireBeforeServing([]Record{ancestor, leaf}, nil)
	if len(open) != 2 || h.record("ancestor").ClosedAt != "" {
		t.Fatalf("failed descendant retirement did not protect ancestor: %+v", open)
	}
	if _, ok := r.closedIndex["ancestor"]; ok {
		t.Fatal("ancestor indexed as retired after descendant write failure")
	}
}

func retentionRecord(r *Runner, id string, parent *ParentRef, closedAt time.Time) Record {
	return Record{ReplyID: id, Profile: "chat", Backend: BackendClaude, Parent: parent,
		Root: r.opts.Dir, WSKey: "key-" + id, CreatedAt: closedAt.Add(-day).UTC().Format(time.RFC3339),
		ClosedAt: closedAt.UTC().Format(time.RFC3339)}
}

func storeRetentionRecord(t *testing.T, r *Runner, rec Record) {
	t.Helper()
	if err := writeRecord(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), rec); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.storeClosedLocked(rec, closedState(rec))
	r.indexChildLocked(rec)
	r.mu.Unlock()
	r.pruneClosedBase()
}

func TestClosedRetentionBoundedCacheAndMemoryEnumeration(t *testing.T) {
	clk := newTestClock()
	var reads atomic.Int64
	r := NewRunner(Options{Dir: t.TempDir(), Now: clk.Now, closedColdCap: 3,
		closedSnapshotRead: func(string) { reads.Add(1) }})
	t.Cleanup(r.Close)
	old := clk.Now().Add(-3 * day)
	for i := 0; i < 10; i++ {
		rec := retentionRecord(r, fmt.Sprintf("cold-%02d", i), &leadParent, old)
		seedRetentionPayload(&rec)
		clearTransientQueues(&rec)
		storeRetentionRecord(t, r, rec)
	}
	warm := retentionRecord(r, "warm", &leadParent, clk.Now())
	storeRetentionRecord(t, r, warm)
	parked := retentionRecord(r, "parked", &leadParent, old)
	parked.ClosedAt = ""
	r.loadParked(parked)
	r.pruneClosedCache()
	r.mu.Lock()
	full, indexes, warmKept, parkedKept := len(r.closed), len(r.closedIndex), r.closed["warm"].ReplyID, r.closed["parked"].ReplyID
	r.mu.Unlock()
	if full != 5 || indexes != 12 || warmKept != "warm" || parkedKept != "parked" {
		t.Fatalf("cache full=%d index=%d warm=%q parked=%q; want 3 cold + warm + parked", full, indexes, warmKept, parkedKept)
	}
	// Give lastCommands a closed hosted lead whose cached command list is
	// populated explicitly, so enumeration cannot pass by always returning nil.
	lead := retentionRecord(r, "commands", nil, old)
	lead.Lead = true
	storeRetentionRecord(t, r, lead)
	r.rememberClosedCommands(lead.ReplyID, []wslive.SlashCommand{{Name: "retained"}})
	// A handed-off durable projection remains discoverable from its summary
	// when its private record cannot serve a process.
	r.opts.Backends = map[string]BackendRegistration{"retained-durable": {ProcessKind: ProcessDurable}}
	durable := retentionRecord(r, "durable", nil, old)
	durable.Backend, durable.ClosedAt, durable.HandedOffAt = "retained-durable", "", old.UTC().Format(time.RFC3339)
	r.loadClosed(durable)
	before := wsstate.FileIOCounters()
	snapshotReads := reads.Load()
	for range 3 {
		if got := len(r.List()); got != 14 {
			t.Fatalf("List = %d", got)
		}
		if got := len(r.Children(leadParent)); got != 12 {
			t.Fatalf("Children = %d", got)
		}
		if id, ok := r.replyIDByWSKey("key-cold-00"); !ok || id != "cold-00" {
			t.Fatalf("WSKey = %q, %v", id, ok)
		}
		if meta, ok := r.SessionMeta("cold-00"); !ok || !meta.Closed {
			t.Fatalf("SessionMeta = %+v, %v", meta, ok)
		}
		if rec, ok := r.AgentRecord("cold-00"); !ok || rec.ClosedAt == "" {
			t.Fatalf("AgentRecord = %+v, %v", rec, ok)
		}
		if got := len(r.Subtree("cold-00")); got != 1 {
			t.Fatalf("Subtree = %d", got)
		}
		if got := r.DurableSessions(); len(got) != 1 || got[0].ID != "durable" || !got[0].Unavailable {
			t.Fatalf("DurableSessions = %+v", got)
		}
		target := lead
		target.ReplyID = "new-lead"
		if got := r.lastCommands(target); len(got) != 1 || got[0].Name != "retained" {
			t.Fatalf("lastCommands = %+v", got)
		}
		reg := registration(lead, clk.Now())
		if got := r.ReconcileClosedRegistration(reg); got.EndedAt != reg.EndedAt {
			t.Fatalf("healthy registration changed: %+v", got)
		}
	}
	if after := wsstate.FileIOCounters(); !reflect.DeepEqual(before, after) || reads.Load() != snapshotReads {
		t.Fatalf("enumeration performed I/O: before=%v after=%v snapshots=%d", before, after, reads.Load()-snapshotReads)
	}
	// An explicit read restores an evicted payload; bulk reads above must not.
	if _, err := r.Get("cold-00"); err != nil {
		t.Fatal(err)
	}
	rec, ok := r.loadClosedRecord("cold-00")
	if !ok {
		t.Fatal("lazy record recovery failed")
	}
	assertRetentionPayload(t, rec)
	r.mu.Lock()
	cold := r.closedCold.Len()
	r.mu.Unlock()
	if cold > 3 {
		t.Fatalf("lazy recovery exceeded cold cap: %d", cold)
	}
}

func TestClosedRetentionStartupOldHistorySkipsSnapshots(t *testing.T) {
	clk := newTestClock()
	var reads atomic.Int64
	dir := t.TempDir()
	r := NewRunner(Options{Dir: dir, Now: clk.Now, closedColdCap: 3,
		closedSnapshotRead: func(string) { reads.Add(1) }})
	for i := 0; i < 20; i++ {
		rec := retentionRecord(r, "old"+strings.Repeat("a", i+1), &leadParent, clk.Now().Add(-3*day))
		if err := writeRecord(wsdashboard.SessionDir(dir, rec.ReplyID), rec); err != nil {
			t.Fatal(err)
		}
	}
	r.Start(nil)
	t.Cleanup(r.Close)
	if reads.Load() != 0 {
		t.Fatalf("startup read %d old snapshots", reads.Load())
	}
	r.mu.Lock()
	full, indexed := len(r.closed), len(r.closedIndex)
	r.mu.Unlock()
	if full != 0 || indexed != 20 {
		t.Fatalf("startup full=%d indexed=%d", full, indexed)
	}
}

func TestClosedRetentionEvictedBridgeTraversalAndForget(t *testing.T) {
	clk := newTestClock()
	r := NewRunner(Options{Dir: t.TempDir(), Now: clk.Now, closedColdCap: 3})
	t.Cleanup(r.Close)
	old := clk.Now().Add(-3 * day)
	ancestor := retentionRecord(r, "ancestor", &leadParent, old)
	bridge := retentionRecord(r, "bridge", &ParentRef{Kind: ParentConversation, ReplyID: "ancestor"}, old)
	leaf := retentionRecord(r, "leaf", &ParentRef{Kind: ParentConversation, ReplyID: "bridge"}, old)
	for _, rec := range []Record{ancestor, bridge, leaf} {
		storeRetentionRecord(t, r, rec)
	}
	for i := 0; i < 5; i++ {
		storeRetentionRecord(t, r, retentionRecord(r, fmt.Sprintf("filler-%d", i), nil, old))
	}
	r.mu.Lock()
	_, resident := r.closed["bridge"]
	r.mu.Unlock()
	if resident {
		t.Fatal("bridge fixture was not evicted")
	}
	if rows := SpawnTree(leadParent, r.Children); len(rows) != 3 {
		t.Fatalf("evicted tree = %+v", rows)
	}
	if nodes := r.Subtree("ancestor"); len(nodes) != 3 {
		t.Fatalf("evicted subtree = %+v", nodes)
	}
	// A subsequently loaded open descendant makes the evicted bridge a
	// protected ancestry link, without restoring its payload.
	leaf.ClosedAt = ""
	r.loadParked(leaf)
	if r.CanForgetClosed("bridge") || r.ForgetClosed("bridge") {
		t.Fatal("forgot bridge above open descendant")
	}
	r.mu.Lock()
	r.dropParkedLocked("leaf")
	leaf.ClosedAt = old.UTC().Format(time.RFC3339)
	r.storeClosedLocked(leaf, closedState(leaf))
	r.mu.Unlock()
	if !r.CanForgetClosed("bridge") || !r.ForgetClosed("bridge") {
		t.Fatal("closed bridge could not be forgotten")
	}
	if _, ok := r.AgentRecord("bridge"); ok {
		t.Fatal("forgotten bridge remains indexed")
	}
}

func TestClosedRetentionLazyLeadReopenPreservesPayload(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t).start()
	id, holder := h.runLead("one")
	h.holders.out(holder, turnLines("sess-1", "u1", "done")...)
	h.idle(id)
	if _, err := h.runner.CloseConversation(id); err != nil {
		t.Fatal(err)
	}
	rec := h.record(id)
	rec.SessionFile = filepath.Join(t.TempDir(), "native.jsonl")
	rec.AccountSlotID, rec.PendingAccountSlotID = "slot-a", "slot-b"
	rec.unknown = map[string]json.RawMessage{"future_retention": json.RawMessage(`{"keep":true}`)}
	if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
		t.Fatal(err)
	}
	// Evict the full record while preserving the same indexed incarnation.
	h.runner.mu.Lock()
	delete(h.runner.closed, id)
	delete(h.runner.closedRows, id)
	h.runner.mu.Unlock()
	if _, err := h.runner.Get(id); err != nil {
		t.Fatal(err)
	}
	loaded, ok := h.runner.loadClosedRecord(id)
	if !ok || loaded.SessionID != rec.SessionID || loaded.SessionFile != rec.SessionFile ||
		loaded.AccountSlotID != "slot-a" || loaded.PendingAccountSlotID != "slot-b" || !retentionJSONEqual(loaded.unknown["future_retention"], rec.unknown["future_retention"]) {
		t.Fatalf("lazy Get lost payload: %+v", loaded)
	}
	h.runner.mu.Lock()
	delete(h.runner.closed, id)
	delete(h.runner.closedRows, id)
	h.runner.mu.Unlock()
	if _, err := h.runner.Reopen(id); err != nil {
		t.Fatal(err)
	}
	reopened := h.runner.conv(id).record()
	if reopened.ClosedAt != "" || reopened.SessionID != rec.SessionID || reopened.SessionFile != rec.SessionFile ||
		reopened.AccountSlotID != "slot-a" || reopened.PendingAccountSlotID != "slot-b" || !retentionJSONEqual(reopened.unknown["future_retention"], rec.unknown["future_retention"]) {
		t.Fatalf("reopen lost payload: %+v", reopened)
	}
}

func retentionJSONEqual(a, b json.RawMessage) bool {
	var av, bv any
	return json.Unmarshal(a, &av) == nil && json.Unmarshal(b, &bv) == nil && reflect.DeepEqual(av, bv)
}

func TestClosedRetentionStartupDrainsAllTransientQueues(t *testing.T) {
	h, clk := expiryHarness(t)
	h.runner.Close()
	rec := retentionRecord(h.runner, "queuedhistory", &leadParent, clk.Now().Add(-3*day))
	rec.ClosedAt = ""
	seedRetentionPayload(&rec)
	ring := wslive.RingDir(wsdashboard.SessionDir(h.dir, rec.ReplyID))
	if err := wslive.AppendRing(ring, []wslive.RingEntry{{Kind: "text", Text: "retained"}}); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(h.config)
	t.Cleanup(r.Close)
	if !r.retireExpiredAtStart(rec) {
		t.Fatal("startup retirement failed")
	}
	retired, err := readRecord(wsdashboard.SessionDir(h.dir, rec.ReplyID))
	if err != nil {
		t.Fatal(err)
	}
	assertRetentionPayload(t, retired)
	assertRetainedRing(t, wsdashboard.SessionDir(h.dir, rec.ReplyID))
}

func TestClosedRetentionSQLiteEvictionUpsertAndForget(t *testing.T) {
	t.Parallel()
	clk := newTestClock()
	dir := t.TempDir()
	store, snap := openCutoverTestMeta(t, dir)
	r := NewRunner(Options{Dir: dir, Now: clk.Now, closedColdCap: 3})
	r.SetMeta(store, snap)
	t.Cleanup(r.Close)
	old := clk.Now().Add(-3 * day)
	parent := ParentRef{Kind: ParentConversation, ReplyID: "parent"}
	rec := retentionRecord(r, "sqlitehistory", &parent, old)
	// External grants are a lead-only historical edit. The incoming edge
	// is still retained so ForgetClosed must remove it from its parent's index.
	rec.Lead = true
	rec.Parent = nil
	rec.SessionID, rec.SessionFile = "native-sqlite", "/native/sqlite.jsonl"
	rec.unknown = map[string]json.RawMessage{"future_native_discard_detail": json.RawMessage(`"2026-01-01T00:00:00Z"`)}
	persist := func(rec Record) {
		t.Helper()
		if err := r.persistAgentRecord(wsdashboard.SessionDir(dir, rec.ReplyID), rec); err != nil {
			t.Fatal(err)
		}
		r.mu.Lock()
		r.storeClosedLocked(rec, closedState(rec))
		r.indexChildLocked(rec)
		r.mu.Unlock()
		r.pruneClosedBase()
	}
	persist(rec)
	for i := 0; i < 5; i++ {
		persist(retentionRecord(r, fmt.Sprintf("sqlitefiller%d", i), nil, old))
	}
	r.mu.Lock()
	_, full := r.closed[rec.ReplyID]
	_, indexed := r.closedIndex[rec.ReplyID]
	r.mu.Unlock()
	r.recordBaseMu.Lock()
	_, base := r.recordBase[rec.ReplyID]
	r.recordBaseMu.Unlock()
	if full || base || !indexed {
		t.Fatalf("eviction full=%v base=%v indexed=%v", full, base, indexed)
	}
	loaded, ok := r.loadClosedRecord(rec.ReplyID)
	if !ok || loaded.SessionID != rec.SessionID || loaded.SessionFile != rec.SessionFile ||
		!retentionJSONEqual(loaded.unknown["future_native_discard_detail"], rec.unknown["future_native_discard_detail"]) {
		t.Fatalf("SQLite lazy read lost payload: %+v", loaded)
	}
	r.recordBaseMu.Lock()
	_, base = r.recordBase[rec.ReplyID]
	r.recordBaseMu.Unlock()
	if base {
		t.Fatal("lazy read unexpectedly repopulated recordBase; upsert fixture is ineffective")
	}
	if _, err := r.SetExtChatAccess(rec.ReplyID, []string{"retained-plugin"}); err != nil {
		t.Fatal(err)
	}
	row, found, err := store.Record(context.Background(), rec.ReplyID)
	if err != nil || !found {
		t.Fatalf("upsert record found=%v err=%v", found, err)
	}
	var saved Record
	if err := json.Unmarshal(row.JSON, &saved); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(saved.ExtChatAccess, []string{"retained-plugin"}) || saved.SessionID != rec.SessionID ||
		saved.SessionFile != rec.SessionFile || !retentionJSONEqual(saved.unknown["future_native_discard_detail"], rec.unknown["future_native_discard_detail"]) {
		t.Fatalf("upsert lost grant or native payload: %+v", saved)
	}
	// Re-parent the ended row to exercise its real incoming index cleanup.
	saved.Parent, saved.Lead = &parent, false
	persist(saved)
	if !r.CanForgetClosed(saved.ReplyID) || !r.ForgetClosed(saved.ReplyID) {
		t.Fatal("closed SQLite row cannot be forgotten")
	}
	r.mu.Lock()
	_, indexed = r.closedIndex[saved.ReplyID]
	incoming := r.childrenIndex[parent][saved.ReplyID]
	r.mu.Unlock()
	if indexed || incoming {
		t.Fatalf("forget retained index=%v incoming=%v", indexed, incoming)
	}
	if _, found, err := store.Record(context.Background(), saved.ReplyID); err != nil || found {
		t.Fatalf("forget retained SQLite row found=%v err=%v", found, err)
	}
}

type retentionParkedMail struct {
	*fakeMail
	parked *fakeMail
}

func (m retentionParkedMail) WatchParked(root, key string, changed func()) func() {
	return m.parked.Watch(root, key, changed)
}

func TestClosedRetentionParkedMailWakeAfterCachePressure(t *testing.T) {
	t.Parallel()
	clk := newTestClock()
	mail := retentionParkedMail{fakeMail: newFakeMail(), parked: newFakeMail()}
	h, got := agentHarness(t, func(o *Options) {
		o.Now, o.Mail, o.ParkIdleChildren, o.closedColdCap = clk.Now, mail, true, 3
	})
	id, proc := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "park then mail", Tier: "small", Authority: "read-only"})
	proc.reply("first done")
	wstestutil.Wait(t, "settled child", func() (bool, string) {
		rec := h.record(id)
		mails := got.lead()
		return rec.LastTurn != nil && rec.LastTurn.Result.Status == TurnDone && !rec.TurnOpen && len(mails) == 1,
			fmt.Sprintf("open=%v lastTurn=%+v mails=%d", rec.TurnOpen, rec.LastTurn, len(mails))
	})
	if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || rep.env.Content != "first done" {
		t.Fatalf("first child mail = %+v", rep)
	}
	h.asleep(id)
	wstestutil.Wait(t, "parked mailbox watcher", func() (bool, string) {
		parked := h.runner.isParked(id)
		resident := h.runner.residentConv(id)
		watched := mail.parked.watched(h.keyOf(id))
		return parked && !resident && watched, fmt.Sprintf("parked=%v resident=%v watched=%v", parked, resident, watched)
	})
	key := h.keyOf(id)
	clk.advance(25 * time.Hour) // Past the warm window, before the child expiry.
	old := clk.Now().Add(-3 * day)
	for i := 0; i < 10; i++ {
		storeRetentionRecord(t, h.runner, retentionRecord(h.runner, fmt.Sprintf("mailfiller%d", i), nil, old))
	}
	h.runner.pruneClosedCache()
	h.runner.mu.Lock()
	full, cold, kept := len(h.runner.closed), h.runner.closedCold.Len(), h.runner.closed[id].ReplyID
	h.runner.mu.Unlock()
	if cold != 3 || full != 4 || kept != id || !h.runner.OwnsLive(id) {
		t.Fatalf("parked pin under pressure full=%d cold=%d kept=%q", full, cold, kept)
	}
	starts := h.backend.startCount()
	mail.deliverFrom(key, leadParent.ReplyID, "wake after cache pressure")
	mail.parked.mu.Lock()
	wake := mail.parked.watches[key]
	mail.parked.mu.Unlock()
	if wake == nil {
		t.Fatal("parked mail watcher lost under cache pressure")
	}
	wake()
	p := h.backend.waitProc(t, starts)
	if text := p.nextSent(t); !strings.Contains(text, "wake after cache pressure") {
		t.Fatalf("mail wake text=%q", text)
	}
	if h.runner.isParked(id) || !h.runner.residentConv(id) {
		t.Fatal("mail failed to rehydrate pinned child")
	}
	if rec := h.runner.conv(id).record(); rec.WSKey != key || rec.Parent == nil || *rec.Parent != leadParent {
		t.Fatalf("mail wake lost parked identity: %+v", rec)
	}
	p.reply("mail done")
	wstestutil.Wait(t, "rehydrated child mail", func() (bool, string) {
		mails := got.lead()
		rec := h.record(id)
		return len(mails) == 2 && !rec.TurnOpen && rec.LastTurn != nil && rec.LastTurn.Result.Status == TurnDone,
			fmt.Sprintf("mails=%d open=%v lastTurn=%+v", len(mails), rec.TurnOpen, rec.LastTurn)
	})
	if rep := got.lead()[1]; rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || rep.env.Content != "mail done" {
		t.Fatalf("second child mail = %+v", rep)
	}
}

func writeRetentionSnapshotEvidence(t *testing.T, dir, id, model string, tokens, window int, cmd string) {
	t.Helper()
	sd := wsdashboard.SessionDir(dir, id)
	tok := int64(tokens)
	snap := wslive.Snapshot{
		ReplyID:  id,
		Commands: []wslive.SlashCommand{{Name: cmd}},
		Usage: &wslive.Usage{
			Context: &wslive.UsageContext{Tokens: &tok, Window: int64(window)},
		},
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wslive.SnapshotPath(sd), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	obs := wslive.ObservedRecord{ModelObservation: wslive.ModelObservation{
		ID: "obs-" + id, Model: model, Source: "claude.assistant", At: 1,
	}}
	if err := wslive.WriteObserved(sd, []wslive.ObservedRecord{obs}); err != nil {
		t.Fatal(err)
	}
}

func TestClosedRetentionRestartSnapshotEvidenceAndCommands(t *testing.T) {
	clk := newTestClock()
	var reads atomic.Int64
	dir := t.TempDir()
	r := NewRunner(Options{Dir: dir, Now: clk.Now, closedColdCap: 2,
		closedSnapshotRead: func(string) { reads.Add(1) }})
	oldLead := retentionRecord(r, "oldlead", nil, clk.Now().Add(-3*day))
	oldLead.Lead = true
	warmLead := retentionRecord(r, "warmlead", nil, clk.Now().Add(-2*time.Hour))
	warmLead.Lead, warmLead.Profile = true, "warm-profile"
	warmChild := retentionRecord(r, "warmchild", &leadParent, clk.Now().Add(-time.Hour))
	for _, rec := range []Record{oldLead, warmLead, warmChild} {
		if err := writeRecord(wsdashboard.SessionDir(dir, rec.ReplyID), rec); err != nil {
			t.Fatal(err)
		}
	}
	writeRetentionSnapshotEvidence(t, dir, oldLead.ReplyID, "claude-old", 1200, 200000, "old-cmd")
	writeRetentionSnapshotEvidence(t, dir, warmLead.ReplyID, "claude-warm", 3400, 200000, "warm-cmd")
	writeRetentionSnapshotEvidence(t, dir, warmChild.ReplyID, "claude-child", 5600, 200000, "child-cmd")

	r.Start(nil)
	t.Cleanup(r.Close)
	// Startup leaves all closed presentations cold.
	if got := reads.Load(); got != 0 {
		t.Fatalf("startup snapshot reads = %d, want 0", got)
	}

	for _, id := range []string{warmLead.ReplyID, warmChild.ReplyID} {
		if _, err := r.Get(id); err != nil {
			t.Fatal(err)
		}
	}

	// lastCommands still inherits commands from the >24h cold lead after restart,
	// reading its snapshot once and serving subsequent calls from memory.
	newOldLead := oldLead
	newOldLead.ReplyID = "fresh-old"
	if got := r.lastCommands(newOldLead); len(got) != 1 || got[0].Name != "old-cmd" {
		t.Fatalf("lastCommands cold restart = %+v, want old-cmd", got)
	}
	beforeCmdIO := wsstate.FileIOCounters()
	if got := r.lastCommands(newOldLead); len(got) != 1 || got[0].Name != "old-cmd" {
		t.Fatalf("cached lastCommands cold restart = %+v, want old-cmd", got)
	}
	if afterCmdIO := wsstate.FileIOCounters(); !reflect.DeepEqual(beforeCmdIO, afterCmdIO) {
		t.Fatalf("cached lastCommands performed I/O: before=%v after=%v", beforeCmdIO, afterCmdIO)
	}

	// Calling recordOf before Get must not poison Get with unhydrated state.
	if _, ok := r.recordOf(oldLead.ReplyID); !ok {
		t.Fatal("recordOf cold lead failed")
	}
	gotOld, err := r.Get(oldLead.ReplyID)
	if err != nil {
		t.Fatal(err)
	}
	if gotOld.Observed == nil || gotOld.Observed.Model != "claude-old" ||
		gotOld.ContextTokens == nil || *gotOld.ContextTokens != 1200 ||
		gotOld.ContextWindow != 200000 || len(gotOld.Observations) != 1 {
		t.Fatalf("Get after recordOf missed snapshot evidence: %+v", gotOld)
	}

	// Advance past warm window and push cold LRU past cap so all three evict.
	clk.advance(25 * time.Hour)
	for i := 0; i < 4; i++ {
		storeRetentionRecord(t, r, retentionRecord(r, fmt.Sprintf("evictor%d", i), nil, clk.Now().Add(-3*day)))
	}
	r.pruneClosedCache()
	r.mu.Lock()
	for _, id := range []string{oldLead.ReplyID, warmLead.ReplyID, warmChild.ReplyID} {
		if _, resident := r.closed[id]; resident {
			r.mu.Unlock()
			t.Fatalf("%s remained resident after eviction", id)
		}
	}
	r.mu.Unlock()

	// Evicted hydrated rows keep Observed/ContextTokens/ContextWindow/Observations
	// and slash commands across List, Children, and lastCommands with zero I/O.
	beforeIO := wsstate.FileIOCounters()
	snapReads := reads.Load()
	byID := map[string]State{}
	for _, st := range r.List() {
		byID[st.ID] = st
	}
	for id, wantModel := range map[string]string{
		oldLead.ReplyID:   "claude-old",
		warmLead.ReplyID:  "claude-warm",
		warmChild.ReplyID: "claude-child",
	} {
		st, ok := byID[id]
		if !ok || st.Observed == nil || st.Observed.Model != wantModel ||
			st.ContextTokens == nil || st.ContextWindow != 200000 || len(st.Observations) != 1 {
			t.Fatalf("List evicted %s lost snapshot evidence: %+v", id, st)
		}
	}
	kids := r.Children(leadParent)
	if len(kids) != 1 || kids[0].ID != warmChild.ReplyID || kids[0].Observed == nil || kids[0].Observed.Model != "claude-child" ||
		kids[0].ContextTokens == nil || *kids[0].ContextTokens != 5600 {
		t.Fatalf("Children evicted lost snapshot evidence: %+v", kids)
	}
	newWarmLead := warmLead
	newWarmLead.ReplyID = "fresh-warm"
	if got := r.lastCommands(newWarmLead); len(got) != 1 || got[0].Name != "warm-cmd" {
		t.Fatalf("lastCommands evicted warm lead = %+v, want warm-cmd", got)
	}
	if afterIO := wsstate.FileIOCounters(); !reflect.DeepEqual(beforeIO, afterIO) || reads.Load() != snapReads {
		t.Fatalf("post-eviction enumeration performed I/O: before=%v after=%v snapshots=%d", beforeIO, afterIO, reads.Load()-snapReads)
	}
}

func TestClosedRetentionRuntimeExpiryDrainsAllTransientQueues(t *testing.T) {
	for _, durable := range []bool{false, true} {
		for _, wakeRefused := range []bool{false, true} {
			name := fmt.Sprintf("durable=%v/wakeRefused=%v", durable, wakeRefused)
			t.Run(name, func(t *testing.T) {
				clk := newTestClock()
				h, _ := agentHarness(t, func(o *Options) {
					o.Now = clk.Now
					o.ChildWaitingDays = 2
					o.heartbeat = time.Hour
					if durable {
						backends := maps.Clone(o.Backends)
						reg := backends[BackendClaude]
						reg.ProcessKind = ProcessDurable
						backends[BackendClaude] = reg
						o.Backends = backends
					}
				})

				var id string
				if durable {
					// Seed a settled durable child record directly so commitDurableRecordIf
					// and conv.closeDurableIf run with durableRecords open.
					id = "durableexp"
					rec := Record{
						ReplyID: id, WSKey: "key-" + id, Profile: AgentWorkerProfile(BackendClaude),
						Backend: BackendClaude, Root: h.root,
						Parent:    &leadParent,
						CreatedAt: clk.Now().UTC().Format(time.RFC3339),
						LastTurn:  turnStamp(1, TurnDone),
					}
					dir := wsdashboard.SessionDir(h.dir, id)
					if err := os.MkdirAll(dir, 0o700); err != nil {
						t.Fatal(err)
					}
					if err := h.runner.persistAgentRecord(dir, rec); err != nil {
						t.Fatal(err)
					}
					h.runner.Close()
					h.start()
				} else {
					var p *fakeProc
					id, p = h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "workdir-write"})
					p.reply("done")
					wstestutil.Wait(t, "settled child", func() (bool, string) {
						rec := h.record(id)
						return rec.LastTurn != nil && rec.LastTurn.Result.Status == TurnDone && !rec.TurnOpen,
							fmt.Sprintf("open=%v lastTurn=%+v", rec.TurnOpen, rec.LastTurn)
					})
					h.asleep(id)
				}

				c := h.runner.conv(id)
				if c == nil {
					t.Fatalf("%s has no open conv", id)
				}
				c.do(func() {
					c.mu.Lock()
					seedRetentionPayload(&c.rec)
					if wakeRefused {
						c.wakeRefused = true
					} else {
						c.rec.Mail = nil
					}
					c.syncStateLocked()
					c.mu.Unlock()
				})

				before := c.record()
				if len(before.Queued) == 0 || len(before.Reports) == 0 || len(before.Steered) == 0 {
					t.Fatalf("seeded queues empty before expiry: %+v", before)
				}
				if wakeRefused && len(before.Mail) == 0 {
					t.Fatalf("Mail empty before wakeRefused expiry: %+v", before)
				}

				clk.advance(3 * day)
				if !h.runner.expire(id) {
					t.Fatalf("runtime expiry (%s) returned false", name)
				}
				wstestutil.Wait(t, "retired record", func() (bool, string) {
					expired := retainedExpired(h, id)
					return expired, fmt.Sprintf("id=%s expired=%v", id, expired)
				})

				var persisted Record
				if durable {
					rows, err := h.runner.durableRecords.DurableAgentRecords(context.Background())
					if err != nil {
						t.Fatalf("DurableAgentRecords: %v", err)
					}
					for _, row := range rows {
						if row.ReplyID == id {
							persisted, err = decodeRecord("durable agent record", id, row.JSON)
							if err != nil {
								t.Fatalf("decodeRecord(%s): %v", id, err)
							}
							break
						}
					}
					if persisted.ReplyID == "" {
						t.Fatalf("durable record %s missing after expiry", id)
					}
				} else {
					var err error
					persisted, err = readRecord(wsdashboard.SessionDir(h.dir, id))
					if err != nil {
						t.Fatalf("readRecord(%s): %v", id, err)
					}
				}
				assertRetentionPayload(t, persisted)
			})
		}
	}
}
