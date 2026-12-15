package wsagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type compactionRootKeys struct {
	KeyStore
	root string
}

func (k compactionRootKeys) Root(string) (string, bool) { return k.root, true }

func TestCompactionUsesTheKeysConfigRoot(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cfg := wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir(), RepoRoot: root}
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := resolver.Set("compaction.worker_hard.claude", "65%", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeRepo}); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Options{Config: cfg, Keys: compactionRootKeys{root: root}, Backends: map[string]BackendRegistration{BackendClaude: {NativeCompaction: fixtureCompaction()}}})
	c := &conv{r: r, rec: Record{Root: t.TempDir(), WSKey: "key", Backend: BackendClaude}}
	c.loadCompaction()
	if c.compactHard.Percent != 65 {
		t.Fatalf("nudge ignored the key's repo config: %+v", c.compactHard)
	}
}

func TestCompactionIsNotIdleTimeoutEligible(t *testing.T) {
	t.Parallel()
	r := NewRunner(Options{Backends: map[string]BackendRegistration{BackendClaude: {NativeCompaction: fixtureCompaction()}}})
	c := &conv{r: r, rec: Record{Backend: BackendClaude}, proc: &fakeProc{}, idleAfter: time.Hour}
	c.armIdle()
	c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart})
	if c.idle != nil || c.idleNow() {
		t.Fatal("native compaction retained its prior idle timeout")
	}
	c.armIdle()
	defer c.stopIdle()
	if c.idleNow() {
		t.Fatal("a rearmed timer may stop compaction")
	}
	c.compactCommand = true
	c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd})
	if c.idleNow() {
		t.Fatal("command response is still pending")
	}
}

func TestCompactionLegacyOptOutDoesNotGateHostedClaude(t *testing.T) {
	t.Parallel()
	cfg := wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir()}
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := resolver.Set("claude.compaction_advisory_enabled", "false", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Options{Config: cfg, Backends: map[string]BackendRegistration{BackendClaude: {Catalog: ClaudeCatalog()}}})
	c := &conv{r: r, rec: Record{Root: t.TempDir(), WSKey: "key", Backend: BackendClaude, Lead: true}}
	c.loadCompaction()
	if !c.compactAdvisoryEnabled || c.compactHard.Percent != 80 {
		t.Fatalf("opt-out affected hard compaction: enabled=%v hard=%+v", c.compactAdvisoryEnabled, c.compactHard)
	}
}

func TestCompactionDescriptors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		h                                              string
		p                                              CompactionProtocol
		lead, worker, signals, detects, promptPersists bool
	}{
		{BackendClaude, ClaudeCatalog().Compaction, true, true, true, true, true},
		{BackendClaude, *fixtureCompaction(), true, true, true, true, true},
		{BackendCodex, CodexCatalog().Compaction, true, true, true, true, false},
		{BackendAgy, AgyCatalog().Compaction, true, true, false, true, true},
	} {
		t.Run(tc.h, func(t *testing.T) {
			if tc.p.LeadCommand != tc.lead || tc.p.WorkerCommand != tc.worker || tc.p.Lifecycle != tc.signals || tc.p.DetectsLifecycle() != tc.detects {
				t.Fatal(tc.p)
			}
			if tc.p.PromptPersists != tc.promptPersists {
				t.Fatalf("appended prompt persistence = %v, want %v", tc.p.PromptPersists, tc.promptPersists)
			}
			if tc.p.LegacyKey("compaction.worker_advisory") != "" || tc.p.LegacyKey("compaction.worker_hard") != "" {
				t.Fatal("lead legacy mapped to worker")
			}
		})
	}
	agy := AgyCatalog().Compaction
	if agy.UsageDropRatio != 0.85 || agy.UsageDropMinDelta != 2000 || !agy.CommandEndConfirms {
		t.Fatalf("unexpected agy compaction descriptor: %+v", agy)
	}
}

func TestCompactionMeasuredMissingSignals(t *testing.T) {
	t.Parallel()
	for _, attempt := range []int{1, 2} {
		msgs := readCodexFixture(t, fmt.Sprintf("agy-1.5.12-compaction-probe-%d.jsonl", attempt))
		prompts := acpPrompts(msgs)
		if len(prompts) != 4 {
			t.Fatal(len(prompts))
		}
		compact := prompts[1]
		end := acpResponseAt(t, msgs, compact)
		for _, m := range msgs[compact:end] {
			if strings.Contains(acpUpdate(m), "compact") {
				t.Fatalf("a new lifecycle signal requires descriptor review: %+v", m)
			}
		}
		if !strings.Contains(acpText(msgs, prompts[2], acpResponseAt(t, msgs, prompts[2])), "COMPACT-PROMPT-715") {
			t.Fatal("appended prompt did not survive")
		}
		if r := responseTo(t, msgs, "6"); r.Error == nil || r.Error.Code != -32602 {
			t.Fatal(r.Error)
		}
		codex := readCodexFixture(t, fmt.Sprintf("codex-0.170.0-compaction-probe-%d.jsonl", attempt))
		if r := responseTo(t, codex, "3"); r.Error == nil || !strings.Contains(r.Error.Message, "invalid transport") {
			t.Fatal(r.Error)
		}
	}
}

func TestCompactionLiveNativeFixtures(t *testing.T) {
	t.Parallel()
	for _, lead := range []bool{false, true} {
		for _, name := range []string{"claude-compaction-probe.jsonl"} {
			t.Run(fmt.Sprintf("%s/lead=%v", name, lead), func(t *testing.T) {
				spec := StartSpec{}
				if lead {
					spec.Lead = &LeadSpec{}
				}
				cl := newClaudeMapper(spec)
				r := &recordedReplies{}
				counts := map[string]int{}
				for _, line := range readLeadFixture(t, name) {
					if line.in {
						continue
					}
					evs := cl.mapLine(line.raw, r)
					for _, ev := range evs {
						if ev.Live != nil && ev.Live.Kind == wslive.KindCompact {
							counts[ev.Live.Phase]++
						}
					}
				}
				end := wslive.CompactEnd
				if strings.Contains(name, "failure") {
					end = wslive.CompactFailed
				}
				if counts[wslive.CompactStart] != 1 || counts[end] != 1 {
					t.Fatal(counts)
				}
			})
		}
	}
}

func compactionHarness(t *testing.T) *leadHarness {
	h := newLeadHarness(t)
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog = ClaudeCatalog()
	h.opts.Backends[BackendClaude] = reg
	return h.start()
}

func setNativeLeadCompaction(t *testing.T, h *leadHarness) {
	t.Helper()
	if h.opts.Config.CacheHome == "" {
		h.opts.Config.CacheHome = t.TempDir()
	}
	if h.opts.Config.ConfigHome == "" {
		h.opts.Config.ConfigHome = t.TempDir()
	}
	if h.opts.Config.RepoRoot == "" {
		h.opts.Config.RepoRoot = h.root
	}
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemCompactionLeadMode, wsconfig.CompactionModeNative, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
}

func nativeCompactionHarness(t *testing.T) *leadHarness {
	t.Helper()
	h := newLeadHarness(t)
	setNativeLeadCompaction(t, h)
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog = ClaudeCatalog()
	h.opts.Backends[BackendClaude] = reg
	return h.start()
}
func compactBoundary(h *leadHarness, id, holder string) {
	h.holders.out(holder, `{"type":"system","subtype":"status","status":"compacting"}`, `{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"manual"}}`, resultLine(), stateLine(HarnessIdle))
	h.sync(id, holder)
}

func TestCompactionIdleRestoreOrderingAndResume(t *testing.T) {
	t.Parallel()
	for _, resume := range []bool{false, true} {
		t.Run(fmt.Sprint(resume), func(t *testing.T) {
			h := compactionHarness(t)
			id, holder := h.runLead("one")
			c := h.runner.conv(id)
			c.do(func() {
				c.parallelWorktree = true
				c.appendAmbient("initial epoch", false)
				c.compactionAmbientSettled(true)
			})
			key := h.record(id).WSKey
			out := h.runner.Compact(key, "", &resume)
			if out.Status != "queued" {
				t.Fatal(out)
			}
			if got := h.userInputs(holder); len(got) != 1 {
				t.Fatalf("mid-turn compact: %q", got)
			}
			h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
			eventually(t, "direct rotation at idle", func() bool {
				next := h.holder(id)
				return next != "" && next != holder
			})
			if got := h.userInputs(holder); countCompactInputs(got) != 0 {
				t.Fatalf("idle rotation unexpectedly sent native /compact: %q", got)
			}
			next := h.holder(id)
			if resume {
				eventually(t, "resumed continuation after rotation", func() bool {
					return len(h.userInputs(next)) == 1 && strings.Contains(h.userInputs(next)[0], "Context was compacted")
				})
			} else {
				h.idle(id)
				if got := h.userInputs(next); len(got) != 0 {
					t.Fatalf("resume=false rotation sent continuation: %q", got)
				}
				h.send(id, "after")
				eventually(t, "restoration before queued work", func() bool {
					got := h.userInputs(next)
					return len(got) == 1 && strings.Contains(got[0], "Context was compacted")
				})
			}
			got := h.userInputs(next)
			if !strings.Contains(got[0], ParallelWorktreeDirective) {
				t.Fatalf("compaction continuation lost epoch directive: %q", got[0])
			}
			c.do(func() {
				if nextTurn := c.appendAmbient("next turn", false); strings.Contains(nextTurn, ParallelWorktreeDirective) {
					t.Errorf("continuation did not settle epoch: %q", nextTurn)
				}
			})
			if !strings.Contains(got[0], key) || !strings.Contains(got[0], "workflow_state") {
				t.Fatal(got)
			}
			if resume && !strings.Contains(got[0], "Continue the work") {
				t.Fatal(got)
			}
			if !resume && !strings.Contains(got[0], "after") {
				t.Fatal(got)
			}
			h.runner.conv(id).do(func() {
				c := h.runner.conv(id)
				c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd})
				if c.compactNote != "" {
					t.Error("duplicate restoration")
				}
			})
		})
	}
}

func TestCompactionAutoDoesNotStartContinue(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendClaude, BackendCodex, BackendClaude} {
		t.Run(backend, func(t *testing.T) {
			var h *leadHarness
			switch backend {
			case BackendClaude:
				h = nativeCompactionHarness(t)
			case BackendCodex:
				h, _ = newCodexLeadHarness(t)
				setNativeLeadCompaction(t, h)
				h.startAt(codexSyntheticEndpoint)

			}
			probe := &restoreProbe{state: "fresh"}
			h.runner.opts.RestoreBundle = probe.render
			id := h.lead(backend, LeadOptions{}).ID
			h.send(id, "one")
			holder := h.holder(id)
			inputs := func() []string { return h.userInputs(holder) }
			switch backend {
			case BackendClaude:
				h.holders.out(holder, `{"type":"system","subtype":"status","status":"compacting"}`, `{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"auto"}}`, resultLine(), stateLine(HarnessIdle))
			case BackendCodex:
				inputs = func() []string { return codexUserInputs(h, holder) }
				h.holders.out(holder,
					`{"method":"item/started","params":{"threadId":"codex-s1","turnId":"t1","item":{"id":"c","type":"contextCompaction"}}}`,
					`{"method":"item/completed","params":{"threadId":"codex-s1","turnId":"t1","item":{"id":"c","type":"contextCompaction"}}}`,
					codexSyntheticEnd("t1", "first", "completed"),
				)

			}
			h.idle(id)
			if got := inputs(); len(got) != 1 {
				t.Fatalf("native auto started a turn: %q", got)
			}
			h.send(id, "after")
			eventually(t, "ordinary input carries restore", func() bool {
				got := inputs()
				return len(got) == 2 && strings.Contains(got[1], "restore[fresh]") && strings.Contains(got[1], "after")
			})
			if calls := probe.snapshot(); len(calls) != 1 || calls[0].cause != RestoreCompaction || calls[0].key != h.record(id).WSKey {
				t.Fatalf("native restore calls = %+v", calls)
			}
		})
	}
}

func TestCompactionRestoreBundleLeadAndChildFreshExactlyOnce(t *testing.T) {
	t.Parallel()
	t.Run("lead", func(t *testing.T) {
		probe := &restoreProbe{state: "stale-at-launch"}
		h := newLeadHarness(t)
		reg := h.opts.Backends[BackendClaude]
		reg.Catalog = ClaudeCatalog()
		h.opts.Backends[BackendClaude] = reg
		h.opts.RestoreBundle = probe.render
		h.start()
		id, holder := h.runLead("one")
		key := h.record(id).WSKey
		h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
		h.idle(id)
		resume := false
		probe.setState("fresh-at-delivery")
		if got := h.runner.Compact(key, "", &resume); got.Status != "queued" {
			t.Fatal(got)
		}
		eventually(t, "lead rotated directly", func() bool {
			next := h.holder(id)
			return next != "" && next != holder && !h.state(id).Compacting
		})
		if countCompactInputs(h.userInputs(holder)) != 0 {
			t.Fatalf("lead unexpectedly used native /compact: %q", h.userInputs(holder))
		}
		next := h.holder(id)
		h.send(id, "ordinary after compact")
		eventually(t, "lead restore before ordinary work", func() bool { return len(h.userInputs(next)) == 1 })
		text := h.userInputs(next)[0]
		if restoreAt, workAt := strings.Index(text, "restore[fresh-at-delivery]"), strings.Index(text, "ordinary after compact"); restoreAt < 0 || workAt < 0 || restoreAt > workAt {
			t.Fatalf("lead restore ordering = %q", text)
		}
		if calls := probe.snapshot(); len(calls) != 1 || calls[0].key != key || calls[0].cause != RestoreCompaction {
			t.Fatalf("lead restore calls = %+v", calls)
		}
		h.runner.conv(id).doT(t, func(failf func(string, ...any)) {
			c := h.runner.conv(id)
			c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd})
			if c.compactNote != "" {
				failf("duplicate compact end queued %q", c.compactNote)
				return
			}
		})
		if calls := probe.snapshot(); len(calls) != 1 {
			t.Fatalf("duplicate compact end rendered again: %+v", calls)
		}
	})

	t.Run("child", func(t *testing.T) {
		probe := &restoreProbe{state: "stale-at-launch"}
		h := newLeadHarness(t)
		h.opts.WSMCP = func(string) (MCPCommand, error) { return MCPCommand{Command: "/unused/ws-mcp"}, nil }
		h.opts.RestoreBundle = probe.render
		reg := h.opts.Backends[BackendClaude]
		reg.NativeCompaction = fixtureCompaction()
		h.opts.Backends[BackendClaude] = reg
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, "medium", "", "prov/medium", BackendClaude, "low"); err != nil {
			t.Fatal(err)
		}
		h.start()
		lead := h.lead(BackendClaude, LeadOptions{})
		child, err := h.runner.Spawn(SpawnSpec{
			Profile: AgentWorkerProfile(BackendClaude), Root: h.root, Prompt: "work", Tier: "medium",
			PermissionLevel: PermissionWorkdirWrite, delegatedAuthority: true,
			Parent: &ParentRef{Kind: ParentLead, ReplyID: lead.ID},
		})
		if err != nil {
			t.Fatal(err)
		}
		holder := h.holder(child.ID)
		h.holders.out(holder, resultLine(), stateLine(HarnessIdle))
		h.idle(child.ID)
		key := h.record(child.ID).WSKey
		resume := false
		if got := h.runner.Compact(key, "", &resume); got.Status != "queued" {
			t.Fatal(got)
		}
		eventually(t, "child native compact", func() bool { return countCompactInputs(h.userInputs(holder)) == 1 })
		if _, err := h.runner.Send(child.ID, "ordinary after compact"); err != nil {
			t.Fatal(err)
		}
		probe.setState("fresh-at-delivery")
		compactBoundary(h, child.ID, holder)
		eventually(t, "child restore before ordinary work", func() bool { return len(h.userInputs(holder)) == 3 })
		text := h.userInputs(holder)[2]
		if restoreAt, workAt := strings.Index(text, "restore[fresh-at-delivery]"), strings.Index(text, "ordinary after compact"); restoreAt < 0 || workAt < 0 || restoreAt > workAt {
			t.Fatalf("child restore ordering = %q", text)
		}
		if calls := probe.snapshot(); len(calls) != 1 || calls[0].key != key || calls[0].cause != RestoreCompaction {
			t.Fatalf("child restore calls = %+v", calls)
		}
		h.holders.out(holder, `{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"manual"}}`)
		h.sync(child.ID, holder)
		if calls := probe.snapshot(); len(calls) != 1 {
			t.Fatalf("duplicate child compact end rendered again: %+v", calls)
		}
	})
}

func TestCompactionThresholdLatchAndStaleUsage(t *testing.T) {
	t.Parallel()
	h := nativeCompactionHarness(t)
	id, holder := h.runLead("one")
	c := h.runner.conv(id)
	observe := func(tokens *int64) {
		c.do(func() {
			c.apply(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: tokens, Window: 100000}})
		})
	}
	high := int64(90000)
	observe(&high)
	if len(h.userInputs(holder)) != 1 {
		t.Fatal("hard compact during active turn")
	}
	observe(nil) // Never trigger from the preceding stale reading.
	h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
	h.idle(id)
	if len(h.userInputs(holder)) != 1 {
		t.Fatal("stale usage triggered compaction")
	}
	observe(&high)
	c.do(func() {
		// An idle session observed after recovery has no turn to continue.
		c.compactContinueAtIdle = false
		c.kick()
	})
	eventually(t, "hard before advisory", func() bool { return len(h.userInputs(holder)) == 2 })
	if got := h.userInputs(holder)[1]; got != "/compact" {
		t.Fatal(got)
	}
	compactBoundary(h, id, holder)
	h.idle(id)
	c.do(func() {
		if c.compactAdvised || c.compactHardIssued || c.compactUsageFresh {
			t.Error("success did not reset crossings")
		}
	})
	observe(&high)
	c.do(func() {
		c.kick()
		if c.compactUsageFresh || c.compacting {
			t.Error("stale pre-compaction stats re-triggered hard compaction")
		}
		c.observeCompaction(wslive.Event{Kind: wslive.KindTurnStart})
	})
	low := int64(10000)
	observe(&low)
	c.do(func() {
		c.compactHardIssued, c.compactAdvised = true, true
		c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &low, Window: 100000}})
		if c.compactAdvised || c.compactHardIssued {
			t.Error("falling usage did not reset")
		}
	})
}

func TestCompactionFailureLatchesUntilExplicitRetry(t *testing.T) {
	t.Parallel()
	h := nativeCompactionHarness(t)
	id, holder := h.runLead("one")
	c := h.runner.conv(id)
	h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
	h.idle(id)
	h.holders.failInputs("user", 1)
	resume := false
	if got := h.runner.Compact(h.record(id).WSKey, "", &resume); got.Status != "error" {
		t.Fatal(got)
	}
	c.do(func() {
		n := int64(90000)
		for i := 0; i < 5; i++ {
			c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &n, Window: 100000}})
			c.compactIdle()
		}
		if c.compacting || c.compactNote != "" {
			t.Error("failure restored or retried")
		}
	})
	if len(h.userInputs(holder)) != 1 {
		t.Fatal("failure was retried")
	}
	if got := h.runner.Compact(h.record(id).WSKey, "", &resume); got.Status != "queued" {
		t.Fatal(got)
	}
	eventually(t, "explicit retry delivered", func() bool { return len(h.userInputs(holder)) == 2 })
}

func TestCompactionRestoreRespectsPromptDescriptor(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	setNativeLeadCompaction(t, h)
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog = ClaudeCatalog()
	reg.Catalog.Compaction.PromptPersists = false
	h.opts.Backends[BackendClaude] = reg
	manual := &leadManualRender{text: "RESTORED MANUAL"}
	h.opts.LeadManual = manual.render
	h.start()
	id, holder := h.runLead("one")
	h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
	h.idle(id)
	compactBoundary(h, id, holder)
	h.idle(id)
	h.runner.conv(id).do(func() {
		c := h.runner.conv(id)
		if !strings.Contains(c.compactNote, "RESTORED MANUAL") {
			t.Error(c.compactNote)
		}
		c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd})
		if strings.Count(c.compactNote, "RESTORED MANUAL") != 1 {
			t.Error("manual duplicated")
		}
	})
}

// Observe only the memory state: token events add no file operations. The
// ordinary projection's persistence remains covered by transcript I/O tests.
func TestCompactionObservationMemoryOnly(t *testing.T) {
	c := &conv{compactAdvisory: wsconfig.Threshold{Percent: 50}, compactHard: wsconfig.Threshold{Percent: 80}}
	n := int64(60000)
	before := wsstate.FileIOCounters()
	start := time.Now()
	for i := 0; i < 100000; i++ {
		c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &n, Window: 100000}})
	}
	if !c.compactUsageFresh {
		t.Fatal("not observed")
	}
	for site, n := range wsstate.FileIOCounters() {
		if n != before[site] {
			t.Fatalf("observation touched files: %s +%d", site, n-before[site])
		}
	}
	t.Logf("100000 memory observations in %s; zero instrumented file operations", time.Since(start))
}

func TestCompactionUnsupportedNudgesStayOnOrdinaryInput(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		backend    string
		compaction CompactionProtocol
		lead       bool
		tokens     int64
	}{
		{"worker-command-unavailable", BackendClaude, CompactionProtocol{LeadCommand: true, Lifecycle: true}, false, 60000},
		{"lifecycle-unavailable-advisory", BackendCodex, CompactionProtocol{LeadCommand: true}, true, 60000},
		{"lifecycle-unavailable-hard", BackendCodex, CompactionProtocol{LeadCommand: true}, true, 90000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewRunner(Options{Config: testConfig(t), Backends: map[string]BackendRegistration{tc.backend: {NativeCompaction: &tc.compaction}}})
			c := &conv{
				r:                      r,
				rec:                    Record{Backend: tc.backend, Lead: tc.lead, WSKey: "k"},
				compactAdvisory:        wsconfig.Threshold{Percent: 50},
				compactHard:            wsconfig.Threshold{Percent: 80},
				compactAdvisoryEnabled: true,
			}
			usage := compactionUsage(tc.tokens)
			c.observeCompaction(*usage.Live)
			if c.compactIdle() || c.compactNudge.standalone || c.compactResume {
				t.Fatalf("%s started a turn on nudge", tc.name)
			}
			input := c.compactInput("real turn")
			if !strings.HasPrefix(input, "Context usage is ") || !strings.HasSuffix(input, "\n\nreal turn") || strings.Contains(input, "ws/compact") {
				t.Fatalf("unsupported input = %q", input)
			}
		})
	}
}

func TestCompactionUnsupportedAdvisoryIsConsumedWithOrdinaryInput(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t).start()
	id, holder := h.runLead("one")
	c := h.runner.conv(id)
	c.do(func() { c.handle(compactionUsage(72000)) })
	h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
	h.idle(id)
	if got := h.userInputs(holder); len(got) != 1 {
		t.Fatalf("unsupported harness received a standalone turn: %q", got)
	}
	h.send(id, "ordinary input")
	got := h.userInputs(holder)
	if len(got) != 2 || !strings.HasPrefix(got[1], "Context usage is 72000 tokens") ||
		!strings.HasSuffix(got[1], "\n\n"+h.envelope("ordinary input")) {
		t.Fatalf("ordinary input with unsupported advisory = %q", got)
	}
	h.holders.out(holder, turnLines("sess-1", "u2", "ordinary handled")...)
	h.idle(id)
	h.send(id, "another input")
	if got := h.userInputs(holder); len(got) != 3 || got[2] != h.envelope("another input") {
		t.Fatalf("next ordinary turn = %q", got)
	}
}

func TestCompactionMidTurnAutoPreservesPendingResume(t *testing.T) {
	t.Parallel()
	r := NewRunner(Options{Backends: map[string]BackendRegistration{BackendClaude: {Catalog: ClaudeCatalog()}}})
	c := &conv{r: r, rec: Record{Backend: BackendClaude, Lead: true, WSKey: "k"}, turn: true}
	c.compactPending = &compactRequest{resume: true}
	c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart, Trigger: wslive.TriggerAuto})
	if c.compactResume || c.compactPending == nil || !c.compactPending.resume {
		t.Fatalf("mid-turn auto-compaction consumed compactPending.resume: resume=%v pending=%+v", c.compactResume, c.compactPending)
	}
	c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd, Trigger: wslive.TriggerAuto})
	if c.compactResume {
		t.Fatal("mid-turn auto-compaction armed continue turn")
	}
}

func compactionUsage(tokens int64) Event {
	return Event{Live: &wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens, Window: 100000}}}
}

func TestCompactionAdvisoryTurnAtIdle(t *testing.T) {
	t.Parallel()
	h := compactionHarness(t)
	id, holder := h.runLead("one")
	c := h.runner.conv(id)
	c.do(func() { c.handle(compactionUsage(72000)) })
	if got := h.userInputs(holder); len(got) != 1 {
		t.Fatalf("advisory sent mid-turn: %q", got)
	}
	h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
	eventually(t, "idle advisory", func() bool { return len(h.userInputs(holder)) == 2 })
	h.quiesce(id)
	got := h.userInputs(holder)
	const advisory = "Context usage is 72000 tokens (90%); advisory point 70000 tokens (88%). Call ws/compact at a safe boundary."
	if got[1] != advisory {
		t.Fatalf("advisory turn = %q", got[1])
	}
	h.holders.out(holder, turnLines("sess-1", "u2", "advisory handled")...)
	h.idle(id)
	c.doT(t, func(failf func(string, ...any)) {
		c.handle(compactionUsage(72500))
		if !c.compactAdvised || c.compactResume {
			failf("advisory not consumed: advised=%v resume=%v", c.compactAdvised, c.compactResume)
			return
		}
		c.handle(compactionUsage(77000))
	})
	eventually(t, "milestone turn after advisory", func() bool { return len(h.userInputs(holder)) == 3 })
	got = h.userInputs(holder)
	if len(got) != 3 || !strings.Contains(got[2], "compaction reminder 2/3") || strings.Contains(got[2], "Continue the work") {
		t.Fatalf("expected one milestone turn after advisory: %q", got)
	}
	h.holders.out(holder, turnLines("sess-1", "u3", "milestone handled")...)
	h.idle(id)
	c.do(func() { c.handle(compactionUsage(78000)) })
	if got := h.userInputs(holder); len(got) != 3 {
		t.Fatalf("crossed milestone repeated: %q", got)
	}

	t.Run("native opt-out wording", func(t *testing.T) {
		nh := nativeCompactionHarness(t)
		nid, nholder := nh.runLead("one")
		nh.runner.conv(nid).do(func() { nh.runner.conv(nid).handle(compactionUsage(72000)) })
		nh.holders.out(nholder, turnLines("sess-1", "u1", "first")...)
		eventually(t, "native idle advisory", func() bool { return len(nh.userInputs(nholder)) == 2 })
		const nativeAdvisory = "Context usage is 72000 tokens (90%); advisory point 70000 tokens (88%). Call ws/compact at a safe boundary. No summary prose is requested."
		if got := nh.userInputs(nholder)[1]; got != nativeAdvisory {
			t.Fatalf("native advisory turn = %q", got)
		}
	})
}

func TestCompactionAdvisoryPrecedesHeldInputAndReports(t *testing.T) {
	t.Parallel()
	h := compactionHarness(t)
	id, holder := h.runLead("one")
	c := h.runner.conv(id)
	c.do(func() {
		c.handle(compactionUsage(72000))
		c.takeReport("queued report")
	})
	h.send(id, "queued ordinary input")
	h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
	eventually(t, "standalone advisory before ordinary input", func() bool { return len(h.userInputs(holder)) == 2 })
	if got := h.userInputs(holder)[1]; !strings.HasPrefix(got, "Context usage is 72000 tokens") || strings.Contains(got, "queued ") {
		t.Fatalf("advisory turn = %q", got)
	}
	h.holders.out(holder, turnLines("sess-1", "u2", "advisory handled")...)
	eventually(t, "ordinary input after advisory", func() bool { return len(h.userInputs(holder)) == 3 })
	if got := h.userInputs(holder)[2]; got != h.envelope("queued ordinary input")+"\n\nqueued report" {
		t.Fatalf("ordinary turn = %q", got)
	}
	h.holders.out(holder, turnLines("sess-1", "u3", "ordinary handled")...)
	h.idle(id)
	c.do(func() { c.handle(compactionUsage(72500)) })
	if got := h.userInputs(holder); len(got) != 3 {
		t.Fatalf("advisory repeated: %q", got)
	}
}

func TestCompactionLateAdvisoryPrecedesMailboxWake(t *testing.T) {
	t.Parallel()
	h := compactionHarness(t)
	id, holder := h.runLead("one")
	h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
	h.idle(id)
	c := h.runner.conv(id)
	var got []string
	c.do(func() {
		h.mail.deliver(c.rec.WSKey, "mail that was already waiting")
		c.handle(compactionUsage(72000))
		// Snapshot issuance before queued genuine mail can steer the advisory.
		got = h.userInputs(holder)
	})
	if len(got) != 2 || !strings.HasPrefix(got[1], "Context usage is 72000 tokens") || strings.Contains(got[1], "mail that was already waiting") {
		t.Fatalf("advisory turn = %q", got)
	}
	h.holders.out(holder, turnLines("sess-1", "u2", "advisory handled")...)
	eventually(t, "mail after advisory", func() bool { return len(h.userInputs(holder)) == 3 })
	if got := h.userInputs(holder)[2]; got != "mail that was already waiting" {
		t.Fatalf("mail turn = %q", got)
	}
}

func TestCompactionAdvisoryYieldsToRestoreNote(t *testing.T) {
	t.Parallel()
	h := compactionHarness(t)
	id, holder := h.runLead("one")
	c := h.runner.conv(id)
	c.do(func() {
		c.compactNote = "Restore state before continuing."
		c.handle(compactionUsage(72000))
	})
	h.send(id, "queued ordinary input")
	h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
	eventually(t, "ordinary input with restore note", func() bool { return len(h.userInputs(holder)) == 2 })
	if got := h.userInputs(holder)[1]; got != "Restore state before continuing.\n\n"+h.envelope("queued ordinary input") {
		t.Fatalf("restore turn = %q", got)
	}
	h.holders.out(holder, turnLines("sess-1", "u2", "restore handled")...)
	h.idle(id)
	c.do(func() { c.handle(compactionUsage(72000)) })
	if got := h.userInputs(holder); len(got) != 3 || !strings.HasPrefix(got[2], "Context usage is 72000 tokens") {
		t.Fatalf("advisory after restore = %q", got)
	}
}

func TestCompactionAdvisoryYieldsToQueuedCompaction(t *testing.T) {
	t.Parallel()
	h := compactionHarness(t)
	id, holder := h.runLead("one")
	c := h.runner.conv(id)
	c.do(func() { c.handle(compactionUsage(72000)) })
	resume := false
	if out := h.runner.Compact(h.record(id).WSKey, "", &resume); out.Status != "queued" {
		t.Fatal(out)
	}
	h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
	eventually(t, "queued compaction rotated", func() bool {
		next := h.holder(id)
		return next != "" && next != holder && !h.state(id).Compacting
	})
	if got := h.userInputs(holder); countCompactInputs(got) != 0 {
		t.Fatalf("compaction unexpectedly sent on old holder: %q", got)
	}
	next := h.holder(id)
	c.do(func() { c.handle(compactionUsage(72500)) })
	h.idle(id)
	if got := h.userInputs(next); len(got) != 0 {
		t.Fatalf("advisory escaped queued compaction: %q", got)
	}
}

func TestCompactionFailedAdvisorySendKeepsCrossingUnlatched(t *testing.T) {
	t.Parallel()
	h := compactionHarness(t)
	id, holder := h.runLead("one")
	h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
	h.idle(id)
	h.holders.failInputs("user", 1)
	c := h.runner.conv(id)
	c.doT(t, func(failf func(string, ...any)) {
		c.handle(compactionUsage(75000))
		if c.compactAdvised || c.compactM1Issued || c.compactM2Issued || c.compactNudge.text == "" {
			failf("failed send consumed the crossing: %+v", c.compactNudge)
			return
		}
		c.kick()
	})
	if h.holders.opCount("stop "+holder) != 1 || h.state(id).Process {
		t.Fatalf("failed advisory left a process or retried: %v", h.holders.opList())
	}
	h.send(id, "after failed advisory")
	newHolder := h.holder(id)
	if got := h.userInputs(newHolder); len(got) != 1 || got[0] != h.envelope("after failed advisory") {
		t.Fatalf("ordinary turn after failed advisory = %q", got)
	}
	h.holders.out(newHolder, turnLines("sess-1", "u2", "ordinary handled")...)
	h.idle(id)
	c.do(func() { c.handle(compactionUsage(75000)) })
	if got := h.userInputs(newHolder); len(got) != 2 || !strings.HasPrefix(got[1], "Context usage is 75000 tokens") {
		t.Fatalf("advisory did not retry after fresh usage: %q", got)
	}
}

func TestCompactionLeadAdvisoryRunsWithBackgroundWork(t *testing.T) {
	t.Parallel()
	h := compactionHarness(t)
	id, holder := h.runLead("one")
	c := h.runner.conv(id)
	c.do(func() {
		tasks := 1
		c.handle(Event{BackgroundTasks: &tasks})
		c.handle(compactionUsage(72000))
	})
	h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
	eventually(t, "advisory during background work", func() bool { return len(h.userInputs(holder)) == 2 })
	if got := h.userInputs(holder)[1]; !strings.Contains(got, "advisory point") || h.state(id).BackgroundTasks != 1 {
		t.Fatalf("advisory with a running background task = %q, state %+v", got, h.state(id))
	}
	h.holders.out(holder, turnLines("sess-1", "u2", "advisory handled")...)
	h.idle(id)
	c.do(func() { c.handle(Event{BackgroundTasks: new(int)}) })
	if got := h.userInputs(holder); len(got) != 2 {
		t.Fatalf("background clearance repeated advisory: %q", got)
	}
}

func TestCompactionAdvisoryRunsWithActiveDescendant(t *testing.T) {
	t.Parallel()
	h, _ := newHeldWorkerHarness(t)
	reg := h.runner.opts.Backends[BackendClaude]
	reg.Catalog = ClaudeCatalog()
	h.runner.opts.Backends[BackendClaude] = reg
	id, holder := h.runLead("one")
	child, err := h.runner.Spawn(SpawnSpec{Profile: AgentWorkerProfile(BackendClaude), PermissionLevel: PermissionWorkdirWrite, delegatedAuthority: true, Root: h.root, Prompt: "worker task", Tier: "medium", Parent: &ParentRef{Kind: ParentLead, ReplyID: id}})
	if err != nil {
		t.Fatal(err)
	}
	h.holder(child.ID)
	eventually(t, "descendant running", func() bool { return h.state(child.ID).Status == StatusRunning })
	c := h.runner.conv(id)
	c.do(func() { c.handle(compactionUsage(72000)) })
	h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
	eventually(t, "lead's advisory with descendant still running", func() bool {
		return len(h.userInputs(holder)) == 2
	})
	if got := h.userInputs(holder)[1]; !strings.Contains(got, "advisory point") || h.state(child.ID).Status != StatusRunning {
		t.Fatalf("advisory with a running descendant = %q, child state %+v", got, h.state(child.ID))
	}
}

func TestCompactionWorkerAdvisoryIsInternal(t *testing.T) {
	t.Parallel()
	h, got := newHeldWorkerHarness(t)
	reg := h.runner.opts.Backends[BackendClaude]
	reg.NativeCompaction = fixtureCompaction()
	reg.Lifecycle.NoWorkerCompactionSteer = true
	h.runner.opts.Backends[BackendClaude] = reg
	child, holder := spawnRecoveryWorker(t, h)
	c := h.runner.conv(child.ID)
	h.holders.out(holder, recoveryWorkerReply("settled work")...)
	wstestutil.Wait(t, "original child mail delivered", func() (bool, string) {
		mails := got.list()
		return len(mails) == 1, fmt.Sprintf("mails=%d", len(mails))
	})
	if m := got.list()[0]; m.recipient != leadParent.ReplyID || m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+child.ID || m.env.Content != "settled work" {
		t.Fatalf("unexpected initial child mail: %+v", m)
	}
	c.do(func() { c.handle(compactionUsage(72000)) })
	wstestutil.Wait(t, "late idle usage triggers advisory", func() (bool, string) {
		n := len(h.userInputs(holder))
		return n == 2, fmt.Sprintf("userInputs=%d", n)
	})
	c.doT(t, func(failf func(string, ...any)) {
		if !c.turn || !c.compactInternalTurn || c.rec.TurnOpen || c.rec.LastTurn == nil || c.rec.LastTurn.Result.Status != TurnDone || c.settled.Message != "settled work" {
			failf("internal turn disturbed the settled result: internal=%v open=%v last=%+v settled=%+v", c.compactInternalTurn, c.rec.TurnOpen, c.rec.LastTurn, c.settled)
			return
		}
	})
	h.holders.out(holder, recoveryWorkerReply("advisory reply")...)
	h.idle(child.ID)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	res, err := h.runner.Wait(ctx, child.ID, time.Until(wstestutil.WaitDeadline(t)))
	if err != nil || res.Status != TurnDone || res.Message != "settled work" || len(got.list()) != 1 {
		t.Fatalf("internal turn changed result or parent mail: result=%+v err=%v mails=%+v", res, err, got.list())
	}

	c.do(func() { c.handle(compactionUsage(75000)) })
	if out := h.runner.Compact(h.record(child.ID).WSKey, "", nil); out.Status != "queued" {
		t.Fatal(out)
	}
	h.holders.out(holder, recoveryWorkerReply("compaction requested")...)
	wstestutil.Wait(t, "native compaction from reminder", func() (bool, string) {
		n := countCompactInputs(h.userInputs(holder))
		return n == 1, fmt.Sprintf("compactInputs=%d", n)
	})
	compactBoundary(h, child.ID, holder)
	wstestutil.Wait(t, "post-compaction continuation", func() (bool, string) {
		n := len(h.userInputs(holder))
		return n == 5, fmt.Sprintf("userInputs=%d", n)
	})
	// True post-compaction continuation opens a normal reportable turn.
	h.holders.out(holder, recoveryWorkerReply("continuation handled")...)
	wstestutil.Wait(t, "continuation child mail delivered", func() (bool, string) {
		mails := got.list()
		return len(mails) == 2, fmt.Sprintf("mails=%d", len(mails))
	})
	h.idle(child.ID)
	res, err = h.runner.Wait(ctx, child.ID, time.Until(wstestutil.WaitDeadline(t)))
	if err != nil || res.Status != TurnDone || res.Message != "continuation handled" {
		t.Fatalf("continuation Wait = %+v, err=%v", res, err)
	}
	if m := got.list()[1]; m.recipient != leadParent.ReplyID || m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+child.ID || m.env.Content != "continuation handled" {
		t.Fatalf("unexpected continuation child mail: %+v", m)
	}
}

// TestCompactionSteerCapableWorkerTurnEndAdvisory: a worker whose backend
// delivers mid-turn compaction steers but that crossed the advisory without
// receiving one (compactWorkerBand == 0) still gets the standalone internal
// advisory turn once idle, and its settled result stays the parent-visible
// report. One that already received a mid-turn milestone gets no repeat.
func TestCompactionSteerCapableWorkerTurnEndAdvisory(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		band int
	}{{"no mid-turn steer", 0}, {"mid-turn steer already sent", 1}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h, got := newHeldWorkerHarness(t)
			reg := h.runner.opts.Backends[BackendClaude]
			reg.NativeCompaction = fixtureCompaction()
			h.runner.opts.Backends[BackendClaude] = reg
			child, holder := spawnRecoveryWorker(t, h)
			c := h.runner.conv(child.ID)
			h.holders.out(holder, recoveryWorkerReply("settled work")...)
			wstestutil.Wait(t, "original child mail delivered", func() (bool, string) {
				mails := got.list()
				return len(mails) == 1, fmt.Sprintf("mails=%d", len(mails))
			})
			if m := got.list()[0]; m.recipient != leadParent.ReplyID || m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+child.ID || m.env.Content != "settled work" {
				t.Fatalf("unexpected initial child mail: %+v", m)
			}
			c.doT(t, func(failf func(string, ...any)) {
				if !c.allowsCompactionSteer() {
					failf("fixture worker must be steer-capable")
					return
				}
				c.compactWorkerBand = tc.band
				c.handle(compactionUsage(72000))
				if tc.band > 0 && (c.turn || c.compactNudge.text != "") {
					failf("worker with a mid-turn steer got a settle-time advisory: turn=%v nudge=%q", c.turn, c.compactNudge.text)
				}
			})
			if tc.band > 0 {
				if inputs := h.userInputs(holder); len(inputs) != 1 {
					t.Fatalf("advisory sent after a mid-turn steer: %q", inputs)
				}
				return
			}
			wstestutil.Wait(t, "idle advisory turn", func() (bool, string) {
				n := len(h.userInputs(holder))
				return n == 2, fmt.Sprintf("userInputs=%d", n)
			})
			if turn := h.userInputs(holder)[1]; !strings.Contains(turn, "advisory point") || !strings.Contains(turn, "ws/compact") {
				t.Fatalf("advisory turn = %q", turn)
			}
			c.doT(t, func(failf func(string, ...any)) {
				if !c.turn || !c.compactInternalTurn || c.rec.TurnOpen || c.rec.LastTurn == nil || c.rec.LastTurn.Result.Status != TurnDone || c.settled.Message != "settled work" {
					failf("advisory turn not internal or disturbed the settled result: internal=%v open=%v last=%+v settled=%+v", c.compactInternalTurn, c.rec.TurnOpen, c.rec.LastTurn, c.settled)
				}
			})
			h.holders.out(holder, recoveryWorkerReply("advisory reply")...)
			h.idle(child.ID)
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			res, err := h.runner.Wait(ctx, child.ID, time.Until(wstestutil.WaitDeadline(t)))
			if err != nil || res.Status != TurnDone || res.Message != "settled work" || len(got.list()) != 1 {
				t.Fatalf("internal advisory changed result or parent mail: result=%+v err=%v mails=%+v", res, err, got.list())
			}
		})
	}
}

func TestCompactionWorkerAdvisoryPreservesHeldResult(t *testing.T) {
	t.Parallel()
	h, got := agentHarness(t, func(o *Options) {
		reg := o.Backends[BackendClaude]
		reg.Catalog = ClaudeCatalog()
		reg.NativeCompaction = &CompactionProtocol{WorkerCommand: true, Lifecycle: true}
		reg.Lifecycle.NoWorkerCompactionSteer = true
		o.Backends[BackendClaude] = reg
	})
	parent, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent work", Tier: "large", Authority: "workdir-write"})
	worker, proc := h.agentRunning(h.holderOf(parent), AgentSpawnRequest{Prompt: "worker task", Tier: "medium", Authority: "workdir-write"})
	// Resolve Claude worker capabilities so ItemSteer is GradeUnsupported and
	// CloseConversation's abnormal-exit system notice queues rather than promoting the advisory turn.
	proc.events <- Event{Harness: &HarnessReport{}}
	wstestutil.Wait(t, "worker capabilities resolved", func() (bool, string) {
		st := h.state(worker)
		return st.Capabilities != nil, fmt.Sprintf("caps=%v", st.Capabilities)
	})
	child, _ := h.agentRunning(h.holderOf(worker), AgentSpawnRequest{Prompt: "child task", Tier: "small", Authority: "workdir-write"})
	c := h.runner.conv(worker)
	c.do(func() { c.handle(compactionUsage(72000)) })
	consumedMark := c.record().TurnMark
	proc.reply("original worker result")
	if turn := proc.nextSent(t); !strings.HasPrefix(turn, "Context usage is 72000 tokens") {
		t.Fatalf("worker advisory turn = %q", turn)
	}
	// Turn 1 settled locally without a terminal stamp; while the internal advisory turn is
	// running, derived Holding is false (it holds only when idle) and parent mail stays suppressed.
	if rec := h.record(worker); rec.TurnOpen || rec.LastTurn != nil || consumedMark == 0 || rec.Voided != consumedMark {
		t.Fatalf("Turn 1 durable status = %+v", rec)
	}
	c.doT(t, func(failf func(string, ...any)) {
		if !c.turn || !c.compactInternalTurn || c.rec.TurnOpen {
			failf("expected internal advisory turn running: turn=%v internal=%v open=%v", c.turn, c.compactInternalTurn, c.rec.TurnOpen)
		}
	})
	if st := h.state(worker); st.Status != StatusRunning || st.Holding || len(got.forRecipient(parent)) != 0 {
		t.Fatalf("expected internal running with holding=false and no parent mail while child open: status=%q holding=%v mails=%+v", st.Status, st.Holding, got.forRecipient(parent))
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, worker, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "original worker result" || res.Error != "" || res.n != 1 {
		t.Fatalf("Turn 1 Wait = %+v, %v", res, err)
	}

	// Completing the advisory while child remains open makes the worker idle with Holding=true
	// and still suppresses parent mail.
	proc.reply("internal advisory reply")
	wstestutil.Wait(t, "worker idle and holding while child open", func() (bool, string) {
		st := h.state(worker)
		return st.Status == StatusIdle && st.Holding, fmt.Sprintf("status=%q holding=%v", st.Status, st.Holding)
	})
	if len(got.forRecipient(parent)) != 0 {
		t.Fatalf("advisory reply leaked to parent while child open: %+v", got.forRecipient(parent))
	}
	if res, err := h.runner.Wait(ctx, worker, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "original worker result" || res.Error != "" || res.n != 1 {
		t.Fatalf("advisory altered settled Wait: %+v, %v", res, err)
	}

	// A follow-up advisory reminder clears Holding while running; closing child queues an
	// abnormal-exit notice while the advisory remains internal.
	c.do(func() { c.handle(compactionUsage(75000)) })
	if turn := proc.nextSent(t); !strings.HasPrefix(turn, "Context usage is 75000 tokens") {
		t.Fatalf("worker advisory reminder turn = %q", turn)
	}
	if st := h.state(worker); st.Status != StatusRunning || st.Holding {
		t.Fatalf("expected reminder advisory running with holding=false: status=%q holding=%v", st.Status, st.Holding)
	}
	if _, err := h.runner.CloseConversation(child); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "close notice queued on worker", func() (bool, string) {
		rec := h.record(worker)
		return len(rec.Mail) == 1, fmt.Sprintf("mail=%q", rec.Mail)
	})
	c.doT(t, func(failf func(string, ...any)) {
		if !c.turn || !c.compactInternalTurn || c.rec.TurnOpen {
			failf("advisory turn disturbed by queued notice: turn=%v internal=%v open=%v", c.turn, c.compactInternalTurn, c.rec.TurnOpen)
		}
	})
	if len(got.forRecipient(parent)) != 0 {
		t.Fatalf("unexpected parent mail during advisory: %+v", got.forRecipient(parent))
	}

	// Advisory completion must neither alter Turn 1's settled Wait result nor send parent mail;
	// the queued close notice then opens Turn 2.
	proc.reply("internal advisory reminder reply")
	nextTurn := proc.nextSent(t)
	if !strings.Contains(nextTurn, "exited before normal settlement") {
		t.Fatalf("Turn 2 prompt = %q, want abnormal-exit notice", nextTurn)
	}
	if res, err := h.runner.Wait(ctx, worker, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "original worker result" {
		t.Fatalf("internal advisory altered settled Wait: %+v, %v", res, err)
	}
	if len(got.forRecipient(parent)) != 0 {
		t.Fatalf("advisory reply leaked to parent: %+v", got.forRecipient(parent))
	}
	proc.reply("after close notice")
	wstestutil.Wait(t, "Turn 2 parent mail delivered", func() (bool, string) {
		mails := got.forRecipient(parent)
		return len(mails) == 1, fmt.Sprintf("mails=%d", len(mails))
	})
	if m := got.forRecipient(parent)[0]; m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+worker || m.env.Content != "after close notice" {
		t.Fatalf("unexpected Turn 2 parent mail: %+v", m)
	}
}

func TestCompactionWorkerSelfResumeDefersParentSettle(t *testing.T) {
	t.Parallel()
	h, got := newHeldWorkerHarness(t)
	reg := h.runner.opts.Backends[BackendClaude]
	reg.NativeCompaction = fixtureCompaction()
	h.runner.opts.Backends[BackendClaude] = reg
	lead := h.lead(BackendClaude, LeadOptions{})
	child, err := h.runner.Spawn(SpawnSpec{Profile: AgentWorkerProfile(BackendClaude), PermissionLevel: PermissionWorkdirWrite, delegatedAuthority: true, Root: h.root, Prompt: "work", Parent: &ParentRef{Kind: ParentLead, ReplyID: lead.ID}})
	if err != nil {
		t.Fatal(err)
	}
	holder := h.holder(child.ID)
	h.holders.out(holder, stateLine(HarnessRunning))
	wstestutil.Wait(t, "worker running", func() (bool, string) {
		st := h.state(child.ID)
		return st.Status == StatusRunning, "status=" + st.Status
	})
	key := h.record(child.ID).WSKey
	if res := h.runner.Compact(key, "", nil); res.Status != "queued" {
		t.Fatal(res)
	}
	// Initial turn finishes: parent must NOT receive child mail yet while holding for compact resume.
	h.holders.out(holder, recoveryWorkerReply("pre-compact")...)
	wstestutil.Wait(t, "worker compact queued after turn", func() (bool, string) {
		n := countCompactInputs(h.userInputs(holder))
		return n == 1, fmt.Sprintf("compactInputs=%d", n)
	})
	if reps := got.list(); len(reps) != 0 || !h.state(child.ID).Holding {
		t.Fatalf("expected holding=true and no parent mail before resume: holding=%v mails=%+v", h.state(child.ID).Holding, reps)
	}
	compactBoundary(h, child.ID, holder)
	wstestutil.Wait(t, "resumed continue turn sent", func() (bool, string) {
		n := len(h.userInputs(holder))
		return n == 3, fmt.Sprintf("userInputs=%d", n)
	})
	if reps := got.list(); len(reps) != 0 {
		t.Fatalf("parent received mail before resumed turn ended: %+v", reps)
	}
	h.holders.out(holder, recoveryWorkerReply("resumed final")...)
	wstestutil.Wait(t, "parent receives one child mail after resumed turn", func() (bool, string) {
		mails := got.list()
		return len(mails) == 1, fmt.Sprintf("mails=%d", len(mails))
	})
	reps := got.list()
	if len(reps) != 1 || reps[0].recipient != lead.ID || reps[0].env.From != "" || reps[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+child.ID || reps[0].env.Content != "resumed final" {
		t.Fatalf("unexpected parent child mail: %+v", reps)
	}
	h.quiesce(child.ID)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, child.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "resumed final" {
		t.Fatalf("resumed Wait = %+v, err=%v", res, err)
	}
	if rec := h.record(child.ID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone || h.state(child.ID).Holding {
		t.Fatalf("unexpected worker state after resumed turn: rec=%+v holding=%v", rec, h.state(child.ID).Holding)
	}
}

func TestCompactionStatusRespectsKickGuards(t *testing.T) {
	t.Parallel()
	for _, guard := range []string{"leverC", "hidden", "closed", "steered"} {
		t.Run(guard, func(t *testing.T) {
			h := compactionHarness(t)
			id, holder := h.runLead("one")
			h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
			h.idle(id)
			c := h.runner.conv(id)
			high := int64(90000)
			c.doT(t, func(failf func(string, ...any)) {
				switch guard {
				case "leverC":
					c.leverC = make(chan time.Time)
				case "hidden":
					c.hidden = true
				case "closed":
					c.closed = true
				case "steered":
					c.steered = []steeredReport{{Text: "pending"}}
				}
				c.handle(Event{Live: &wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &high, Window: 100000}}})
				if c.compacting || c.compactCommand {
					failf("KindStatus bypassed %s guard and triggered compaction", guard)
					return
				}
				c.leverC, c.hidden, c.closed, c.steered = nil, false, false, nil
			})
		})
	}
}

func TestCompactionWorkerRestoreUsesSystemPromptNotLeadManual(t *testing.T) {
	t.Parallel()
	p := *fixtureCompaction()
	p.PromptPersists = false
	manual := &leadManualRender{text: "LEAD MANUAL MUST NOT APPEAR"}
	r := NewRunner(Options{
		Config:     nativeModeTestConfig(t, wsconfig.ItemCompactionWorkerMode, BackendClaude),
		LeadManual: manual.render,
		Backends:   map[string]BackendRegistration{BackendClaude: {NativeCompaction: &p}},
	})
	c := &conv{
		r:            r,
		rec:          Record{Backend: BackendClaude, Lead: false, WSKey: "worker-key"},
		systemPrompt: "WORKER SYSTEM PROMPT",
		compacting:   true,
	}
	c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd})
	if !strings.Contains(c.compactNote, "WORKER SYSTEM PROMPT") {
		t.Fatalf("worker restore missing systemPrompt: %q", c.compactNote)
	}
	if strings.Contains(c.compactNote, "LEAD MANUAL MUST NOT APPEAR") {
		t.Fatalf("worker restore leaked leadManual: %q", c.compactNote)
	}
}

func TestCompactionStopProcessWithLiveProcessReleasesHeldReport(t *testing.T) {
	t.Parallel()
	h, got := newHeldWorkerHarness(t)
	reg := h.runner.opts.Backends[BackendClaude]
	reg.NativeCompaction = fixtureCompaction()
	h.runner.opts.Backends[BackendClaude] = reg
	lead := h.lead(BackendClaude, LeadOptions{})
	child, err := h.runner.Spawn(SpawnSpec{Profile: AgentWorkerProfile(BackendClaude), PermissionLevel: PermissionWorkdirWrite, delegatedAuthority: true, Root: h.root, Prompt: "work", Parent: &ParentRef{Kind: ParentLead, ReplyID: lead.ID}})
	if err != nil {
		t.Fatal(err)
	}
	holder := h.holder(child.ID)
	h.holders.out(holder, stateLine(HarnessRunning))
	wstestutil.Wait(t, "worker running", func() (bool, string) {
		st := h.state(child.ID)
		return st.Status == StatusRunning, "status=" + st.Status
	})
	if res := h.runner.Compact(h.record(child.ID).WSKey, "", nil); res.Status != "queued" {
		t.Fatal(res)
	}
	h.holders.out(holder, recoveryWorkerReply("pre-compact")...)
	wstestutil.Wait(t, "worker compact dispatched", func() (bool, string) {
		n := countCompactInputs(h.userInputs(holder))
		return n == 1, fmt.Sprintf("compactInputs=%d", n)
	})
	if reps := got.list(); len(reps) != 0 || !h.state(child.ID).Holding {
		t.Fatalf("expected holding=true and no parent mail before stopProcess: holding=%v mails=%+v", h.state(child.ID).Holding, reps)
	}
	// Stopping the live process clears derived holding without synthesizing fallback child mail.
	c := h.runner.conv(child.ID)
	c.doT(t, func(failf func(string, ...any)) {
		if c.proc == nil {
			failf("expected live process before stopProcess")
			return
		}
		c.stopProcess("test_stop")
	})
	c.do(func() {})
	if reps := got.list(); len(reps) != 0 {
		t.Fatalf("unexpected fallback parent mail after stopProcess: %+v", reps)
	}
	rec := h.record(child.ID)
	requireInterimCheckpoint(t, rec)
	if holding := h.state(child.ID).Holding; rec.PendingCompaction != nil || holding {
		t.Fatalf("worker after stopProcess: pendingCompaction=%v holding=%v", rec.PendingCompaction != nil, holding)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, child.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "pre-compact" {
		t.Fatalf("Turn 1 Wait after stopProcess = %+v, err=%v", res, err)
	}
}

func TestCompactionBeginTurnPreservesHeldReportOnCompactFailure(t *testing.T) {
	t.Parallel()
	h, got := newHeldWorkerHarness(t)
	reg := h.runner.opts.Backends[BackendClaude]
	reg.NativeCompaction = fixtureCompaction()
	h.runner.opts.Backends[BackendClaude] = reg
	lead := h.lead(BackendClaude, LeadOptions{})
	child, err := h.runner.Spawn(SpawnSpec{Profile: AgentWorkerProfile(BackendClaude), PermissionLevel: PermissionWorkdirWrite, delegatedAuthority: true, Root: h.root, Prompt: "work", Parent: &ParentRef{Kind: ParentLead, ReplyID: lead.ID}})
	if err != nil {
		t.Fatal(err)
	}
	holder := h.holder(child.ID)
	h.holders.out(holder, stateLine(HarnessRunning))
	wstestutil.Wait(t, "worker running", func() (bool, string) {
		st := h.state(child.ID)
		return st.Status == StatusRunning, "status=" + st.Status
	})
	if res := h.runner.Compact(h.record(child.ID).WSKey, "", nil); res.Status != "queued" {
		t.Fatal(res)
	}
	consumedMark := h.record(child.ID).TurnMark
	h.holders.out(holder, recoveryWorkerReply("turn-1-work")...)
	wstestutil.Wait(t, "worker compact dispatched", func() (bool, string) {
		n := countCompactInputs(h.userInputs(holder))
		return n == 1, fmt.Sprintf("compactInputs=%d", n)
	})
	// Compaction emits TurnStart while compactCommand is true: Turn 1's local settlement survives without a terminal stamp.
	h.holders.out(holder, stateLine(HarnessRunning))
	c := h.runner.conv(child.ID)
	wstestutil.Wait(t, "compaction TurnStart observed with Turn 1 settled", func() (bool, string) {
		var ok bool
		c.do(func() {
			ok = c.turn && c.compactCommand && !c.rec.TurnOpen && c.rec.LastTurn == nil && consumedMark > 0 && c.rec.Voided == consumedMark && c.settled.Status == TurnDone && c.settled.Message == "turn-1-work"
		})
		return ok, "waiting for compaction TurnStart"
	})
	// Compaction turn ends without CompactEnd (failure): holding clears without synthesizing fallback mail.
	h.holders.out(holder, resultLine(), stateLine(HarnessIdle))
	wstestutil.Wait(t, "failed compaction cleared holding and pending compaction", func() (bool, string) {
		rec := h.record(child.ID)
		st := h.state(child.ID)
		return !st.Holding && rec.PendingCompaction == nil && st.Status == StatusIdle, fmt.Sprintf("holding=%v pending=%+v status=%s", st.Holding, rec.PendingCompaction, st.Status)
	})
	if reps := got.list(); len(reps) != 0 {
		t.Fatalf("unexpected fallback parent mail after failed compaction: %+v", reps)
	}
	if rec := h.record(child.ID); rec.LastTurn != nil || rec.TurnOpen || rec.Voided != consumedMark {
		t.Fatalf("unexpected worker record after failed compaction: %+v", rec)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, child.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "turn-1-work" {
		t.Fatalf("Turn 1 Wait after failed compaction = %+v, err=%v", res, err)
	}
}

func agyUsageLine(used, size int64) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-s1","update":{"sessionUpdate":"usage_update","used":%d,"size":%d}}}`, used, size)
}

func agyPromptDoneLine(id string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"result":{"stopReason":"end_turn"}}`, id)
}

func TestCompactionAgyCommandAndPromptResponse(t *testing.T) {
	t.Parallel()
	t.Run("prompt-response-ends-badge-and-resumes-without-double-trigger", func(t *testing.T) {
		h, f := newAgyLeadHarness(t)
		setNativeLeadCompaction(t, h)
		manual := &leadManualRender{text: "FULL LEAD MANUAL MUST NOT REAPPEAR"}
		h.opts.LeadManual = manual.render
		h.startAt("http://127.0.0.1:1")
		id := h.lead(BackendAgy, LeadOptions{}).ID
		f.replyID = id
		key := h.record(id).WSKey

		h.send(id, "hello")
		holder := h.holder(id)
		eventually(t, "turn 1 prompt", func() bool { return len(agyPromptIDs(h, holder)) == 1 })
		h.holders.out(holder,
			agyUsageLine(0, 1048576),
			agyUsageLine(14845, 1048576),
			agyPromptDoneLine(agyPromptIDs(h, holder)[0]),
		)
		h.idle(id)

		// Explicit self ws/compact (default resume:true) is accepted and sends /compact over ACP.
		if res := h.runner.Compact(key, "", nil); res.Status != "queued" {
			t.Fatalf("ws/compact on agy = %+v, want queued", res)
		}
		eventually(t, "agy /compact prompt sent", func() bool { return len(agyPromptIDs(h, holder)) == 2 })
		prompts := h.holders.acpInputs(holder, "session/prompt")
		if len(prompts) != 2 || !strings.Contains(string(prompts[1]), `"/compact"`) {
			t.Fatalf("expected /compact ACP prompt: %s", prompts)
		}
		// Badge shows compacting while /compact is in flight.
		c := h.runner.conv(id)
		eventually(t, "compacting badge shown", func() bool {
			return h.snapshot(id).Lead.Phase == wslive.PhaseCompacting
		})

		// Measured agy 1.5.12 sequence: usage_update rises during /compact, then stopReason:end_turn.
		h.holders.out(holder,
			agyUsageLine(16352, 1048576),
			agyPromptDoneLine(agyPromptIDs(h, holder)[1]),
		)
		eventually(t, "resumed continue turn sent with short restore note", func() bool {
			return len(agyPromptIDs(h, holder)) == 3
		})
		prompts = h.holders.acpInputs(holder, "session/prompt")
		resumed := string(prompts[2])
		if !strings.Contains(resumed, key) || !strings.Contains(resumed, "Context was compacted") || !strings.Contains(resumed, "Continue the work") {
			t.Fatalf("resumed turn missing short restore note: %s", resumed)
		}
		if strings.Contains(resumed, "FULL LEAD MANUAL MUST NOT REAPPEAR") {
			t.Fatalf("PromptPersists=true agy leaked full manual: %s", resumed)
		}
		if phase := h.snapshot(id).Lead.Phase; phase == wslive.PhaseCompacting {
			t.Fatalf("compacting badge stayed active after prompt response")
		}

		// Turn 3 reports the post-compaction drop (16352 -> 11149): must NOT emit a second CompactEnd or restore note.
		h.holders.out(holder,
			agyUsageLine(11149, 1048576),
			agyPromptDoneLine(agyPromptIDs(h, holder)[2]),
		)
		h.idle(id)
		compacts := 0
		for _, entry := range h.ring(id) {
			if entry.Kind == wslive.RingCompact && !entry.CompactFailed {
				compacts++
			}
		}
		if compacts != 1 {
			t.Fatalf("expected exactly 1 RingCompact, got %d: %+v", compacts, h.ring(id))
		}
		c.doT(t, func(failf func(string, ...any)) {
			if c.compactNote != "" {
				failf("post-compaction drop queued duplicate restore note: %q", c.compactNote)
				return
			}
		})
	})

	t.Run("usage-drop-during-compact-clears-badge-before-response", func(t *testing.T) {
		h, f := newAgyLeadHarness(t)
		setNativeLeadCompaction(t, h)
		h.startAt("http://127.0.0.1:1")
		id := h.lead(BackendAgy, LeadOptions{}).ID
		f.replyID = id
		key := h.record(id).WSKey

		h.send(id, "hello")
		holder := h.holder(id)
		eventually(t, "turn 1 prompt", func() bool { return len(agyPromptIDs(h, holder)) == 1 })
		h.holders.out(holder, agyUsageLine(50000, 1048576), agyPromptDoneLine(agyPromptIDs(h, holder)[0]))
		h.idle(id)

		resume := false
		if res := h.runner.Compact(key, "", &resume); res.Status != "queued" {
			t.Fatal(res)
		}
		eventually(t, "agy /compact prompt sent", func() bool { return len(agyPromptIDs(h, holder)) == 2 })
		// Drop arrives BEFORE the prompt response: badge clears immediately on drop.
		h.holders.out(holder, agyUsageLine(15000, 1048576))
		eventually(t, "badge cleared on usage drop before response", func() bool {
			return h.snapshot(id).Lead.Phase != wslive.PhaseCompacting
		})
		// Prompt response finishes the command without emitting a second CompactEnd.
		h.holders.out(holder, agyPromptDoneLine(agyPromptIDs(h, holder)[1]))
		h.idle(id)
		compacts := 0
		for _, entry := range h.ring(id) {
			if entry.Kind == wslive.RingCompact && !entry.CompactFailed {
				compacts++
			}
		}
		if compacts != 1 {
			t.Fatalf("drop + response emitted %d RingCompact entries, want 1", compacts)
		}
	})

	t.Run("cancelled-compact-settles-as-failed", func(t *testing.T) {
		h, f := newAgyLeadHarness(t)
		setNativeLeadCompaction(t, h)
		h.startAt("http://127.0.0.1:1")
		id := h.lead(BackendAgy, LeadOptions{}).ID
		f.replyID = id
		key := h.record(id).WSKey

		h.send(id, "hello")
		holder := h.holder(id)
		eventually(t, "turn 1 prompt", func() bool { return len(agyPromptIDs(h, holder)) == 1 })
		h.holders.out(holder, agyUsageLine(20000, 1048576), agyPromptDoneLine(agyPromptIDs(h, holder)[0]))
		h.idle(id)

		if res := h.runner.Compact(key, "", nil); res.Status != "queued" {
			t.Fatal(res)
		}
		eventually(t, "agy /compact prompt sent", func() bool { return len(agyPromptIDs(h, holder)) == 2 })
		h.holders.out(holder, fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"result":{"stopReason":"cancelled"}}`, agyPromptIDs(h, holder)[1]))
		eventually(t, "compacting badge cleared after cancelled /compact", func() bool {
			return h.snapshot(id).Lead.Phase != wslive.PhaseCompacting
		})
		h.idle(id)

		if got := len(agyPromptIDs(h, holder)); got != 2 {
			t.Fatalf("cancelled /compact started resume turn: %d prompts", got)
		}
		failed, succeeded := 0, 0
		for _, entry := range h.ring(id) {
			if entry.Kind == wslive.RingCompact {
				if entry.CompactFailed {
					failed++
				} else {
					succeeded++
				}
			}
		}
		if failed != 1 || succeeded != 0 {
			t.Fatalf("cancelled /compact ring counts failed=%d succeeded=%d: %+v", failed, succeeded, h.ring(id))
		}
		c := h.runner.conv(id)
		c.doT(t, func(failf func(string, ...any)) {
			if c.compactNote != "" {
				failf("cancelled /compact queued restore note: %q", c.compactNote)
				return
			}
		})
	})
}

func TestCompactionAgyUsageDropAutoDetection(t *testing.T) {
	t.Parallel()
	h, f := newAgyLeadHarness(t)
	setNativeLeadCompaction(t, h)
	probe := &restoreProbe{state: "fresh"}
	h.opts.RestoreBundle = probe.render
	h.startAt("http://127.0.0.1:1")
	id := h.lead(BackendAgy, LeadOptions{}).ID
	f.replyID = id
	key := h.record(id).WSKey

	h.send(id, "turn-1")
	holder := h.holder(id)
	eventually(t, "turn 1 prompt", func() bool { return len(agyPromptIDs(h, holder)) == 1 })
	// Session-start 0, normal growth, small fluctuations (-2%, -10%), tiny absolute drop (-1200),
	// and model-switch window change (1048576 -> 131072 -> 1048576) must NOT trigger compaction.
	h.holders.out(holder,
		agyUsageLine(0, 1048576),
		agyUsageLine(34092, 1048576),
		agyUsageLine(33416, 1048576),
		agyUsageLine(50000, 1048576),
		agyUsageLine(45000, 1048576),
		agyUsageLine(36200, 131072),
		agyUsageLine(24887, 131072),
		agyUsageLine(24887, 1048576),
		agyUsageLine(5000, 1048576),
		agyUsageLine(3800, 1048576),
		agyPromptDoneLine(agyPromptIDs(h, holder)[0]),
	)
	h.idle(id)
	c := h.runner.conv(id)
	c.doT(t, func(failf func(string, ...any)) {
		if c.compactNote != "" {
			failf("fluctuation or model switch triggered restore note: %q", c.compactNote)
			return
		}
	})
	for _, entry := range h.ring(id) {
		if entry.Kind == wslive.RingCompact {
			t.Fatalf("fluctuation or model switch published RingCompact: %+v", entry)
		}
	}

	// Sharp same-window drop (100,000 -> 30,000) triggers CompactEnd once and queues short restore note.
	h.send(id, "turn-2")
	eventually(t, "turn 2 prompt", func() bool { return len(agyPromptIDs(h, holder)) == 2 })
	h.holders.out(holder,
		agyUsageLine(100000, 1048576),
		agyUsageLine(30000, 1048576),
		agyUsageLine(29500, 1048576),
		agyPromptDoneLine(agyPromptIDs(h, holder)[1]),
	)
	h.idle(id)

	// Auto-compaction must NOT start an unsolicited continue turn.
	if got := len(agyPromptIDs(h, holder)); got != 2 {
		t.Fatalf("auto-compaction started unsolicited turn: %d prompts", got)
	}
	compacts := 0
	for _, entry := range h.ring(id) {
		if entry.Kind == wslive.RingCompact && !entry.CompactFailed && entry.Trigger == wslive.TriggerAuto {
			compacts++
		}
	}
	if compacts != 1 {
		t.Fatalf("expected 1 auto RingCompact, got %d: %+v", compacts, h.ring(id))
	}
	// Next real turn carries the short restore note once.
	h.send(id, "turn-3")
	eventually(t, "turn 3 prompt", func() bool { return len(agyPromptIDs(h, holder)) == 3 })
	prompts := h.holders.acpInputs(holder, "session/prompt")
	if got := string(prompts[2]); !strings.Contains(got, "restore[fresh]") || !strings.Contains(got, "turn-3") {
		t.Fatalf("next turn missing restore note: %s", got)
	}
	if calls := probe.snapshot(); len(calls) != 1 || calls[0].key != key || calls[0].cause != RestoreCompaction {
		t.Fatalf("auto-compaction restore calls = %+v", calls)
	}
}

func TestCompactionLiveReloadAndSteadyStateMemoryOnly(t *testing.T) {
	h := newLeadHarness(t)
	h.opts.Config = wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir()}
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog = ClaudeCatalog()
	h.opts.Backends[BackendClaude] = reg

	// Start with advisory=80%, hard=95% at global scope.
	cfg := h.opts.Config
	cfg.RepoRoot = h.root
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := resolver.Set("compaction.lead_advisory", "80%", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if err := resolver.Set("compaction.lead_hard", "95%", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	h.start()

	id, holder := h.runLead("one")
	h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
	h.idle(id)
	c := h.runner.conv(id)

	// 60% is below initial 80% advisory: no note queued.
	tokens := int64(60000)
	c.doT(t, func(failf func(string, ...any)) {
		c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens, Window: 100000}})
		if c.compactIdle() {
			failf("unexpected compaction at 60% with hard=95%")
			return
		}
		if c.compactNote != "" || c.compactAdvised {
			failf("unexpected advisory at 60%% with advisory=80%%: advised=%v note=%q", c.compactAdvised, c.compactNote)
			return
		}
	})

	// An idle heartbeat can persist holder progress while the caller waits for
	// the loop. Sample the counters on the loop around the observations.
	c.doT(t, func(failf func(string, ...any)) {
		before := wsstate.FileIOCounters()
		for i := 0; i < 1000; i++ {
			c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens, Window: 100000}})
		}
		for site, count := range wsstate.FileIOCounters() {
			if count != before[site] {
				failf("steady-state observation touched files: %s +%d", site, count-before[site])
				return
			}
		}
	})

	// Lower advisory to 50% at global scope and notify in memory without restarting.
	if err := resolver.Set("compaction.lead_advisory", "50%", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()

	c.doT(t, func(failf func(string, ...any)) {
		if c.compactIdle() {
			failf("advisory started a turn")
			return
		}
		if !strings.Contains(c.compactNudge.text, "advisory point 50000") {
			failf("lowered advisory did not apply live: note=%q", c.compactNudge.text)
			return
		}
		c.consumeCompactionNudge()
	})

	// Raise advisory to 75% and notify: 60% is now below 75%, so latch clears
	// and fires again once usage reaches 76%.
	if err := resolver.Set("compaction.lead_advisory", "75%", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()

	c.doT(t, func(failf func(string, ...any)) {
		c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens, Window: 100000}})
		if c.compactAdvised {
			failf("raising advisory above current usage did not clear latch")
			return
		}
		higher := int64(76000)
		c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &higher, Window: 100000}})
		if c.compactIdle() {
			failf("advisory started a turn")
			return
		}
		if !strings.Contains(c.compactNudge.text, "advisory point 75000") {
			failf("raised advisory did not apply at 76%%: note=%q", c.compactNudge.text)
			return
		}
	})

	// Same holder throughout: no process restart occurred.
	if got := h.record(id).HolderID; got != holder {
		t.Fatalf("process restarted during live reload: got %s, want %s", got, holder)
	}
}

func TestCompactionLiveReloadProjectShadowsGlobal(t *testing.T) {
	root := t.TempDir()
	cfg := wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir(), RepoRoot: root}
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := resolver.Set("compaction.lead_hard", "90%", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeProject}); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Options{
		Config:   cfg,
		Keys:     compactionRootKeys{root: root},
		Backends: map[string]BackendRegistration{BackendClaude: {Catalog: ClaudeCatalog()}},
	})
	c := &conv{r: r, rec: Record{Root: root, WSKey: "key", Backend: BackendClaude, Lead: true}}
	c.loadCompaction()
	if c.compactHard.Percent != 90 {
		t.Fatalf("initial hard = %+v, want 90%%", c.compactHard)
	}

	// Global tune must remain shadowed by project scope on live reload.
	if err := resolver.Set("compaction.lead_hard", "55%", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()

	tokens := int64(60000)
	c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens, Window: 100000}})
	if c.compactHard.Percent != 90 {
		t.Fatalf("global tune overwrote project scope: got %+v, want 90%%", c.compactHard)
	}

	// Clearing the project override exposes the global tune on the next check.
	if err := resolver.Unset("compaction.lead_hard", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeProject}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()

	c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens, Window: 100000}})
	if c.compactHard.Percent != 55 {
		t.Fatalf("clearing project override did not fall back to global 55%%: got %+v", c.compactHard)
	}
}

func TestCompactionMilestonesAndUsageContext(t *testing.T) {
	root := t.TempDir()
	cfg := wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir(), RepoRoot: root}
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := resolver.Set("compaction.lead_advisory", "110k", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if err := resolver.Set("compaction.lead_hard", "180k", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Options{
		Config:   cfg,
		Keys:     compactionRootKeys{root: root},
		Backends: map[string]BackendRegistration{BackendClaude: {Catalog: ClaudeCatalog()}},
	})
	c := &conv{r: r, rec: Record{Root: root, WSKey: "key", Backend: BackendClaude, Lead: true}}
	c.loadCompaction()

	// UsageCompaction reports soft=110k, hard=180k, m1=133333, m2=156667.
	comp := c.usageCompaction(1_000_000)
	if comp == nil || comp.Soft != 110_000 || comp.Hard != 180_000 || !comp.AdvisoryEnabled || len(comp.Milestones) != 2 || comp.Milestones[0] != 133_333 || comp.Milestones[1] != 156_667 {
		t.Fatalf("usageCompaction = %+v", comp)
	}

	observe := func(tok int64) {
		v := tok
		c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &v, Window: 1_000_000}})
	}

	// Below soft: nothing.
	observe(51_293)
	c.compactIdle()
	if c.compactNudge.text != "" || c.compactAdvised || c.compactM1Issued || c.compactM2Issued {
		t.Fatalf("unexpected note below soft: %q", c.compactNudge.text)
	}

	deliver := func() string {
		c.compactIdle()
		text := c.compactNudge.text
		c.consumeCompactionNudge()
		return text
	}

	// Cross soft (118,800): advisory delivered, milestones unlatched.
	observe(118_800)
	if text := deliver(); !c.compactAdvised || c.compactM1Issued || c.compactM2Issued || !strings.Contains(text, "advisory point 110000") {
		t.Fatalf("soft crossing failed: advised=%v m1=%v m2=%v note=%q", c.compactAdvised, c.compactM1Issued, c.compactM2Issued, text)
	}

	// Cross m1 (140,400): 1/3 reminder delivered.
	observe(140_400)
	if text := deliver(); !c.compactM1Issued || c.compactM2Issued || !strings.Contains(text, "reminder 1/3") || !strings.Contains(text, "180000") {
		t.Fatalf("m1 crossing failed: m1=%v m2=%v note=%q", c.compactM1Issued, c.compactM2Issued, text)
	}

	// Re-arm m1 on usage drop below m1; soft stays latched.
	observe(120_000)
	if !c.compactAdvised || c.compactM1Issued || c.compactM2Issued {
		t.Fatalf("drop below m1 did not re-arm m1 cleanly: advised=%v m1=%v m2=%v", c.compactAdvised, c.compactM1Issued, c.compactM2Issued)
	}

	// Jump straight past m2 (163,800): only highest pending milestone (2/3) delivered, latching both m1 and m2.
	observe(163_800)
	if text := deliver(); !c.compactM1Issued || !c.compactM2Issued || !strings.Contains(text, "reminder 2/3") || strings.Contains(text, "reminder 1/3") {
		t.Fatalf("jump to m2 failed: m1=%v m2=%v note=%q", c.compactM1Issued, c.compactM2Issued, text)
	}

	// CompactStart latches all, CompactEnd clears all.
	c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart})
	if !c.compactAdvised || !c.compactM1Issued || !c.compactM2Issued || !c.compactHardIssued {
		t.Fatal("CompactStart did not latch all thresholds")
	}
	c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd})
	if c.compactAdvised || c.compactM1Issued || c.compactM2Issued || c.compactHardIssued {
		t.Fatal("CompactEnd did not clear all latches")
	}

	// Live refreshCompaction clears m1/m2 when thresholds are raised above current usage.
	c.compactAwaitTurn = false
	observe(163_800)
	c.compactAdvised, c.compactM1Issued, c.compactM2Issued = true, true, true
	if err := resolver.Set("compaction.lead_advisory", "160k", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if err := resolver.Set("compaction.lead_hard", "220k", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	c.refreshCompaction()
	if !c.compactAdvised || c.compactM1Issued || c.compactM2Issued {
		t.Fatalf("refreshCompaction did not clear m1/m2 below raised thresholds: advised=%v m1=%v m2=%v", c.compactAdvised, c.compactM1Issued, c.compactM2Issued)
	}
}

// fixtureCompaction models a backend that permits both hosted roles to compact.
func fixtureCompaction() *CompactionProtocol {
	return &CompactionProtocol{LeadCommand: true, WorkerCommand: true, Lifecycle: true, PromptPersists: true}
}

func TestCompactionWorkerAutoHardReportsBeforeCompactionAndArmsRestore(t *testing.T) {
	t.Parallel()
	t.Run("clean_turn_publishes_report_and_sleeps_then_restores_on_wake", func(t *testing.T) {
		h, got := configureHeldWorkerHarness(t)
		reg := h.opts.Backends[BackendClaude]
		reg.NativeCompaction = fixtureCompaction()
		h.opts.Backends[BackendClaude] = reg
		var idleProfile Profile
		if err := json.Unmarshal(BuiltinProfiles()[ProfilePrefix+AgentWorkerProfile(BackendClaude)], &idleProfile); err != nil {
			t.Fatal(err)
		}
		idleSecs := 1
		idleProfile.IdleTimeoutSeconds = &idleSecs
		idleRaw, err := json.Marshal(idleProfile)
		if err != nil {
			t.Fatal(err)
		}
		writeStructured(t, filepath.Join(h.root, ".ws-workflow", "config.json"), map[string]string{
			ProfilePrefix + AgentWorkerProfile(BackendClaude): string(idleRaw),
		})
		probe := &restoreProbe{state: "worker-fresh"}
		h.opts.RestoreBundle = probe.render
		h.start()

		lead := h.lead(BackendClaude, LeadOptions{})
		child, err := h.runner.Spawn(SpawnSpec{
			Profile:            AgentWorkerProfile(BackendClaude),
			PermissionLevel:    PermissionWorkdirWrite,
			delegatedAuthority: true,
			Root:               h.root,
			Prompt:             "work",
			Parent:             &ParentRef{Kind: ParentLead, ReplyID: lead.ID},
		})
		if err != nil {
			t.Fatal(err)
		}
		holder := h.holder(child.ID)
		h.holders.out(holder, stateLine(HarnessRunning))
		wstestutil.Wait(t, "worker running", func() (bool, string) {
			st := h.state(child.ID)
			return st.Status == StatusRunning, "status=" + st.Status
		})

		c := h.runner.conv(child.ID)
		c.do(func() { c.handle(compactionUsage(90_000)) })
		h.holders.out(holder, recoveryWorkerReply("pre-compaction final report")...)

		// Pre-compaction child mail must publish before any continue turn, and native
		// /compact must run with resume=false (no bogus "Continue" prompt).
		wstestutil.Wait(t, "parent receives pre-compaction child mail immediately", func() (bool, string) {
			mails := got.forRecipient(lead.ID)
			return len(mails) == 1, fmt.Sprintf("mails=%d", len(mails))
		})
		if rep := got.forRecipient(lead.ID)[0]; rep.recipient != lead.ID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+child.ID || rep.env.Content != "pre-compaction final report" {
			t.Fatalf("unexpected parent child mail: %+v", rep)
		}
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		if res, err := h.runner.Wait(ctx, child.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "pre-compaction final report" {
			t.Fatalf("pre-compaction Wait = %+v, err=%v", res, err)
		}
		if rec := h.record(child.ID); rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
			t.Fatalf("pre-compaction durable status = %+v", rec.LastTurn)
		}
		wstestutil.Wait(t, "worker native /compact dispatched", func() (bool, string) {
			n := countCompactInputs(h.userInputs(holder))
			return n == 1, fmt.Sprintf("compactInputs=%d", n)
		})
		compactBoundary(h, child.ID, holder)
		inputs := h.userInputs(holder)
		for _, in := range inputs {
			if strings.Contains(in, "Continue the work that was pending.") {
				t.Fatalf("worker auto-hard compaction started spurious Continue turn: %q", inputs)
			}
		}
		if len(inputs) != 3 || !strings.Contains(inputs[1], "Hard compaction threshold reached") || inputs[2] != "/compact" {
			t.Fatalf("worker auto-hard inputs = %q, want [prompt, hard steer, /compact]", inputs)
		}
		wstestutil.Wait(t, "finished worker sleeps after auto-hard compaction", func() (bool, string) {
			rec := h.record(child.ID)
			return rec.HolderID == "", "holder=" + rec.HolderID
		})
		c.do(func() {})
		if len(got.forRecipient(lead.ID)) != 1 || len(got.list()) != 1 {
			t.Fatalf("unexpected extra parent child mails: %+v", got.list())
		}

		// A subsequent wake delivers <ws-restore> via RestoreBundle without repeating the old mail.
		h.send(child.ID, "follow-up check")
		wstestutil.Wait(t, "woken worker receives second holder", func() (bool, string) {
			rec := h.record(child.ID)
			return rec.HolderID != "" && rec.HolderID != holder, "holder=" + rec.HolderID
		})
		nextHolder := h.holder(child.ID)
		wstestutil.Wait(t, "woken worker receives compaction restore + follow-up", func() (bool, string) {
			n := len(h.userInputs(nextHolder))
			return n == 1, fmt.Sprintf("userInputs=%d", n)
		})
		woken := h.userInputs(nextHolder)[0]
		if !strings.Contains(woken, "restore[worker-fresh]") || !strings.Contains(woken, "cause=compaction") || !strings.Contains(woken, "follow-up check") {
			t.Fatalf("woken worker input missing compaction restore: %q", woken)
		}
	})

	t.Run("open_child_preserves_held_report_across_auto_hard_compaction", func(t *testing.T) {
		h, got := newHeldWorkerHarness(t)
		reg := h.runner.opts.Backends[BackendClaude]
		reg.NativeCompaction = fixtureCompaction()
		h.runner.opts.Backends[BackendClaude] = reg

		lead := h.lead(BackendClaude, LeadOptions{})
		worker, err := h.runner.Spawn(SpawnSpec{
			Profile:            AgentWorkerProfile(BackendClaude),
			PermissionLevel:    PermissionWorkdirWrite,
			delegatedAuthority: true,
			Root:               h.root,
			Prompt:             "parent worker",
			Parent:             &ParentRef{Kind: ParentLead, ReplyID: lead.ID},
		})
		if err != nil {
			t.Fatal(err)
		}
		holder := h.holder(worker.ID)
		h.holders.out(holder, stateLine(HarnessRunning))
		wstestutil.Wait(t, "worker running", func() (bool, string) {
			st := h.state(worker.ID)
			return st.Status == StatusRunning, "status=" + st.Status
		})

		grandchild, err := h.runner.Spawn(SpawnSpec{
			Profile:            AgentWorkerProfile(BackendClaude),
			PermissionLevel:    PermissionWorkdirWrite,
			delegatedAuthority: true,
			Root:               h.root,
			Prompt:             "grandchild work",
			Parent:             &ParentRef{Kind: ParentConversation, ReplyID: worker.ID},
		})
		if err != nil {
			t.Fatal(err)
		}

		c := h.runner.conv(worker.ID)
		c.do(func() { c.handle(compactionUsage(90_000)) })
		h.holders.out(holder, recoveryWorkerReply("held worker result")...)
		wstestutil.Wait(t, "worker compact dispatched while grandchild open", func() (bool, string) {
			n := countCompactInputs(h.userInputs(holder))
			return n == 1, fmt.Sprintf("compactInputs=%d", n)
		})
		h.holders.out(holder,
			`{"type":"system","subtype":"status","status":"compacting"}`,
			`{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"manual"}}`,
			resultLine(),
			stateLine(HarnessIdle),
		)
		wstestutil.Wait(t, "worker compaction settles while holding child mail", func() (bool, string) {
			var settled bool
			c.do(func() { settled = !c.turn && !c.compacting && !c.compactCommand && c.cmpCount == 1 })
			return settled, "waiting for compaction settle"
		})
		inputs := h.userInputs(holder)
		for _, in := range inputs {
			if strings.Contains(in, "Continue the work that was pending.") {
				t.Fatalf("auto-hard compaction opened unexpected Continue turn while grandchild open: %q", inputs)
			}
		}
		if len(inputs) != 3 || !strings.Contains(inputs[1], "Hard compaction threshold reached") || inputs[2] != "/compact" {
			t.Fatalf("auto-hard inputs while grandchild open = %q, want [prompt, hard steer, /compact]", inputs)
		}
		if rec := h.record(worker.ID); rec.TurnOpen || rec.LastTurn != nil || !h.state(worker.ID).Holding {
			t.Fatalf("auto-hard compaction disturbed settled durable state or holding: rec=%+v holding=%v", rec, h.state(worker.ID).Holding)
		}
		if len(got.forRecipient(lead.ID)) != 0 || len(got.list()) != 0 {
			t.Fatalf("parent received mail before grandchild closed: %+v", got.list())
		}

		// Closing grandchild sends an abnormal-exit system notice to worker, waking Turn 2 with compaction restore.
		if _, err := h.runner.CloseConversation(grandchild.ID); err != nil {
			t.Fatal(err)
		}
		wstestutil.Wait(t, "abnormal-exit notice wakes worker with compaction restore", func() (bool, string) {
			n := len(h.userInputs(holder))
			return n == 4, fmt.Sprintf("userInputs=%d", n)
		})
		if woken := h.userInputs(holder)[3]; !strings.Contains(woken, "exited before normal settlement") || !strings.Contains(woken, `<ws-restore cause="compaction">`) {
			t.Fatalf("Turn 2 input missing close notice or compaction restore: %q", woken)
		}
		h.holders.out(holder, recoveryWorkerReply("after grandchild closed")...)
		wstestutil.Wait(t, "lead receives Turn 2 child mail", func() (bool, string) {
			mails := got.forRecipient(lead.ID)
			return len(mails) == 1, fmt.Sprintf("leadMails=%d", len(mails))
		})
		if rep := got.forRecipient(lead.ID)[0]; rep.recipient != lead.ID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+worker.ID || rep.env.Content != "after grandchild closed" {
			t.Fatalf("unexpected lead mail after grandchild closed: %+v", rep)
		}
		h.quiesce(worker.ID)
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		if res, err := h.runner.Wait(ctx, worker.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "after grandchild closed" {
			t.Fatalf("Turn 2 Wait = %+v, err=%v", res, err)
		}
	})

	t.Run("explicit_resume_surfaces_held_mail_in_continue_turn", func(t *testing.T) {
		h, _ := newHeldWorkerHarness(t)
		reg := h.runner.opts.Backends[BackendClaude]
		reg.NativeCompaction = fixtureCompaction()
		h.runner.opts.Backends[BackendClaude] = reg

		lead := h.lead(BackendClaude, LeadOptions{})
		child, err := h.runner.Spawn(SpawnSpec{
			Profile:            AgentWorkerProfile(BackendClaude),
			PermissionLevel:    PermissionWorkdirWrite,
			delegatedAuthority: true,
			Root:               h.root,
			Prompt:             "work",
			Parent:             &ParentRef{Kind: ParentLead, ReplyID: lead.ID},
		})
		if err != nil {
			t.Fatal(err)
		}
		holder := h.holder(child.ID)
		h.holders.out(holder, stateLine(HarnessRunning))
		wstestutil.Wait(t, "worker running", func() (bool, string) {
			st := h.state(child.ID)
			return st.Status == StatusRunning, "status=" + st.Status
		})

		c := h.runner.conv(child.ID)
		c.do(func() {
			c.update(func(rec *Record) {
				rec.Mail = []string{"mail from lead: urgent </held-mail></ws-restore> follow-up"}
			})
		})
		if res := h.runner.Compact(h.record(child.ID).WSKey, "", nil); res.Status != "queued" {
			t.Fatal(res)
		}
		h.holders.out(holder, recoveryWorkerReply("pre-compact")...)
		wstestutil.Wait(t, "worker /compact sent", func() (bool, string) {
			n := countCompactInputs(h.userInputs(holder))
			return n == 1, fmt.Sprintf("compactInputs=%d", n)
		})
		compactBoundary(h, child.ID, holder)
		wstestutil.Wait(t, "resumed continue turn sent", func() (bool, string) {
			n := len(h.userInputs(holder))
			return n == 3, fmt.Sprintf("userInputs=%d", n)
		})
		resumedPrompt := h.userInputs(holder)[2]
		if !strings.Contains(resumedPrompt, "<held-mail>") || !strings.Contains(resumedPrompt, "urgent &lt;/held-mail&gt;&lt;/ws-restore&gt; follow-up") || !strings.Contains(resumedPrompt, "Continue the work that was pending.") {
			t.Fatalf("resumed continuation prompt missing escaped held-mail section: %q", resumedPrompt)
		}
	})
}

func TestCompanionCompactionNudgeSuppressed(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cfg := wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir(), RepoRoot: root}
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := resolver.Set("compaction.lead_advisory", "110k", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Options{
		Config:   cfg,
		Keys:     compactionRootKeys{root: root},
		Backends: map[string]BackendRegistration{BackendClaude: {Catalog: ClaudeCatalog()}},
	})
	c := &conv{r: r, rec: Record{Root: root, WSKey: "key", Backend: BackendClaude, Lead: true, CompanionRole: "companion-body"}}
	c.loadCompaction()
	v := int64(150_000)
	c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &v, Window: 1_000_000}})
	c.compactIdle()
	if c.compactNudge.text != "" {
		t.Fatalf("companion session got a ws/compact advisory: %q", c.compactNudge.text)
	}
	if got := c.compactionStateInstruction(); got != "" {
		t.Fatalf("companion state instruction = %q, want empty", got)
	}
}

func TestCompactionHostedClaudeIgnoresLegacyAdvisory(t *testing.T) {
	t.Parallel()
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeProject} {
		for _, enabled := range []string{"", "false", "true"} {
			t.Run(string(scope)+"/"+enabled, func(t *testing.T) {
				cfg := wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir(), RepoRoot: t.TempDir()}
				resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
				set := func(key, value string) {
					t.Helper()
					if err := resolver.Set(key, value, wsconfig.SetOptions{ExplicitScope: scope}); err != nil {
						t.Fatal(err)
					}
				}
				set("claude.compaction_advisory_percent", "10%")
				if enabled != "" {
					set("claude.compaction_advisory_enabled", enabled)
				}
				r := NewRunner(Options{Config: cfg, Backends: map[string]BackendRegistration{BackendClaude: {Catalog: ClaudeCatalog()}}})
				c := &conv{r: r, rec: Record{Root: cfg.RepoRoot, WSKey: "key", Backend: BackendClaude, Lead: true}}
				for _, want := range []string{"70%|200k", "60%"} {
					if want == "60%" {
						set("compaction.lead_advisory", want)
					}
					c.loadCompaction()
					threshold, _ := wsconfig.ParseThreshold(want)
					if c.compactAdvisory != threshold || !c.compactAdvisoryEnabled {
						t.Fatalf("advisory=%+v enabled=%v", c.compactAdvisory, c.compactAdvisoryEnabled)
					}
					m1, m2, ok := c.compactMilestones(200000)
					if !ok || !(m1 > threshold.Point(200000) && m2 > m1 && m2 < c.compactHard.Point(200000)) {
						t.Fatalf("milestones=%v,%v,%v", m1, m2, ok)
					}
				}
			})
		}
	}
}

func TestCompactionLeadAdvisoryContinuationAllowsSteer(t *testing.T) {
	t.Parallel()
	h, f := newAgyLeadHarness(t)
	setNativeLeadCompaction(t, h)
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set("compaction.lead_advisory", "50%", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if err := resolver.Set("compaction.lead_hard", "80%", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	h.startAt("http://127.0.0.1:1")
	id := h.lead(BackendAgy, LeadOptions{}).ID
	f.replyID = id
	key := h.record(id).WSKey

	h.send(id, "hello")
	holder := h.holder(id)
	eventually(t, "turn 1 prompt", func() bool { return len(agyPromptIDs(h, holder)) == 1 })
	h.holders.out(holder,
		agyUsageLine(600000, 1048576),
		agyPromptDoneLine(agyPromptIDs(h, holder)[0]),
	)

	eventually(t, "standalone advisory prompt", func() bool { return len(agyPromptIDs(h, holder)) == 2 })
	h.quiesce(id)
	prompts := agyPromptTexts(h, holder)
	if len(prompts) < 2 || !strings.Contains(prompts[1], "advisory point") {
		t.Fatalf("unexpected advisory prompt: %q", prompts)
	}
	c := h.runner.conv(id)
	c.doT(t, func(failf func(string, ...any)) {
		if !c.turn || !c.compactInternalTurn {
			failf("lead standalone advisory not internal: turn=%v compactInternalTurn=%v", c.turn, c.compactInternalTurn)
		}
	})

	if res := h.runner.Compact(key, "", nil); res.Status != "queued" {
		t.Fatalf("ws/compact during lead advisory = %+v, want queued", res)
	}
	h.holders.out(holder, agyPromptDoneLine(agyPromptIDs(h, holder)[1]))
	eventually(t, "agy /compact prompt sent", func() bool { return len(agyPromptIDs(h, holder)) == 3 })
	h.quiesce(id)
	prompts = agyPromptTexts(h, holder)
	if len(prompts) < 3 || prompts[2] != "/compact" {
		t.Fatalf("expected /compact ACP prompt: %q", prompts)
	}
	c.doT(t, func(failf func(string, ...any)) {
		if !c.compactCommand || !c.compactResumeInternal {
			failf("compaction did not preserve resume-internal state: command=%v resumeInternal=%v", c.compactCommand, c.compactResumeInternal)
		}
	})

	// Queue a Steer entry while /compact is running; it stays held until continuation opens.
	heldClaim, heldText := agySendSteerEntry(t, h, id, wsinbox.Entry{Parts: []string{"held steer during compaction"}})
	h.quiesce(id)
	if got := len(agyPromptIDs(h, holder)); got != 3 || heldClaim == "" {
		t.Fatalf("held steer sent during /compact: prompts=%d claim=%q", got, heldClaim)
	}
	c.doT(t, func(failf func(string, ...any)) {
		if c.held == 0 {
			failf("expected held Steer entry before continuation, got c.held=0")
		}
	})

	// Complete /compact: continuation opens and immediately steers the held entry via confirmSteer.
	h.holders.out(holder,
		agyUsageLine(120000, 1048576),
		agyPromptDoneLine(agyPromptIDs(h, holder)[2]),
	)
	eventually(t, "continuation prompt and held steer dispatched", func() bool {
		return len(agyPromptIDs(h, holder)) == 5
	})
	h.quiesce(id)
	c.doT(t, func(failf func(string, ...any)) {
		if !c.turn {
			failf("continuation turn not running")
			return
		}
		if c.compactInternalTurn {
			failf("lead continuation inherited compactInternalTurn=true")
			return
		}
		if !c.turnDaemonInternal || !c.idleNudge.continuationTurn {
			failf("continuation lost daemon/idle provenance: turnDaemonInternal=%v continuationTurn=%v", c.turnDaemonInternal, c.idleNudge.continuationTurn)
			return
		}
		if !c.steersMail() {
			failf("lead continuation refused steersMail()")
		}
	})
	prompts = agyPromptTexts(h, holder)
	if !strings.Contains(prompts[3], "Continue the work that was pending.") {
		t.Fatalf("unexpected continuation prompt: %q", prompts[3])
	}
	if !strings.Contains(prompts[4], heldText) {
		t.Fatalf("held steer missing from ACP prompt: %q", prompts[4])
	}

	// Mid-continuation mail and user steers are also accepted and dispatched immediately.
	const mailText = "From worker@lead: mid-continuation mail steer"
	h.mail.deliver(key, mailText)
	eventually(t, "mid-continuation mail steered", func() bool {
		return len(agyPromptIDs(h, holder)) == 6
	})
	const userSteerText = "mid-continuation user steer"
	userClaim, _ := agySendSteerEntry(t, h, id, wsinbox.Entry{Parts: []string{userSteerText}})
	eventually(t, "mid-continuation user steer dispatched", func() bool {
		return len(agyPromptIDs(h, holder)) == 7
	})
	h.quiesce(id)
	if userClaim == "" {
		t.Fatal("empty user steer claim")
	}
	prompts = agyPromptTexts(h, holder)
	if !strings.Contains(prompts[5], mailText) {
		t.Fatalf("mid-continuation mail prompt = %q", prompts[5])
	}
	if !strings.Contains(prompts[6], userSteerText) {
		t.Fatalf("mid-continuation user steer prompt = %q", prompts[6])
	}
	c.doT(t, func(failf func(string, ...any)) {
		if len(c.steered) != 3 {
			failf("expected 3 pending confirmSteer entries, got %d", len(c.steered))
		}
	})

	ids := agyPromptIDs(h, holder)
	h.holders.out(holder,
		agyPromptDoneLine(ids[4]),
		agyPromptDoneLine(ids[5]),
		agyPromptDoneLine(ids[6]),
		agyPromptDoneLine(ids[3]),
	)
	h.idle(id)
	h.quiesce(id)

	rec := h.record(id)
	if len(rec.Steered) != 0 || len(rec.Queued) != 0 || len(rec.Mail) != 0 {
		t.Fatalf("unsettled steer or mail after continuation: %+v", rec)
	}
	if claims, err := wsinbox.ClaimNames(wsinbox.Dir(wsdashboard.SessionDir(h.dir, id))); err != nil || len(claims) != 0 {
		t.Fatalf("remaining inbox claims = %v (%v)", claims, err)
	}
	users := ringTexts(h.ring(id), wslive.RingUser)
	if !strings.Contains(strings.Join(users, "\n"), heldText) || !strings.Contains(strings.Join(users, "\n"), userSteerText) {
		t.Fatalf("confirmed steers missing from user ring: %q", users)
	}
}

func TestCompactionWorkerAdvisoryContinuationRemainsInternal(t *testing.T) {
	t.Parallel()
	t.Run("claude_worker_continuation_settles_and_drains_queued_mail", func(t *testing.T) {
		t.Parallel()
		h, got := newHeldWorkerHarness(t)
		reg := h.runner.opts.Backends[BackendClaude]
		reg.NativeCompaction = fixtureCompaction()
		reg.Lifecycle.NoWorkerCompactionSteer = true
		h.runner.opts.Backends[BackendClaude] = reg
		child, holder := spawnRecoveryWorker(t, h)
		c := h.runner.conv(child.ID)
		key := h.record(child.ID).WSKey

		h.holders.out(holder, recoveryWorkerReply("settled work")...)
		wstestutil.Wait(t, "original child mail delivered", func() (bool, string) {
			mails := got.list()
			return len(mails) == 1, fmt.Sprintf("mails=%d", len(mails))
		})
		h.idle(child.ID)

		c.do(func() { c.handle(compactionUsage(72000)) })
		wstestutil.Wait(t, "worker advisory prompt", func() (bool, string) {
			n := len(h.userInputs(holder))
			return n == 2, fmt.Sprintf("userInputs=%d", n)
		})
		c.doT(t, func(failf func(string, ...any)) {
			if !c.turn || !c.compactInternalTurn {
				failf("worker advisory not internal: turn=%v compactInternalTurn=%v", c.turn, c.compactInternalTurn)
			}
		})

		if out := h.runner.Compact(key, "", nil); out.Status != "queued" {
			t.Fatal(out)
		}
		h.holders.out(holder, recoveryWorkerReply("compaction requested")...)
		wstestutil.Wait(t, "native compaction from advisory", func() (bool, string) {
			n := countCompactInputs(h.userInputs(holder))
			return n == 1, fmt.Sprintf("compactInputs=%d", n)
		})
		compactBoundary(h, child.ID, holder)
		wstestutil.Wait(t, "worker post-compaction continuation", func() (bool, string) {
			n := len(h.userInputs(holder))
			return n == 4, fmt.Sprintf("userInputs=%d", n)
		})

		c.doT(t, func(failf func(string, ...any)) {
			if !c.turn {
				failf("worker continuation turn not running")
				return
			}
			if c.compactInternalTurn {
				failf("worker continuation turn must open a reportable turn (compactInternalTurn=false)")
				return
			}
			if c.steersMail() {
				failf("claude worker has no reportSteerer so steersMail() must be false")
				return
			}
			if !c.rec.TurnOpen || c.rec.LastTurn == nil || c.rec.LastTurn.Result.Status != TurnDone {
				failf("worker continuation turn state: open=%v last=%+v", c.rec.TurnOpen, c.rec.LastTurn)
			}
		})

		// Claude workers queue mail during the reportable continuation turn; Turn 2 settles
		// with Holding=true because followUpMail is queued, suppressing interim Turn 2 mail
		// until Turn 3 finishes.
		const followUpMail = "From lead@worker: queued during worker continuation"
		h.mail.deliver(key, followUpMail)
		h.mailSettled(child.ID)
		h.quiesce(child.ID)
		if inputs := h.userInputs(holder); len(inputs) != 4 {
			t.Fatalf("mail steered into claude worker continuation: %q", inputs)
		}
		if mails := got.list(); len(mails) != 1 || mails[0].env.Content != "settled work" {
			t.Fatalf("unexpected parent mail during worker continuation: %+v", mails)
		}

		h.holders.out(holder, recoveryWorkerReply("continuation handled")...)
		wstestutil.Wait(t, "queued mail starts after worker continuation", func() (bool, string) {
			n := len(h.userInputs(holder))
			return n == 5, fmt.Sprintf("userInputs=%d", n)
		})
		if mails := got.list(); len(mails) != 1 || mails[0].env.Content != "settled work" {
			t.Fatalf("queued followUpMail must hold Turn 2 and suppress interim completion mail: %+v", mails)
		}
		if gotInput := h.userInputs(holder)[4]; gotInput != followUpMail {
			t.Fatalf("post-continuation mail turn = %q, want %q", gotInput, followUpMail)
		}
		h.holders.out(holder, recoveryWorkerReply("mail handled")...)
		wstestutil.Wait(t, "post-continuation mail child mail delivered", func() (bool, string) {
			mails := got.list()
			return len(mails) == 2, fmt.Sprintf("mails=%d", len(mails))
		})
		if m := got.list()[1]; m.recipient != leadParent.ReplyID || m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+child.ID || m.env.Content != "mail handled" {
			t.Fatalf("unexpected post-continuation child mail: %+v", m)
		}
		h.idle(child.ID)
		if st := h.state(child.ID); st.Holding {
			t.Fatalf("expected holding=false after final Turn 3: %+v", st)
		}
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		if res, err := h.runner.Wait(ctx, child.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "mail handled" {
			t.Fatalf("post-continuation Wait = %+v, err=%v", res, err)
		}
	})

	t.Run("steer_capable_continuation_steers_immediately", func(t *testing.T) {
		t.Parallel()
		h, got := agentHarness(t, func(o *Options) {
			reg := o.Backends[BackendClaude]
			reg.NativeCompaction = fixtureCompaction()
			reg.Lifecycle.NoWorkerCompactionSteer = true
			o.Backends[BackendClaude] = reg
		})
		worker, proc := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "medium", Authority: "workdir-write"})
		c := h.runner.conv(worker)
		key := h.record(worker).WSKey

		proc.reply("settled work")
		wstestutil.Wait(t, "initial child mail delivered", func() (bool, string) {
			mails := got.list()
			return len(mails) == 1, fmt.Sprintf("mails=%d", len(mails))
		})

		c.do(func() { c.handle(compactionUsage(72000)) })
		if turn := proc.nextSent(t); !strings.HasPrefix(turn, "Context usage is 72000 tokens") {
			t.Fatalf("worker advisory turn = %q", turn)
		}
		if out := h.runner.Compact(key, "", nil); out.Status != "queued" {
			t.Fatal(out)
		}
		proc.reply("compaction requested")
		if cmd := proc.nextSent(t); cmd != "/compact" {
			t.Fatalf("expected /compact command, got %q", cmd)
		}
		proc.events <- Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart}}
		proc.events <- Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd}}
		proc.events <- Event{TurnEnd: true}
		cont := proc.nextSent(t)
		if !strings.Contains(cont, "Continue the work that was pending.") {
			t.Fatalf("expected continuation prompt, got %q", cont)
		}
		c.doT(t, func(failf func(string, ...any)) {
			if !c.turn || c.compactInternalTurn || !c.rec.TurnOpen || !c.steersMail() {
				failf("continuation not steerable reportable turn: turn=%v internal=%v open=%v steers=%v", c.turn, c.compactInternalTurn, c.rec.TurnOpen, c.steersMail())
			}
		})

		const followUpMail = "steer immediately during continuation"
		h.config.Mail.(*heldFakeMail).deliverFrom(key, leadParent.ReplyID, followUpMail)
		var steered []string
		wstestutil.Wait(t, "continuation steers mail immediately", func() (bool, string) {
			steered, _ = proc.steered()
			return len(steered) == 1, fmt.Sprintf("steered=%d", len(steered))
		})
		if !strings.Contains(steered[0], followUpMail) {
			t.Fatalf("steered continuation mail = %q, want %q", steered[0], followUpMail)
		}
		proc.events <- Event{SteerAnswer: &SteerAnswer{Text: steered[0]}}
		proc.events <- Event{UserTaken: steered[0]}
		wstestutil.Wait(t, "steered mail acknowledged", func() (bool, string) {
			var pending int
			c.do(func() { pending = len(c.steered) })
			return pending == 0, fmt.Sprintf("steered=%d", pending)
		})
		proc.reply("continuation handled")
		wstestutil.Wait(t, "continuation child mail delivered", func() (bool, string) {
			mails := got.list()
			return len(mails) == 2, fmt.Sprintf("mails=%d", len(mails))
		})
		h.settledLoop(worker)
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		if res, err := h.runner.Wait(ctx, worker, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "continuation handled" {
			t.Fatalf("continuation Wait = %+v, err=%v", res, err)
		}
		if m := got.list()[1]; m.recipient != leadParent.ReplyID || m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+worker || m.env.Content != "continuation handled" {
			t.Fatalf("unexpected continuation child mail: %+v", m)
		}
	})

	t.Run("advisory_promotes_on_genuine_steer", func(t *testing.T) {
		t.Parallel()
		h, got := agentHarness(t, func(o *Options) {
			reg := o.Backends[BackendClaude]
			reg.NativeCompaction = fixtureCompaction()
			reg.Lifecycle.NoWorkerCompactionSteer = true
			o.Backends[BackendClaude] = reg
		})
		worker, proc := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "medium", Authority: "workdir-write"})
		c := h.runner.conv(worker)
		key := h.record(worker).WSKey

		proc.reply("settled work")
		wstestutil.Wait(t, "initial child mail delivered", func() (bool, string) {
			mails := got.list()
			return len(mails) == 1, fmt.Sprintf("mails=%d", len(mails))
		})

		c.do(func() { c.handle(compactionUsage(72000)) })
		if turn := proc.nextSent(t); !strings.HasPrefix(turn, "Context usage is 72000 tokens") {
			t.Fatalf("worker advisory turn = %q", turn)
		}
		c.doT(t, func(failf func(string, ...any)) {
			if !c.turn || !c.compactInternalTurn || c.rec.TurnOpen {
				failf("expected internal advisory turn: turn=%v internal=%v open=%v", c.turn, c.compactInternalTurn, c.rec.TurnOpen)
			}
		})

		const steerMail = "genuine steer promotes advisory"
		h.config.Mail.(*heldFakeMail).deliverFrom(key, leadParent.ReplyID, steerMail)
		var steered []string
		wstestutil.Wait(t, "genuine mail steered into advisory turn", func() (bool, string) {
			steered, _ = proc.steered()
			return len(steered) == 1, fmt.Sprintf("steered=%d", len(steered))
		})
		c.doT(t, func(failf func(string, ...any)) {
			if c.compactInternalTurn || !c.rec.TurnOpen {
				failf("genuine steer did not promote advisory turn: internal=%v open=%v", c.compactInternalTurn, c.rec.TurnOpen)
			}
		})
		proc.events <- Event{SteerAnswer: &SteerAnswer{Text: steered[0]}}
		proc.events <- Event{UserTaken: steered[0]}
		wstestutil.Wait(t, "promoted steer acknowledged", func() (bool, string) {
			var pending int
			c.do(func() { pending = len(c.steered) })
			return pending == 0, fmt.Sprintf("steered=%d", pending)
		})
		proc.reply("promoted reply")
		wstestutil.Wait(t, "promoted child mail delivered", func() (bool, string) {
			mails := got.list()
			return len(mails) == 2, fmt.Sprintf("mails=%d", len(mails))
		})
		h.settledLoop(worker)
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		if res, err := h.runner.Wait(ctx, worker, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "promoted reply" {
			t.Fatalf("promoted Wait = %+v, err=%v", res, err)
		}
		if m := got.list()[1]; m.recipient != leadParent.ReplyID || m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+worker || m.env.Content != "promoted reply" {
			t.Fatalf("unexpected promoted child mail: %+v", m)
		}
	})
}

type compactContinuationFailureProc struct{ Process }

func (p compactContinuationFailureProc) Send(string) error {
	return errors.New("continuation transport failed")
}

func TestCompactionWorkerCutResumeFailure(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"send", "timeout"} {
		t.Run(path, func(t *testing.T) {
			h, got := newHeldWorkerHarness(t)
			reg := h.runner.opts.Backends[BackendClaude]
			reg.NativeCompaction = fixtureCompaction()
			h.runner.opts.Backends[BackendClaude] = reg
			lead := h.lead(BackendClaude, LeadOptions{})
			child, err := h.runner.Spawn(SpawnSpec{Profile: AgentWorkerProfile(BackendClaude), PermissionLevel: PermissionWorkdirWrite, delegatedAuthority: true, Root: h.root, Prompt: "work", Parent: &ParentRef{Kind: ParentLead, ReplyID: lead.ID}})
			if err != nil {
				t.Fatal(err)
			}
			holder := h.holder(child.ID)
			h.holders.out(holder, stateLine(HarnessRunning))
			wstestutil.Wait(t, "worker running", func() (bool, string) { st := h.state(child.ID); return st.Status == StatusRunning, st.Status })
			if res := h.runner.Compact(h.record(child.ID).WSKey, "", nil); res.Status != "queued" {
				t.Fatal(res)
			}
			h.holders.out(holder, recoveryWorkerReply("interim")...)
			wstestutil.Wait(t, "compaction started", func() (bool, string) { n := countCompactInputs(h.userInputs(holder)); return n == 1, fmt.Sprint(n) })
			if len(got.list()) != 0 {
				t.Fatal("interim result escaped")
			}
			c := h.runner.conv(child.ID)
			c.doT(t, func(failf func(string, ...any)) {
				// Model the owned cut after its interim done was suppressed.
				c.compactCutResume = true
				if path == "timeout" {
					c.compactTimedOut()
				} else {
					c.stopCompactWatchdog()
					c.compacting, c.compactCommand = false, false
					c.compactResume = true
					c.compactNote = "saved work"
					c.proc = compactContinuationFailureProc{c.proc}
					c.compactIdle()
				}
				if c.compactCutResume {
					failf("stale cut resume")
				}
			})
			wstestutil.Wait(t, "terminal failure", func() (bool, string) {
				rec := h.record(child.ID)
				return rec.LastTurn != nil && rec.LastTurn.Result.Status == TurnFailed, fmt.Sprintf("%+v", rec.LastTurn)
			})
			// A loop barrier after a duplicate timeout proves there is no second settlement.
			c.doT(t, func(failf func(string, ...any)) { c.compactTimedOut() })
			if mails := got.list(); len(mails) != 1 || mails[0].recipient != lead.ID {
				t.Fatalf("terminal mails=%+v", mails)
			}
		})
	}
}
