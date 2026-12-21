package wsagent

import (
	"errors"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
)

func zeroToolConv() (*conv, *fakeProc) {
	p := &fakeProc{}
	c := &conv{r: NewRunner(Options{}), rec: Record{Backend: BackendCodex, Lead: true},
		proc: fakeSteerProc{p}, turn: true, compactHard: wsconfig.Threshold{Tokens: 100_000},
		compactUsageFresh: true, compactTokens: 120_000, compactWindow: 1_000_000}
	return c, p
}

func TestZeroToolOverflowGuards(t *testing.T) {
	t.Parallel()
	cases := map[string]func(*conv){
		"idle": func(c *conv) { c.turn = false },
		"capability": func(c *conv) {
			c.caps = &Capabilities{Items: map[CapabilityItem]Capability{ItemInterrupt: {Grade: GradeUnsupported}}}
		},
		"no process":      func(c *conv) { c.proc = nil },
		"quitting":        func(c *conv) { c.quitting = true },
		"replay":          func(c *conv) { c.replaying = true },
		"wrap hold":       func(c *conv) { c.wrapHold = true },
		"closed":          func(c *conv) { c.closed = true; c.syncStateLocked() },
		"hidden":          func(c *conv) { c.hidden = true; c.syncStateLocked() },
		"compacting":      func(c *conv) { c.compacting = true },
		"command":         func(c *conv) { c.compactCommand = true },
		"internal":        func(c *conv) { c.compactInternalTurn = true },
		"handled":         func(c *conv) { c.compactHardHandled = true },
		"no shrink":       func(c *conv) { c.compactNoShrink = compactNoShrinkCap },
		"interrupt owned": func(c *conv) { c.compactHardInterrupt = true },
		"released":        func(c *conv) { c.releasedCheckout = "/released" },
		"stale usage":     func(c *conv) { c.compactUsageFresh = false },
		"below ceiling":   func(c *conv) { c.compactTokens = 119_999 },
		"custom ceiling":  func(c *conv) { c.compactNativeFallbackPercent = 130 },
		"running tool":    func(c *conv) { c.batches = []wslive.BatchView{{Running: &wslive.RunningView{}}} },
		"approval":        func(c *conv) { c.approvals = []ApprovalRequest{{ID: "approval"}} },
		"owned exec": func(c *conv) {
			jobs := newFakeExecJobs()
			c.rec.ReplyID = "owner"
			jobs.set("owner", 1)
			c.r.BindExecJobs(jobs)
			if !c.ownsLiveExec() {
				t.Fatal("fixture did not publish owned exec")
			}
		},
		"pending ACP tool": func(c *conv) { c.modelWaitPending = 1 },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			c, p := zeroToolConv()
			setup(c)
			c.escalateZeroToolOverflow()
			if got := procInterrupts(p); got != 0 {
				t.Fatalf("guard allowed %d interrupts", got)
			}
		})
	}
}

func TestZeroToolOverflowImmediateAndIdempotent(t *testing.T) {
	t.Parallel()
	for _, generating := range []bool{false, true} {
		c, p := zeroToolConv()
		if generating {
			c.batches = []wslive.BatchView{{Generating: &wslive.GeneratingView{}}}
		}
		c.modelWaitArmed = true
		c.escalateZeroToolOverflow()
		c.escalateZeroToolOverflow()
		if !c.compactHardInterrupt || c.modelWaitArmed || procInterrupts(p) != 1 || c.canSteerCompaction() {
			t.Fatalf("generating=%v interrupt=%v armed=%v count=%d", generating, c.compactHardInterrupt, c.modelWaitArmed, procInterrupts(p))
		}
	}
	c, p := zeroToolConv()
	p.failInterrupts(errors.New("refused"))
	c.escalateZeroToolOverflow()
	if c.compactHardInterrupt || procInterrupts(p) != 1 {
		t.Fatal("failed interrupt retained ownership")
	}
}

func TestZeroToolOverflowStatusAndNativeResume(t *testing.T) {
	t.Parallel()
	for _, generating := range []bool{false, true} {
		t.Run(map[bool]string{false: "empty", true: "thinking"}[generating], func(t *testing.T) {
			h := nativeCompactionHarness(t)
			// Parallel compaction tests invalidate the shared config generation.
			// Persist this fixture's threshold so a reload keeps the same ceiling.
			resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
			if err := resolver.Set("compaction.lead_hard."+BackendClaude, "250k", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
				t.Fatal(err)
			}
			NotifyCompactionConfigChanged()
			id, holder := h.runLead("work")
			c := h.runner.conv(id)
			c.do(func() {
				if generating {
					c.batches = []wslive.BatchView{{Generating: &wslive.GeneratingView{}}}
				}
				c.handle(hardUsage(265_000, 1_000_000))
				if !c.compactHardSteered || c.compactHardInterrupt {
					t.Error("Stage 1 must steer below ceiling")
				}
				c.handle(hardUsage(299_999, 1_000_000))
				if c.compactHardInterrupt {
					t.Error("interrupted below ceiling")
				}
				c.handle(hardUsage(300_000, 1_000_000))
				if !c.compactHardInterrupt {
					t.Error("first ceiling sample did not interrupt")
				}
				c.summaryReason = wslive.TurnAborted
				c.endTurn("", false)
				c.summaryReason = ""
			})
			if cutInterrupts(h, holder) != 1 || countCompactInputs(h.userInputs(holder)) != 1 {
				t.Fatalf("expected one interrupt and native compact: %q", h.userInputs(holder))
			}
			compactBoundary(h, id, holder)
			eventually(t, "zero-tool native continuation", func() bool { return len(h.userInputs(holder)) == 4 })
		})
	}
}

func TestZeroToolFinalUsageDoesNotInterrupt(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"final", "coalesced", "replay"} {
		t.Run(mode, func(t *testing.T) {
			h := compactionHarness(t)
			id, holder := h.runLead("work")
			c := h.runner.conv(id)
			c.do(func() {
				c.compactHard = wsconfig.Threshold{Tokens: 250_000}
				ev := hardUsage(300_000, 1_000_000)
				ev.FinalUsage, ev.LiveCoalescesTurnEnd, ev.Replay = mode == "final", mode == "coalesced", mode == "replay"
				c.handle(ev)
				if c.compactHardInterrupt {
					t.Error("terminal/replayed usage interrupted")
				}
			})
			if cutInterrupts(h, holder) != 0 {
				t.Fatal("terminal/replayed usage sent interrupt")
			}
		})
	}
}

func TestZeroToolHardSteerResendsAreBounded(t *testing.T) {
	t.Parallel()
	for _, async := range []bool{false, true} {
		t.Run(map[bool]string{false: "sync", true: "async"}[async], func(t *testing.T) {
			c, p := zeroToolConv()
			now := time.Unix(100, 0)
			c.r.opts.Now = func() time.Time { return now }
			c.compactTokens = 110_000
			if async {
				c.proc = compactSteerTestProc{fakeSteerProc{p}}
			}
			c.steerCompaction(false)
			if async {
				now = now.Add(time.Hour)
				c.observeCompaction(*hardUsage(110_000, 1_000_000).Live)
				c.steerCompaction(false)
				if len(p.steers) != 1 {
					t.Fatal("resent before initial confirmation")
				}
				c.compactSteerAnswered(compactSteerReply{id: c.compactHardSteerID})
			}
			for i := 0; i < compactZeroToolSteerCap; i++ {
				c.observeCompaction(*hardUsage(110_000, 1_000_000).Live)
				if i == 0 {
					now = now.Add(compactZeroToolSteerCooldown - time.Nanosecond)
					c.steerCompaction(false)
					if len(p.steers) != 1 {
						t.Fatal("resent before cooldown")
					}
					now = now.Add(time.Nanosecond)
				}
				c.steerCompaction(false)
				if len(p.steers) != i+2 || c.compactZeroToolStepPending || !c.compactHardStepPending {
					t.Fatalf("resend %d did not consume only zero-tool step", i)
				}
				now = now.Add(time.Hour)
				c.steerCompaction(false)
				if len(p.steers) != i+2 {
					t.Fatal("resent without post-steer progress")
				}
			}
			c.observeCompaction(*hardUsage(110_000, 1_000_000).Live)
			c.steerCompaction(false)
			if len(p.steers) != 3 {
				t.Fatal("repeat cap exceeded")
			}
			for _, reset := range []func(){c.resetHardOverflow, func() { c.observeCompaction(wslive.Event{Kind: wslive.KindTurnStart}) }} {
				c.compactZeroToolSteers, c.compactZeroToolStepPending, c.compactHardSteerAt = 2, true, now
				reset()
				if c.compactZeroToolSteers != 0 || c.compactZeroToolStepPending || !c.compactHardSteerAt.IsZero() {
					t.Fatal("reset left zero-tool state")
				}
			}
		})
	}
}

func TestZeroToolResendGuards(t *testing.T) {
	t.Parallel()
	for name, setup := range map[string]func(*conv){
		"no step":         func(c *conv) { c.compactZeroToolStepPending = false },
		"pending steer":   func(c *conv) { c.compactHardSteerID = "pending" },
		"interrupt owned": func(c *conv) { c.compactHardInterrupt = true },
		"running tool":    func(c *conv) { c.modelWaitPending = 1 },
		"ceiling":         func(c *conv) { c.compactTokens = 120_000 },
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := zeroToolConv()
			c.compactTokens = 110_000
			c.compactZeroToolStepPending = true
			c.compactHardSteerAt = c.r.opts.Now().Add(-time.Minute)
			setup(c)
			if c.canResendZeroToolHardSteer() {
				t.Fatal("resend ignored guard")
			}
		})
	}
}

func TestZeroToolAgySingleHardSteerAndCustomCeiling(t *testing.T) {
	r := newStallRig(t, 45, 1, nil)
	c := r.conv()
	c.do(func() {
		c.compactHard = wsconfig.Threshold{Tokens: 100_000}
		c.compactNativeFallbackPercent = 130
		c.handle(hardUsage(110_000, 1_000_000))
		if !c.compactHardSteered {
			t.Error("initial hard steer missing")
		}
	})
	for range 3 {
		r.clock.advance(time.Minute)
		c.do(func() { c.handle(hardUsage(120_000, 1_000_000)) })
	}
	if n := len(agyPromptIDs(r.h, r.holder)); n != 2 {
		t.Fatalf("AgY received %d prompts, want initial and one hard steer", n)
	}
	c.do(func() {
		if c.compactHardInterrupt {
			t.Error("custom ceiling interrupted early")
		}
		c.handle(hardUsage(130_000, 1_000_000))
		if !c.compactHardInterrupt || c.modelWaitArmed {
			t.Error("custom ceiling did not claim EMS and disarm wait")
		}
	})
	if n := r.cancels(); n != 1 {
		t.Fatalf("custom ceiling sent %d cancels", n)
	}
	if n := len(agyPromptIDs(r.h, r.holder)); n != 2 {
		t.Fatalf("EMS sent redundant steer, prompts=%d", n)
	}
}

func TestZeroToolJumpFromBelowHard(t *testing.T) {
	h, id, holder := wsWorkerHarnessWith(t, noSteerWorker)
	c := h.runner.conv(id)
	c.do(func() {
		c.compactHard = wsconfig.Threshold{Tokens: 200_000}
		c.handle(hardUsage(150_000, 320_000))
		c.handle(hardUsage(240_000, 320_000))
		if !c.compactHardInterrupt || c.compactHardSteered {
			t.Error("no-steer worker jump did not interrupt without steer")
		}
	})
	if cutInterrupts(h, holder) != 1 {
		t.Fatal("worker jump did not send exactly one interrupt")
	}
}

func TestZeroToolUnsupportedCompactionDoesNotResumeLoop(t *testing.T) {
	h := compactionHarness(t)
	reg := h.opts.Backends[BackendClaude]
	reg.NativeCompaction = &CompactionProtocol{}
	h.opts.Backends[BackendClaude] = reg
	id, holder := h.runLead("work")
	c := h.runner.conv(id)
	c.do(func() {
		c.compactHard = wsconfig.Threshold{Tokens: 250_000}
		c.handle(hardUsage(300_000, 1_000_000))
		c.summaryReason = wslive.TurnAborted
		c.endTurn("", false)
		c.summaryReason = ""
		if c.turn || c.compactPending != nil {
			t.Error("unsupported compaction resumed an EMS loop")
		}
		c.handle(hardUsage(300_000, 1_000_000))
	})
	if cutInterrupts(h, holder) != 1 {
		t.Fatal("unsupported compaction repeated interrupt after settlement")
	}
}
