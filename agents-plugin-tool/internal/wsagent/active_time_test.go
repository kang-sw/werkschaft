package wsagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscron"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestChildActiveTimePersistsAndExcludesIdle(t *testing.T) {
	t.Parallel()
	rec := Record{Parent: &ParentRef{Kind: ParentLead}, TurnOpen: true, TurnStartedAt: 1000}
	finishActiveTurn(&rec, 1500)
	rec.TurnOpen = false
	// A duplicate settlement cannot add time.
	finishActiveTurn(&rec, 5000)
	if rec.ActiveMs != 500 || rec.TurnStartedAt != 0 {
		t.Fatalf("first turn: %+v", rec)
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	var restored Record
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	restored.TurnOpen, restored.TurnStartedAt = true, 10000
	finishActiveTurn(&restored, 10750)
	if restored.ActiveMs != 1250 {
		t.Fatalf("total = %d, want 1250", restored.ActiveMs)
	}
	finishActiveTurn(&restored, 20000)
	if restored.ActiveMs != 1250 {
		t.Fatalf("double settlement: %d", restored.ActiveMs)
	}
}

func TestSpawnAgentEventActiveTime(t *testing.T) {
	t.Parallel()
	st := State{ID: "child", Status: StatusRunning, ActiveMs: 500, TurnStartedAt: 10000}
	ev := SpawnAgentEvent(st, "")
	if ev.ActiveMs != 500 || ev.TurnStartedAt != 10000 {
		t.Fatalf("running: %+v", ev)
	}
	st.Status, st.Held = StatusIdle, 1
	ev = SpawnAgentEvent(st, "")
	if ev.Status != wslive.StatusRunning || ev.ActiveMs != 500 || ev.TurnStartedAt != 0 {
		t.Fatalf("held idle: %+v", ev)
	}
	st.Status, st.Held = StatusClosed, 0
	ev = SpawnAgentEvent(st, "")
	if ev.Status != wslive.StatusDone || ev.ActiveMs != 500 || ev.TurnStartedAt != 0 {
		t.Fatalf("closed: %+v", ev)
	}
}

// activityUnionClock is a fake epoch-ms clock: tests advance it explicitly
// instead of sleeping (unified test-wait criteria).
type activityUnionClock struct{ ms atomic.Int64 }

func (c *activityUnionClock) now() time.Time { return time.UnixMilli(c.ms.Load()).UTC() }
func (c *activityUnionClock) set(ms int64)   { c.ms.Store(ms) }

type activityUnionFixture struct {
	clock   *activityUnionClock
	jobs    *fakeExecJobs
	r       *Runner
	leadRef ParentRef
}

func newActivityUnionFixture(t *testing.T, bind bool) *activityUnionFixture {
	t.Helper()
	clock := &activityUnionClock{}
	jobs := newFakeExecJobs()
	r := &Runner{
		opts:   Options{Dir: t.TempDir(), Log: io.Discard, Now: clock.now},
		convs:  map[string]*conv{},
		notify: func(string, string) {},
	}
	f := &activityUnionFixture{clock: clock, jobs: jobs, r: r, leadRef: ParentRef{Kind: ParentLead, ReplyID: "lead-1"}}
	if bind {
		r.BindExecJobs(jobs)
	}
	return f
}

func (f *activityUnionFixture) conv(t *testing.T, id string, parent *ParentRef) *conv {
	t.Helper()
	c := &conv{
		r:       f.r,
		dir:     t.TempDir(),
		rec:     Record{ReplyID: id, WSKey: id + "-key", Root: f.r.opts.Dir, Parent: parent},
		mailC:   make(chan struct{}, 1),
		settleC: make(chan struct{}),
	}
	f.r.convs[id] = c
	f.r.mu.Lock()
	f.r.indexChildLocked(c.rec)
	f.r.trackResidentChildLocked(c)
	f.r.mu.Unlock()
	return c
}

func assertActivityRecord(t *testing.T, c *conv, wantActiveMs, wantActivityStartedAt int64, wantTurnOpen bool, wantTurnStartedAt int64) {
	t.Helper()
	rec := c.record()
	if rec.ActiveMs != wantActiveMs || rec.ActivityStartedAt != wantActivityStartedAt || rec.TurnOpen != wantTurnOpen || rec.TurnStartedAt != wantTurnStartedAt {
		t.Fatalf("record ActiveMs=%d ActivityStartedAt=%d TurnOpen=%v TurnStartedAt=%d, want ActiveMs=%d ActivityStartedAt=%d TurnOpen=%v TurnStartedAt=%d",
			rec.ActiveMs, rec.ActivityStartedAt, rec.TurnOpen, rec.TurnStartedAt, wantActiveMs, wantActivityStartedAt, wantTurnOpen, wantTurnStartedAt)
	}
}

// settleOrdinaryTurn runs the production nonterminal child settlement
// (commitTurn -> checkpointChildTurn) at the fake clock's current reading.
func (f *activityUnionFixture) settleOrdinaryTurn(t *testing.T, c *conv) {
	t.Helper()
	if err := c.commitTurn(TurnResult{ID: c.rec.ReplyID, Status: TurnDone, mark: 1}, nil); err != nil {
		t.Fatal(err)
	}
}

// (a) turn-only accounting plus legacy turn-start promotion, and (h) the
// turn identity staying cleared once the turn ends.
func TestActivityUnionTurnOnlyAndLegacyPromotion(t *testing.T) {
	t.Parallel()
	f := newActivityUnionFixture(t, true)
	c := f.conv(t, "worker", &f.leadRef)
	f.clock.set(1000)
	c.turn = true
	c.rec.TurnOpen = true
	c.rec.TurnStartedAt = 1000
	c.refreshHolding()
	// The segment opens aligned to the own-turn start.
	assertActivityRecord(t, c, 0, 1000, true, 1000)

	f.clock.set(2500)
	f.settleOrdinaryTurn(t, c)
	c.turn = false
	assertActivityRecord(t, c, 1500, 0, false, 0)

	// No wait source: later refreshes neither reopen nor double-settle.
	f.clock.set(9000)
	c.refreshHolding()
	assertActivityRecord(t, c, 1500, 0, false, 0)

	// A legacy record with a turn start but no segment promotes the turn
	// start into the segment when the turn identity clears.
	legacy := Record{Parent: &f.leadRef, TurnOpen: true, TurnStartedAt: 2000}
	clearActiveTurn(&legacy)
	if legacy.ActivityStartedAt != 2000 || legacy.TurnStartedAt != 0 || legacy.ActiveMs != 0 {
		t.Fatalf("legacy promotion: %+v", legacy)
	}
	settleActivitySegment(&legacy, 2700)
	if legacy.ActiveMs != 700 || legacy.ActivityStartedAt != 0 {
		t.Fatalf("legacy settle: %+v", legacy)
	}
	// A segment observed ending before it started clamps to zero, once.
	stale := Record{Parent: &f.leadRef, ActivityStartedAt: 5000, ActiveMs: 100}
	settleActivitySegment(&stale, 4000)
	if stale.ActiveMs != 100 || stale.ActivityStartedAt != 0 {
		t.Fatalf("stale segment clamp: %+v", stale)
	}
}

// Rows without a parent (leads) never open a union segment, whatever they
// are waiting on.
func TestActivityUnionParentlessExcluded(t *testing.T) {
	t.Parallel()
	f := newActivityUnionFixture(t, true)
	lead := f.conv(t, "leadrow", nil)
	lead.rec.Lead = true
	lead.bgTasks = 1
	f.jobs.set("leadrow", 1)
	f.r.ExecJobsChanged()
	f.clock.set(1000)
	lead.refreshHolding()
	assertActivityRecord(t, lead, 0, 0, false, 0)
	f.clock.set(6000)
	lead.refreshHolding()
	assertActivityRecord(t, lead, 0, 0, false, 0)
}

// (b) nested child, (c) owned hosted exec and (d) background tasks each
// keep one segment alive after the own turn ends, with (h) TurnStartedAt
// staying zero throughout the idle wait.
func TestActivityUnionWaitsContinueAfterTurnEnds(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		start func(f *activityUnionFixture, c, kid *conv)
		stop  func(f *activityUnionFixture, c, kid *conv)
	}{
		{
			name: "nested child",
			start: func(_ *activityUnionFixture, _, kid *conv) {
				kid.rec.TurnOpen = true
				kid.rec.TurnStartedAt = 2000
			},
			stop: func(_ *activityUnionFixture, _, kid *conv) {
				kid.rec.TurnOpen = false
				kid.rec.TurnStartedAt = 0
			},
		},
		{
			name: "owned hosted exec",
			start: func(f *activityUnionFixture, c *conv, _ *conv) {
				f.jobs.set(c.rec.ReplyID, 1)
				f.r.ExecJobsChanged()
			},
			stop: func(f *activityUnionFixture, c *conv, _ *conv) {
				f.jobs.set(c.rec.ReplyID, 0)
				f.r.ExecJobsChanged()
			},
		},
		{
			name:  "background tasks",
			start: func(_ *activityUnionFixture, c *conv, _ *conv) { c.bgTasks = 2 },
			stop:  func(_ *activityUnionFixture, c *conv, _ *conv) { c.bgTasks = 0 },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newActivityUnionFixture(t, true)
			c := f.conv(t, "worker", &f.leadRef)
			kidRef := ParentRef{Kind: ParentConversation, ReplyID: "worker"}
			kid := f.conv(t, "kid", &kidRef)

			f.clock.set(1000)
			c.turn = true
			c.rec.TurnOpen = true
			c.rec.TurnStartedAt = 1000
			c.refreshHolding()
			assertActivityRecord(t, c, 0, 1000, true, 1000)

			// The wait starts during the own turn; the segment is unchanged.
			f.clock.set(2000)
			tc.start(f, c, kid)
			c.refreshHolding()
			assertActivityRecord(t, c, 0, 1000, true, 1000)

			// Ordinary settlement clears only the turn identity: the wait
			// keeps the segment, and nothing has settled yet.
			f.settleOrdinaryTurn(t, c)
			c.turn = false
			assertActivityRecord(t, c, 0, 1000, false, 0)
			if c.waitsInactive() {
				t.Fatal("wait source must read active after the own turn ends")
			}

			f.clock.set(5000)
			c.refreshHolding()
			assertActivityRecord(t, c, 0, 1000, false, 0)

			f.clock.set(6000)
			tc.stop(f, c, kid)
			c.refreshHolding()
			assertActivityRecord(t, c, 5000, 0, false, 0)

			// The settle is once-only.
			f.clock.set(9000)
			c.refreshHolding()
			assertActivityRecord(t, c, 5000, 0, false, 0)
		})
	}
}

// (e)+(f) overlapping sources share one segment: waits starting during the
// own turn, then ending one by one, settle only when the last one ends and
// never double-count the overlap.
func TestActivityUnionOverlapSettlesOnlyWhenLastWaitEnds(t *testing.T) {
	t.Parallel()
	f := newActivityUnionFixture(t, true)
	c := f.conv(t, "worker", &f.leadRef)
	kidRef := ParentRef{Kind: ParentConversation, ReplyID: "worker"}
	kid := f.conv(t, "kid", &kidRef)

	f.clock.set(1000)
	c.turn = true
	c.rec.TurnOpen = true
	c.rec.TurnStartedAt = 1000
	c.refreshHolding()
	assertActivityRecord(t, c, 0, 1000, true, 1000)

	// Exec and background work start during the own turn.
	f.clock.set(2000)
	f.jobs.set("worker", 1)
	f.r.ExecJobsChanged()
	c.bgTasks = 1
	c.refreshHolding()
	assertActivityRecord(t, c, 0, 1000, true, 1000)

	f.clock.set(3000)
	f.settleOrdinaryTurn(t, c)
	c.turn = false
	assertActivityRecord(t, c, 0, 1000, false, 0)

	// Exec ends first; background work keeps the segment.
	f.clock.set(4000)
	f.jobs.set("worker", 0)
	f.r.ExecJobsChanged()
	c.refreshHolding()
	assertActivityRecord(t, c, 0, 1000, false, 0)

	// A nested child joins before the background wait ends.
	f.clock.set(4500)
	kid.rec.TurnOpen = true
	kid.rec.TurnStartedAt = 4500
	c.refreshHolding()
	assertActivityRecord(t, c, 0, 1000, false, 0)

	// Background ends next; the child still keeps the segment.
	f.clock.set(6000)
	c.bgTasks = 0
	c.refreshHolding()
	assertActivityRecord(t, c, 0, 1000, false, 0)
	if c.waitsInactive() {
		t.Fatal("nested child must read active")
	}

	// The last wait ends: the whole union settles exactly once.
	f.clock.set(8000)
	kid.rec.TurnOpen = false
	kid.rec.TurnStartedAt = 0
	c.refreshHolding()
	assertActivityRecord(t, c, 7000, 0, false, 0)
	if !c.waitsInactive() {
		t.Fatal("no wait source may remain")
	}

	f.clock.set(9000)
	c.refreshHolding()
	assertActivityRecord(t, c, 7000, 0, false, 0)
}

// (g) restart continuity: the persisted open segment survives into a new
// runner whose BindExecJobs re-observes the surviving exec job, without
// reopening at the restart reading.
func TestActivityUnionRestartContinuityWithSurvivingExec(t *testing.T) {
	t.Parallel()
	f := newActivityUnionFixture(t, true)
	c := f.conv(t, "worker", &f.leadRef)
	f.clock.set(1000)
	c.turn = true
	c.rec.TurnOpen = true
	c.rec.TurnStartedAt = 1000
	c.refreshHolding()

	f.clock.set(2000)
	f.jobs.set("worker", 1)
	f.r.ExecJobsChanged()
	c.refreshHolding()

	f.clock.set(3000)
	f.settleOrdinaryTurn(t, c)
	c.turn = false
	assertActivityRecord(t, c, 0, 1000, false, 0)

	// The open segment is in the persisted record on disk.
	path := recordPath(c.dir)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"activity_started_at": 1000`) {
		t.Fatalf("persisted record lacks the open segment:\n%s", raw)
	}
	rec2, err := decodeRecord(path, "worker", raw)
	if err != nil {
		t.Fatal(err)
	}
	if rec2.ActivityStartedAt != 1000 || rec2.ActiveMs != 0 || rec2.TurnOpen || rec2.TurnStartedAt != 0 {
		t.Fatalf("reloaded record: %+v", rec2)
	}

	// A fresh runner installs the persisted segment before its exec
	// inventory is bound: the open segment must survive the refresh
	// (unknown inventory settles nothing) and must not cold-park,
	// then BindExecJobs revives the surviving job as usual.
	f2 := newActivityUnionFixture(t, false)
	f2.r.ExpectExecJobs()
	c2 := f2.conv(t, "worker", &f2.leadRef)
	c2.rec = rec2
	f2.clock.set(4000)
	c2.refreshHolding()
	assertActivityRecord(t, c2, 0, 1000, false, 0)
	if f2.r.recordParkable(c2.rec) {
		t.Fatal("open persisted segment must not cold-park before its waits are reconciled")
	}
	f2.jobs.set("worker", 1)
	f2.r.BindExecJobs(f2.jobs)
	c2.refreshHolding()
	assertActivityRecord(t, c2, 0, 1000, false, 0)

	f2.clock.set(7000)
	f2.jobs.set("worker", 0)
	f2.r.ExecJobsChanged()
	c2.refreshHolding()
	assertActivityRecord(t, c2, 6000, 0, false, 0)
}

// A known-ready parent must not settle its segment while a resident
// child's persisted segment is still unresolved: the child finished
// its own turn before the restart and waits only on harness
// background tasks, which replay restores after the parent's own
// startup completed (bgTasks still 0, TurnOpen false). The child's
// stored segment alone keeps the parent's segment (real only, never
// broad holding), and the exact continuous total settles only after
// the child's background wait drains.
func TestActivityUnionParentWaitsForReplayingChildBackgroundSegment(t *testing.T) {
	t.Parallel()
	f := newActivityUnionFixture(t, true)
	parent := f.conv(t, "parent", &f.leadRef)
	parent.rec.ActivityStartedAt = 1000
	childRef := ParentRef{Kind: ParentConversation, ReplyID: "parent"}
	child := f.conv(t, "kid", &childRef)
	child.rec.ActivityStartedAt = 1000
	child.replaying = true // background state not yet restored: bgTasks == 0

	f.clock.set(4000)
	parent.refreshHolding()
	assertActivityRecord(t, parent, 0, 1000, false, 0)
	if parent.holding || parent.holdingShell {
		t.Fatal("child segment alone must not broaden parent holding")
	}
	if parent.hasActiveResidentChild(childRef) {
		t.Fatal("child segment alone must not make the child broad-active for the router")
	}

	// Replay restores the background wait; both segments are unchanged.
	f.clock.set(5000)
	child.replaying = false
	child.bgTasks = 1
	child.refreshHolding()
	assertActivityRecord(t, child, 0, 1000, false, 0)
	parent.refreshHolding()
	assertActivityRecord(t, parent, 0, 1000, false, 0)

	// The drain settles the child's segment and reports the union
	// change, so watched() wakes the parent to rescan and settle its
	// own segment at the same reading: one continuous 1000->9000 span.
	f.clock.set(9000)
	child.bgTasks = 0
	if !child.refreshHolding() {
		t.Fatal("child segment settlement must report a change so the parent wakes")
	}
	assertActivityRecord(t, child, 8000, 0, false, 0)
	parent.refreshHolding()
	assertActivityRecord(t, parent, 8000, 0, false, 0)
}

// A successful non-durable turn delivery must publish TurnOpen
// before reconciling a still-open exec-wait segment: the send
// samples startedAt (base+6000) and completes after the exec ended
// and the clock advanced (base+7000), so reconciling in between
// would settle the segment at the post-send reading and reopen it
// at startedAt, double-counting the send interval. The segment
// must keep its original start until the new turn settles.
func TestActivityUnionKickInputSendKeepsOpenWaitSegment(t *testing.T) {
	h, _ := childHarness(t)
	clock := &activityUnionClock{}
	base := time.Now().UnixMilli()
	clock.set(base)
	h.config.Now = clock.now
	h.runner.Close()
	h.start()

	jobs := newFakeExecJobs()
	h.runner.BindExecJobs(jobs)

	clock.set(base + 1000)
	w := h.spawnWorker("medium")
	h.backend.waitProcStart(t, 0)
	proc := h.backend.proc(0)
	proc.nextSent(t)
	c := h.runner.conv(w.ID)
	if c == nil {
		t.Fatal("worker conversation missing")
	}
	wstestutil.Wait(t, "initial turn open", func() (bool, string) {
		rec := c.record()
		return rec.TurnOpen && rec.TurnStartedAt == base+1000, fmt.Sprintf("turnOpen=%v startedAt=%d", rec.TurnOpen, rec.TurnStartedAt)
	})

	// An owned exec job keeps the segment after the own turn ends.
	jobs.set(w.ID, 1)
	h.runner.ExecJobsChanged()
	proc.reply("first done")
	wstestutil.Wait(t, "first turn settled into exec wait", func() (bool, string) {
		rec := c.record()
		return !rec.TurnOpen && rec.ActivityStartedAt == base+1000 && rec.ActiveMs == 0, fmt.Sprintf("open=%v startedAt=%d activeMs=%d", rec.TurnOpen, rec.ActivityStartedAt, rec.ActiveMs)
	})

	// The follow-up send starts at base+6000 and is held inside the
	// process Send; the exec ends and the clock advances to
	// base+7000 before the send completes.
	gate := h.backend.gateSends(t)
	clock.set(base + 6000)
	if _, err := h.runner.Send(w.ID, "follow up"); err != nil {
		t.Fatal(err)
	}
	gate.awaitEntered(t)
	jobs.set(w.ID, 0)
	h.runner.ExecJobsChanged()
	clock.set(base + 7000)
	gate.release()

	if !c.do(func() {}) {
		t.Fatal("worker loop ended before the send checkpoint")
	}
	assertActivityRecord(t, c, 0, base+1000, true, base+6000)

	clock.set(base + 8000)
	proc.reply("follow up done")
	wstestutil.Wait(t, "follow-up turn settled", func() (bool, string) {
		rec := c.record()
		return !rec.TurnOpen && rec.ActivityStartedAt == 0, fmt.Sprintf("open=%v startedAt=%d activeMs=%d", rec.TurnOpen, rec.ActivityStartedAt, rec.ActiveMs)
	})
	assertActivityRecord(t, c, 7000, 0, false, 0)
}

// The other non-union holding sources (grace timer, queued mail,
// compaction resume) may set holding flags but never open or accrue
// a segment. The sleeping cron schedule has its own test below.
func TestActivityUnionIgnoredHoldingSources(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		setup       func(t *testing.T, c *conv)
		wantHolding bool
	}{
		{name: "clean idle"},
		{
			name: "background grace timer",
			// Literal fixture conv: refreshHolding only reads
			// bgGraceTimer != nil here, so an inert marker suffices
			// (no stop, no channel read).
			setup:       func(_ *testing.T, c *conv) { c.bgGraceTimer = &time.Timer{} },
			wantHolding: true,
		},
		{
			name:        "queued mail",
			setup:       func(_ *testing.T, c *conv) { c.rec.Mail = []string{"m1"} },
			wantHolding: true,
		},
		{
			name: "compaction resume",
			setup: func(_ *testing.T, c *conv) {
				c.compactNote = "summary"
				c.compactResume = true
			},
			wantHolding: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newActivityUnionFixture(t, true)
			c := f.conv(t, "worker", &f.leadRef)
			if tc.setup != nil {
				tc.setup(t, c)
			}
			f.clock.set(1000)
			c.refreshHolding()
			if c.holding != tc.wantHolding {
				t.Fatalf("holding=%v, want %v", c.holding, tc.wantHolding)
			}
			assertActivityRecord(t, c, 0, 0, false, 0)
			f.clock.set(6000)
			c.refreshHolding()
			assertActivityRecord(t, c, 0, 0, false, 0)
		})
	}
}

// (i) cron: a sleeping schedule on the lead delivers nothing until it
// fires, opens no segment on its hosted child, and cannot be created on
// the child at all.
func TestActivityUnionSleepingCronScheduleIgnored(t *testing.T) {
	t.Parallel()
	f := newActivityUnionFixture(t, true)
	lead := f.conv(t, "lead-1", nil)
	lead.rec.Lead = true
	lead.inbox = filepath.Join(lead.dir, "inbox")
	child := f.conv(t, "worker", &f.leadRef)

	store, err := wscron.OpenStore(filepath.Join(t.TempDir(), wscron.StoreName))
	if err != nil {
		t.Fatal(err)
	}
	sched, err := wscron.New(wscron.Options{Store: store, Sessions: runnerCronSessions{r: f.r}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sched.Close() })
	f.r.BindCron(sched)
	t.Cleanup(func() { f.r.BindCron(nil) })

	if _, _, err := sched.Add("lead-1", "tick", "@daily", "cron tick", ""); err != nil {
		t.Fatalf("add on lead: %v", err)
	}
	if _, _, err := sched.Add("worker", "tick", "@daily", "cron tick", ""); !errors.Is(err, wscron.ErrNotLead) {
		t.Fatalf("add on worker = %v, want ErrNotLead", err)
	}
	if got := len(sched.List("lead-1")); got != 1 {
		t.Fatalf("lead schedules = %d, want 1 sleeping schedule", got)
	}
	if got := f.r.CronHeld("lead-1"); len(got) != 0 {
		t.Fatalf("sleeping schedule already delivered: held %v", got)
	}

	f.clock.set(1000)
	child.refreshHolding()
	assertActivityRecord(t, child, 0, 0, false, 0)
	f.clock.set(6000)
	child.refreshHolding()
	assertActivityRecord(t, child, 0, 0, false, 0)
}

// The pre-bind exec sentinel (ownsLiveExec == 1 for every conversation
// until BindExecJobs) is broad holding only: it opens no segment for the
// child itself or for an ancestor scanning it.
func TestActivityUnionPreBindSentinelIgnored(t *testing.T) {
	t.Parallel()
	f := newActivityUnionFixture(t, false)
	f.r.ExpectExecJobs()
	top := f.conv(t, "top", &f.leadRef)
	kidRef := ParentRef{Kind: ParentConversation, ReplyID: "top"}
	kid := f.conv(t, "kid", &kidRef)
	if !kid.ownsLiveExec() || kid.realOwnedExec() {
		t.Fatal("fixture must sit on the pre-bind sentinel")
	}

	f.clock.set(1000)
	kid.refreshHolding()
	if !kid.holding || !kid.holdingShell || kid.holdingGenuine {
		t.Fatalf("sentinel holding=%v shell=%v genuine=%v, want broad-only shell holding", kid.holding, kid.holdingShell, kid.holdingGenuine)
	}
	assertActivityRecord(t, kid, 0, 0, false, 0)

	f.clock.set(2000)
	top.refreshHolding()
	if !top.holding {
		t.Fatal("broad sentinel holding must still reach the ancestor")
	}
	assertActivityRecord(t, top, 0, 0, false, 0)

	f.clock.set(9000)
	kid.refreshHolding()
	top.refreshHolding()
	assertActivityRecord(t, kid, 0, 0, false, 0)
	assertActivityRecord(t, top, 0, 0, false, 0)

	// Binding the real (empty) inventory must not retro-open a segment.
	f.r.BindExecJobs(f.jobs)
	kid.refreshHolding()
	top.refreshHolding()
	assertActivityRecord(t, kid, 0, 0, false, 0)
	assertActivityRecord(t, top, 0, 0, false, 0)
}

// (k) nonterminal retirements preserve an open segment while a wait source
// remains: the ordinary turn settlement and the idle-compaction advisory
// retirement.
func TestActivityUnionNonterminalRetirementPreservesSegment(t *testing.T) {
	t.Parallel()
	t.Run("ordinary turn settlement", func(t *testing.T) {
		t.Parallel()
		f := newActivityUnionFixture(t, true)
		c := f.conv(t, "worker", &f.leadRef)
		f.clock.set(1000)
		c.turn = true
		c.rec.TurnOpen = true
		c.rec.TurnStartedAt = 1000
		c.refreshHolding()
		f.clock.set(2000)
		f.jobs.set("worker", 1)
		f.r.ExecJobsChanged()
		c.refreshHolding()
		f.clock.set(3000)
		f.settleOrdinaryTurn(t, c)
		c.turn = false
		assertActivityRecord(t, c, 0, 1000, false, 0)
		f.clock.set(6500)
		f.jobs.set("worker", 0)
		f.r.ExecJobsChanged()
		c.refreshHolding()
		assertActivityRecord(t, c, 5500, 0, false, 0)
	})

	t.Run("idle compaction advisory retirement", func(t *testing.T) {
		t.Parallel()
		clock := &activityUnionClock{}
		jobs := newFakeExecJobs()
		r := &Runner{
			opts: Options{
				Dir:      t.TempDir(),
				Log:      io.Discard,
				Now:      clock.now,
				Backends: map[string]BackendRegistration{"durable-test": {ProcessKind: ProcessDurable}},
			},
			convs:  map[string]*conv{},
			notify: func(string, string) {},
		}
		r.BindExecJobs(jobs)
		if _, complete := r.openDurableAgentRecords(); !complete {
			t.Fatal("durable record store did not open completely")
		}
		t.Cleanup(func() { _ = r.durableRecords.Close() })
		f := &activityUnionFixture{clock: clock, jobs: jobs, r: r, leadRef: ParentRef{Kind: ParentLead, ReplyID: "lead-1"}}
		c := f.conv(t, "worker", &f.leadRef)
		c.rec.Backend = "durable-test"
		c.rec.DurableTurn = &durableTurnInput{ID: "advisory-1", Text: "suggestion"}
		c.rec.TurnOpen = true
		c.rec.TurnStartedAt = 1000
		c.bgTasks = 1
		c.idleNudge.nudgeTurn = true

		clock.set(1000)
		c.refreshHolding()
		assertActivityRecord(t, c, 0, 1000, true, 1000)

		clock.set(4000)
		c.onIdleCompactionTurnEnd(true, false, false, false)
		if c.rec.DurableTurn != nil {
			t.Fatal("advisory retirement did not commit")
		}
		assertActivityRecord(t, c, 0, 1000, false, 0)

		clock.set(7500)
		c.bgTasks = 0
		c.refreshHolding()
		assertActivityRecord(t, c, 6500, 0, false, 0)
	})
}

// Terminal close settles a surviving wait segment even though no own turn
// is open (finishClose with TurnOpen=false).
func TestActivityUnionTerminalFinishCloseSettlesWaitSegment(t *testing.T) {
	t.Parallel()
	f := newActivityUnionFixture(t, true)
	c := f.conv(t, "worker", &f.leadRef)
	dir := t.TempDir()
	c.dir = dir
	c.inbox = filepath.Join(dir, "inbox")
	c.live = newLiveWriter(dir, "worker-key", "", f.clock.now, io.Discard)
	c.closed = true
	c.rec.ActiveMs = 200
	c.rec.ActivityStartedAt = 1000
	c.rec.TurnOpen = false
	c.rec.TurnStartedAt = 0

	f.clock.set(6000)
	c.finishClose()
	assertActivityRecord(t, c, 5200, 0, false, 0)

	// A duplicate terminal settle adds nothing.
	rec := c.record()
	finishActiveTurn(&rec, 9000)
	if rec.ActiveMs != 5200 || rec.ActivityStartedAt != 0 {
		t.Fatalf("duplicate terminal settle: %+v", rec)
	}
}

// legacyActivityRecord is the pre-change Record shape: it knows the fields
// it mutates and retains every other top-level member as unknown raw JSON
// across its read-modify-write, exactly like the pre-change writer.
type legacyActivityRecord struct {
	SchemaVersion int        `json:"schema_version"`
	ReplyID       string     `json:"reply_id"`
	Root          string     `json:"root"`
	WSKey         string     `json:"ws_session_key"`
	Parent        *ParentRef `json:"parent,omitempty"`
	TurnOpen      bool       `json:"turn_open,omitempty"`
	TurnStartedAt int64      `json:"turn_started_at,omitempty"`
	ActiveMs      int64      `json:"active_ms,omitempty"`
}

func legacyActivityRewrite(t *testing.T, raw []byte, mutate func(*legacyActivityRecord)) []byte {
	t.Helper()
	var old legacyActivityRecord
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	var unknown map[string]json.RawMessage
	if err := json.Unmarshal(raw, &unknown); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"schema_version", "reply_id", "root", "ws_session_key", "parent", "turn_open", "turn_started_at", "active_ms"} {
		delete(unknown, key)
	}
	mutate(&old)
	knownRaw, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	var rewritten map[string]json.RawMessage
	if err := json.Unmarshal(knownRaw, &rewritten); err != nil {
		t.Fatal(err)
	}
	for key, value := range unknown {
		if _, known := rewritten[key]; !known {
			rewritten[key] = value
		}
	}
	out, err := json.Marshal(rewritten)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func writeRawActivityRecord(t *testing.T, replyID string, raw []byte) Record {
	t.Helper()
	dir := filepath.Join(t.TempDir(), replyID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(recordPath(dir), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	rec, err := readRecord(dir)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

// (j) new -> pre-change -> new Record downgrade. The supported path starts
// from a settled/drained union and preserves settled time plus the old
// writer's own-turn accumulation exactly; the unsupported overlapping path
// only guarantees the open segment's bytes survive the old writer.
func TestActivityUnionLegacyRecordDowngrade(t *testing.T) {
	t.Parallel()
	leadRef := ParentRef{Kind: ParentLead, ReplyID: "lead-1"}
	root := t.TempDir()

	t.Run("supported drained downgrade preserves exact totals", func(t *testing.T) {
		t.Parallel()
		rec := Record{SchemaVersion: 1, ReplyID: "child-1", Root: root, WSKey: "k", Parent: &leadRef, ActiveMs: 2000}
		raw, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "activity_started_at") {
			t.Fatalf("drained record must omit the segment field: %s", raw)
		}
		// The pre-change writer runs an own turn (10000 -> 10500) and
		// settles it the old way, unaware of any union segment.
		rewritten := legacyActivityRewrite(t, raw, func(old *legacyActivityRecord) {
			old.TurnOpen = false
			old.TurnStartedAt = 0
			old.ActiveMs = 2500
		})
		restored := writeRawActivityRecord(t, "child-1", rewritten)
		if restored.ActiveMs != 2500 || restored.ActivityStartedAt != 0 {
			t.Fatalf("reopened after drained downgrade: %+v", restored)
		}
		// Subsequent new-writer accumulation stays exact.
		restored.TurnOpen, restored.TurnStartedAt = true, 20000
		finishActiveTurn(&restored, 20750)
		if restored.ActiveMs != 3250 || restored.ActivityStartedAt != 0 || restored.TurnStartedAt != 0 {
			t.Fatalf("new accumulation after downgrade: %+v", restored)
		}
	})

	t.Run("unsupported overlapping downgrade retains segment bytes only", func(t *testing.T) {
		t.Parallel()
		rec := Record{SchemaVersion: 1, ReplyID: "child-1", Root: root, WSKey: "k", Parent: &leadRef, ActiveMs: 500, ActivityStartedAt: 1000}
		raw, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"activity_started_at":1000`) {
			t.Fatalf("open segment must persist: %s", raw)
		}
		// The pre-change writer overlaps the open segment with an own
		// turn (2000 -> 3000) the union-aware writer never saw.
		rewritten := legacyActivityRewrite(t, raw, func(old *legacyActivityRecord) {
			old.TurnOpen = false
			old.TurnStartedAt = 0
			old.ActiveMs = 1500
		})
		if !strings.Contains(string(rewritten), `"activity_started_at":1000`) {
			t.Fatalf("legacy writer dropped the unknown segment member: %s", rewritten)
		}
		restored := writeRawActivityRecord(t, "child-1", rewritten)
		if restored.ActivityStartedAt != 1000 {
			t.Fatalf("segment must reopen retained, got %+v", restored)
		}
		// Reopen without panic and let the new writer settle the retained
		// segment. The exact total across the old writer's overlap is
		// explicitly not asserted (no exact recovery guarantee).
		finishActiveTurn(&restored, 6000)
		if restored.ActivityStartedAt != 0 || restored.TurnStartedAt != 0 {
			t.Fatalf("retained segment must settle cleanly: %+v", restored)
		}
	})
}

// The open segment rides SpawnAgentEvent for live rows (including a held
// idle wait and a background-only wait) and is suppressed for closed or
// wake-blocked rows that would otherwise tick from a stale start.
func TestSpawnAgentEventActivityUnionProjection(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		st     State
		checks func(t *testing.T, ev wslive.Event)
	}{
		{
			name: "running turn",
			st:   State{ID: "child", Status: StatusRunning, ActiveMs: 500, ActivityStartedAt: 10000, TurnStartedAt: 10000},
			checks: func(t *testing.T, ev wslive.Event) {
				if ev.ActivityStartedAt != 10000 || ev.TurnStartedAt != 10000 || ev.ActiveMs != 500 {
					t.Fatalf("running turn: %+v", ev)
				}
			},
		},
		{
			name: "held idle wait without a turn",
			st:   State{ID: "child", Status: StatusIdle, Held: 1, Holding: true, ActiveMs: 500, ActivityStartedAt: 10000},
			checks: func(t *testing.T, ev wslive.Event) {
				if ev.Status != wslive.StatusRunning || !ev.Holding || ev.ActivityStartedAt != 10000 || ev.TurnStartedAt != 0 {
					t.Fatalf("held idle wait: %+v", ev)
				}
			},
		},
		{
			name: "background tasks without a turn",
			st:   State{ID: "child", Status: StatusIdle, Held: 1, Holding: true, BackgroundTasks: 2, ActiveMs: 500, ActivityStartedAt: 10000},
			checks: func(t *testing.T, ev wslive.Event) {
				if ev.BackgroundTasks != 2 || ev.ActivityStartedAt != 10000 || ev.TurnStartedAt != 0 {
					t.Fatalf("background wait: %+v", ev)
				}
			},
		},
		{
			name: "closed row suppresses stale segment",
			st:   State{ID: "child", Status: StatusClosed, ActiveMs: 500, ActivityStartedAt: 10000, TurnStartedAt: 10000},
			checks: func(t *testing.T, ev wslive.Event) {
				if ev.Status != wslive.StatusDone || ev.ActivityStartedAt != 0 || ev.TurnStartedAt != 0 {
					t.Fatalf("closed: %+v", ev)
				}
			},
		},
		{
			name: "wake-blocked idle row suppresses stale segment",
			st:   State{ID: "child", Status: StatusIdle, WakeBlocked: true, ActiveMs: 500, ActivityStartedAt: 10000},
			checks: func(t *testing.T, ev wslive.Event) {
				if ev.ActivityStartedAt != 0 {
					t.Fatalf("wake-blocked: %+v", ev)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.checks(t, SpawnAgentEvent(tc.st, ""))
		})
	}
}
