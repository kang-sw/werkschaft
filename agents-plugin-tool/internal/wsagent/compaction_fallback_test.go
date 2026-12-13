package wsagent

import (
	"math"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The existing backend records Send and RunCommand separately, so assertions
// distinguish Stage 1 prose from native /compact and process replacement.
func newNativeFallbackLead(t *testing.T) (*Runner, *wsCompactBackend, *conv, *wsCompactProc) {
	t.Helper()
	r, b, id := newWSCompactTestRunner(t, t.TempDir(), BackendClaude, wsconfig.CompactionModeWS, nil)
	resolver := wsconfig.NewResolver(r.opts.Config, nil, nil, nil)
	if err := resolver.Set("compaction.lead_hard."+BackendClaude, "250k", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if err := resolver.Set(wsconfig.ItemCompactionSummaryMode, wsconfig.CompactionSummaryPooled, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	if _, err := r.Send(id, "한국어 작업을 계속하세요"); err != nil {
		t.Fatal(err)
	}
	c := r.conv(id)
	wstestutil.Wait(t, "initial work accepted", func() (bool, string) {
		p := b.latest()
		if p == nil {
			return false, "no process"
		}
		sends, _ := p.sent()
		var running bool
		c.do(func() { running = c.turn })
		return len(sends) == 1 && running, "waiting for work turn"
	})
	return r, b, c, b.latest()
}

func endNativeFallbackTurn(c *conv, tokens int64) {
	c.do(func() {
		c.handle(hardUsage(tokens, 1_000_000))
		c.handle(Event{TurnEnd: true})
	})
}

func assertNativeFallbackDeferred(t *testing.T, b *wsCompactBackend, c *conv, p *wsCompactProc) {
	t.Helper()
	c.do(func() {
		if !c.compactHardIssued || !c.compactNativeFallbackDeferred || c.compactStage1Active || c.compactPending != nil {
			t.Errorf("deferred state: issued=%v deferred=%v stage1=%v pending=%+v",
				c.compactHardIssued, c.compactNativeFallbackDeferred, c.compactStage1Active, c.compactPending)
		}
	})
	// endNativeFallbackTurn joins the loop's terminal handling and kick, so
	// these negatives observe the actual fallback dispatch boundary.
	sends, cmds := p.sent()
	starts, _, _ := b.snapshot()
	if len(sends) != 2 || len(cmds) != 0 || len(starts) != 1 {
		t.Fatalf("missed Stage 1 dispatched fallback: sends=%q commands=%+v starts=%d", sends, cmds, len(starts))
	}
}

// Pin the language boundary independently of the production prompt builder.
func TestStage1CompactionPromptRequiresEnglish(t *testing.T) {
	t.Parallel()
	if !strings.Contains(stage1CompactionPrompt(), "Write the summary in English regardless of the transcript language.") {
		t.Fatal("Stage 1 must request an English summary even for a non-English transcript")
	}
}

func TestNativeFallbackThresholdPoint(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		hard    wsconfig.Threshold
		window  float64
		percent int
		want    float64
	}{
		{"zero_initialized_percent", wsconfig.Threshold{Tokens: 250_000}, 1_000_000, 0, 300_000},
		{"invalid_cached_percent", wsconfig.Threshold{Tokens: 250_000}, 1_000_000, 99, 300_000},
		{"custom", wsconfig.Threshold{Tokens: 250_000}, 1_000_000, 135, 337_500},
		{"minimum", wsconfig.Threshold{Tokens: 250_000}, 1_000_000, 100, 250_000},
		{"percent_wins", wsconfig.Threshold{Percent: 20, Tokens: 250_000}, 1_000_000, 120, 240_000},
		{"disabled", wsconfig.Threshold{}, 1_000_000, 120, math.Inf(1)},
		{"missing_window", wsconfig.Threshold{Tokens: 250_000}, 0, 120, 300_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &conv{compactHard: tc.hard, compactNativeFallbackPercent: tc.percent}
			if got := c.nativeFallbackPoint(tc.window); got != tc.want {
				t.Fatalf("nativeFallbackPoint = %v, want %v", got, tc.want)
			}
			c.compactWindow, c.compactTokens = tc.window, tc.want
			if c.aboveNativeFallback() {
				t.Fatal("stale usage crossed fallback")
			}
			if math.IsInf(tc.want, 0) {
				c.compactTokens = 1_000_000
				c.compactUsageFresh = true
				if c.aboveNativeFallback() {
					t.Fatal("disabled hard point crossed fallback")
				}
				return
			}
			c.compactUsageFresh = true
			c.compactTokens--
			if c.aboveNativeFallback() {
				t.Fatal("crossed below native fallback point")
			}
			c.compactTokens++
			if !c.aboveNativeFallback() {
				t.Fatal("equality did not cross native fallback point")
			}
		})
	}
}

func TestNativeFallbackMissedStage1DefersUntilConfiguredPoint(t *testing.T) {
	for _, tc := range []struct {
		name    string
		percent string
		below   int64
		at      int64
	}{
		{"default_120", "", 260_000, 300_000},
		{"custom_135", "135", 312_500, 337_500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, b, c, p := newNativeFallbackLead(t)
			if tc.percent != "" {
				resolver := wsconfig.NewResolver(c.r.opts.Config, nil, nil, nil)
				if err := resolver.Set(wsconfig.ItemCompactionNativeFallbackPercent, tc.percent, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
					t.Fatal(err)
				}
				NotifyCompactionConfigChanged()
			}
			endNativeFallbackTurn(c, 260_000)
			c.do(func() {
				if !c.compactStage1Active || !c.compactStage1Auto || !c.compactHardIssued {
					t.Errorf("hard crossing did not start automatic Stage 1")
				}
			})
			if sends, cmds := p.sent(); len(sends) != 2 || sends[1] != stage1CompactionPrompt() || len(cmds) != 0 {
				t.Fatalf("hard crossing: sends=%q commands=%+v", sends, cmds)
			}
			if sends, _ := p.sent(); !strings.Contains(sends[1], "Write the summary in English regardless of the transcript language.") {
				t.Fatal("Stage 1 following Korean input must still request an English summary")
			}
			endNativeFallbackTurn(c, tc.below)
			assertNativeFallbackDeferred(t, b, c, p)
			c.do(func() {
				c.handle(hardUsage(tc.at-1, 1_000_000))
				if !c.compactNativeFallbackDeferred || c.compactPending != nil || c.compactCommand {
					t.Errorf("native fallback dispatched below configured point")
				}
				c.handle(hardUsage(tc.at, 1_000_000))
			})
			if sends, cmds := p.sent(); len(sends) != 2 || len(cmds) != 0 {
				t.Fatalf("deferred fallback sends=%q commands=%+v", sends, cmds)
			}
			if starts, _, _ := b.snapshot(); len(starts) != 2 {
				t.Fatalf("deferred fallback did not rotate directly: starts=%d", len(starts))
			}
			c.do(func() {
				if c.compactNativeFallbackDeferred {
					t.Errorf("deferred dispatch state: deferred=%v", c.compactNativeFallbackDeferred)
				}
			})
			if st, err := c.r.Get(c.record().ReplyID); err != nil || st.Compactions != 1 {
				t.Fatalf("deferred fallback compactions=%v err=%v", st.Compactions, err)
			}
		})
	}
}

func TestNativeFallbackLiveReloadAtHardStaging(t *testing.T) {
	_, b, c, p := newNativeFallbackLead(t)
	resolver := wsconfig.NewResolver(c.r.opts.Config, nil, nil, nil)
	setPercent := func(value string) {
		t.Helper()
		if err := resolver.Set(wsconfig.ItemCompactionNativeFallbackPercent, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		NotifyCompactionConfigChanged()
	}
	setPercent("135")
	endNativeFallbackTurn(c, 260_000)
	endNativeFallbackTurn(c, 312_500)
	assertNativeFallbackDeferred(t, b, c, p)
	c.do(func() {
		if c.nativeFallbackPercent() != 135 {
			t.Errorf("configured fallback = %d, want 135", c.nativeFallbackPercent())
		}
	})
	setPercent("120")
	c.do(func() {
		// No usage event refreshes config here: stageHardCompaction must do it.
		c.stageHardCompaction(true, false)
		if c.nativeFallbackPercent() != 120 || c.compactPending == nil || c.compactPending.stage1 {
			t.Errorf("staging did not reload threshold: percent=%d pending=%+v", c.nativeFallbackPercent(), c.compactPending)
		}
		c.kick()
	})
	if _, cmds := p.sent(); len(cmds) != 0 {
		t.Fatalf("lowered live threshold unexpectedly dispatched native /compact: %+v", cmds)
	}
	if starts, _, _ := b.snapshot(); len(starts) != 2 {
		t.Fatalf("lowered live threshold did not rotate directly: starts=%d", len(starts))
	}
}

func TestNativeFallbackDeferredLeadInterruptsWithoutAnotherSteer(t *testing.T) {
	r, b, c, p := newNativeFallbackLead(t)
	endNativeFallbackTurn(c, 260_000)
	endNativeFallbackTurn(c, 275_000)
	if _, err := r.Send(c.record().ReplyID, "continue work"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "deferred lead resumed work", func() (bool, string) {
		var running bool
		c.do(func() { running = c.turn && !c.compactInternalTurn })
		return running, "waiting for new work turn"
	})
	bt := newBatchTracker("t")
	c.do(func() {
		c.handle(hardUsage(300_000, 1_000_000))
		if !c.compactHardIssued || c.compactHardSteered {
			t.Errorf("fixture must retain issued without another steer")
		}
	})
	toolBoundary(c, &bt, "at-fallback", 1)
	c.do(func() {
		if !c.compactHardInterrupt {
			t.Error("issued latch stranded deferred fallback above its ceiling")
		}
		c.summaryReason = wslive.TurnAborted
		c.endTurn("", false)
		c.summaryReason = ""
	})
	if _, cmds := p.sent(); len(cmds) != 0 {
		t.Fatalf("interrupted deferred turn unexpectedly dispatched native /compact: %+v", cmds)
	}
	if starts, _, _ := b.snapshot(); len(starts) != 2 {
		t.Fatalf("interrupted deferred turn did not rotate directly: starts=%d", len(starts))
	}
	next := b.latest()
	wstestutil.Wait(t, "interrupted deferred turn resumed after rotation", func() (bool, string) {
		sends, _ := next.sent()
		return len(sends) == 1 && strings.Contains(sends[0], "Continue the work that was pending."), "waiting for continuation"
	})
}

func TestNativeFallbackThreeBoundariesReinduceStage1Once(t *testing.T) {
	h := compactionHarness(t)
	id, holder := h.runLead("work")
	c := h.runner.conv(id)
	bt := newBatchTracker("t")
	c.do(func() {
		c.compactHard = wsconfig.Threshold{Tokens: 250_000}
		c.handle(hardUsage(275_000, 1_000_000))
	})
	for i := 0; i < 3; i++ {
		c.do(func() { c.handle(hardUsage(275_000, 1_000_000)) })
		toolBoundary(c, &bt, "before-"+string(rune('a'+i)), int64(i*10))
		c.do(func() {
			if c.compactHardInterrupt != (i == 2) {
				t.Errorf("boundary %d: interrupt=%v", i+1, c.compactHardInterrupt)
			}
		})
	}
	c.do(func() {
		c.summaryReason = wslive.TurnAborted
		c.endTurn("", false)
		c.summaryReason = ""
		if !c.compactStage1Active || !c.compactStage1Reinduced || !c.compactStage1Auto {
			t.Errorf("forced interrupt below fallback did not re-induce Stage 1")
		}
	})
	endNativeFallbackTurn(c, 275_000)
	if _, err := h.runner.Send(id, "continue without summary"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "lead resumed after ignored forced Stage 1", func() bool {
		var running bool
		c.do(func() { running = c.turn && !c.compactInternalTurn })
		return running
	})
	// Even 125% remains below a configured 135% fallback: the historical
	// 120% overflow ceiling must not restart the forced-summary loop.
	c.do(func() { c.compactNativeFallbackPercent = 135 })
	for i := 0; i < 6; i++ {
		c.do(func() { c.handle(hardUsage(312_500, 1_000_000)) })
		toolBoundary(c, &bt, "after-"+string(rune('a'+i)), int64(100+i*10))
		c.do(func() {
			if c.compactHardInterrupt || !c.compactStage1Reinduced || !c.compactNativeFallbackDeferred {
				t.Errorf("reinduced Stage 1 spun again at boundary %d", i+1)
			}
		})
	}
	inputs := h.userInputs(holder)
	stage1 := 0
	for _, in := range inputs {
		if in == stage1CompactionPrompt() {
			stage1++
		}
		if in == "/compact" {
			t.Error("native fallback dispatched below configured point")
		}
	}
	if stage1 != 1 || h.holder(id) != holder {
		t.Fatalf("bounded Stage 1: count=%d holder=%s inputs=%q", stage1, h.holder(id), inputs)
	}
	c.do(func() {
		c.compactHardForce = true
		if req := c.stageLeadAutoHardCompaction(true, false, false, "stage2_hard_cap"); req != nil {
			t.Errorf("second forced request escaped bounded re-induction: %+v", req)
		}
		c.compactHardForce = false
	})
}

func TestNativeFallbackForcedAtCeilingRotatesDirectly(t *testing.T) {
	t.Parallel()
	h := compactionHarness(t)
	setCompactionTestHardThreshold(t, h, "250k")
	id, holder := h.runLead("work")
	c := h.runner.conv(id)
	c.do(func() {
		// Other parallel fixtures notify this same process-wide generation.
		// Reloading must retain this fixture's configured threshold.
		NotifyCompactionConfigChanged()
		c.handle(hardUsage(300_000, 1_000_000))
	})
	bt := newBatchTracker("t")
	toolBoundary(c, &bt, "at-ceiling", 1)
	c.do(func() {
		if !c.compactHardInterrupt {
			t.Error("fallback ceiling did not interrupt")
		}
		c.summaryReason = wslive.TurnAborted
		c.endTurn("", false)
		c.summaryReason = ""
	})
	eventually(t, "ceiling rotated the lead directly", func() bool {
		rec, err := h.readRecord(id)
		return err == nil && rec.HolderID != "" && rec.HolderID != holder
	})
	if countCompactInputs(h.userInputs(holder)) != 0 {
		t.Fatalf("ceiling unexpectedly dispatched native /compact: %q", h.userInputs(holder))
	}
	for _, in := range h.userInputs(holder) {
		if in == stage1CompactionPrompt() {
			t.Fatal("forced fallback at ceiling took another Stage 1 turn")
		}
	}
	next := h.holder(id)
	eventually(t, "rotation resumed lead", func() bool {
		in := h.userInputs(next)
		return len(in) != 0 && strings.Contains(in[0], "Continue the work that was pending.")
	})
}

func TestNativeFallbackExplicitNoArgDuringAutomaticStage1(t *testing.T) {
	r, b, c, p := newNativeFallbackLead(t)
	endNativeFallbackTurn(c, 275_000)
	var key string
	c.do(func() {
		key = c.rec.WSKey
		if !c.compactStage1Active || !c.compactStage1Auto {
			t.Error("automatic Stage 1 missing")
		}
	})
	if res := r.CompactWithSummary(key, "", nil, nil); res.Status != "queued" {
		t.Fatalf("explicit no-arg ws/compact = %+v", res)
	}
	endNativeFallbackTurn(c, 275_000)
	if sends, cmds := p.sent(); len(sends) != 2 || len(cmds) != 0 {
		t.Fatalf("explicit no-arg request sends=%q commands=%+v", sends, cmds)
	}
	if starts, _, _ := b.snapshot(); len(starts) != 2 {
		t.Fatalf("explicit no-arg request did not rotate directly: starts=%d", len(starts))
	}
}

func TestNativeFallbackManualDashboardStage1RotatesDirectly(t *testing.T) {
	_, b, c, p := newNativeFallbackLead(t)
	endNativeFallbackTurn(c, 100_000)
	if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Command: &wsinbox.Command{Name: "compact"}}, c.r.opts.Now()); err != nil {
		t.Fatal(err)
	}
	c.signalInbox()
	wstestutil.Wait(t, "manual dashboard Stage 1", func() (bool, string) {
		var active bool
		c.do(func() { active = c.compactStage1Active && !c.compactStage1Auto })
		return active, "waiting for manual Stage 1"
	})
	endNativeFallbackTurn(c, 275_000)
	if _, cmds := p.sent(); len(cmds) != 0 {
		t.Fatalf("manual Stage 1 fallback unexpectedly dispatched native /compact: %+v", cmds)
	}
	if starts, _, _ := b.snapshot(); len(starts) != 2 {
		t.Fatalf("manual Stage 1 fallback was gated below 120%% instead of rotating: starts=%d", len(starts))
	}
}

func TestNativeFallbackPreservesQueuedStructuredCompact(t *testing.T) {
	for _, tokens := range []int64{262_500, 300_000} {
		t.Run(compactTokenCount(float64(tokens)), func(t *testing.T) {
			r, b, c, p := newNativeFallbackLead(t)
			endNativeFallbackTurn(c, 260_000)
			endNativeFallbackTurn(c, 275_000)
			var key string
			c.do(func() { key = c.rec.WSKey })
			if _, err := r.Send(c.record().ReplyID, "prepare structured checkpoint"); err != nil {
				t.Fatal(err)
			}
			wstestutil.Wait(t, "structured checkpoint turn started", func() (bool, string) {
				var running bool
				c.do(func() { running = c.turn && !c.compactInternalTurn })
				return running, "waiting for checkpoint turn"
			})
			summary := testLeadSummary()
			if res := r.CompactWithSummary(key, "", nil, summary); res.Status != "queued" {
				t.Fatalf("structured ws/compact = %+v", res)
			}
			var original *compactRequest
			c.do(func() {
				original = c.compactPending
				c.handle(hardUsage(tokens, 1_000_000))
				c.stageHardCompaction(true, false)
				if original == nil || c.compactPending != original || c.compactPending.lead != summary {
					t.Errorf("automatic hard staging replaced structured request")
				}
				if !c.compactNativeFallbackDeferred || !c.compactHardIssued {
					t.Errorf("fixture did not retain deferred/issued state")
				}
			})
			if res := r.CompactWithSummary(key, "", nil, testLeadSummary("other.go")); res.Status != "queued" || !strings.Contains(res.Reason, "already pending") {
				t.Fatalf("overlapping ws/compact = %+v", res)
			}
			c.do(func() {
				if c.compactPending != original || c.compactPending.lead != summary {
					t.Error("overlapping request clobbered accepted summary")
				}
			})
			endNativeFallbackTurn(c, tokens)
			wstestutil.Wait(t, "structured checkpoint completed", func() (bool, string) {
				starts, _, _ := b.snapshot()
				st, err := r.Get(c.record().ReplyID)
				return err == nil && len(starts) == 2 && st.Compactions == 1, "waiting for structured rotation"
			})
			if _, cmds := p.sent(); len(cmds) != 0 {
				t.Fatalf("native /compact preempted structured checkpoint: %+v", cmds)
			}
			next := b.latest()
			wstestutil.Wait(t, "structured summary carried forward", func() (bool, string) {
				sends, _ := next.sent()
				return len(sends) == 1 && strings.Contains(sends[0], "implementing phase 1"), "waiting for summary continuation"
			})
			c.do(func() {
				if c.compactPending != nil || c.compactNativeFallbackDeferred {
					t.Error("completed structured rotation retained fallback request")
				}
			})
		})
	}
}

func TestNativeFallbackDoesNotPreemptInFlightCompact(t *testing.T) {
	for _, command := range []bool{false, true} {
		name := "compacting"
		if command {
			name = "compact_command"
		}
		t.Run(name, func(t *testing.T) {
			r, _, c, p := newNativeFallbackLead(t)
			var key string
			c.do(func() {
				key = c.rec.WSKey
				c.compactUsageFresh, c.compactTokens, c.compactWindow = true, 300_000, 1_000_000
				c.compactNativeFallbackDeferred = true
				c.compactCommand, c.compacting = command, !command
				c.stageHardCompaction(true, false)
				if c.compactPending != nil {
					t.Error("automatic fallback queued during in-flight compact")
				}
			})
			if res := r.CompactWithSummary(key, "", nil, testLeadSummary()); res.Status != "queued" || !strings.Contains(res.Reason, "already pending") {
				t.Fatalf("in-flight overlap = %+v", res)
			}
			if _, cmds := p.sent(); len(cmds) != 0 {
				t.Fatalf("in-flight request preempted: %+v", cmds)
			}
			c.do(func() { c.compactCommand, c.compacting = false, false })
		})
	}
}

func TestNativeFallbackWorkerRotatesAtHard(t *testing.T) {
	h, id, holder := wsWorkerHarness(t)
	c := h.runner.conv(id)
	c.do(func() {
		c.compactHard = wsconfig.Threshold{Tokens: 250_000}
		c.handle(hardUsage(262_500, 1_000_000))
		if c.gatesAutoNativeFallback() {
			t.Error("worker was placed behind lead fallback gate")
		}
		c.handle(Event{TurnEnd: true})
	})
	eventually(t, "worker rotates directly at 105% of hard", func() bool {
		next := h.holder(id)
		return next != "" && next != holder
	})
	if countCompactInputs(h.userInputs(holder)) != 0 {
		t.Fatalf("worker used native /compact instead of direct rotation: %q", h.userInputs(holder))
	}
}

func TestNativeFallbackStage1SendErrorDefersAndRecovers(t *testing.T) {
	_, b, c, p := newNativeFallbackLead(t)
	p.mu.Lock()
	p.failSend = true
	p.mu.Unlock()
	var req *compactRequest
	c.do(func() {
		c.handle(hardUsage(275_000, 1_000_000))
		c.stageHardCompaction(true, false)
		req = c.compactPending
		c.handle(Event{TurnEnd: true})
		if req == nil || req.err == nil || !strings.Contains(req.err.Error(), "simulated send failure") {
			t.Errorf("Stage 1 send error not recorded: %+v", req)
		}
		if !strings.Contains(c.lastErr, "compaction stage 1: simulated send failure") || !c.compactNativeFallbackDeferred {
			t.Errorf("Stage 1 send error state: lastErr=%q deferred=%v", c.lastErr, c.compactNativeFallbackDeferred)
		}
		if c.compactPending != nil || c.compactCommand || c.compactStage1Active {
			t.Error("failed Stage 1 fell through to native dispatch")
		}
	})
	if starts, _, _ := b.snapshot(); len(starts) != 1 {
		t.Fatal("failed Stage 1 rotated below fallback point")
	}
	if _, cmds := p.sent(); len(cmds) != 0 {
		t.Fatalf("failed Stage 1 dispatched native /compact: %+v", cmds)
	}
	c.do(func() { c.handle(hardUsage(300_000, 1_000_000)) })
	if _, cmds := p.sent(); len(cmds) != 0 {
		t.Fatalf("send failure recovery unexpectedly dispatched native /compact: %+v", cmds)
	}
	if starts, _, _ := b.snapshot(); len(starts) != 2 {
		t.Fatalf("send failure stranded later fallback: starts=%d", len(starts))
	}
}

func TestNativeFallbackScopeAndSendErrorExceptions(t *testing.T) {
	_, _, c, _ := newNativeFallbackLead(t)
	c.do(func() {
		c.compactUsageFresh, c.compactTokens, c.compactWindow = true, 275_000, 1_000_000
		if !c.gatesAutoNativeFallback() || !c.suppressAutoStage1Fallback(true) || c.suppressAutoStage1Fallback(false) {
			t.Error("automatic/manual lead gate mismatch")
		}
		for _, tc := range []struct {
			name       string
			req        compactRequest
			pending    bool
			pinned     bool
			suppressed bool
		}{
			{name: "automatic", req: compactRequest{auto: true}, suppressed: true},
			{name: "manual"},
			{name: "pending_slot", req: compactRequest{auto: true}, pending: true},
			{name: "pinned_slot", req: compactRequest{auto: true}, pinned: true},
			{name: "forced_rotation", req: compactRequest{auto: true, forceRotate: true}},
			{name: "target", req: compactRequest{auto: true, target: &harnessTarget{}}},
		} {
			c.clearNativeFallbackState()
			if got := c.suppressAutoNativeDispatchOnStage1SendError(&tc.req, tc.pending, tc.pinned); got != tc.suppressed || c.compactNativeFallbackDeferred != tc.suppressed {
				t.Errorf("%s: suppressed=%v deferred=%v", tc.name, got, c.compactNativeFallbackDeferred)
			}
		}
		c.rec.CompanionRole = companionRoleBody
		if c.gatesAutoNativeFallback() {
			t.Error("companion body behind lead fallback gate")
		}
		c.rec.CompanionRole = ""
		c.summaryCache.mode[c.rec.Backend] = true
		c.summaryCache.wired = true
		c.summaryCache.large = map[string]AcquireSpec{c.rec.Backend: {Harness: c.rec.Backend, Model: "large"}}
		if c.gatesAutoNativeFallback() {
			t.Error("pooled lead behind fallback gate")
		}
		c.summaryCache.mode[c.rec.Backend] = false
		c.compactTokens = 300_000
		if c.suppressAutoNativeDispatchOnStage1SendError(&compactRequest{auto: true}, false, false) {
			t.Error("send failure suppressed at fallback ceiling")
		}
	})
	// Resolve native lead mode through the real generation cache.
	resolver := wsconfig.NewResolver(c.r.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemCompactionLeadMode+"."+BackendClaude, wsconfig.CompactionModeNative, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	c.do(func() {
		if c.gatesAutoNativeFallback() {
			t.Error("native-mode lead behind fallback gate")
		}
	})
}

func TestNativeFallbackStateResetsAtUsageDropAndLifecycle(t *testing.T) {
	_, _, c, _ := newNativeFallbackLead(t)
	c.do(func() {
		arm := func() { c.compactStage1Reinduced, c.compactNativeFallbackDeferred = true, true }
		check := func(where string) {
			if c.compactStage1Reinduced || c.compactNativeFallbackDeferred {
				t.Errorf("%s retained fallback latches", where)
			}
		}
		arm()
		c.handle(hardUsage(100_000, 1_000_000))
		check("below hard")
		arm()
		c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart})
		check("CompactStart")
		arm()
		c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd})
		check("CompactEnd")
	})
}

func TestNativeFallbackInvalidConfigUsesDefault(t *testing.T) {
	r, _, c, _ := newNativeFallbackLead(t)
	resolver := wsconfig.NewResolver(r.opts.Config, nil, nil, nil)
	// Resolver.Set stores string overrides; parsing belongs to the reader.
	if err := resolver.Set(wsconfig.ItemCompactionNativeFallbackPercent, "99", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	c.do(func() {
		c.refreshCompaction()
		if c.compactNativeFallbackPercent != wsconfig.DefaultCompactionNativeFallbackPercent {
			t.Errorf("invalid fallback = %d", c.compactNativeFallbackPercent)
		}
	})
}
