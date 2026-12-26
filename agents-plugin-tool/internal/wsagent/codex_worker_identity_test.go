package wsagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func codexIdentityRecord() Record {
	rec := Record{ReplyID: "r", Backend: BackendCodex, Parent: &leadParent, TurnOpen: true, TurnStartedAt: 1, HolderID: "h1"}
	rec.setTurnStartSeq(7)
	rec.CodexWorkerTurn = rec.bindCodexTurn("t1")
	return rec
}

func TestCodexWorkerIdentityTrust(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		edit func(*Record)
		want string
	}{
		{"bound", func(*Record) {}, "t1"},
		{"zero boundary", func(r *Record) { r.setTurnStartSeq(0); r.CodexWorkerTurn = r.bindCodexTurn("t0") }, "t0"},
		{"absent", func(r *Record) { r.CodexWorkerTurn = nil }, ""},
		{"empty id", func(r *Record) { r.CodexWorkerTurn = &codexWorkerTurn{HolderID: "h1", StartSeq: 7} }, ""},
		{"another harness", func(r *Record) { r.Backend = BackendClaude }, ""},
		{"lead", func(r *Record) { r.Lead = true }, ""},
		{"no parent", func(r *Record) { r.Parent = nil }, ""},
		{"closed turn", func(r *Record) { r.TurnOpen = false }, ""},
		{"later boundary", func(r *Record) { r.TurnStartSeq = 9 }, ""},
		{"later holder", func(r *Record) { r.HolderID = "h2" }, ""},
		{"boundary rebound to a later holder", func(r *Record) { r.HolderID, r.TurnStartHolderID = "h2", "h2" }, ""},
		{"boundary of an earlier holder", func(r *Record) { r.TurnStartHolderID = "h0" }, ""},
		{"no holder on any side", func(r *Record) {
			r.HolderID, r.TurnStartHolderID = "", ""
			r.CodexWorkerTurn = &codexWorkerTurn{ID: "t1", StartSeq: 7}
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := codexIdentityRecord()
			tc.edit(&rec)
			if got := rec.codexWorkerTurnID(); got != tc.want {
				t.Fatalf("codexWorkerTurnID = %q, want %q", got, tc.want)
			}
			var h holderChild
			h.resumeFrom(rec)
			if h.codexWorkerTurnID != tc.want {
				t.Fatalf("attach snapshot = %q, want %q", h.codexWorkerTurnID, tc.want)
			}
		})
	}
}

func TestCodexWorkerIdentityClears(t *testing.T) {
	t.Parallel()
	seed := codexIdentityRecord()
	for name, clear := range map[string]func(*Record){
		"new boundary": func(r *Record) { r.setTurnStartSeq(7) },
		"new holder":   func(r *Record) { r.resetHolder("h1", 2) },
		"turn end":     clearActiveTurn,
	} {
		rec := seed
		clear(&rec)
		if rec.CodexWorkerTurn != nil {
			t.Errorf("%s kept %+v", name, rec.CodexWorkerTurn)
		}
	}
	if seed.codexWorkerTurnID() != "t1" {
		t.Fatal("clearing a copy changed the original record")
	}
}

// An older writer keeps the member unread, so it can go stale but not vanish.
func TestCodexWorkerIdentityOlderWriter(t *testing.T) {
	t.Parallel()
	if raw := string(mustJSON(t, Record{ReplyID: "r"})); strings.Contains(raw, "codex_worker_turn") {
		t.Fatalf("empty member was written: %s", raw)
	}
	for _, tc := range []struct {
		name string
		edit func(*preSidecarRecord)
		want string
	}{
		{"unrelated write", func(r *preSidecarRecord) { r.Label = "edited" }, "t1"},
		{"new boundary", func(r *preSidecarRecord) { r.TurnStartSeq = 9 }, ""},
		{"new holder", func(r *preSidecarRecord) { r.HolderID = "h2" }, ""},
	} {
		var old preSidecarRecord
		if err := json.Unmarshal(mustJSON(t, codexIdentityRecord()), &old); err != nil {
			t.Fatal(err)
		}
		tc.edit(&old)
		var next Record
		if err := json.Unmarshal(mustJSON(t, old), &next); err != nil {
			t.Fatal(err)
		}
		if next.CodexWorkerTurn == nil || *next.CodexWorkerTurn != (codexWorkerTurn{ID: "t1", HolderID: "h1", StartSeq: 7}) {
			t.Fatalf("%s: older rewrite changed the member: %+v", tc.name, next.CodexWorkerTurn)
		}
		if got := next.codexWorkerTurnID(); got != tc.want {
			t.Errorf("%s: codexWorkerTurnID = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// The id is stored by the same write as the cursor that passes turn/started,
// in a holder's first turn (boundary 0 or not) and in later ones.
func TestCodexWorkerIdentityStampIsDurable(t *testing.T) {
	t.Parallel()
	for _, store := range []string{"file", "sqlite"} {
		t.Run(store, func(t *testing.T) {
			h, _ := newWorkerRecoveryHarness(t, BackendCodex, true)
			if store == "sqlite" {
				meta, snap := openCutoverTestMeta(t, h.dir)
				h.runner = NewRunner(h.opts)
				h.runner.SetMeta(meta, snap)
				h.runner.SetEndpoint(replayTestEndpoint)
				h.runner.Start(nil)
				t.Cleanup(h.runner.Close)
			} else {
				h.startAt(replayTestEndpoint)
			}
			id, holder := spawnHeldRecoveryWorker(t, h, BackendCodex, "workdir-write")
			assertStoredCodexTurn(t, h, id, holder, "t1")
			completeRecoveryWorker(t, h, BackendCodex, holder)
			wstestutil.Wait(t, "first turn settled", func() (bool, string) {
				rec := h.record(id)
				return !rec.TurnOpen && rec.LastTurn != nil, fmt.Sprintf("open=%v", rec.TurnOpen)
			})
			if turn := h.record(id).CodexWorkerTurn; turn != nil {
				t.Fatalf("settled turn kept %+v", turn)
			}
			h.send(id, "second task")
			wstestutil.Wait(t, "the second Codex turn/start", func() (bool, string) {
				n := len(h.holders.acpInputs(holder, "turn/start"))
				return n == 2, fmt.Sprintf("starts=%d", n)
			})
			assertStoredCodexTurn(t, h, id, holder, "t2")
		})
	}
}

// A turn that settles before its start keeps neither the prompt marker nor the
// id, in memory or in the next write of the record.
func TestCodexWorkerIdentitySettlementBeforeStart(t *testing.T) {
	t.Parallel()
	c := recordConv(t, Record{
		ReplyID: "worker", WSKey: "worker-key", Root: t.TempDir(), Backend: BackendCodex,
		Parent: &leadParent, TurnOpen: true, TurnMark: 1, Sends: 1, TurnStartedAt: 1000,
		HolderID: "h1", TurnStartHolderID: "h1", TurnStartSeq: 7, CodexPromptSeq: 7,
		CodexWorkerTurn: &codexWorkerTurn{ID: "t1", HolderID: "h1", StartSeq: 7},
	})
	if rec := c.record(); !rec.codexStartPending() || rec.codexWorkerTurnID() != "t1" {
		t.Fatalf("fixture: marker=%d turn=%+v", rec.CodexPromptSeq, rec.CodexWorkerTurn)
	}
	if err := c.checkpointChildTurn(TurnResult{Status: TurnFailed, mark: 1}, false, ""); err != nil {
		t.Fatal(err)
	}
	check := func(where string, rec Record) {
		t.Helper()
		if rec.TurnOpen || rec.CodexPromptSeq != 0 || rec.CodexWorkerTurn != nil {
			t.Errorf("%s: open=%v marker=%d turn=%+v", where, rec.TurnOpen, rec.CodexPromptSeq, rec.CodexWorkerTurn)
		}
	}
	check("settlement write", queuedMailSnapshot(t, c))
	check("memory", c.record())
	if err := c.update(func(rec *Record) { rec.Label = "later write" }); err != nil {
		t.Fatal(err)
	}
	check("later write", queuedMailSnapshot(t, c))
}

func assertStoredCodexTurn(t *testing.T, h *leadHarness, id, holder, want string) {
	t.Helper()
	waitHolderSeqApplied(t, h, id, holder)
	h.runner.conv(id).doT(t, func(func(string, ...any)) { h.runner.conv(id).persistSeq() })
	rec := h.record(id)
	if start := ringSeq(t, h, holder, "turn/started"); rec.HolderSeq < start || rec.codexWorkerTurnID() != want {
		t.Fatalf("stored cursor=%d (start %d) turn=%+v, want %s", rec.HolderSeq, start, rec.CodexWorkerTurn, want)
	}
}

// Only a start that nothing can have preceded names the open turn during a
// replay, and a proven id outlives replayed ends and later starts.
func TestCodexWorkerIdentityReplay(t *testing.T) {
	t.Parallel()
	type replay struct {
		turn   *codexWorkerTurn // stored before the rejoin
		marker uint64
		start  uint64
		events []Event
		want   string
	}
	started := func(id string, seq uint64) Event { return Event{TurnStart: true, codexTurnID: id, Seq: seq} }
	trusted := &codexWorkerTurn{ID: "t1", HolderID: "h1", StartSeq: 7}
	done := Event{ReplayDone: true}
	for name, tc := range map[string]replay{
		"prompt awaiting its start":       {marker: 7, start: 7, events: []Event{started("t1", 8), done}, want: "t1"},
		"first of two starts":             {marker: 7, start: 7, events: []Event{started("t1", 8), {TurnEnd: true, Seq: 9}, started("t2", 10), done}, want: "t1"},
		"first turn of a holder":          {events: []Event{started("t1", 3), done}, want: "t1"},
		"loss before the turn":            {marker: 7, start: 7, events: []Event{{ReplayGap: true, lossBeforeTurn: true}, started("t1", 8), {ReplayDone: true, ReplayLost: true, lossBeforeTurn: true}}, want: "t1"},
		"gap after the start":             {marker: 7, start: 7, events: []Event{started("t1", 8), {ReplayGap: true}, done}, want: "t1"},
		"gap before the start":            {marker: 7, start: 7, events: []Event{{ReplayGap: true}, started("t2", 12), done}},
		"wrapped past the boundary":       {marker: 7, start: 7, events: []Event{started("t2", 12), {ReplayDone: true, ReplayLost: true}}},
		"wrapped in a holder's first":     {events: []Event{started("t2", 12), {ReplayDone: true, ReplayLost: true}}},
		"absent id, later start":          {start: 7, events: []Event{started("t2", 12), done}},
		"end without its start":           {events: []Event{{TurnEnd: true, Seq: 5}, started("t2", 12), done}},
		"start from before the turn":      {marker: 7, start: 7, events: []Event{started("t0", 6), done}},
		"trusted id, later replay start":  {turn: trusted, start: 7, events: []Event{{TurnEnd: true, Seq: 9}, started("t2", 12), done}, want: "t1"},
		"trusted id, start after a gap":   {turn: trusted, start: 7, events: []Event{{ReplayGap: true}, started("t2", 12), done}, want: "t1"},
		"trusted id of an earlier holder": {turn: &codexWorkerTurn{ID: "t1", HolderID: "h0", StartSeq: 7}, start: 7, events: []Event{started("t2", 12), done}},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCodexIdentityConv(t)
			c.replaying = true
			c.rec.TurnStartSeq, c.rec.CodexPromptSeq, c.rec.CodexWorkerTurn = tc.start, tc.marker, tc.turn
			for _, ev := range tc.events {
				// handle's order around noteCodexTurn, without a process.
				before := ev.Seq != 0 && ev.Seq <= c.rec.TurnStartSeq
				c.noteCodexTurn(ev, before)
				switch {
				case ev.ReplayGap:
					c.replayStartKept, c.replayStartLost = false, false
				case (ev.TurnStart || ev.TurnEnd) && !c.replayStartKept && !c.replayStartLost:
					c.replayStartKept = ev.TurnStart || before
					c.replayStartLost = !c.replayStartKept
				}
				if (ev.TurnStart || ev.TurnEnd) && !before {
					c.rec.CodexPromptSeq = 0
				}
				if ev.TurnStart && !before {
					c.adoptCodexTurn(ev)
				}
			}
			if got := c.rec.codexWorkerTurnID(); got != tc.want {
				t.Fatalf("identity after replay = %q, want %q", got, tc.want)
			}
		})
	}
}

func newCodexIdentityConv(t *testing.T) *conv {
	t.Helper()
	c := &conv{deferRecordPersist: true, r: &Runner{}}
	c.rec = codexIdentityRecord()
	c.rec.CodexWorkerTurn = nil
	return c
}

// A live start names the open turn unless it is a compaction or advisory turn,
// or records of the open turn may be missing.
func TestCodexWorkerIdentityLiveStart(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		set  func(*conv)
		want string
	}{
		"ordinary":           {func(*conv) {}, "t2"},
		"compaction command": {func(c *conv) { c.compactCommand = true }, "t1"},
		"compacting":         {func(c *conv) { c.compacting = true }, "t1"},
		"advisory":           {func(c *conv) { c.compactInternalTurn = true }, "t1"},
		"recovery hold":      {func(c *conv) { c.wrapHold = true }, "t1"},
		"after a gap":        {func(c *conv) { c.noteCodexTurn(Event{ReplayGap: true}, false) }, "t1"},
		"gap in an earlier turn": {func(c *conv) {
			c.noteCodexTurn(Event{ReplayGap: true}, false)
			c.rec.setTurnStartSeq(9)
		}, "t2"},
		"closed turn": {func(c *conv) { c.rec.TurnOpen = false }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCodexIdentityConv(t)
			c.stampCodexTurn("t1")
			if !c.recordDirty {
				t.Fatal("a stamp left the record clean")
			}
			tc.set(c)
			ev := Event{TurnStart: true, codexTurnID: "t2", Seq: 12}
			c.noteCodexTurn(ev, false)
			c.adoptCodexTurn(ev)
			if got := c.rec.codexWorkerTurnID(); got != tc.want {
				t.Fatalf("identity = %q, want %q", got, tc.want)
			}
		})
	}
}

// A genuine steer opens a worker turn on an advisory turn that already runs.
// Its boundary follows that turn's start, so the running turn names it.
func TestCodexWorkerIdentityPromotion(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		events []Event
		open   bool
		want   string
	}{
		"running advisory turn": {events: []Event{{TurnStart: true, codexTurnID: "t2"}}, want: "t2"},
		"start not applied yet": {},
		"advisory turn ended":   {events: []Event{{TurnStart: true, codexTurnID: "t2"}, {TurnEnd: true}}},
		"start before a gap":    {events: []Event{{TurnStart: true, codexTurnID: "t2"}, {ReplayGap: true}}},
		"task already open":     {events: []Event{{TurnStart: true, codexTurnID: "t2"}}, open: true, want: "t2"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCodexIdentityConv(t)
			c.seq = 20
			if tc.open {
				c.stampCodexTurn("t1")
			} else {
				c.rec.TurnOpen, c.rec.TurnStartedAt = false, 0
			}
			c.compactInternalTurn = true
			for _, ev := range tc.events {
				c.noteCodexTurn(ev, false)
				if ev.TurnStart {
					c.adoptCodexTurn(ev)
				}
			}
			c.noteGenuineSteer()
			if !c.rec.TurnOpen || c.rec.codexWorkerTurnID() != tc.want {
				t.Fatalf("promoted open=%v identity=%q, want %q", c.rec.TurnOpen, c.rec.codexWorkerTurnID(), tc.want)
			}
		})
	}
	t.Run("another holder", func(t *testing.T) {
		c := newCodexIdentityConv(t)
		c.noteCodexTurn(Event{TurnStart: true, codexTurnID: "t2"}, false)
		c.rec.resetHolder("h2", 2)
		c.rec.TurnOpen, c.rec.TurnStartedAt = false, 0
		c.compactInternalTurn = true
		c.noteGenuineSteer()
		if turn := c.rec.CodexWorkerTurn; turn != nil {
			t.Fatalf("promotion under a new holder bound %+v", turn)
		}
	})
}

// The mapper's own id reaches the record, survives a daemon restart as the
// attach snapshot, and a turn started while no daemon ran does not replace it.
func TestCodexWorkerIdentityRejoin(t *testing.T) {
	t.Parallel()
	h, _ := workerRecoveryHarness(t, BackendCodex, true)
	id, holder, boundary := openSecondWorkerTurn(t, h, BackendCodex)
	stopReplayDaemon(h)
	if turn := h.record(id).CodexWorkerTurn; turn == nil || *turn != (codexWorkerTurn{ID: "t2", HolderID: holder, StartSeq: boundary}) {
		t.Fatalf("stored turn = %+v, want t2 under %s at %d", turn, holder, boundary)
	}
	rejoinReplayDaemon(t, h)
	waitRejoinedReplayFinished(t, h, id, "open turn replay finished")
	c := h.runner.conv(id)
	c.doT(t, func(failf func(string, ...any)) {
		p, ok := c.proc.(interface{ replayFirst() uint64 })
		if !ok || p == nil {
			failf("no held process after the rejoin")
			return
		}
		c.r.holders.mu.Lock()
		child := c.r.holders.procs[holder]
		c.r.holders.mu.Unlock()
		if child == nil || child.codexWorkerTurnID != "t2" {
			failf("attach snapshot = %+v, want t2", child)
			return
		}
		if c.codexTurn.ID != "t2" || c.rec.codexWorkerTurnID() != "t2" {
			failf("rejoined running=%+v record=%+v", c.codexTurn, c.rec.CodexWorkerTurn)
		}
	})
}

// A rejected slot resume restores the interrupted turn's boundary. The id goes
// with it exactly, and proves nothing once the holder changed.
func TestCodexWorkerIdentitySlotRollback(t *testing.T) {
	t.Parallel()
	h, _ := workerRecoveryHarness(t, BackendCodex, true)
	id, holder, boundary := openSecondWorkerTurn(t, h, BackendCodex)
	c := h.runner.conv(id)
	var before, after Record
	c.doT(t, func(failf func(string, ...any)) {
		before = c.record()
		if before.codexWorkerTurnID() != "t2" {
			failf("identity before the rollback = %+v", before.CodexWorkerTurn)
			return
		}
		_ = c.recoverSlot2aTurn(errors.New("resume rejected"))
		after = c.record()
	})
	if after.TurnStartSeq != boundary || after.CodexWorkerTurn == nil || *after.CodexWorkerTurn != *before.CodexWorkerTurn {
		t.Fatalf("rollback restored boundary=%d turn=%+v, want %d %+v", after.TurnStartSeq, after.CodexWorkerTurn, boundary, before.CodexWorkerTurn)
	}
	if after.HolderID == holder {
		t.Fatalf("fixture: the rotation kept holder %s", holder)
	}
	if got := after.codexWorkerTurnID(); got != "" {
		t.Fatalf("a rotated holder trusts turn %q of %s", got, holder)
	}
}
