package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRunAlarmWatcherTinyBindingAndRequest(t *testing.T) {
	env := newHopTestEnv(t, false, nil)
	if value, ok := wsconfig.GlobalOverride(env.h.config.Config, wsconfig.ItemAgentUserMessagePreRouter); ok {
		t.Fatalf("legacy pre-router default = %q", value)
	}
	pool := newFakeSupervisorPool()
	const answer = `{"suspected":[]}`
	// claude-small remains configured for ordinary small-tier children; the
	// watcher must independently use the built-in tiny default.
	pool.script("haiku", supervisorPoolReply{text: answer})
	schema := json.RawMessage(`{"type":"object"}`)
	got, err := env.h.runner.RunAlarmWatcher(context.Background(), pool, env.h.root, "alarm-session", BackendClaude, "alarm snapshot", "alarm system", schema)
	if err != nil || got != answer {
		t.Fatalf("watcher = %q, %v", got, err)
	}
	reqs := pool.requests()
	if len(reqs) != 1 {
		t.Fatalf("requests=%d", len(reqs))
	}
	req := reqs[0]
	if req.Acquire.Harness != BackendClaude || req.Acquire.Model != "haiku" || req.Acquire.Effort != "low" || req.Acquire.Mode != PureOneShot || req.Acquire.SystemPrompt != "alarm system" || req.Prompt != "alarm snapshot" || string(req.ResponseSchema) != string(schema) || req.Timeout != 60*time.Second || req.Attribution != (EphemeralAttribution{Role: "alarm-watcher", Tier: "tiny", Session: "alarm-session"}) {
		t.Fatalf("request=%+v", req)
	}
	if _, err := env.h.runner.RunAlarmWatcher(context.Background(), nil, env.h.root, "alarm-session", BackendClaude, "", "", nil); err == nil {
		t.Fatal("nil pool accepted")
	}
}

func TestDeliverAlarmCheckAndLeadTurnSettledOrdering(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	settled := make(chan LeadTurnSnapshot, 16)
	idle := make(chan LeadIdleSnapshot, 16)
	busy := make(chan string, 16)
	closed := make(chan string, 16)
	h.opts.OnLeadBusy = func(id string) { busy <- id }
	h.opts.OnLeadTurnSettled = func(_ string, s LeadTurnSnapshot) { settled <- s }
	h.opts.OnLeadIdle = func(_ string, s LeadIdleSnapshot) { idle <- s }
	h.opts.OnLeadClosed = func(id string) { closed <- id }
	h.start()
	id, holder := h.runLead("initial")
	if got := alarmReceive(t, busy); got != id {
		t.Fatalf("busy=%s", got)
	}
	h.holders.out(holder, turnLines("sess-1", "u1", "initial reply")...)
	h.idle(id)
	first := alarmReceive(t, settled)
	initialIdle := alarmReceive(t, idle)
	if first.AlarmCheckOnly || first.DaemonInternal || first.TurnReply != "initial reply" || initialIdle.ActivityGen == 0 {
		t.Fatalf("snapshots=%+v %+v", first, initialIdle)
	}
	if err := h.runner.DeliverAlarmCheck(id, initialIdle.ActivityGen-1, "stale"); !errors.Is(err, ErrAlarmLeadBusy) {
		t.Fatalf("stale=%v", err)
	}
	const check = "<ws:alarm-check>verify alarm</ws:alarm-check>"
	if err := h.runner.DeliverAlarmCheck(id, initialIdle.ActivityGen, check); err != nil {
		t.Fatal(err)
	}
	c := h.runner.resident(id)
	c.do(func() {
		if !c.turnAlarmCheckOnly || c.turnDaemonInternal || c.alarmCheckPending {
			t.Error("alarm-only admission lost provenance")
		}
	})
	if got := alarmReceive(t, busy); got != id {
		t.Fatalf("alarm busy=%s", got)
	}
	if err := h.runner.DeliverAlarmCheck(id, initialIdle.ActivityGen, check); !errors.Is(err, ErrAlarmLeadBusy) {
		t.Fatalf("busy delivery=%v", err)
	}
	// This real input waits behind verification. Settlement must be observed
	// before kick admits it, even though there is no intermediate idle hook.
	h.send(id, "external follow-up")
	h.holders.out(holder, turnLines("sess-1", "u2", "not yet met")...)
	h.sync(id, holder)
	c.do(func() {})
	alarmSettled := alarmReceive(t, settled)
	if !alarmSettled.AlarmCheckOnly || alarmSettled.DaemonInternal || alarmSettled.TurnReply != "not yet met" {
		t.Fatalf("alarm settled=%+v", alarmSettled)
	}
	select {
	case s := <-idle:
		t.Fatalf("idle emitted with external work queued: %+v", s)
	default:
	}
	if got := alarmReceive(t, busy); got != id {
		t.Fatalf("follow-up busy=%s", got)
	}
	c.do(func() {
		if c.turnAlarmCheckOnly || c.turnDaemonInternal {
			t.Error("external turn retained alarm provenance")
		}
	})
	h.holders.out(holder, turnLines("sess-1", "u3", "follow-up done")...)
	h.idle(id)
	final := alarmReceive(t, settled)
	finalIdle := alarmReceive(t, idle)
	if final.AlarmCheckOnly || final.DaemonInternal || finalIdle.ActivityGen <= initialIdle.ActivityGen {
		t.Fatalf("final=%+v idle=%+v", final, finalIdle)
	}
	if _, err := h.runner.CloseConversation(id); err != nil {
		t.Fatal(err)
	}
	c.do(func() {})
	if got := alarmReceive(t, closed); got != id {
		t.Fatalf("closed=%s", got)
	}
}

func TestDeliverAlarmCheckRefusalsAndMixedProvenance(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"closed", "worker", "child-lead", "handoff", "turn", "compacting", "command", "pending", "generation"} {
		t.Run(kind, func(t *testing.T) {
			c := &conv{rec: Record{Lead: true, ReplyID: "lead"}, reqs: make(chan func()), done: make(chan struct{})}
			r := &Runner{convs: map[string]*conv{"lead": c}}
			c.r = r
			gen := uint64(0)
			switch kind {
			case "closed":
				c.closed = true
				c.syncStateLocked()
			case "worker":
				c.rec.Lead = false
			case "child-lead":
				c.rec.Parent = &ParentRef{ReplyID: "parent"}
			case "handoff":
				c.rec.HandedOffAt = "now"
			case "turn":
				c.turn = true
			case "compacting":
				c.compacting = true
			case "command":
				c.compactCommand = true
			case "pending":
				c.held = 1
			case "generation":
				gen++
			}
			// Exercise c.do admission without a lifecycle loop: a closed fixture
			// must remain resident long enough to inspect the refusal's state.
			go func() {
				defer close(c.done)
				for fn := range c.reqs {
					fn()
				}
			}()
			t.Cleanup(func() { close(c.reqs); wstestutil.WaitSignal(t, "refusal loop joined", c.done) })
			err := r.DeliverAlarmCheck("lead", gen, "check")
			if !errors.Is(err, ErrAlarmLeadBusy) {
				t.Fatalf("refusal=%v", err)
			}
			if c.alarmCheckPending || c.alarmCheckReport != "" {
				t.Fatal("refused check changed state")
			}
		})
	}
	for _, kind := range []string{"report", "queued", "mail", "command"} {
		t.Run("mixed-"+kind, func(t *testing.T) {
			h := newLeadHarness(t).start()
			id, holder := h.runLead("initial")
			h.holders.out(holder, turnLines("sess-1", "u1", "done")...)
			h.idle(id)
			c := h.runner.resident(id)
			var only, pending bool
			c.do(func() {
				c.alarmCheckPending, c.alarmCheckReport = true, "check"
				c.rec.Reports = []string{"check"}
				switch kind {
				case "report":
					c.rec.Reports = append(c.rec.Reports, "child report")
				case "queued":
					c.rec.Queued = []QueuedInput{{Text: "real input"}}
				case "mail":
					c.rec.Mail = []string{"real mail"}
				case "command":
					c.rec.Queued = []QueuedInput{{Command: &wsinbox.Command{Name: "clear"}}}
				}
				c.kick()
				only, pending = c.turnAlarmCheckOnly, c.alarmCheckPending
			})
			if only || pending {
				t.Fatal("mixed input tagged alarm-only")
			}
		})
	}
	r := &Runner{parked: map[string]bool{"parked": true}}
	for _, name := range []string{"parked", "unknown"} {
		if !errors.Is(r.DeliverAlarmCheck(name, 0, "check"), ErrAlarmLeadBusy) {
			t.Fatal("nonresident accepted")
		}
	}
}

func TestActiveChildrenSummaryResidentOnly(t *testing.T) {
	t.Parallel()
	child := func(id, parent string) *conv {
		return &conv{rec: Record{ReplyID: id, Label: id + " label", Parent: &ParentRef{ReplyID: parent}}}
	}
	a, b, c, d := child("a", "lead"), child("b", "a"), child("c", "lead"), child("d", "lead")
	a.turn = true
	b.holding = true
	c.bgTasks = 1
	d.rec.Queued = []QueuedInput{{Text: "pending"}}
	// A dormant direct child still connects an active descendant to its lead.
	bridge, desc := child("bridge", "lead"), child("e", "bridge")
	desc.turn = true
	closed := child("closed", "lead")
	closed.closed = true
	closed.turn = true
	other := child("other", "elsewhere")
	other.turn = true
	r := &Runner{convs: map[string]*conv{"d": d, "b": b, "c": c, "a": a, "bridge": bridge, "e": desc, "closed": closed, "other": other}, parked: map[string]bool{"parked": true}}
	got := r.ActiveChildrenSummary("lead")
	want := []ActiveChildSummary{{"a", "a label", "running"}, {"b", "b label", "awaiting-report"}, {"c", "c label", "background"}, {"d", "d label", "pending"}, {"e", "e label", "running"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got=%+v want=%+v", got, want)
	}
}

func TestAlarmLeadHookGatesAndCompactionSuppression(t *testing.T) {
	t.Parallel()
	calls := 0
	r := NewRunner(Options{OnLeadBusy: func(string) { calls++ }, OnLeadTurnSettled: func(string, LeadTurnSnapshot) { calls++ }, OnLeadIdle: func(string, LeadIdleSnapshot) { calls++ }})
	for _, kind := range []string{"worker", "child-lead", "replay"} {
		c := &conv{r: r, rec: Record{Lead: kind != "worker", ReplyID: kind}}
		if kind == "child-lead" {
			c.rec.Parent = &ParentRef{ReplyID: "parent"}
		}
		if kind == "replay" {
			c.replaying = true
		}
		c.notifyLeadBusy()
		c.notifyLeadTurnSettled(LeadTurnSnapshot{})
		c.notifyLeadIdle(LeadTurnSnapshot{})
		if c.alarmActivityGen != 0 {
			t.Error("non-top-level activity incremented")
		}
	}
	if calls != 0 {
		t.Fatalf("ineligible hooks=%d", calls)
	}
	c := &conv{r: r, rec: Record{Lead: true, ReplyID: "lead"}, turnAlarmCheckOnly: true, compactNudge: compactionNudge{text: "nudge", standalone: true}}
	c.stageCompactionNudge(100)
	if c.compactNudge.text != "" || c.compactionNudgeReady() {
		t.Fatal("alarm check armed compaction nudge")
	}
	c.turnAlarmCheckOnly = false
	c.alarmNudgeSuppressed = true
	c.stageCompactionNudge(100)
	if c.compactNudge.text != "" {
		t.Fatal("late alarm usage armed nudge")
	}
	c.turnDaemonInternal = true
	c.finishAlarmCompactionBoundary()
	if c.turnDaemonInternal {
		t.Fatal("internal provenance not consumed")
	}
	c.notifyLeadIdle(c.leadTurnSnapshot(false, true, ""))
	if calls != 2 {
		t.Fatalf("compaction hooks=%d", calls)
	}
}

func alarmReceive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case v := <-ch:
		return v
	case <-timer.C:
		t.Fatal("alarm lifecycle callback was not delivered")
	}
	var zero T
	return zero
}

func TestLeadIdleCompactionAndNudgeProvenance(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	setNativeLeadCompaction(t, h)
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog = ClaudeCatalog()
	h.opts.Backends[BackendClaude] = reg
	settled := make(chan LeadTurnSnapshot, 32)
	idle := make(chan LeadIdleSnapshot, 32)
	busy := make(chan string, 32)
	h.opts.OnLeadBusy = func(id string) { busy <- id }
	h.opts.OnLeadTurnSettled = func(_ string, s LeadTurnSnapshot) { settled <- s }
	h.opts.OnLeadIdle = func(_ string, s LeadIdleSnapshot) { idle <- s }
	h.start()
	id, holder := h.runLead("initial")
	h.holders.out(holder, turnLines("sess-1", "u1", "done")...)
	h.idle(id)
	alarmReceive(t, busy)
	alarmReceive(t, settled)
	initial := alarmReceive(t, idle)
	c := h.runner.resident(id)
	resume := false
	if out := h.runner.Compact(h.record(id).WSKey, "", &resume); out.Status != "queued" {
		t.Fatal(out)
	}
	c.do(func() {})
	// Busy is already observable while native compaction is still running,
	// before the harness emits any completion event.
	alarmReceive(t, busy)
	compactBoundary(h, id, holder)
	h.idle(id)
	done := alarmReceive(t, settled)
	if !done.DaemonInternal || done.AlarmCheckOnly {
		t.Fatalf("compaction settlement=%+v", done)
	}
	compIdle := alarmReceive(t, idle)
	if !compIdle.DaemonInternal || compIdle.ActivityGen <= initial.ActivityGen {
		t.Fatalf("compaction idle=%+v", compIdle)
	}
	// Drain known completed fixture notifications before the standalone nudge.
	for len(busy) > 0 {
		alarmReceive(t, busy)
	}
	for len(idle) > 0 {
		alarmReceive(t, idle)
	}
	c.do(func() {
		// The preceding command left a restore note for its next real input.
		// This subscenario isolates nudge admission after that note is used.
		c.compactNote = ""
		c.compactNudge = compactionNudge{text: "internal compaction reminder", level: 1, standalone: true}
		c.compactUsageFresh = true
		if !c.sendCompactionNudge() {
			t.Error("fixture nudge was not admitted")
		}
	})
	alarmReceive(t, busy)
	h.holders.out(holder, turnLines("sess-1", "nudge", "state retained")...)
	h.idle(id)
	nudge := alarmReceive(t, settled)
	if !nudge.DaemonInternal || nudge.AlarmCheckOnly || nudge.TurnReply != "state retained" {
		t.Fatalf("nudge settled=%+v", nudge)
	}
	nudgeIdle := alarmReceive(t, idle)
	if !nudgeIdle.DaemonInternal {
		t.Fatalf("nudge idle=%+v", nudgeIdle)
	}
}

func TestLeadTurnSettledNativeAutoCompactionKeepsRealActivity(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog = ClaudeCatalog()
	h.opts.Backends[BackendClaude] = reg
	settled := make(chan LeadTurnSnapshot, 16)
	h.opts.OnLeadTurnSettled = func(_ string, s LeadTurnSnapshot) { settled <- s }
	h.start()
	id, holder := h.runLead("real activity")
	// Native auto-compaction completes while the original model turn is open.
	// The final answer still settles that real activity, rather than being
	// mistaken for a standalone daemon compaction/nudge turn.
	h.holders.out(holder, `{"type":"system","subtype":"status","status":"compacting"}`, `{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"auto"}}`)
	h.sync(id, holder)
	h.holders.out(holder, turnLines("sess-1", "u1", "real answer")...)
	h.idle(id)
	snap := alarmReceive(t, settled)
	if snap.DaemonInternal || snap.AlarmCheckOnly || snap.TurnReply != "real answer" {
		t.Fatalf("real turn=%+v", snap)
	}
}
