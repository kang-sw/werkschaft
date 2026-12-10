package wsagent

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestNativeFirstFallbackPreservesSessionOnShrink(t *testing.T) {
	t.Parallel()
	t.Run("forced_stage2_interrupt_preserves_session_and_resumes", func(t *testing.T) {
		h, id, holder := wsWorkerHarness(t)
		c := h.runner.conv(id)
		bt := newBatchTracker("t")
		c.do(func() {
			c.compactHard = wsconfig.Threshold{Tokens: 200_000}
			c.handle(hardUsage(250_000, 320_000))
		})
		toolBoundary(c, &bt, "a", 1)
		c.do(func() {
			if !c.compactHardInterrupt {
				t.Errorf("expected Stage 2 forced interrupt at >=120%% of hard")
				return
			}
			c.summaryReason = wslive.TurnAborted
			c.endTurn("", false)
			c.summaryReason = ""
		})
		eventually(t, "native /compact dispatched on existing holder", func() bool {
			return slices.Contains(h.userInputs(holder), "/compact")
		})
		// Native compaction succeeds and emits CompactEnd.
		h.holders.out(holder,
			`{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"auto","pre_tokens":250000}}`,
			resultLine(),
		)
		eventually(t, "resumed on the same holder after native CompactEnd", func() bool {
			for _, in := range h.userInputs(holder) {
				if strings.Contains(in, "Continue the work that was pending.") {
					return true
				}
			}
			return false
		})
		// Fresh post-compaction usage shrank below hard: session stays on the original holder.
		c.do(func() {
			c.handle(hardUsage(90_000, 320_000))
			if c.compactNativeFallback != nil {
				t.Errorf("compactNativeFallback was not cleared after verified shrink")
			}
			if c.compactPending != nil {
				t.Errorf("unexpected Stage 2 fallback queued after verified shrink: %+v", c.compactPending)
			}
			if c.compactNoShrink != 0 {
				t.Errorf("compactNoShrink = %d, want 0 after shrink", c.compactNoShrink)
			}
		})
		if gotHolder := h.holder(id); gotHolder != holder {
			t.Fatalf("holder rotated despite native shrink: %q -> %q", holder, gotHolder)
		}
	})

	t.Run("natural_turn_end_overflow_preserves_session_without_reopening", func(t *testing.T) {
		h, id, holder := wsWorkerHarness(t)
		h.holders.out(holder, `{"type":"system","subtype":"init","session_id":"worker","model":"claude-opus-5-5","permissionMode":"dontAsk","claude_code_version":"2.1.332","slash_commands":["clear","compact","context"]}`)
		h.holders.out(holder, string(usageLine(220_000, "")))
		h.holders.out(holder, resultLine())
		eventually(t, "native /compact dispatched at natural worker turn end", func() bool {
			return slices.Contains(h.userInputs(holder), "/compact")
		})
		h.holders.out(holder,
			`{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"auto","pre_tokens":220000}}`,
			resultLine(),
		)
		eventually(t, "worker idle after native compaction", func() bool {
			return h.state(id).Status == StatusIdle
		})
		if gotHolder := h.holder(id); gotHolder != holder {
			t.Fatalf("holder rotated on natural turn-end native compact: %q -> %q", holder, gotHolder)
		}
		for _, in := range h.userInputs(holder) {
			if strings.Contains(in, "Continue the work that was pending.") {
				t.Fatalf("natural worker turn-end overflow must not reopen turn (resume=false): %q", in)
			}
		}
	})
}

func TestNativeFirstFallbackEscalatesOnErrorToWorkerFallbackRotation(t *testing.T) {
	t.Parallel()
	t.Run("async_compact_failed_escalates_with_worker_fallback_summary", func(t *testing.T) {
		h, id, holder := wsWorkerHarness(t)
		editedPath := filepath.Join(h.root, "edited.go")
		if err := os.WriteFile(editedPath, []byte("package demo\n// edited before native compact error\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		c := h.runner.conv(id)
		c.do(func() {
			if err := wslive.AppendRing(filepath.Join(c.dir, "ring"), []wslive.RingEntry{{
				Kind: wslive.RingTools,
				Tools: &wslive.ToolSummary{
					Calls: 1,
					Batches: []wslive.ToolBatch{{
						Calls:    1,
						CallArgs: []wslive.ToolCallArgs{{Name: "edit_file", ArgsPreview: editedPath}},
					}},
				},
			}}); err != nil {
				t.Errorf("AppendRing: %v", err)
			}
			c.compactHard = wsconfig.Threshold{Tokens: 200_000}
			c.handle(hardUsage(250_000, 320_000))
		})
		bt := newBatchTracker("t")
		toolBoundary(c, &bt, "a", 1)
		c.do(func() {
			c.summaryReason = wslive.TurnAborted
			c.endTurn("", false)
			c.summaryReason = ""
		})
		eventually(t, "Stage 1 native /compact dispatched first", func() bool {
			return slices.Contains(h.userInputs(holder), "/compact")
		})
		// Native /compact fails -> Stage 2 escalation rotates with BuildWorkerFallbackSummary.
		c.do(func() {
			c.handle(Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: "native compact unsupported"}})
		})
		eventually(t, "Stage 2 escalated to external rotation", func() bool {
			rec, err := h.readRecord(id)
			return err == nil && rec.HolderID != "" && rec.HolderID != holder
		})
		next := h.holder(id)
		eventually(t, "resumed worker received fallback summary + reread", func() bool {
			in := h.userInputs(next)
			return len(in) >= 1 && strings.Contains(in[0], "Continue the work that was pending.")
		})
		cp := h.userInputs(next)[0]
		for _, want := range []string{"<worker-summary>", "Edited files: edited.go", `<file path="edited.go">`, "// edited before native compact error"} {
			if !strings.Contains(cp, want) {
				t.Fatalf("escalated checkpoint missing %q:\n%s", want, cp)
			}
		}
	})

	t.Run("timeout_escalates_even_after_stopping_stalled_process", func(t *testing.T) {
		h, id, holder := wsWorkerHarness(t)
		c := h.runner.conv(id)
		bt := newBatchTracker("t")
		c.do(func() {
			c.compactHard = wsconfig.Threshold{Tokens: 200_000}
			c.handle(hardUsage(250_000, 320_000))
		})
		toolBoundary(c, &bt, "a", 1)
		c.do(func() {
			c.summaryReason = wslive.TurnAborted
			c.endTurn("", false)
			c.summaryReason = ""
		})
		eventually(t, "Stage 1 native /compact dispatched", func() bool {
			return slices.Contains(h.userInputs(holder), "/compact")
		})
		c.do(func() {
			c.compactTimedOut()
		})
		eventually(t, "timeout escalated to fresh rotated holder", func() bool {
			rec, err := h.readRecord(id)
			return err == nil && rec.HolderID != "" && rec.HolderID != holder
		})
		next := h.holder(id)
		eventually(t, "resumed after timeout escalation", func() bool {
			in := h.userInputs(next)
			return len(in) >= 1 && strings.Contains(in[0], "Continue the work that was pending.")
		})
	})
}

func TestNativeFirstFallbackEscalatesOnNoShrinkToWorkerFallbackRotation(t *testing.T) {
	t.Parallel()
	h, id, holder := wsWorkerHarness(t)
	editedPath := filepath.Join(h.root, "noshrink.go")
	if err := os.WriteFile(editedPath, []byte("package demo\n// preserved across no-shrink escalation\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := h.runner.conv(id)
	c.do(func() {
		if err := wslive.AppendRing(filepath.Join(c.dir, "ring"), []wslive.RingEntry{{
			Kind: wslive.RingTools,
			Tools: &wslive.ToolSummary{
				Calls: 1,
				Batches: []wslive.ToolBatch{{
					Calls:    1,
					CallArgs: []wslive.ToolCallArgs{{Name: "edit_file", ArgsPreview: editedPath}},
				}},
			},
		}}); err != nil {
			t.Errorf("AppendRing: %v", err)
		}
		c.compactHard = wsconfig.Threshold{Tokens: 200_000}
		c.handle(hardUsage(250_000, 320_000))
	})
	bt := newBatchTracker("t")
	toolBoundary(c, &bt, "a", 1)
	c.do(func() {
		c.summaryReason = wslive.TurnAborted
		c.endTurn("", false)
		c.summaryReason = ""
	})
	eventually(t, "Stage 1 native /compact dispatched", func() bool {
		return slices.Contains(h.userInputs(holder), "/compact")
	})
	// Native compact finishes with CompactEnd and resumes on the same holder.
	h.holders.out(holder,
		`{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"auto","pre_tokens":250000}}`,
		resultLine(),
	)
	eventually(t, "continuation sent on original holder", func() bool {
		for _, in := range h.userInputs(holder) {
			if strings.Contains(in, "Continue the work that was pending.") {
				return true
			}
		}
		return false
	})
	// First post-compaction usage sample is STILL >= hard (no-shrink!).
	c.do(func() {
		c.handle(hardUsage(240_000, 320_000))
		if c.compactPending == nil || !c.compactPending.forceRotate {
			t.Errorf("expected Stage 2 forceRotate pending on no-shrink, got %+v", c.compactPending)
		}
	})
	// Next safe tool boundary interrupts the turn so Stage 2 rotation executes.
	toolBoundary(c, &bt, "b", 10)
	c.do(func() {
		if !c.compactHardInterrupt {
			t.Errorf("expected interrupt at tool boundary for pending no-shrink fallback rotation")
			return
		}
		c.summaryReason = wslive.TurnAborted
		c.endTurn("", false)
		c.summaryReason = ""
	})
	eventually(t, "no-shrink escalated to external rotation", func() bool {
		rec, err := h.readRecord(id)
		return err == nil && rec.HolderID != "" && rec.HolderID != holder
	})
	next := h.holder(id)
	eventually(t, "resumed on rotated holder with fallback summary", func() bool {
		in := h.userInputs(next)
		return len(in) >= 1 && strings.Contains(in[0], "Continue the work that was pending.")
	})
	cp := h.userInputs(next)[0]
	for _, want := range []string{"<worker-summary>", "Edited files: noshrink.go", "// preserved across no-shrink escalation"} {
		if !strings.Contains(cp, want) {
			t.Fatalf("no-shrink escalated checkpoint missing %q:\n%s", want, cp)
		}
	}
	// If even the fresh rotated session reports >= hard, compactNoShrink reaches cap (2) and halts!
	c.do(func() {
		if c.compactTurnRotations != 1 {
			t.Errorf("native + no-shrink escalation should count as 1 logical rotation, got %d", c.compactTurnRotations)
		}
		c.compactHard = wsconfig.Threshold{Tokens: 200_000}
		c.compactAwaitTurn = false
		c.handle(hardUsage(240_000, 320_000))
		if c.compactNoShrink != compactNoShrinkCap || !c.compactHardHandled {
			t.Errorf("post-escalation no-shrink did not trip cap: noShrink=%d handled=%v", c.compactNoShrink, c.compactHardHandled)
		}
	})
}

func TestNativeFirstFallbackPendingAccountSlotBypassesNativeCompact(t *testing.T) {
	t.Parallel()
	reg, _ := compactionSlotRegistry(t, BackendClaude)
	h, id, holder := compactionSlotWorker(t, reg)
	c := h.runner.conv(id)
	c.do(func() {
		c.update(func(rec *Record) { rec.PendingAccountSlotID = "slot-next" })
	})
	key := h.record(id).WSKey
	if res := h.runner.Compact(key, "", nil); res.Status != "queued" {
		t.Fatalf("Compact() = %+v, want queued", res)
	}
	h.holders.out(holder, resultLine())
	eventually(t, "pending account slot bypassed native compact and rotated", func() bool {
		rec, err := h.readRecord(id)
		return err == nil && rec.HolderID != "" && rec.HolderID != holder && rec.AccountSlotID == "slot-next" && rec.PendingAccountSlotID == ""
	})
	if slices.Contains(h.userInputs(holder), "/compact") {
		t.Fatal("pending account slot switch must bypass native /compact")
	}
}

func TestNativeFirstFallbackVoluntarySummaryStillRotatesDirectly(t *testing.T) {
	t.Parallel()
	h, id, holder := wsWorkerHarness(t)
	key := h.record(id).WSKey
	prose := make([]string, len(wscompact.ProseFields()))
	prose[3] = "Voluntary worker summary."
	prose[4] = "Continue directly after rotation."
	if res := h.runner.CompactWithSummary(key, "", nil, wscompact.DraftFromSummary(&wscompact.LeadSummary{Prose: prose})); res.Status != "queued" {
		t.Fatalf("CompactWithSummary() = %+v, want queued", res)
	}
	h.holders.out(holder, resultLine())
	eventually(t, "voluntary summary rotated directly without native /compact", func() bool {
		rec, err := h.readRecord(id)
		return err == nil && rec.HolderID != "" && rec.HolderID != holder
	})
	if slices.Contains(h.userInputs(holder), "/compact") {
		t.Fatal("voluntary ws/compact(summary) in ws mode must not send native /compact")
	}
}

func TestNativeFirstFallbackLeadStage2AndFailureEscalation(t *testing.T) {
	t.Parallel()
	h := compactionHarness(t)
	id, holder := h.runLead("work")
	c := h.runner.conv(id)
	c.do(func() {
		c.compactHard = wsconfig.Threshold{Tokens: 250_000}
		c.handle(hardUsage(265_000, 1_000_000))
		c.handle(hardUsage(305_000, 1_000_000))
	})
	bt := newBatchTracker("t")
	toolBoundary(c, &bt, "a", 1)
	c.do(func() {
		c.summaryReason = wslive.TurnAborted
		c.endTurn("", false)
		c.summaryReason = ""
	})
	eventually(t, "lead Stage 2 tried native /compact first", func() bool {
		return slices.Contains(h.userInputs(holder), "/compact")
	})
	c.do(func() {
		c.handle(Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: "native error"}})
	})
	eventually(t, "lead escalated to external rotation after native failure", func() bool {
		rec, err := h.readRecord(id)
		return err == nil && rec.HolderID != "" && rec.HolderID != holder
	})
	next := h.holder(id)
	eventually(t, "lead resumed after Stage 2 escalation", func() bool {
		in := h.userInputs(next)
		return len(in) >= 1 && strings.Contains(in[0], "Continue the work that was pending.")
	})
}

func TestClaudeWorkerCompactionSteerDecoupledFromItemSteer(t *testing.T) {
	t.Parallel()
	// 1. Catalog ItemSteer for Claude workers MUST remain GradeUnsupported.
	workerCaps := ClaudeCatalog().Resolve(RoleWorker, "2.1.327")
	if workerCaps.Grade(ItemSteer) != GradeUnsupported {
		t.Fatalf("Claude worker ItemSteer = %q, want %q", workerCaps.Grade(ItemSteer), GradeUnsupported)
	}
	if BuiltinBackendRegistrations()[BackendClaude].Lifecycle.NoWorkerCompactionSteer {
		t.Fatal("Claude must have NoWorkerCompactionSteer=false for decoupled compaction steers")
	}

	// 2. Real Claude worker receives Soft-band and Hard-Stage-1 fire-and-forget
	// steers over stream-json stdin while ItemSteer stays GradeUnsupported and
	// user/mail steersMail() stays false.
	h, id, holder := wsWorkerHarness(t)
	h.holders.out(holder, `{"type":"system","subtype":"init","session_id":"worker","model":"claude-opus-5-5","permissionMode":"dontAsk","claude_code_version":"2.1.327","slash_commands":["clear","compact","context"]}`)
	eventually(t, "claude worker caps resolved", func() bool {
		st := h.state(id)
		return st.Capabilities != nil
	})
	c := h.runner.conv(id)
	bt := newBatchTracker("t")
	c.do(func() {
		if c.caps == nil || c.caps.Grade(ItemSteer) != GradeUnsupported {
			t.Errorf("live Claude worker caps ItemSteer = %v, want GradeUnsupported", c.caps)
			return
		}
		if c.steersMail() {
			t.Errorf("Claude worker steersMail() = true, want false (ItemSteer must stay unsupported)")
		}
		c.compactAdvisory = wsconfig.Threshold{Tokens: 200_000}
		c.compactHard = wsconfig.Threshold{Tokens: 500_000}
		// Soft band 1 (210k >= 200k): fires at tool boundary.
		c.handle(hardUsage(210_000, 1_000_000))
	})
	toolBoundary(c, &bt, "soft1", 1)
	eventually(t, "Claude worker received Soft-band compaction steer", func() bool {
		for _, in := range h.userInputs(holder) {
			if strings.Contains(in, "checkpoint 1/6") && strings.Contains(in, "ws/compact with summary") {
				return true
			}
		}
		return false
	})
	c.do(func() {
		if len(c.steered) != 0 {
			t.Errorf("compaction steer entangled user/mail steer queue: %+v", c.steered)
		}
		if c.compactWorkerBand != 1 || c.compactHardSteered {
			t.Errorf("soft state: band=%d hardSteered=%v", c.compactWorkerBand, c.compactHardSteered)
		}
		// Hard Stage 1 steer (510k >= 500k).
		c.handle(hardUsage(510_000, 1_000_000))
	})
	eventually(t, "Claude worker received Hard Stage 1 compaction steer", func() bool {
		for _, in := range h.userInputs(holder) {
			if strings.Contains(in, "Hard compaction threshold reached") && strings.Contains(in, "ws/compact with summary") {
				return true
			}
		}
		return false
	})
	c.do(func() {
		if !c.compactHardSteered || c.compactHardInterrupt || len(c.steered) != 0 {
			t.Errorf("hard steer state: hardSteered=%v interrupt=%v steered=%+v", c.compactHardSteered, c.compactHardInterrupt, c.steered)
		}
	})
}

type testPipeChild struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	failErr error
}

func (c *testPipeChild) name() string { return "claude" }
func (c *testPipeChild) write(line []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failErr != nil {
		return c.failErr
	}
	_, err := c.buf.Write(line)
	return err
}
func (c *testPipeChild) kill()                {}
func (c *testPipeChild) stop(<-chan struct{}) {}

func TestClaudeProcessSteerCompactionConcurrentAndClosedPipeSafety(t *testing.T) {
	t.Parallel()
	ch := &testPipeChild{}
	sp := newStreamProcess(nil, claudeProtocol{})
	sp.child = ch
	p := claudeProcess{streamProcess: sp, lead: false}

	// Concurrent writes serialize cleanly under writeMu without interleaving JSON lines.
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := p.steerCompaction("nudge"); err != nil {
				t.Errorf("steerCompaction: %v", err)
			}
		}()
	}
	wg.Wait()
	lines := strings.Split(strings.TrimSpace(ch.buf.String()), "\n")
	if len(lines) != 16 {
		t.Fatalf("wrote %d lines, want 16", len(lines))
	}
	for i, line := range lines {
		var msg map[string]any
		if err := json.Unmarshal([]byte(line), &msg); err != nil || msg["type"] != "user" {
			t.Fatalf("line %d corrupted: %q (%v)", i, line, err)
		}
	}

	// Erroring pipe returns the write error without blocking or panicking.
	ch.mu.Lock()
	ch.failErr = errors.New("broken pipe")
	ch.mu.Unlock()
	if _, err := p.steerCompaction("after-error"); err == nil {
		t.Fatal("expected write error on broken pipe")
	}

	// Closing pipe returns io.ErrClosedPipe immediately without touching child.write.
	close(sp.closing)
	if _, err := p.steerCompaction("after-closing"); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("after closing err = %v, want io.ErrClosedPipe", err)
	}

	// Nil streamProcess does not panic.
	if _, err := (claudeProcess{}).steerCompaction("nil"); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("nil process err = %v, want io.ErrClosedPipe", err)
	}
}

func TestClaudeAutoCompactWindowBackstopCompatibility(t *testing.T) {
	t.Parallel()
	adv, err := wsconfig.ParseThreshold(wsconfig.CompactionDefaults["compaction.worker_advisory"])
	if err != nil {
		t.Fatal(err)
	}
	hard, err := wsconfig.ParseThreshold(wsconfig.CompactionDefaults["compaction.worker_hard"])
	if err != nil {
		t.Fatal(err)
	}
	env := claudeAutoCompactEnv(adv, hard)
	if env[claudeAutoCompactWindowEnv] != "625000" || env[claudeAutoCompactPctEnv] != "80" {
		t.Fatalf("claudeAutoCompactEnv = %v, want window=625000 pct=80", env)
	}
	// Against the 625k backstop window, ws thresholds resolve identically to 200k / 500k / 600k (120% <= 625k).
	const window = 625_000.0
	if got := adv.Point(window); got != 200_000 {
		t.Fatalf("soft on 625k window = %.0f, want 200000", got)
	}
	if got := hard.Point(window); got != 500_000 {
		t.Fatalf("hard on 625k window = %.0f, want 500000", got)
	}
	if stage2 := hard.Point(window) * 120 / 100; stage2 != 600_000 || stage2 > window {
		t.Fatalf("Stage 2 120%% = %.0f, want 600000 <= 625000", stage2)
	}
}

type werkDurableSteerTestProc struct {
	fakeProc
	mu     sync.Mutex
	steers []durableSteer
}

func (p *werkDurableSteerTestProc) Steer(text string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.steers = append(p.steers, durableSteer{Text: text})
	return nil
}

func (p *werkDurableSteerTestProc) submitSteer(_ string, s durableSteer) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.steers = append(p.steers, s)
	return nil
}

func TestWerkWorkerDeliversMidTurnCompactionSteersViaDurableSteerProcess(t *testing.T) {
	t.Parallel()
	if BuiltinBackendRegistrations()[BackendWerk].Lifecycle.NoWorkerCompactionSteer {
		t.Fatal("Werk must have NoWorkerCompactionSteer=false")
	}
	proc := &werkDurableSteerTestProc{}
	caps := WerkCatalog().Resolve(RoleWorker, BuiltinBackendRegistrations()[BackendWerk].Catalog.Newest)
	c := &conv{
		r:    NewRunner(Options{Backends: BuiltinBackendRegistrations()}),
		rec:  Record{Backend: BackendWerk, Lead: false, WSKey: "k-werk-steer", DurableTurn: &durableTurnInput{ID: "dt-1"}},
		proc: proc,
		caps: &caps,
		turn: true,
	}
	c.loadCompaction()
	c.compactAdvisory = wsconfig.Threshold{Tokens: 200_000}
	c.compactHard = wsconfig.Threshold{Tokens: 500_000}

	// Soft-band milestone steer via durableSteerProcess.submitSteer.
	tok := int64(210_000)
	c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tok, Window: 1_000_000}})
	c.steerCompaction(true)
	if len(proc.steers) != 1 || !strings.Contains(proc.steers[0].Text, "ws/compact with summary") || !strings.Contains(proc.steers[0].Text, "reread") {
		t.Fatalf("Werk soft steer = %+v", proc.steers)
	}
	if c.compactWorkerBand != 1 {
		t.Fatalf("compactWorkerBand = %d, want 1", c.compactWorkerBand)
	}

	// Hard Stage 1 steer via durableSteerProcess.submitSteer.
	tok = 510_000
	c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tok, Window: 1_000_000}})
	c.steerCompaction(false)
	if len(proc.steers) != 2 || !strings.Contains(proc.steers[1].Text, "Hard compaction threshold reached") || !strings.Contains(proc.steers[1].Text, "ws/compact with summary") {
		t.Fatalf("Werk hard steer = %+v", proc.steers)
	}
	if !c.compactHardSteered {
		t.Fatal("compactHardSteered not latched for Werk worker")
	}
}
