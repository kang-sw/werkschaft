package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestCompactionHardSteersAtParallelBoundariesUntilRequest(t *testing.T) {
	h := compactionHarness(t)
	id, holder := h.runLead("work")
	c := h.runner.conv(id)
	c.do(func() {
		c.compactHard = wsconfig.Threshold{Tokens: 250_000}
		used := int64(265_000)
		c.handle(Event{Live: &wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &used, Window: 1_000_000}}})
		if c.compactPending != nil || c.compactCommand || !c.compactHardSteered {
			t.Error("hard guidance must leave the active turn running")
		}
	})
	got := h.userInputs(holder)
	if len(got) != 2 || !strings.Contains(got[1], "STOP starting any new reads, edits, or other tool calls.") || !strings.Contains(got[1], "Call ws/compact now.") || !strings.Contains(got[1], "End your turn immediately") || !strings.Contains(got[1], "120%") || strings.Contains(got[1], "agenda.set") || strings.Contains(got[1], "agenda.clear") {
		t.Fatalf("initial hard steer = %q", got)
	}

	batch := newBatchTracker("test")
	feed := func(events []Event) {
		c.do(func() {
			for _, ev := range events {
				c.handle(ev)
			}
		})
	}
	feed(batch.addCall("parallel", "a", "one", "", 0, 1))
	feed(batch.addCall("parallel", "b", "two", "", 0, 2))
	feed(batch.endCall("a", false, 0, 3))
	if got := h.userInputs(holder); len(got) != 2 {
		t.Fatalf("first result of a parallel batch delivered a steer: %q", got)
	}
	feed(batch.endCall("b", false, 0, 4))
	got = h.userInputs(holder)
	if len(got) != 3 || !strings.HasPrefix(got[2], "Hard 250k, +6% (265k).") || !strings.Contains(got[2], "STOP starting any new reads, edits, or other tool calls") || !strings.Contains(got[2], "120%") || strings.Contains(got[2], "\n") {
		t.Fatalf("parallel boundary steer = %q", got)
	}

	if result := h.runner.Compact(h.record(id).WSKey, "", nil); result.Status != "queued" {
		t.Fatal(result)
	}
	feed(batch.addCall("next", "c", "three", "", 0, 5))
	feed(batch.endCall("c", false, 0, 6))
	// A queued request waits for the idle boundary but must not silence hard
	// guidance for a turn that keeps running past hard: the boundary keeps
	// steering the turn to end, and nothing compacts mid-turn.
	got = h.userInputs(holder)
	if len(got) != 4 || !strings.HasPrefix(got[3], "Hard 250k,") {
		t.Fatalf("queued request did not keep steering the open turn: %q", got)
	}
	c.do(func() { c.endTurn("", false) })
	eventually(t, "queued request rotated lead", func() bool {
		next := h.holder(id)
		return next != "" && next != holder
	})
	if got := h.userInputs(holder); countCompactInputs(got) != 0 {
		t.Fatalf("turn boundary unexpectedly sent native /compact: %q", got)
	}
	next := h.holder(id)
	eventually(t, "request continuation", func() bool {
		got := h.userInputs(next)
		return len(got) == 1 && strings.Contains(got[0], "Context was compacted") && strings.Contains(got[0], "Continue the work")
	})
}

type compactSteerTestProc struct{ fakeSteerProc }

func (p compactSteerTestProc) steerCompaction(text string) (string, error) {
	_ = p.Steer(text)
	return string(rune('a' + len(p.steers))), nil
}

func TestCompactionHardSteerRetriesLongGuidanceAfterNativeRefusal(t *testing.T) {
	t.Parallel()
	p := compactSteerTestProc{fakeSteerProc{&fakeProc{}}}
	c := &conv{
		r: NewRunner(Options{}), rec: Record{Backend: BackendCodex, Lead: true}, proc: p, turn: true,
		compactHard: wsconfig.Threshold{Percent: 80},
	}
	c.observeCompaction(*compactionUsage(90_000).Live)
	c.steerCompaction(false)
	rejected := c.compactHardSteerID
	c.steerCompaction(true)
	if len(p.steers) != 1 || c.compactHardSteered {
		t.Fatal("short guidance preceded acknowledgement of the long steer")
	}
	c.handle(Event{compactSteerReply: &compactSteerReply{id: rejected, refusal: "late"}})
	c.steerCompaction(true)
	if len(p.steers) != 2 || p.steers[0] != p.steers[1] || c.compactHardSteerID == rejected {
		t.Fatalf("retry did not send the first guidance again: %q", p.steers)
	}
	c.handle(Event{compactSteerReply: &compactSteerReply{id: rejected}})
	if c.compactHardSteered {
		t.Fatal("old acknowledgement changed the current crossing")
	}
	c.handle(Event{compactSteerReply: &compactSteerReply{id: c.compactHardSteerID}})
	c.steerCompaction(true)
	if len(p.steers) != 3 || !strings.HasPrefix(p.steers[2], "Hard 80k,") {
		t.Fatalf("acknowledged guidance did not switch to short steer: %q", p.steers)
	}
}

func TestCompactionHardFallbackContinuesWithRestoreWithoutRequest(t *testing.T) {
	t.Parallel()
	h := nativeCompactionHarness(t)
	id, holder := h.runLead("work")
	c := h.runner.conv(id)
	c.doT(t, func(failf func(string, ...any)) {
		usage := compactionUsage(90_000)
		usage.FinalUsage = true
		c.handle(usage)
		if got := h.userInputs(holder); len(got) != 1 {
			failf("hard usage cut the active turn: %q", got)
			return
		}
		c.endTurn("", false)
	})
	if got := h.userInputs(holder); len(got) != 2 || got[1] != "/compact" {
		t.Fatalf("hard turn boundary = %q", got)
	}
	compactBoundary(h, id, holder)
	if got := h.userInputs(holder); len(got) != 3 || !strings.Contains(got[2], "Context was compacted") || !strings.Contains(got[2], "Continue the work") {
		t.Fatalf("automatic restoration and continuation = %q", got)
	}
}

func TestCompactionHardGuidanceFailureLeavesCrossingUnsteered(t *testing.T) {
	t.Parallel()
	h := compactionHarness(t)
	id, holder := h.runLead("work")
	c := h.runner.conv(id)
	h.holders.failInputs("user", 1)
	c.do(func() {
		c.handle(compactionUsage(90_000))
		if c.compactHardSteered {
			t.Error("failed write consumed hard guidance")
		}
		c.steerCompaction(true)
	})
	if got := h.userInputs(holder); len(got) != 2 || !strings.Contains(got[1], "STOP starting any new reads, edits, or other tool calls.") || !strings.Contains(got[1], "Call ws/compact now.") {
		t.Fatalf("next boundary did not deliver first guidance: %q", got)
	}
}

func TestCompactionHardNativeCompletionHandlesQueuedCrossing(t *testing.T) {
	t.Parallel()
	h := nativeCompactionHarness(t)
	id, holder := h.runLead("work")
	c := h.runner.conv(id)
	c.do(func() { c.handle(compactionUsage(90_000)) })
	if got := h.runner.Compact(h.record(id).WSKey, "", nil); got.Status != "queued" {
		t.Fatal(got)
	}
	c.do(func() {
		for _, phase := range []string{wslive.CompactStart, wslive.CompactEnd} {
			c.handle(Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: phase, Trigger: wslive.TriggerAuto}})
		}
		if c.compactPending != nil || c.compactNoShrink != 1 || c.compactResume {
			t.Error("native completion did not handle the crossing exactly once")
		}
		c.endTurn("", false)
	})
	if got := h.userInputs(holder); len(got) != 2 {
		t.Fatalf("native completion was followed by redundant compaction: %q", got)
	}
	h.send(id, "next input")
	if got := h.userInputs(holder); len(got) != 3 || !strings.Contains(got[2], "Context was compacted") || !strings.Contains(got[2], "next input") {
		t.Fatalf("native completion restore = %q", got)
	}
}

func TestCompactionHardSteerWorkerRoles(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		backend string
		noSteer bool
	}{
		{name: BackendClaude, backend: BackendClaude},
		{name: BackendPi, backend: BackendPi},
		{name: "no-steer-policy", backend: BackendClaude, noSteer: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := fakeSteerProc{&fakeProc{}}
			lc := builtinLifecycle(tc.backend)
			if tc.noSteer {
				lc.NoWorkerCompactionSteer = true
			}
			c := &conv{
				r: NewRunner(Options{Backends: map[string]BackendRegistration{tc.backend: {Lifecycle: lc}}}), rec: Record{Backend: tc.backend}, proc: p, turn: true,
				workerPermissionLevel: PermissionReadOnly, compactHard: wsconfig.Threshold{Percent: 80},
			}
			c.observeCompaction(*compactionUsage(90_000).Live)
			c.steerCompaction(false)
			c.steerCompaction(true)
			if tc.noSteer {
				if len(p.steers) != 0 {
					t.Fatalf("no-steer worker received guidance: %q", p.steers)
				}
				return
			}
			if len(p.steers) != 2 || !strings.Contains(p.steers[0], "already-ready report") || !strings.Contains(p.steers[0], "STOP") || !strings.Contains(p.steers[0], "ws/compact") || strings.Contains(p.steers[0], "agenda") {
				t.Fatalf("read-only guidance = %q", p.steers)
			}
		})
	}
}

func TestCompactionRatioDefaultsAcrossContextWindows(t *testing.T) {
	t.Parallel()
	t.Run("builtin defaults", func(t *testing.T) {
		leadCases := []struct {
			window int64
			soft   int64
			hard   int64
			m1, m2 int64
		}{
			{window: 128_000, soft: 89_600, hard: 102_400, m1: 93_867, m2: 98_133},
			{window: 200_000, soft: 140_000, hard: 160_000, m1: 146_667, m2: 153_333},
			{window: 500_000, soft: 200_000, hard: 300_000, m1: 233_333, m2: 266_667},
			{window: 1_000_000, soft: 200_000, hard: 300_000, m1: 233_333, m2: 266_667},
		}
		workerCases := []struct {
			window int64
			soft   int64
			hard   int64
			m1, m2 int64
		}{
			{window: 128_000, soft: 89_600, hard: 102_400, m1: 93_867, m2: 98_133},
			{window: 200_000, soft: 140_000, hard: 160_000, m1: 146_667, m2: 153_333},
			{window: 500_000, soft: 200_000, hard: 400_000, m1: 266_667, m2: 333_333},
			{window: 1_000_000, soft: 200_000, hard: 500_000, m1: 300_000, m2: 400_000},
		}
		for _, lead := range []bool{false, true} {
			c := &conv{r: NewRunner(Options{}), rec: Record{Lead: lead}}
			c.loadCompaction()
			cases := workerCases
			if lead {
				cases = leadCases
			}
			for _, tc := range cases {
				got := c.usageCompaction(tc.window)
				if got == nil || got.Soft != tc.soft || got.Hard != tc.hard || len(got.Milestones) != 2 || got.Milestones[0] != tc.m1 || got.Milestones[1] != tc.m2 {
					t.Fatalf("lead=%v window=%d compaction thresholds %+v, want soft=%d hard=%d m=[%d,%d]", lead, tc.window, got, tc.soft, tc.hard, tc.m1, tc.m2)
				}
			}
		}
	})
	t.Run("explicit ratio overrides", func(t *testing.T) {
		cfg := wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir()}
		resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
		for _, kv := range [][2]string{
			{"compaction.lead_advisory", "50%"},
			{"compaction.lead_hard", "80%"},
			{"compaction.worker_advisory", "50%"},
			{"compaction.worker_hard", "80%"},
		} {
			if err := resolver.Set(kv[0], kv[1], wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
				t.Fatal(err)
			}
		}
		r := NewRunner(Options{Config: cfg})
		for _, lead := range []bool{false, true} {
			c := &conv{r: r, rec: Record{Lead: lead}}
			c.loadCompaction()
			for _, window := range []int64{128_000, 500_000, 1_000_000} {
				got := c.usageCompaction(window)
				if got == nil || got.Soft != window/2 || got.Hard != window*8/10 || len(got.Milestones) != 2 || got.Milestones[0] != window*6/10 || got.Milestones[1] != window*7/10 {
					t.Fatalf("lead=%v window=%d compaction thresholds %+v", lead, window, got)
				}
			}
		}
	})
}

func TestAgyHardCompactionSteersOnceAcrossToolBoundaries(t *testing.T) {
	t.Parallel()
	p := fakeSteerProc{&fakeProc{}}
	agyReg := BuiltinBackendRegistrations()[BackendAgy]
	if !agyReg.Lifecycle.SingleHardCompactionSteer {
		t.Fatal("AgyBackend registration must set SingleHardCompactionSteer")
	}
	c := &conv{
		r: NewRunner(Options{Backends: map[string]BackendRegistration{BackendAgy: agyReg}}),
		rec: Record{
			Backend: BackendAgy,
			Lead:    true,
			WSKey:   "k-agy",
		},
		proc:        p,
		turn:        true,
		compactHard: wsconfig.Threshold{Percent: 80},
	}
	c.observeCompaction(*compactionUsage(90_000).Live)
	c.steerCompaction(false)
	c.steerCompaction(true)
	c.steerCompaction(true)
	c.steerCompaction(true)
	if len(p.steers) != 1 || !strings.Contains(p.steers[0], "has reached the hard point") {
		t.Fatalf("agy steers = %q, want single initial hard steer without boundary repeats", p.steers)
	}
}

func TestWorkerCompactionBandsGranularSpacing(t *testing.T) {
	t.Parallel()
	c := &conv{r: NewRunner(Options{}), rec: Record{Lead: false}}
	c.loadCompaction()

	// 1M window: default 70%|200k soft, 80%|500k hard -> step = min(50k, 100k) = 50k.
	got1M := c.workerCompactionBands(1_000_000)
	want1M := []float64{200_000, 250_000, 300_000, 350_000, 400_000, 450_000}
	if len(got1M) != len(want1M) {
		t.Fatalf("1M bands = %v, want %v", got1M, want1M)
	}
	for i := range want1M {
		if got1M[i] != want1M[i] {
			t.Fatalf("1M bands[%d] = %.0f, want %.0f (%v)", i, got1M[i], want1M[i], got1M)
		}
	}

	// 200k window: default 70%|200k -> 140k soft, 80%|500k -> 160k hard -> step = min(50k, 6.667k) = 6.667k.
	got200k := c.workerCompactionBands(200_000)
	want200k := []float64{140_000, 140_000 + 20_000.0/3, 140_000 + 2*(20_000.0/3)}
	if len(got200k) != len(want200k) {
		t.Fatalf("200k bands = %v, want %v", got200k, want200k)
	}
	for i := range want200k {
		if got200k[i] != want200k[i] {
			t.Fatalf("200k bands[%d] = %.0f, want %.0f (%v)", i, got200k[i], want200k[i], got200k)
		}
	}
}

func TestWorkerCompactionEscalatingSteersAndReset(t *testing.T) {
	t.Parallel()
	agyReg := BuiltinBackendRegistrations()[BackendAgy]
	p := fakeSteerProc{&fakeProc{}}
	c := &conv{
		r:   NewRunner(Options{Backends: map[string]BackendRegistration{BackendAgy: agyReg}}),
		dir: t.TempDir(),
		rec: Record{
			Backend: BackendAgy,
			Lead:    false,
			WSKey:   "k-agy-worker",
		},
		proc: p,
		turn: true,
	}
	c.loadCompaction()

	usage1M := func(tokens int64) wslive.Event {
		return wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens, Window: 1_000_000}}
	}

	// Below soft (180k): no steer on status or tool boundary.
	c.observeCompaction(usage1M(180_000))
	c.steerCompaction(false)
	c.steerCompaction(true)
	if len(p.steers) != 0 {
		t.Fatalf("steered below soft: %q", p.steers)
	}

	// Cross soft (205k): no steer on bare status; fires ONCE at tool boundary with gentle nuance.
	c.observeCompaction(usage1M(205_000))
	c.steerCompaction(false)
	if len(p.steers) != 0 {
		t.Fatalf("pre-hard worker steer fired on status instead of tool boundary: %q", p.steers)
	}
	c.steerCompaction(true)
	c.steerCompaction(true) // Same band: must NOT duplicate!
	if len(p.steers) != 1 || c.compactWorkerBand != 1 || c.compactHardInterrupt {
		t.Fatalf("soft steer = %q band=%d interrupt=%v", p.steers, c.compactWorkerBand, c.compactHardInterrupt)
	}
	for _, want := range []string{"at your judgment", "ws/compact"} {
		if !strings.Contains(p.steers[0], want) {
			t.Fatalf("soft steer missing %q: %q", want, p.steers[0])
		}
	}
	if strings.Contains(p.steers[0], "agenda.set") || strings.Contains(p.steers[0], "agenda.clear") {
		t.Fatalf("soft steer unexpectedly contains agenda pre-save: %q", p.steers[0])
	}

	// Jump straight across 250k and 300k to 310k: fires ONCE for band 3 (intermediate nuance).
	c.observeCompaction(usage1M(310_000))
	c.steerCompaction(true)
	c.steerCompaction(true)
	if len(p.steers) != 2 || c.compactWorkerBand != 3 {
		t.Fatalf("mid steer = %q band=%d", p.steers, c.compactWorkerBand)
	}
	if !strings.Contains(p.steers[1], "checkpoint 3/6") || !strings.Contains(p.steers[1], "next clean boundary") {
		t.Fatalf("unexpected mid steer text: %q", p.steers[1])
	}

	// Late pre-hard band (455k, 6/6): firmer pre-hard nuance.
	c.observeCompaction(usage1M(455_000))
	c.steerCompaction(true)
	if len(p.steers) != 3 || c.compactWorkerBand != 6 {
		t.Fatalf("late steer = %q band=%d", p.steers, c.compactWorkerBand)
	}
	if !strings.Contains(p.steers[2], "getting close to the hard cap") || !strings.Contains(p.steers[2], "checkpoint 6/6") || !strings.Contains(p.steers[2], "Finish only the current atomic step") || !strings.Contains(p.steers[2], "do not start another batch") {
		t.Fatalf("unexpected late steer text: %q", p.steers[2])
	}

	// Hard threshold (505k): urgent Stage 1 steer; SingleHardCompactionSteer stops repeat spam.
	c.observeCompaction(usage1M(505_000))
	c.steerCompaction(false)
	c.steerCompaction(true)
	c.steerCompaction(true)
	if len(p.steers) != 4 || !c.compactHardSteered || c.compactHardInterrupt {
		t.Fatalf("hard steer = %q hardSteered=%v interrupt=%v", p.steers, c.compactHardSteered, c.compactHardInterrupt)
	}
	if !strings.Contains(p.steers[3], "Hard compaction threshold reached") || !strings.Contains(p.steers[3], "STOP starting any new reads, edits, or other tool calls") || !strings.Contains(p.steers[3], "120%") || strings.Contains(p.steers[3], "agenda.set") || strings.Contains(p.steers[3], "Stop exploring") {
		t.Fatalf("unexpected hard steer text: %q", p.steers[3])
	}

	// After compaction completes, bands reset cleanly and fire again from soft in the next segment.
	c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart})
	c.compactRotated = true
	c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd})
	c.compactRotated = false
	c.resetHardOverflow()
	c.compactAwaitTurn = false
	if c.compactWorkerBand != 0 {
		t.Fatalf("CompactEnd did not reset compactWorkerBand: %d", c.compactWorkerBand)
	}
	c.observeCompaction(usage1M(210_000))
	c.steerCompaction(true)
	if len(p.steers) != 5 || c.compactWorkerBand != 1 || !strings.Contains(p.steers[4], "checkpoint 1/6") {
		t.Fatalf("post-rotation soft steer = %q band=%d", p.steers, c.compactWorkerBand)
	}

	// Queued ws/compact suppresses further pre-hard milestone steers.
	c.compactPending = &compactRequest{resume: true}
	c.observeCompaction(usage1M(260_000))
	c.steerCompaction(true)
	if len(p.steers) != 5 {
		t.Fatalf("pre-hard milestone steered after ws/compact was already queued: %q", p.steers)
	}
	c.compactPending = nil

	// On a turn-replacing steer backend (agy), an in-flight ws MCP call defers
	// pre-hard milestone steers until a clean boundary with no MCP call open.
	c.proc = replacingSteerProc{fakeSteerProc: p}
	c.mcpCalls.Store(1)
	c.observeCompaction(usage1M(310_000))
	c.steerCompaction(true)
	if len(p.steers) != 5 {
		t.Fatalf("pre-hard milestone steered while ws MCP call was in flight: %q", p.steers)
	}
	c.mcpCalls.Store(0)
	c.steerCompaction(true)
	if len(p.steers) != 6 || c.compactWorkerBand != 3 {
		t.Fatalf("deferred pre-hard milestone did not fire once MCP call cleared: steers=%d band=%d", len(p.steers), c.compactWorkerBand)
	}

	// Lead sessions never receive pre-hard mid-turn steers (lead settle-time nudges stay intact).
	leadProc := fakeSteerProc{&fakeProc{}}
	lead := &conv{
		r:    NewRunner(Options{Backends: map[string]BackendRegistration{BackendAgy: agyReg}}),
		rec:  Record{Backend: BackendAgy, Lead: true, WSKey: "k-agy-lead"},
		proc: leadProc,
		turn: true,
	}
	lead.loadCompaction()
	lead.observeCompaction(usage1M(215_000)) // between lead soft 200k and lead hard 300k
	lead.steerCompaction(false)
	lead.steerCompaction(true)
	if len(leadProc.steers) != 0 {
		t.Fatalf("lead received mid-turn pre-hard steer: %q", leadProc.steers)
	}
	lead.stageCompactionNudge(lead.compactHard.Point(lead.compactWindow))
	if !strings.Contains(lead.compactNudge.text, "advisory point 200000") {
		t.Fatalf("lead settle-time nudge broken: %q", lead.compactNudge.text)
	}
}

func TestWorkerCompactionCodexAsyncSteerAckAndRefusal(t *testing.T) {
	t.Parallel()
	p := compactSteerTestProc{fakeSteerProc{&fakeProc{}}}
	c := &conv{
		r:    NewRunner(Options{Backends: BuiltinBackendRegistrations()}),
		rec:  Record{Backend: BackendCodex, Lead: false, WSKey: "k-codex-worker"},
		proc: p,
		turn: true,
	}
	c.loadCompaction()

	tok := int64(142_000)
	c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tok, Window: 200_000}})
	c.steerCompaction(true)
	if len(p.steers) != 1 || c.compactWorkerBand != 0 || c.compactWorkerSteerID == "" {
		t.Fatalf("async worker steer did not wait for ack: steers=%d band=%d id=%q", len(p.steers), c.compactWorkerBand, c.compactWorkerSteerID)
	}
	// A subsequent status update below hard must NOT drop the in-flight worker steer ID.
	tok2 := int64(145_000)
	c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tok2, Window: 200_000}})
	if c.compactWorkerSteerID == "" {
		t.Fatal("status update below hard cleared in-flight compactWorkerSteerID")
	}
	// Refusal leaves band unlatched so the next boundary retries.
	rejected := c.compactWorkerSteerID
	c.handle(Event{compactSteerReply: &compactSteerReply{id: rejected, refusal: "busy"}})
	if c.compactWorkerBand != 0 || c.compactWorkerSteerID != "" {
		t.Fatalf("refusal mutated band: band=%d id=%q", c.compactWorkerBand, c.compactWorkerSteerID)
	}
	c.steerCompaction(true)
	c.handle(Event{compactSteerReply: &compactSteerReply{id: c.compactWorkerSteerID}})
	if len(p.steers) != 2 || c.compactWorkerBand != 1 {
		t.Fatalf("ack did not latch band 1: steers=%d band=%d", len(p.steers), c.compactWorkerBand)
	}
}

type acpPromptRecord struct {
	ID   string
	Text string
}

type acpRecordingChild struct {
	mu      sync.Mutex
	prompts []acpPromptRecord
	proc    *streamProcess
}

func (c *acpRecordingChild) name() string { return "agy-test" }
func (c *acpRecordingChild) write(line []byte) error {
	var msg struct {
		ID     string `json:"id"`
		Method string `json:"method"`
		Params struct {
			Prompt []struct {
				Text string `json:"text"`
			} `json:"prompt"`
		} `json:"params"`
	}
	if json.Unmarshal(line, &msg) == nil && msg.Method == "session/prompt" {
		text := ""
		if len(msg.Params.Prompt) > 0 {
			text = msg.Params.Prompt[0].Text
		}
		c.mu.Lock()
		c.prompts = append(c.prompts, acpPromptRecord{ID: msg.ID, Text: text})
		c.mu.Unlock()
	}
	return nil
}
func (c *acpRecordingChild) kill() {
	if c.proc != nil {
		c.proc.finish(nil)
	}
}
func (c *acpRecordingChild) stop(<-chan struct{}) {
	if c.proc != nil {
		c.proc.finish(nil)
	}
}
func (c *acpRecordingChild) snapshot() []acpPromptRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]acpPromptRecord, len(c.prompts))
	copy(out, c.prompts)
	return out
}

type acpTestBackend func(context.Context, StartSpec) (Process, error)

func (f acpTestBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	return f(ctx, spec)
}

// TestACPCompactionSteerSkipsSettledTurnOnBufferedToolBoundary reproduces the
// real ACP buffered-event race: ToolBoundary and prompt completion (TurnEnd)
// both enter streamProcess.events before the runner drains ToolBoundary.
// Because acpMapper already removed the prompt from m.outstanding,
// acpProcess.steerCompaction must refuse without writing a fresh session/prompt
// or latching compactWorkerBand, while normal in-flight ToolBoundary steers
// still fire cleanly while m.outstanding is active.
func TestACPCompactionSteerSkipsSettledTurnOnBufferedToolBoundary(t *testing.T) {
	h := newLeadHarness(t)
	var (
		mu       sync.Mutex
		acpProc  *acpProcess
		recChild *acpRecordingChild
	)
	agyReg := BuiltinBackendRegistrations()[BackendAgy]
	agyReg.crossHarnessRefusal = ""
	agyReg.Backend = acpTestBackend(func(_ context.Context, _ StartSpec) (Process, error) {
		m := newAgyMapper("acp-sess-1")
		sp := newStreamProcess(m, agyProtocol{})
		rc := &acpRecordingChild{proc: sp}
		sp.child = rc
		p := &acpProcess{streamProcess: sp, m: m, epoch: "e1", worker: true}
		mu.Lock()
		acpProc = p
		recChild = rc
		mu.Unlock()
		return p, nil
	})
	h.opts.Backends[BackendAgy] = agyReg
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemCompactionWorkerMode, wsconfig.CompactionModeWS, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	h.start()
	h.globalProfile("agy-worker", `{"backend":"agy"}`)

	worker, err := h.runner.Spawn(SpawnSpec{Profile: "agy-worker", Root: h.root, Prompt: "first task"})
	if err != nil {
		t.Fatal(err)
	}
	id := worker.ID
	eventually(t, "initial ACP prompt written", func() bool {
		mu.Lock()
		rc := recChild
		mu.Unlock()
		return rc != nil && len(rc.snapshot()) == 1
	})
	mu.Lock()
	p, rc := acpProc, recChild
	mu.Unlock()
	prompt1 := rc.snapshot()[0]
	c := h.runner.conv(id)

	// Subcase A: queue usage_update (210k / 1M), tool_call + completed
	// tool_call_update (ToolBoundary), AND prompt1's end_turn response
	// (settling m.outstanding and queuing TurnEnd) while conv.loop is parked
	// inside c.do so the runner drains ToolBoundary AFTER mapper settlement.
	c.do(func() {
		p.feed([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-sess-1","update":{"sessionUpdate":"usage_update","used":210000,"size":1000000}}}`), 0, false)
		p.feed([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-sess-1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-1","name":"read_file","status":"in_progress","args":{"Path":"a.go"}}}}`), 0, false)
		p.feed([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-sess-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-1","name":"read_file","status":"completed"}}}`), 0, false)
		p.feed([]byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"result":{"stopReason":"end_turn"}}`, prompt1.ID)), 0, false)
	})

	// Turn 1 settles above the advisory with no mid-turn milestone delivered
	// (compactWorkerBand == 0), so the idle worker gets the standalone
	// internal advisory turn: the only prompt after settlement, and not a
	// milestone steer from the stale ToolBoundary.
	eventually(t, "turn 1 settled into the internal advisory turn", func() bool { return len(rc.snapshot()) == 2 })
	advisory := rc.snapshot()[1]
	if !strings.Contains(advisory.Text, "advisory point") || strings.Contains(advisory.Text, "checkpoint") {
		t.Fatalf("stale ToolBoundary wrote spurious ACP session/prompt after mapper settlement: %+v", rc.snapshot())
	}
	var bandAfterSettled int
	c.do(func() { bandAfterSettled = c.compactWorkerBand })
	if bandAfterSettled != 0 {
		t.Fatalf("skipped compaction steer latched compactWorkerBand=%d, want 0", bandAfterSettled)
	}
	p.feed([]byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"result":{"stopReason":"end_turn"}}`, advisory.ID)), 0, false)
	eventually(t, "internal advisory turn settled", func() bool {
		settled := false
		c.do(func() { settled = !c.turn })
		return settled
	})
	if got := rc.snapshot(); len(got) != 2 {
		t.Fatalf("prompts after the advisory turn: %+v", got)
	}
	p.m.mu.Lock()
	outstandingCount := len(p.m.outstanding)
	p.m.mu.Unlock()
	if outstandingCount != 0 {
		t.Fatalf("m.outstanding not empty after turn 1 settlement: %d", outstandingCount)
	}

	// Subcase B: normal in-flight ACP ToolBoundary while m.outstanding IS active
	// must still fire the compaction steer cleanly and keep the turn open until
	// the replacement steer prompt finishes.
	if _, err := h.runner.Send(id, "second task"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "second ACP prompt written", func() bool { return len(rc.snapshot()) == 3 })
	prompt2 := rc.snapshot()[2]

	c.do(func() {
		p.feed([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-sess-1","update":{"sessionUpdate":"usage_update","used":210000,"size":1000000}}}`), 0, false)
		p.feed([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-sess-1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-2","name":"read_file","status":"in_progress","args":{"Path":"b.go"}}}}`), 0, false)
		p.feed([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-sess-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-2","name":"read_file","status":"completed"}}}`), 0, false)
	})

	eventually(t, "in-flight ACP ToolBoundary wrote compaction steer", func() bool {
		return len(rc.snapshot()) == 4
	})
	steerPrompt := rc.snapshot()[3]
	if !strings.Contains(steerPrompt.Text, "ws/compact") || strings.Contains(steerPrompt.Text, "agenda_updates") || strings.Contains(steerPrompt.Text, "lead_summary") {
		t.Fatalf("unexpected ACP compaction steer text: %q", steerPrompt.Text)
	}
	var bandAfterSteer int
	c.do(func() { bandAfterSteer = c.compactWorkerBand })
	if bandAfterSteer != 1 {
		t.Fatalf("in-flight steer did not latch band 1: got %d", bandAfterSteer)
	}

	// Completing the superseded prompt2 must NOT end the turn while steerPrompt is open.
	p.feed([]byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"result":{"stopReason":"end_turn"}}`, prompt2.ID)), 0, false)
	eventually(t, "runner drained superseded prompt2 events", func() bool {
		return len(p.streamProcess.events) == 0
	})
	var turnOpenAfterSuperseded bool
	c.do(func() { turnOpenAfterSuperseded = c.turn })
	if !turnOpenAfterSuperseded {
		t.Fatal("superseded prompt2 ended the turn before replacement compaction steer completed")
	}

	// Completing steerPrompt settles the turn cleanly once.
	p.feed([]byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"result":{"stopReason":"end_turn"}}`, steerPrompt.ID)), 0, false)
	eventually(t, "turn 2 settled after steer completion", func() bool {
		settled := false
		c.do(func() { settled = !c.turn })
		return settled
	})
	p.m.mu.Lock()
	outstandingCount = len(p.m.outstanding)
	p.m.mu.Unlock()
	if outstandingCount != 0 {
		t.Fatalf("m.outstanding not empty after turn 2 settlement: %d", outstandingCount)
	}
}

// TestAgyDeferredMilestoneFiresWhenMCPCallEnds: on agy, whose steer replaces
// the running prompt, a pre-hard milestone due at a tool boundary waits while
// a ws MCP call is in flight (holdsNotices) and goes as soon as that call's
// end drops mcpCalls to zero, without waiting for another tool boundary. A
// milestone still deferred when the turn ends is dropped with the turn.
func TestAgyDeferredMilestoneFiresWhenMCPCallEnds(t *testing.T) {
	h := newLeadHarness(t)
	var (
		mu       sync.Mutex
		acpProc  *acpProcess
		recChild *acpRecordingChild
	)
	agyReg := BuiltinBackendRegistrations()[BackendAgy]
	agyReg.crossHarnessRefusal = ""
	agyReg.Backend = acpTestBackend(func(_ context.Context, _ StartSpec) (Process, error) {
		m := newAgyMapper("acp-sess-1")
		sp := newStreamProcess(m, agyProtocol{})
		rc := &acpRecordingChild{proc: sp}
		sp.child = rc
		p := &acpProcess{streamProcess: sp, m: m, epoch: "e1", worker: true}
		mu.Lock()
		acpProc, recChild = p, rc
		mu.Unlock()
		return p, nil
	})
	h.opts.Backends[BackendAgy] = agyReg
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemCompactionWorkerMode, wsconfig.CompactionModeWS, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	h.start()
	h.globalProfile("agy-worker", `{"backend":"agy"}`)
	worker, err := h.runner.Spawn(SpawnSpec{Profile: "agy-worker", Root: h.root, Prompt: "first task"})
	if err != nil {
		t.Fatal(err)
	}
	id := worker.ID
	eventually(t, "initial ACP prompt written", func() bool {
		mu.Lock()
		rc := recChild
		mu.Unlock()
		return rc != nil && len(rc.snapshot()) == 1
	})
	mu.Lock()
	p, rc := acpProc, recChild
	mu.Unlock()
	prompt1 := rc.snapshot()[0]
	c := h.runner.conv(id)
	// A given token binds without an endpoint; MCPCallBegin resolves it.
	const token = "deferred-milestone-token"
	if s := h.runner.attachMCP(id, token, nil, h.root, 0, BackendAgy); s == nil {
		t.Fatal("attachMCP bound no session")
	}
	deferred := func() (on bool, band int) {
		c.do(func() { on, band = c.compactMilestoneDeferred, c.compactWorkerBand })
		return on, band
	}
	boundary := func(used int, tool string) {
		c.do(func() {
			p.feed([]byte(fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-sess-1","update":{"sessionUpdate":"usage_update","used":%d,"size":1000000}}}`, used)), 0, false)
			p.feed([]byte(fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-sess-1","update":{"sessionUpdate":"tool_call","toolCallId":%q,"name":"read_file","status":"in_progress","args":{"Path":"a.go"}}}}`, tool)), 0, false)
			p.feed([]byte(fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-sess-1","update":{"sessionUpdate":"tool_call_update","toolCallId":%q,"name":"read_file","status":"completed"}}}`, tool)), 0, false)
		})
	}

	// A tool boundary past soft while a ws MCP call is in flight: held.
	end := h.runner.MCPCallBegin(token)
	boundary(210_000, "tc-1")
	eventually(t, "the boundary's milestone deferred behind the MCP call", func() bool {
		on, _ := deferred()
		return on
	})
	if got := rc.snapshot(); len(got) != 1 {
		t.Fatalf("milestone steered during the MCP call: %+v", got)
	}
	// The call's end (mcpCalls -> 0) signals the inbox: the milestone goes
	// now, with no further tool boundary.
	end()
	eventually(t, "deferred milestone steered at the MCP call's end", func() bool { return len(rc.snapshot()) == 2 })
	steer := rc.snapshot()[1]
	if !strings.Contains(steer.Text, "checkpoint 1/") || !strings.Contains(steer.Text, "ws/compact") {
		t.Fatalf("deferred milestone text = %q", steer.Text)
	}
	if on, band := deferred(); on || band != 1 {
		t.Fatalf("after the deferred milestone: deferred=%v band=%d, want false/1", on, band)
	}

	// A later band deferred behind another call, then the turn ends first:
	// the turn's end drops it, and the call's end steers nothing.
	end = h.runner.MCPCallBegin(token)
	defer end()
	boundary(310_000, "tc-2")
	eventually(t, "the later milestone deferred", func() bool {
		on, _ := deferred()
		return on
	})
	c.do(func() {
		p.feed([]byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"result":{"stopReason":"end_turn"}}`, prompt1.ID)), 0, false)
		p.feed([]byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"result":{"stopReason":"end_turn"}}`, steer.ID)), 0, false)
	})
	eventually(t, "turn settled", func() bool {
		settled := false
		c.do(func() { settled = !c.turn })
		return settled
	})
	if on, _ := deferred(); on {
		t.Fatal("turn end left the milestone deferred")
	}
	end()
	// Run the inbox path once more on the loop so the call's end has been
	// evaluated before the negative assertion.
	c.do(func() { c.inboxChanged() })
	for _, pr := range rc.snapshot()[2:] {
		if strings.Contains(pr.Text, "checkpoint") {
			t.Fatalf("a milestone steered after its turn ended: %+v", rc.snapshot())
		}
	}
}

// TestDeferredMilestonePastHardSendsNoBoundaryHardSteer: the re-evaluation at
// an MCP call's end runs only the milestone branch. Past hard it sends
// nothing and clears the flag, where steerCompaction(true) would send a
// boundary hard steer outside the zero-tool resend bookkeeping.
func TestDeferredMilestonePastHardSendsNoBoundaryHardSteer(t *testing.T) {
	t.Parallel()
	p := fakeSteerProc{&fakeProc{}}
	c := &conv{
		r:    NewRunner(Options{Backends: BuiltinBackendRegistrations()}),
		rec:  Record{Backend: BackendCodex, Lead: false, WSKey: "k-codex-deferred"},
		proc: replacingSteerProc{fakeSteerProc: p},
		turn: true,
	}
	c.loadCompaction()
	if c.r.lifecycle(c.rec.Backend).SingleHardCompactionSteer {
		t.Fatal("fixture backend must allow boundary hard-steer repeats")
	}
	usage1M := func(tokens int64) wslive.Event {
		return wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens, Window: 1_000_000}}
	}

	// Deferred at a boundary past soft, then usage crosses hard: the status
	// path's first hard steer clears the deferral.
	c.mcpCalls.Store(1)
	c.observeCompaction(usage1M(210_000))
	c.steerCompaction(true)
	if len(p.steers) != 0 || !c.compactMilestoneDeferred {
		t.Fatalf("boundary during an MCP call: steers=%q deferred=%v", p.steers, c.compactMilestoneDeferred)
	}
	c.observeCompaction(usage1M(510_000))
	c.steerCompaction(false)
	if len(p.steers) != 1 || !c.compactHardSteered || c.compactMilestoneDeferred {
		t.Fatalf("first hard steer: steers=%d hardSteered=%v deferred=%v", len(p.steers), c.compactHardSteered, c.compactMilestoneDeferred)
	}
	c.mcpCalls.Store(0)
	c.steerDeferredMilestone()
	if len(p.steers) != 1 {
		t.Fatalf("MCP call end past hard steered: %q", p.steers)
	}

	// A deferral still set when usage is past hard (its crossing not yet
	// steered at a boundary): the re-run sends nothing and clears it.
	c.compactMilestoneDeferred = true
	zeroTool := c.compactZeroToolSteers
	c.steerDeferredMilestone()
	if len(p.steers) != 1 || c.compactMilestoneDeferred || c.compactZeroToolSteers != zeroTool {
		t.Fatalf("re-run past hard: steers=%d deferred=%v zeroTool=%d", len(p.steers), c.compactMilestoneDeferred, c.compactZeroToolSteers)
	}
	// Control for the rejected re-run path: a boundary evaluation here repeats
	// the hard steer.
	c.steerCompaction(true)
	if len(p.steers) != 2 {
		t.Fatalf("control: boundary evaluation past hard sent %d steers, want a repeat", len(p.steers))
	}
}

// TestStageCompactionNudgeWorkerBandGate: the settle-time advisory is skipped
// only for a worker that already received a mid-turn milestone steer in the
// segment. A steer-capable external worker with none still stages it as a
// standalone turn; durable workers stage it for the next input; leads are
// unaffected by the worker band.
func TestStageCompactionNudgeWorkerBandGate(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		backend string
		lead    bool
		proc    Process
		band    int
		staged  bool
	}{
		{"steer-capable worker without a mid-turn steer", BackendAgy, false, fakeSteerProc{&fakeProc{}}, 0, true},
		{"steer-capable worker after a mid-turn steer", BackendAgy, false, fakeSteerProc{&fakeProc{}}, 1, false},
		{"durable worker without a mid-turn steer", BackendWerk, false, &fakeProc{}, 0, true},
		{"durable worker after a mid-turn steer", BackendWerk, false, &fakeProc{}, 1, false},
		{"lead ignores the worker band", BackendAgy, true, fakeSteerProc{&fakeProc{}}, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := &conv{
				r:    NewRunner(Options{Backends: BuiltinBackendRegistrations()}),
				rec:  Record{Backend: tc.backend, Lead: tc.lead, WSKey: "k-band-gate"},
				proc: tc.proc,
			}
			c.loadCompaction()
			if !tc.lead && tc.backend == BackendAgy && !c.allowsCompactionSteer() {
				t.Fatal("fixture worker must be steer-capable")
			}
			tok := int64(215_000)
			c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tok, Window: 1_000_000}})
			c.compactWorkerBand = tc.band
			c.stageCompactionNudge(c.compactHard.Point(c.compactWindow))
			if got := c.compactNudge.text != ""; got != tc.staged {
				t.Fatalf("staged = %v (%q), want %v", got, c.compactNudge.text, tc.staged)
			}
			if tc.staged && tc.backend == BackendWerk && c.compactNudge.standalone {
				t.Fatalf("durable worker staged a standalone wake: %+v", c.compactNudge)
			}
			if tc.staged && tc.backend == BackendAgy && c.compactUnsupported() == "" && !c.compactNudge.standalone {
				t.Fatalf("external session staged no standalone turn: %+v", c.compactNudge)
			}
		})
	}
}

func TestDurableWerkWorkerCompactionGuidanceIncludesSummaryAndReread(t *testing.T) {
	t.Parallel()
	c := &conv{
		r:    NewRunner(Options{Backends: BuiltinBackendRegistrations()}),
		rec:  Record{Backend: BackendWerk, Lead: false, WSKey: "k-werk-worker"},
		proc: &fakeProc{},
		turn: true,
	}
	c.loadCompaction()
	if !c.workerAcceptsCompactionSummary() {
		t.Fatal("durable Werk worker should accept summary + reread")
	}
	if hint := c.workerCompactCallHint(); !strings.Contains(hint, "ws/compact") || strings.Contains(hint, "agenda.set") || strings.Contains(hint, "agenda.clear") || strings.Contains(hint, "lead_summary") || strings.Contains(hint, "agenda_updates") {
		t.Fatalf("Werk workerCompactCallHint unexpected guidance: %q", hint)
	}
	tok := int64(210_000)
	c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tok, Window: 1_000_000}})
	if hardText := c.workerHardSteerText(500_000); !strings.Contains(hardText, "ws/compact") || !strings.Contains(hardText, "STOP") || strings.Contains(hardText, "agenda.set") || strings.Contains(hardText, "agenda.clear") || strings.Contains(hardText, "lead_summary") || strings.Contains(hardText, "agenda_updates") {
		t.Fatalf("Werk workerHardSteerText unexpected guidance: %q", hardText)
	}
	c.stageCompactionNudge(500_000)
	if !strings.Contains(c.compactNudge.text, "ws/compact") || strings.Contains(c.compactNudge.text, "agenda.set") || strings.Contains(c.compactNudge.text, "agenda.clear") || strings.Contains(c.compactNudge.text, "lead_summary") || strings.Contains(c.compactNudge.text, "agenda_updates") {
		t.Fatalf("Werk settle-time compaction nudge = %q, want ws/compact without agenda.set", c.compactNudge.text)
	}
}

func TestStageCompactionNudgePercentageBasis(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                 string
		lead                 bool
		window, hard, tokens float64
		usage, advisory      string
	}{
		{"lead hard point", true, 1000000, 300000, 240000, "(80%)", "(67%)"},
		{"unresolved infinity", true, 1000000, math.Inf(1), 200000, "(20%)", "(20%)"},
		{"unresolved zero", true, 1000000, 0, 200000, "(20%)", "(20%)"},
		{"unresolved NaN", true, 1000000, math.NaN(), 200000, "(20%)", "(20%)"},
		{"worker hard point", false, 1000000, 500000, 210000, "(42%)", "(40%)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &conv{r: NewRunner(Options{}), rec: Record{Lead: tc.lead}}
			c.loadCompaction()
			c.compactWindow, c.compactTokens = tc.window, tc.tokens
			c.stageCompactionNudge(tc.hard)
			text := c.compactNudge.text
			if !strings.Contains(text, tc.usage+"; advisory point") || !strings.Contains(text, tc.advisory+".") {
				t.Fatalf("nudge = %q, want usage %s and advisory %s", text, tc.usage, tc.advisory)
			}
		})
	}
	// No known window or hard point must never format a division by zero.
	c := &conv{r: NewRunner(Options{}), rec: Record{Lead: true}, compactAdvisoryEnabled: true, compactTokens: math.Inf(1)}
	c.stageCompactionNudge(0)
	if strings.Contains(c.compactNudge.text, "NaN%") || strings.Contains(c.compactNudge.text, "Inf%") {
		t.Fatal(c.compactNudge.text)
	}
}

func TestWorkerMilestoneLateThresholdAndWording(t *testing.T) {
	t.Parallel()
	newWorker := func(perm PermissionLevel) *conv {
		c := &conv{
			r:                     NewRunner(Options{Backends: BuiltinBackendRegistrations()}),
			rec:                   Record{Backend: BackendAgy, Lead: false, WSKey: "k-milestone"},
			proc:                  fakeSteerProc{&fakeProc{}},
			turn:                  true,
			workerPermissionLevel: perm,
		}
		c.loadCompaction()
		return c
	}

	t.Run("three_band_200k_window", func(t *testing.T) {
		c := newWorker(PermissionWorkdirWrite)
		bands := c.workerCompactionBands(200_000)
		if len(bands) != 3 {
			t.Fatalf("200k bands = %v, want 3 bands", bands)
		}
		soft, hard := c.compactAdvisory.Point(200_000), c.compactHard.Point(200_000)

		c.compactTokens = bands[0] + 100
		band1 := c.workerMilestoneSteerText(soft, hard, 1, bands)
		if !strings.Contains(band1, "Continue if you are close to finishing") || strings.Contains(band1, "Finish only the current atomic step") {
			t.Fatalf("band 1 should stay gentle: %q", band1)
		}

		c.compactTokens = bands[1] + 100
		band2 := c.workerMilestoneSteerText(soft, hard, 2, bands)
		if !strings.Contains(band2, "next clean boundary") || strings.Contains(band2, "Finish only the current atomic step") {
			t.Fatalf("band 2 should stay intermediate: %q", band2)
		}

		c.compactTokens = bands[2] + 100
		band3 := c.workerMilestoneSteerText(soft, hard, 3, bands)
		for _, want := range []string{"Finish only the current atomic step", "do not start another batch of reads, edits, or other tool calls", "call ws/compact now and end your turn"} {
			if !strings.Contains(band3, want) {
				t.Fatalf("band 3 missing late firm directive %q: %q", want, band3)
			}
		}
		if strings.Contains(band3, "agenda.set") || strings.Contains(band3, "agenda.clear") {
			t.Fatalf("band 3 contains agenda pre-save: %q", band3)
		}
	})

	t.Run("wider_6_band_hits_late_at_two_thirds_before_final", func(t *testing.T) {
		c := newWorker(PermissionWorkdirWrite)
		bands := c.workerCompactionBands(1_000_000)
		if len(bands) != 6 {
			t.Fatalf("1M bands = %v, want 6 bands", bands)
		}
		soft, hard := c.compactAdvisory.Point(1_000_000), c.compactHard.Point(1_000_000)

		c.compactTokens = bands[3] + 100 // 350k, progress = 0.5
		band4 := c.workerMilestoneSteerText(soft, hard, 4, bands)
		if !strings.Contains(band4, "next clean boundary") || strings.Contains(band4, "Finish only the current atomic step") {
			t.Fatalf("band 4 (0.5 progress) should not escalate early: %q", band4)
		}

		c.compactTokens = bands[4] + 100 // 400k, progress = 2/3 (band 5 of 6)
		band5 := c.workerMilestoneSteerText(soft, hard, 5, bands)
		for _, want := range []string{"checkpoint 5/6", "Finish only the current atomic step", "do not start another batch of reads, edits, or other tool calls", "call ws/compact now"} {
			if !strings.Contains(band5, want) {
				t.Fatalf("band 5 (2/3 progress) missing late firm directive %q: %q", want, band5)
			}
		}
	})

	t.Run("read_only_late_milestone_trims_escape_hatch", func(t *testing.T) {
		c := newWorker(PermissionReadOnly)
		bands := c.workerCompactionBands(1_000_000)
		if len(bands) != 6 {
			t.Fatalf("1M bands = %v, want 6 bands", bands)
		}
		soft, hard := c.compactAdvisory.Point(1_000_000), c.compactHard.Point(1_000_000)
		c.compactTokens = bands[4] + 100
		lateRO := c.workerMilestoneSteerText(soft, hard, 5, bands)
		for _, want := range []string{"Finish only the current atomic step", "do not start another batch of reads or tool calls", "Only finish your report if all gathering is already complete and only the final answer remains; otherwise call ws/compact now and end your turn"} {
			if !strings.Contains(lateRO, want) {
				t.Fatalf("read-only late milestone missing %q: %q", want, lateRO)
			}
		}
		if strings.Contains(lateRO, "put resume state in your report") || strings.Contains(lateRO, "agenda.set") || strings.Contains(lateRO, "agenda.clear") {
			t.Fatalf("read-only late milestone kept permissive escape or agenda hint: %q", lateRO)
		}
	})
}

func TestCompactionSteerImperativeHardWordingAndAgendaRemoval(t *testing.T) {
	t.Parallel()
	assertNoLegacyPhrases := func(label, text string) {
		t.Helper()
		for _, banned := range []string{"agenda.set", "agenda.clear", "Stop exploring", "stop exploring", "Wrap up the current step", "Prefer finishing"} {
			if strings.Contains(text, banned) {
				t.Fatalf("%s unexpectedly contains %q: %q", label, banned, text)
			}
		}
	}

	for _, perm := range []PermissionLevel{PermissionWorkdirWrite, PermissionReadOnly} {
		p := fakeSteerProc{&fakeProc{}}
		c := &conv{
			r:                      NewRunner(Options{Backends: BuiltinBackendRegistrations()}),
			rec:                    Record{Backend: BackendClaude, Lead: false, WSKey: "k-hard-worker"},
			proc:                   p,
			turn:                   true,
			workerPermissionLevel:  perm,
			compactAdvisory:        wsconfig.Threshold{Tokens: 200_000},
			compactHard:            wsconfig.Threshold{Tokens: 500_000},
			compactAdvisoryEnabled: true,
		}
		tok := int64(520_000)
		c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tok, Window: 1_000_000}})
		c.steerCompaction(false)
		c.steerCompaction(true)
		if len(p.steers) != 2 {
			t.Fatalf("%s expected first + repeat hard steers, got %d: %q", perm, len(p.steers), p.steers)
		}
		first, repeat := p.steers[0], p.steers[1]
		assertNoLegacyPhrases("workerHardSteer/"+string(perm), first)
		assertNoLegacyPhrases("workerRepeatHardSteer/"+string(perm), repeat)
		for _, want := range []string{"STOP starting any new reads", "ws/compact", "end your turn immediately", "120%", "two more model steps"} {
			if !strings.Contains(first, want) {
				t.Fatalf("worker first hard steer (%s) missing %q: %q", perm, want, first)
			}
		}
		if perm == PermissionReadOnly && !strings.Contains(first, "already-ready report") {
			t.Fatalf("read-only worker hard steer missing trimmed report clause: %q", first)
		}
		for _, want := range []string{"Hard 500k, +4% (520k).", "STOP starting any new reads, edits, or other tool calls", "end your turn immediately", "120%", "two more model steps"} {
			if !strings.Contains(repeat, want) {
				t.Fatalf("repeat hard steer (%s) missing %q: %q", perm, want, repeat)
			}
		}
	}

	leadProc := fakeSteerProc{&fakeProc{}}
	lead := &conv{
		r:                      NewRunner(Options{Backends: BuiltinBackendRegistrations()}),
		rec:                    Record{Backend: BackendClaude, Lead: true, WSKey: "k-hard-lead"},
		proc:                   leadProc,
		turn:                   true,
		compactAdvisory:        wsconfig.Threshold{Tokens: 200_000},
		compactHard:            wsconfig.Threshold{Tokens: 300_000},
		compactAdvisoryEnabled: true,
	}
	tok := int64(315_000)
	lead.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tok, Window: 1_000_000}})
	lead.steerCompaction(false)
	if len(leadProc.steers) != 1 {
		t.Fatalf("lead hard steer count = %d, want 1", len(leadProc.steers))
	}
	assertNoLegacyPhrases("leadHardSteer", leadProc.steers[0])
	for _, want := range []string{"STOP starting any new reads, edits, or other tool calls.", "Call ws/compact now.", "End your turn immediately", "120%", "two more model steps"} {
		if !strings.Contains(leadProc.steers[0], want) {
			t.Fatalf("lead first hard steer missing %q: %q", want, leadProc.steers[0])
		}
	}
}

func TestNativeCompactionAgendaFallbacksPinned(t *testing.T) {
	t.Parallel()
	// Backend with no NativeCompaction and no ws-managed mode -> compactUnsupported() != "".
	reg := BackendRegistration{}
	r := NewRunner(Options{Backends: map[string]BackendRegistration{"unsupported-native": reg}})

	lead := &conv{
		r:                      r,
		rec:                    Record{Backend: "unsupported-native", Lead: true, WSKey: "k-native-lead"},
		compactAdvisory:        wsconfig.Threshold{Tokens: 70_000},
		compactHard:            wsconfig.Threshold{Tokens: 80_000},
		compactAdvisoryEnabled: true,
		compactTokens:          72_000,
		compactWindow:          100_000,
	}
	if lead.compactUnsupported() == "" {
		t.Fatal("fixture expected compactUnsupported() != empty")
	}
	if got := lead.compactionStateInstruction(); got != "Save the state needed to resume in your agenda." {
		t.Fatalf("lead native fallback compactionStateInstruction = %q", got)
	}
	lead.stageCompactionNudge(80_000)
	if want := "Write durable state to your agenda before compacting. No summary prose is requested."; !strings.HasSuffix(lead.compactNudge.text, want) {
		t.Fatalf("native fallback stageCompactionNudge = %q, want suffix %q", lead.compactNudge.text, want)
	}

	roWorker := &conv{
		r:                     r,
		rec:                   Record{Backend: "unsupported-native", Lead: false, WSKey: "k-native-ro"},
		workerPermissionLevel: PermissionReadOnly,
	}
	if got := roWorker.compactionStateInstruction(); got != "Put the state needed to resume in your report." {
		t.Fatalf("read-only fallback compactionStateInstruction = %q", got)
	}
}
