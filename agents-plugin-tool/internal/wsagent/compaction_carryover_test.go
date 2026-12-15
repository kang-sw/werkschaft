package wsagent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

func newCarryoverWSFixture(t *testing.T, auditRoot string) (*leadHarness, *wsauditstore.Store) {
	t.Helper()
	h := newLeadHarness(t)
	builtin := BuiltinBackendRegistrations()[BackendClaude]
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog = builtin.Catalog
	reg.NativeCompaction = builtin.NativeCompaction
	reg.Profiles = builtin.Profiles
	h.opts.Backends[BackendClaude] = reg
	if auditRoot == "" {
		auditRoot = filepath.Join(t.TempDir(), "audit")
	}
	store, err := wsauditstore.Open(wsauditstore.Options{Root: auditRoot, SweepInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	h.opts.AuditSink = store
	h.opts.RestoreBundle = func(_, _, _ string, cause RestoreCause, _ []AgentChild) (string, error) {
		return "## Hosted Session Restore\n\n(cause=" + string(cause) + ")\n", nil
	}
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemCompactionLeadMode+"."+BackendClaude, wsconfig.CompactionModeWS, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	h.start()
	return h, store
}

func waitHolderSwap(t *testing.T, h *leadHarness, id, prevHolder string) string {
	t.Helper()
	var next string
	eventually(t, "replacement holder "+prevHolder, func() bool {
		rec := h.record(id)
		next = rec.HolderID
		return next != "" && next != prevHolder
	})
	h.quiesce(id)
	return next
}

func waitFirstInput(t *testing.T, h *leadHarness, holder string) string {
	t.Helper()
	var out string
	eventually(t, "holder checkpoint input "+holder, func() bool {
		inputs := h.userInputs(holder)
		if len(inputs) == 0 {
			return false
		}
		out = inputs[0]
		return true
	})
	return out
}

func TestCompactionCarryoverExplicitSummaryAcrossThreeRapidCompactions(t *testing.T) {
	h, store := newCarryoverWSFixture(t, "")
	id, h1 := h.runLead("turn-1: establish API boundary")
	h.holders.out(h1,
		stateLine(HarnessRunning),
		initLine("sid-1", "auto"),
		replyLine("u1", "reply-1: API boundary confirmed"),
		resultLine(),
		stateLine(HarnessIdle),
	)
	h.idle(id)

	rec := h.record(id)
	resume := true
	d1 := wscompact.NewLeadDraft()
	d1.Prose[0], d1.Has[0] = "Prefer concise replies.", true
	d1.Prose[3], d1.Has[3] = "Phase 1 rolling dialog", true
	if res := h.runner.CompactWithSummary(rec.WSKey, "", &resume, d1); res.Status != "queued" {
		t.Fatalf("compact 1 = %+v", res)
	}
	h2 := waitHolderSwap(t, h, id, h1)
	cp1 := waitFirstInput(t, h, h2)
	h.holders.out(h2, initLine("sid-2", "auto"), replyLine("u2", "reply-2: continuing after cut 1"), resultLine(), stateLine(HarnessIdle))
	h.idle(id)

	if _, err := h.runner.Send(id, "turn-2: add zero-delta guard"); err != nil {
		t.Fatal(err)
	}
	h.holders.out(h2, stateLine(HarnessRunning), replyLine("u3", "reply-3: guard added"), resultLine(), stateLine(HarnessIdle))
	h.idle(id)

	d2 := wscompact.NewLeadDraft()
	d2.Prose[3], d2.Has[3] = "Phase 1 after cut 2", true
	if res := h.runner.CompactWithSummary(rec.WSKey, "", &resume, d2); res.Status != "queued" {
		t.Fatalf("compact 2 = %+v", res)
	}
	h3 := waitHolderSwap(t, h, id, h2)
	_ = waitFirstInput(t, h, h3)
	h.holders.out(h3, initLine("sid-3", "auto"), replyLine("u4", "reply-4: cut 2 resumed"), resultLine(), stateLine(HarnessIdle))
	h.idle(id)

	if _, err := h.runner.Send(id, "turn-3: third rapid compaction"); err != nil {
		t.Fatal(err)
	}
	h.holders.out(h3, stateLine(HarnessRunning), replyLine("u5", "reply-5: ready for cut 3"), resultLine(), stateLine(HarnessIdle))
	h.idle(id)

	d3 := wscompact.NewLeadDraft()
	d3.Prose[4], d3.Has[4] = "Run full race suite", true
	if res := h.runner.CompactWithSummary(rec.WSKey, "", &resume, d3); res.Status != "queued" {
		t.Fatalf("compact 3 = %+v", res)
	}
	h4 := waitHolderSwap(t, h, id, h3)
	cp3 := waitFirstInput(t, h, h4)
	if err := store.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Explicit summaries carry authored prose across rapid cuts; their
	// checkpoints never replay <dialog> (transcript tools recover it).
	for _, cp := range []string{cp1, cp3} {
		if strings.Contains(cp, "<dialog>") || strings.Contains(cp, "turn-1: establish API boundary") {
			t.Errorf("explicit checkpoint replayed dialog:\n%s", cp)
		}
	}
	for _, want := range []string{
		"Prefer concise replies.",
		"Phase 1 after cut 2",
		"Run full race suite",
	} {
		if !strings.Contains(cp3, want) {
			t.Errorf("checkpoint 3 missing %q:\n%s", want, cp3)
		}
	}
	if strings.Count(cp1, "<compaction-checkpoint") != 1 || strings.Count(cp3, "<compaction-checkpoint") != 1 {
		t.Errorf("unexpected nested <compaction-checkpoint> in cp1=%d cp3=%d",
			strings.Count(cp1, "<compaction-checkpoint"), strings.Count(cp3, "<compaction-checkpoint"))
	}
}

func TestCompactionCarryoverZeroDeltaSurvivesColdDiskAuditReload(t *testing.T) {
	auditRoot := filepath.Join(t.TempDir(), "audit")
	h, store := newCarryoverWSFixture(t, auditRoot)
	if err := os.WriteFile(filepath.Join(h.root, "carry.txt"), []byte("carry-file-body\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	id, h1 := h.runLead("initial work before cold reload")
	h.holders.out(h1, stateLine(HarnessRunning), initLine("sid-1", "auto"), replyLine("u1", "saved work"), resultLine(), stateLine(HarnessIdle))
	h.idle(id)

	rec := h.record(id)
	resume := false
	d1 := wscompact.NewLeadDraft()
	d1.Prose[0], d1.Has[0] = "Always keep Korean explanations brief.", true
	d1.Prose[2], d1.Has[2] = "T0 only via Meta[compaction_summary].", true
	d1.Prose[3], d1.Has[3] = "Implementing carryover", true
	d1.Paths, d1.HasReread = []string{"carry.txt"}, true
	if res := h.runner.CompactWithSummary(rec.WSKey, "", &resume, d1); res.Status != "queued" {
		t.Fatalf("compact 1 = %+v", res)
	}
	h2 := waitHolderSwap(t, h, id, h1)
	if err := store.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen a cold wsauditstore.Store from disk (simulating daemon restart)
	// and verify zero-delta rotation skips pooled LLM and carries prose + rereads.
	coldStore, err := wsauditstore.Open(wsauditstore.Options{Root: auditRoot, SweepInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = coldStore.Close() })
	h.runner.opts.AuditSink = coldStore
	h.runner.opts.AuditViewer = coldStore
	h.runner.opts.AuditWindow = coldStore

	pool := newControlledSummaryPool()
	installPooledSummary(t, h.runner, pool)
	c := h.runner.conv(id)
	c.do(func() {
		c.summaryCache = compactionSummaryCache{
			wired:   true,
			mode:    map[string]bool{BackendClaude: true},
			targets: map[summaryTargetKey]AcquireSpec{{BackendClaude, summaryTierCeiling(c.rec.Tier)}: {Harness: BackendClaude, Model: "primary"}},
		}
	})

	// Trigger a second forced/manual zero-delta compaction right after cold reload.
	resume = true
	if res := h.runner.compactSession(rec.WSKey, "", &resume, nil, true, ""); res.Status != "queued" {
		t.Fatalf("compact 2 = %+v", res)
	}
	h3 := waitHolderSwap(t, h, id, h2)
	cp2 := waitFirstInput(t, h, h3)

	pool.mu.Lock()
	calls := len(pool.requests)
	pool.mu.Unlock()
	if calls != 0 {
		t.Fatalf("pooled summarizer ran %d times on zero-delta compaction, want 0", calls)
	}
	for _, want := range []string{
		"Always keep Korean explanations brief.",
		"T0 only via Meta[compaction_summary].",
		"Implementing carryover",
		"- carry.txt (1 line)",
	} {
		if !strings.Contains(cp2, want) {
			t.Errorf("zero-delta post-cold-reload checkpoint missing %q:\n%s", want, cp2)
		}
	}
	// Reread paths are an index only; zero-delta rotations replay no dialog.
	for _, banned := range []string{"carry-file-body", "<file path=", "<dialog>"} {
		if strings.Contains(cp2, banned) {
			t.Errorf("zero-delta post-cold-reload checkpoint contains %q:\n%s", banned, cp2)
		}
	}
}

func TestCompactionZeroDeltaSuppressionAndIdleNudgeLatch(t *testing.T) {
	t.Run("queued_auto_non_crossing_suppressed", func(t *testing.T) {
		h, store := newCarryoverWSFixture(t, "")
		id, h1 := h.runLead("work before first cut")
		h.holders.out(h1, stateLine(HarnessRunning), initLine("sid-1", "auto"), replyLine("u1", "done"), resultLine(), stateLine(HarnessIdle))
		h.idle(id)

		rec := h.record(id)
		resume := false
		d1 := wscompact.NewLeadDraft()
		d1.Prose[3], d1.Has[3] = "Finished step 1", true
		if res := h.runner.CompactWithSummary(rec.WSKey, "", &resume, d1); res.Status != "queued" {
			t.Fatalf("compact 1 = %+v", res)
		}
		h2 := waitHolderSwap(t, h, id, h1)
		if err := store.Flush(context.Background()); err != nil {
			t.Fatal(err)
		}

		c := h.runner.conv(id)
		var ringBefore, rotationsBefore, noShrinkBefore int
		compactionsBefore := h.state(id).Compactions
		c.do(func() {
			ringBefore = len(c.readRingRecords())
			rotationsBefore = c.compactTurnRotations
			noShrinkBefore = c.compactNoShrink
			c.compactAdvised = true
			c.compactPending = &compactRequest{auto: true, crossing: false, resume: false}
			c.publishCompaction(false)
			c.kick()
		})
		h.quiesce(id)

		if got := h.record(id).HolderID; got != h2 {
			t.Fatalf("holder rotated on redundant auto zero-delta compaction: got %s, want %s", got, h2)
		}
		if got := h.state(id).Compactions; got != compactionsBefore {
			t.Fatalf("compactions changed from %d to %d", compactionsBefore, got)
		}
		c.doT(t, func(failf func(string, ...any)) {
			if got := len(c.readRingRecords()); got != ringBefore {
				failf("ring grew from %d to %d on suppressed compaction", ringBefore, got)
			}
			if c.compactTurnRotations != rotationsBefore || c.compactNoShrink != noShrinkBefore {
				failf("bookkeeping mutated: rotations=%d noShrink=%d", c.compactTurnRotations, c.compactNoShrink)
			}
			if !c.compactAdvised {
				failf("advisory latch was unexpectedly cleared")
			}
			if c.compactPending != nil || c.compacting {
				failf("pending=%v compacting=%v after suppression", c.compactPending, c.compacting)
			}
		})
	})

	t.Run("idle_nudge_zero_delta_suppressed_and_hard_cap_unblocked", func(t *testing.T) {
		h, _ := newCarryoverWSFixture(t, "")
		id, h1 := h.runLead("work before cut")
		h.holders.out(h1, stateLine(HarnessRunning), initLine("sid-1", "auto"), replyLine("u1", "ok"), resultLine(), stateLine(HarnessIdle))
		h.idle(id)

		c := h.runner.conv(id)
		hardThresh, err := wsconfig.ParseThreshold("90%")
		if err != nil {
			t.Fatal(err)
		}
		// Append a clean RingCompact cut with zero post-cut delta.
		c.doT(t, func(failf func(string, ...any)) {
			if err := wslive.AppendRing(filepath.Join(c.dir, "ring"), []wslive.RingEntry{{Kind: wslive.RingCompact}}); err != nil {
				failf("append cut: %v", err)
			}
			c.compactTokens = 160_000
			c.compactWindow = 320_000
			c.compactUsageFresh = true
			c.compactHard = hardThresh
			c.idleNudge.configLoaded = true
			c.idleNudge.tokensThreshold = 100_000
			c.idleNudge.delaySeconds = 300
			c.idleNudge.snapshotValid = true
			c.idleNudge.snapshotTokens = 160_000
			c.idleNudge.snapshotWindow = 320_000
			c.idleNudge.eligibleForIdle = true
			c.idleNudge.latched = false
		})

		inputsBefore := len(h.userInputs(h1))
		c.do(func() { c.idleCompactionNudgeTimedOut() })
		h.quiesce(id)

		if got := len(h.userInputs(h1)); got != inputsBefore {
			t.Fatalf("idle nudge woke process on zero post-cut delta: inputs %d -> %d", inputsBefore, got)
		}
		c.doT(t, func(failf func(string, ...any)) {
			if !c.idleNudge.latched || c.idleNudge.eligibleForIdle {
				failf("expected latched=true eligibleForIdle=false, got %+v", c.idleNudge)
			}
		})

		// Later crossing hard cap MUST still escalate cleanly even while idleNudge is latched.
		c.do(func() {
			c.compactTokens = 300_000
			c.compactPending = &compactRequest{auto: true, crossing: true, resume: true}
			c.publishCompaction(false)
			c.kick()
		})
		h2 := waitHolderSwap(t, h, id, h1)
		if h2 == h1 {
			t.Fatal("hard-cap escalation was blocked by idleNudge latch")
		}
	})
}

func TestCompactionPartialLeadDraftOverlayAndRereadLifetime(t *testing.T) {
	h, store := newCarryoverWSFixture(t, "")
	if err := os.WriteFile(filepath.Join(h.root, "sticky.txt"), []byte("sticky-reread-content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	id, h1 := h.runLead("start task")
	h.holders.out(h1, stateLine(HarnessRunning), initLine("sid-1", "auto"), replyLine("u1", "started"), resultLine(), stateLine(HarnessIdle))
	h.idle(id)

	rec := h.record(id)
	resume := true
	d1 := wscompact.NewLeadDraft()
	d1.Prose[0], d1.Has[0] = "Prefer Go table tests.", true
	d1.Prose[1], d1.Has[1] = "Run -race on touched packages.", true
	d1.Prose[2], d1.Has[2] = "Keep Meta T0.", true
	d1.Prose[3], d1.Has[3] = "Step 1", true
	d1.Prose[4], d1.Has[4] = "Step 2", true
	d1.Prose[5], d1.Has[5] = "Upbeat rapport", true
	d1.Paths, d1.HasReread = []string{"sticky.txt"}, true
	if res := h.runner.CompactWithSummary(rec.WSKey, "", &resume, d1); res.Status != "queued" {
		t.Fatalf("compact 1 = %+v", res)
	}
	h2 := waitHolderSwap(t, h, id, h1)
	_ = waitFirstInput(t, h, h2)
	h.holders.out(h2, initLine("sid-2", "auto"), resultLine(), stateLine(HarnessIdle))
	h.idle(id)
	if err := store.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Zero-delta partial overlay: update current_work, clear mood_rapport (""), omit reread -> sticky + reread preserved.
	d2 := wscompact.NewLeadDraft()
	d2.Prose[3], d2.Has[3] = "Step 1 refined", true
	d2.Prose[5], d2.Has[5] = "", true
	if res := h.runner.CompactWithSummary(rec.WSKey, "", &resume, d2); res.Status != "queued" {
		t.Fatalf("compact 2 = %+v", res)
	}
	h3 := waitHolderSwap(t, h, id, h2)
	cp2 := waitFirstInput(t, h, h3)
	h.holders.out(h3, initLine("sid-3", "auto"), resultLine(), stateLine(HarnessIdle))
	h.idle(id)
	if err := store.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"Prefer Go table tests.", "Run -race on touched packages.", "Keep Meta T0.", "Step 1 refined", "Step 2", "- sticky.txt (1 line)"} {
		if !strings.Contains(cp2, want) {
			t.Errorf("zero-delta partial overlay checkpoint missing %q:\n%s", want, cp2)
		}
	}
	if strings.Contains(cp2, "sticky-reread-content") {
		t.Errorf("reread index inlined a file body:\n%s", cp2)
	}
	if strings.Contains(cp2, "Upbeat rapport") {
		t.Errorf("explicitly cleared mood_rapport leaked into cp2:\n%s", cp2)
	}

	// Real delta turn -> partial 3-field draft (like worker nudge) preserves sticky prose, strips prior reread.
	if _, err := h.runner.Send(id, "new turn with real delta"); err != nil {
		t.Fatal(err)
	}
	h.holders.out(h3, stateLine(HarnessRunning), replyLine("u2", "real delta reply"), resultLine(), stateLine(HarnessIdle))
	h.idle(id)

	d3 := wscompact.NewLeadDraft()
	d3.Prose[3], d3.Has[3] = "Step 3 after delta", true
	d3.Prose[4], d3.Has[4] = "Verify all tests", true
	d3.Prose[6], d3.Has[6] = "Edge case noted", true
	if res := h.runner.CompactWithSummary(rec.WSKey, "", &resume, d3); res.Status != "queued" {
		t.Fatalf("compact 3 = %+v", res)
	}
	h4 := waitHolderSwap(t, h, id, h3)
	cp3 := waitFirstInput(t, h, h4)

	for _, want := range []string{"Prefer Go table tests.", "Run -race on touched packages.", "Keep Meta T0.", "Step 3 after delta", "Verify all tests", "Edge case noted"} {
		if !strings.Contains(cp3, want) {
			t.Errorf("delta partial overlay checkpoint missing %q:\n%s", want, cp3)
		}
	}
	if strings.Contains(cp3, "sticky-reread-content") || strings.Contains(cp3, "sticky.txt") {
		t.Errorf("prior reread should be single-shot (stripped on hasDelta), leaked into cp3:\n%s", cp3)
	}
}

func TestCompactionZeroDeltaManualSlashCompactBypassesStage1WithoutPool(t *testing.T) {
	h, store := newCarryoverWSFixture(t, "")
	id, h1 := h.runLead("initial work")
	h.holders.out(h1, stateLine(HarnessRunning), initLine("sid-1", "auto"), replyLine("u1", "reply"), resultLine(), stateLine(HarnessIdle))
	h.idle(id)

	rec := h.record(id)
	resume := false
	d1 := wscompact.NewLeadDraft()
	d1.Prose[0], d1.Has[0] = "Zero-delta slash compact carryover", true
	if res := h.runner.CompactWithSummary(rec.WSKey, "", &resume, d1); res.Status != "queued" {
		t.Fatalf("compact 1 = %+v", res)
	}
	h2 := waitHolderSwap(t, h, id, h1)
	if err := store.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Pooled summary is disabled; user sends manual /compact command with 0 post-cut delta.
	c := h.runner.conv(id)
	c.doT(t, func(failf func(string, ...any)) {
		if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Command: &wsinbox.Command{Name: "compact"}}, time.Now()); err != nil {
			failf("send /compact: %v", err)
		}
		c.kick()
	})
	h3 := waitHolderSwap(t, h, id, h2)
	// Confirm h2 did NOT receive a Stage 1 LLM prompt or native /compact command.
	for _, in := range h.userInputs(h2) {
		if strings.Contains(in, "Call ws/compact with your summary") || in == "/compact" {
			t.Fatalf("zero-delta /compact unexpectedly ran Stage 1 or native /compact on h2: %q", in)
		}
	}
	// Wake h3 with a prompt to inspect the carried checkpoint.
	if _, err := h.runner.Send(id, "after manual compact"); err != nil {
		t.Fatal(err)
	}
	cp := waitFirstInput(t, h, h3)
	if !strings.Contains(cp, "Zero-delta slash compact carryover") {
		t.Errorf("manual /compact lost prior summary:\n%s", cp)
	}
	// Zero-delta rotations carry the prior summary, never a replayed dialog.
	if strings.Contains(cp, "<dialog>") {
		t.Errorf("manual zero-delta /compact replayed dialog:\n%s", cp)
	}
}

func TestCompactionZeroDeltaPreservesSummaryAcrossPersonaRefreshAndHarnessSwitch(t *testing.T) {
	h := newLeadHarness(t)
	h.opts.AccountSlots, _ = compactionSlotRegistry(t, BackendClaude)
	builtin := BuiltinBackendRegistrations()[BackendClaude]
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog = builtin.Catalog
	reg.NativeCompaction = builtin.NativeCompaction
	reg.Profiles = builtin.Profiles
	h.opts.Backends[BackendClaude] = reg
	codexReg := BuiltinBackendRegistrations()[BackendCodex]
	codexReg.Backend = reg.Backend
	h.opts.Backends[BackendCodex] = codexReg
	auditRoot := filepath.Join(t.TempDir(), "audit")
	store, err := wsauditstore.Open(wsauditstore.Options{Root: auditRoot, SweepInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	h.opts.AuditSink = store
	h.opts.RestoreBundle = func(_, _, _ string, cause RestoreCause, _ []AgentChild) (string, error) {
		return "## Hosted Session Restore\n\n(cause=" + string(cause) + ")\n", nil
	}
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemCompactionLeadMode+"."+BackendClaude, wsconfig.CompactionModeWS, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	h.start()

	id, h1 := h.runLead("persona and switch base work")
	h.holders.out(h1, stateLine(HarnessRunning), initLine("sid-1", "auto"), replyLine("u1", "base reply"), resultLine(), stateLine(HarnessIdle))
	h.idle(id)

	rec := h.record(id)
	resume := false
	d1 := wscompact.NewLeadDraft()
	d1.Prose[0], d1.Has[0] = "Sticky preference across refresh and switch.", true
	d1.Prose[2], d1.Has[2] = "Unrecorded architecture decision.", true
	if res := h.runner.CompactWithSummary(rec.WSKey, "", &resume, d1); res.Status != "queued" {
		t.Fatalf("compact 1 = %+v", res)
	}
	h2 := waitHolderSwap(t, h, id, h1)
	if err := store.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}

	// 1. Persona refresh with 0 delta (promptRefresh=true, rotate=true, lead=nil).
	c := h.runner.conv(id)
	c.do(func() {
		c.compactPending = &compactRequest{resume: true, promptRefresh: true, forceRotate: true, rotate: true, triggerPath: "persona_refresh"}
		c.publishCompaction(false)
		c.kick()
	})
	h3 := waitHolderSwap(t, h, id, h2)
	cpRefresh := waitFirstInput(t, h, h3)
	h.holders.out(h3, initLine("sid-3", "auto"), resultLine(), stateLine(HarnessIdle))
	h.idle(id)
	if err := store.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Sticky preference across refresh and switch.", "Unrecorded architecture decision."} {
		if !strings.Contains(cpRefresh, want) {
			t.Errorf("persona refresh lost %q:\n%s", want, cpRefresh)
		}
	}
	if strings.Contains(cpRefresh, "<dialog>") {
		t.Errorf("zero-delta persona refresh replayed dialog:\n%s", cpRefresh)
	}

	// 2. Manual compaction with a queued slot and no new dialog.
	if _, err := h.runner.QueueConversationAccountSlot(id, "slot-next"); err != nil {
		t.Fatal(err)
	}
	if res := h.runner.Compact(rec.WSKey, "", nil); res.Status != "queued" {
		t.Fatalf("compact on queued slot = %+v", res)
	}
	hSlot := waitHolderSwap(t, h, id, h3)
	if slot := h.record(id).AccountSlotID; slot != "slot-next" {
		t.Fatalf("compaction used slot %q", slot)
	}
	cpSlot := waitFirstInput(t, h, hSlot)
	h.holders.out(hSlot, initLine("sid-3b", "auto"), resultLine(), stateLine(HarnessIdle))
	h.idle(id)
	if err := store.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Sticky preference across refresh and switch.", "Unrecorded architecture decision."} {
		if !strings.Contains(cpSlot, want) {
			t.Errorf("account-slot switch lost %q:\n%s", want, cpSlot)
		}
	}
	if strings.Contains(cpSlot, "<dialog>") {
		t.Errorf("zero-delta account-slot switch replayed dialog:\n%s", cpSlot)
	}

	// 3. Harness switch with 0 delta (using switchTestEnv with real audit store).
	env := newSwitchTestEnv(t, nil)
	switchStore, err := wsauditstore.Open(wsauditstore.Options{Root: filepath.Join(t.TempDir(), "switch-audit"), SweepInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = switchStore.Close() })
	env.runner.opts.AuditSink = switchStore
	env.runner.opts.AuditViewer = switchStore
	env.runner.opts.AuditWindow = switchStore
	st := env.createLead(BackendClaude, LeadOptions{})
	env.sendAndSettle(st.ID, "switch base prompt", env.claude, "sw-sid-1")
	switchRec := env.runner.conv(st.ID).record()
	dSwitch := wscompact.NewLeadDraft()
	dSwitch.Prose[0], dSwitch.Has[0] = "Sticky preference across harness switch.", true
	dSwitch.Prose[2], dSwitch.Has[2] = "Unrecorded architecture decision.", true
	if res := env.runner.CompactWithSummary(switchRec.WSKey, "", &resume, dSwitch); res.Status != "queued" {
		t.Fatalf("switch pre-compact = %+v", res)
	}
	waitWSCompact(t, "pre-switch compaction rotated", func() bool {
		starts, _, _ := env.claude.snapshot()
		_, events := env.claude.latest().audits()
		return len(starts) >= 2 && len(events) >= 1
	})
	// Forward mock wsCompactProc's committed audit checkpoint into switchStore
	// (real streamProcess commits directly to the configured wsauditstore.Store).
	_, committed := env.claude.latest().audits()
	for i, ev := range committed {
		if ev.Seq == 0 {
			ev.Seq = uint64(i + 1)
		}
		if err := switchStore.Append(context.Background(), ev); err != nil {
			t.Fatal(err)
		}
	}
	if err := switchStore.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := env.runner.SwitchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: BackendCodex}); err != nil {
		t.Fatalf("SwitchHarness: %v", err)
	}
	waitWSCompact(t, "codex replacement started", func() bool {
		return env.codex.latest() != nil
	})
	if _, err := env.runner.Send(st.ID, "post-switch check"); err != nil {
		t.Fatal(err)
	}
	var cpSwitch string
	waitWSCompact(t, "codex received carried checkpoint", func() bool {
		sends, _ := env.codex.latest().sent()
		if len(sends) == 0 {
			return false
		}
		cpSwitch = sends[0]
		return true
	})
	for _, want := range []string{"Sticky preference across harness switch.", "Unrecorded architecture decision."} {
		if !strings.Contains(cpSwitch, want) {
			t.Errorf("harness switch lost %q:\n%s", want, cpSwitch)
		}
	}
	if strings.Contains(cpSwitch, "<dialog>") {
		t.Errorf("zero-delta harness switch replayed dialog:\n%s", cpSwitch)
	}
}

func TestCompanionHandoffCarryPreservesPriorSummaryAndRollingDialog(t *testing.T) {
	t.Parallel()
	auditRoot := filepath.Join(t.TempDir(), "audit")
	store, err := wsauditstore.Open(wsauditstore.Options{Root: auditRoot, SweepInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	r := carryRunner(t, "a", "b")
	r.opts.AuditSink = store
	r.opts.AuditViewer = store
	r.opts.AuditWindow = store

	// Write dialog before a RingCompact cut so rolling dialog must cross it.
	if err := wslive.AppendRing(carryRing(r, "a"), []wslive.RingEntry{
		{Kind: wslive.RingUser, Text: "pre-cut companion message"},
		{Kind: wslive.RingReply, Text: "pre-cut companion reply"},
		{Kind: wslive.RingCompact},
	}); err != nil {
		t.Fatal(err)
	}
	prior := &wscompact.LeadSummary{Prose: make([]string, len(wscompact.ProseFields()))}
	prior.Prose[0] = "Speak warmly in Korean."
	prior.Prose[2] = "Remember user's project cadence."
	prior.Prose[6] = "Old residual"
	meta, ok := wscompact.EncodeCompactionSummaryMeta(prior)
	if !ok {
		t.Fatal("EncodeCompactionSummaryMeta failed")
	}
	if err := store.Append(context.Background(), wsaudit.Envelope{
		V:       wsaudit.SchemaVersion,
		ID:      "comp-a-1",
		Seq:     1,
		At:      time.Now().UTC(),
		Session: "a",
		Harness: BackendClaude,
		Kind:    wsaudit.KindCompaction,
		Out:     "<compaction-checkpoint></compaction-checkpoint>",
		Meta:    map[string]any{wsaudit.MetaCompactionSummary: meta},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}

	cp, carry, err := r.CompanionHandoffCarry("a", "New handoff residual")
	if err != nil {
		t.Fatalf("CompanionHandoffCarry: %v", err)
	}
	for _, want := range []string{
		"Speak warmly in Korean.",
		"Remember user's project cadence.",
		"New handoff residual",
		"pre-cut companion message",
		"pre-cut companion reply",
	} {
		if !strings.Contains(cp, want) {
			t.Errorf("CompanionHandoffCarry missing %q:\n%s", want, cp)
		}
	}
	if strings.Contains(cp, "Old residual") {
		t.Errorf("non-empty residual should replace prior residual_details:\n%s", cp)
	}
	if len(carry) != 2 {
		t.Fatalf("SeedCompanionRing carry rows = %d, want 2", len(carry))
	}
	if n, err := r.SeedCompanionRing("b", carry); err != nil || n != 2 {
		t.Fatalf("SeedCompanionRing = (%d, %v), want (2, nil)", n, err)
	}
}

func TestCompactionLegacyAndOversizedEnvelopeOutFallbackAndEviction(t *testing.T) {
	t.Parallel()
	auditRoot := filepath.Join(t.TempDir(), "audit")
	store, err := wsauditstore.Open(wsauditstore.Options{Root: auditRoot, SweepInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	r := carryRunner(t, "legacy", "oversized", "empty")
	r.opts.AuditSink = store
	r.opts.AuditViewer = store
	r.opts.AuditWindow = store

	// 1. Legacy KindCompaction without Meta["compaction_summary"] -> parsed from Envelope.Out.
	legacyProse := make([]string, len(wscompact.ProseFields()))
	legacyProse[0] = "Legacy user preference."
	legacyProse[3] = "Legacy current work."
	legacyXML := wscompact.BuildCheckpoint(wscompact.CheckpointInput{
		Lead:  true,
		Prose: legacyProse,
		// Literal legacy (pre-index) deferred-only rendering.
		Rereads: "\n<rereads>\n## Required re-reads (to read first)\n- docs/plan.md\n</rereads>\n",
	})
	if err := store.Append(context.Background(), wsaudit.Envelope{
		V:       wsaudit.SchemaVersion,
		ID:      "legacy-1",
		Seq:     1,
		At:      time.Now().UTC(),
		Session: "legacy",
		Harness: BackendClaude,
		Kind:    wsaudit.KindCompaction,
		Out:     legacyXML,
		Meta:    map[string]any{"trigger": "manual"},
	}); err != nil {
		t.Fatal(err)
	}

	// 2. Oversized caller summary (> MaxSummaryMetaBytes) -> Meta omits compaction_summary, sibling Meta intact, Envelope.Out recovers verbatim.
	hugeProse := strings.TrimSpace(strings.Repeat("한국어 긴 요약 문장입니다. ", 1600))
	if len(hugeProse) <= wscompact.MaxSummaryMetaBytes {
		t.Fatalf("expected hugeProse > MaxSummaryMetaBytes, got %d", len(hugeProse))
	}
	hugeSummary := &wscompact.LeadSummary{
		Prose: make([]string, len(wscompact.ProseFields())),
		Paths: []string{"pkg/core.go"},
	}
	hugeSummary.Prose[3] = hugeProse
	if _, ok := wscompact.EncodeCompactionSummaryMeta(hugeSummary); ok {
		t.Fatal("oversized summary should omit Meta[compaction_summary]")
	}
	oversizedMeta := map[string]any{"trigger": "manual", "trigger_path": "ws_compact", "mode": "ws"}
	if encoded, ok := wscompact.EncodeCompactionSummaryMeta(hugeSummary); ok {
		oversizedMeta[wsaudit.MetaCompactionSummary] = encoded
	}
	hugeXML := wscompact.BuildCheckpoint(wscompact.CheckpointInput{
		Lead:    true,
		Prose:   hugeSummary.Prose,
		Rereads: wscompact.FormatRereadIndex([]string{"pkg/core.go"}, map[string]wscompact.LineCount{"pkg/core.go": {Lines: 1}}),
	})
	if err := store.Append(context.Background(), wsaudit.Envelope{
		V:       wsaudit.SchemaVersion,
		ID:      "oversized-1",
		Seq:     1,
		At:      time.Now().UTC(),
		Session: "oversized",
		Harness: BackendClaude,
		Kind:    wsaudit.KindCompaction,
		Out:     hugeXML,
		Meta:    oversizedMeta,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}

	gotLegacy := r.loadPriorCompactionSummary(context.Background(), "legacy")
	if gotLegacy == nil || gotLegacy.Prose[0] != "Legacy user preference." || gotLegacy.Prose[3] != "Legacy current work." || len(gotLegacy.Paths) != 1 || gotLegacy.Paths[0] != "docs/plan.md" {
		t.Fatalf("legacy fallback = %+v", gotLegacy)
	}

	// Verify sibling Meta keys were NOT dropped by wsauditstore.boundMeta.
	view, err := store.View(context.Background(), "oversized")
	if err != nil || len(view.Events) != 1 {
		t.Fatalf("oversized view = (%+v, %v)", view, err)
	}
	if view.Events[0].Meta["trigger_path"] != "ws_compact" || view.Events[0].Meta["meta_truncated"] != nil {
		raw, _ := json.Marshal(view.Events[0].Meta)
		t.Fatalf("oversized sibling Meta damaged: %s", raw)
	}
	gotHuge := r.loadPriorCompactionSummary(context.Background(), "oversized")
	if gotHuge == nil || gotHuge.Prose[3] != hugeProse || len(gotHuge.Paths) != 1 || gotHuge.Paths[0] != "pkg/core.go" {
		t.Fatalf("oversized fallback failed: nil=%v len=%d paths=%v", gotHuge == nil, len(gotHuge.Prose[3]), gotHuge.Paths)
	}

	// 3. Missing/evicted history and nil audit store return nil cleanly.
	if gotEmpty := r.loadPriorCompactionSummary(context.Background(), "empty"); gotEmpty != nil {
		t.Fatalf("empty session returned %+v, want nil", gotEmpty)
	}
	r.opts.AuditSink = nil
	r.opts.AuditViewer = nil
	r.opts.AuditWindow = nil
	if gotNil := r.loadPriorCompactionSummary(context.Background(), "legacy"); gotNil != nil {
		t.Fatalf("nil audit store returned %+v, want nil", gotNil)
	}
}
