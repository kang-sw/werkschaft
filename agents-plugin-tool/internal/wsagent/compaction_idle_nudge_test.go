package wsagent

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type idleNudgeRig struct {
	h          *leadHarness
	c          *conv
	id, holder string
	timers     *leverTimers
}

func newIdleNudgeRig(t *testing.T) *idleNudgeRig {
	t.Helper()
	h := newLeadHarness(t)
	h.globalProfile(LeadProfileClaude, `{"backend":"claude","lead":true,"idle_timeout_seconds":900}`)
	setNativeLeadCompaction(t, h)
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog = ClaudeCatalog()
	h.opts.Backends[BackendClaude] = reg
	timers := &leverTimers{}
	h.opts.Timer = timers.start
	h.execJobs = newFakeExecJobs()
	h.start()
	id, holder := h.runLead("real work")
	c := h.runner.conv(id)
	return &idleNudgeRig{h, c, id, holder, timers}
}

func idleNudgeUsage(tokens int64) Event {
	return Event{Live: &wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens, Window: 1_000_000}}}
}

func (f *idleNudgeRig) end(tokens int64) {
	f.h.t.Helper()
	f.c.do(func() {
		f.c.handle(idleNudgeUsage(tokens))
		f.c.endTurn("", false)
	})
	f.h.quiesce(f.id)
}

func (f *idleNudgeRig) timer() <-chan time.Time {
	var ch <-chan time.Time
	f.c.do(func() { ch = f.c.idleNudge.timerC })
	return ch
}

// fire waits for the loop to consume the injected timer, so both positive
// and negative assertions observe the expiry boundary, not scheduler timing.
func (f *idleNudgeRig) fire() {
	f.h.t.Helper()
	ch := f.timer()
	if ch == nil {
		f.h.t.Fatal("idle nudge timer was not armed")
	}
	f.timers.mu.Lock()
	index := -1
	for i, candidate := range f.timers.chans {
		if (<-chan time.Time)(candidate) == ch {
			index = i
		}
	}
	f.timers.mu.Unlock()
	if index < 0 {
		f.h.t.Fatal("timer not found in fixture")
	}
	f.timers.fire(f.h.t, index)
	eventually(f.h.t, "idle nudge timer consumed", func() bool { return f.timer() != ch })
	f.h.quiesce(f.id)
}

func (f *idleNudgeRig) assertArmed(want bool) {
	f.h.t.Helper()
	if got := f.timer() != nil; got != want {
		f.h.t.Fatalf("armed = %v, want %v", got, want)
	}
}

func TestIdleCompactionNudgeAwakeOnceAndExternalRearm(t *testing.T) {
	t.Parallel()
	for _, external := range []string{"user", "mail"} {
		t.Run(external, func(t *testing.T) {
			f := newIdleNudgeRig(t)
			f.end(100_000)
			f.assertArmed(true)
			first := f.timer()
			f.c.do(func() { f.c.maybeArmIdleCompactionNudge() })
			if f.timer() != first {
				t.Fatal("already armed timer was restarted")
			}
			f.timers.mu.Lock()
			delay := f.timers.durs[len(f.timers.durs)-1]
			f.timers.mu.Unlock()
			if delay != 25*time.Minute {
				t.Fatalf("delay = %v", delay)
			}
			f.fire()
			inputs := f.h.userInputs(f.holder)
			if len(inputs) != 2 {
				t.Fatalf("inputs = %q", inputs)
			}
			prompt := inputs[1]
			for _, text := range []string{"100k tokens", "25 minutes", "ws/compact", "not a requirement", "feel free to ignore"} {
				if !strings.Contains(prompt, text) {
					t.Errorf("prompt missing %q: %q", text, prompt)
				}
			}
			if strings.Contains(prompt, " /compact") {
				t.Fatalf("forced native compaction: %q", prompt)
			}
			f.end(110_000) // Ignore the suggestion.
			f.assertArmed(false)
			f.c.do(func() {
				if !f.c.idleNudge.latched {
					t.Error("ignored nudge unlatched")
				}
				f.c.maybeArmIdleCompactionNudge()
			})
			f.assertArmed(false)
			if external == "user" {
				f.h.send(f.id, "next real task")
			} else {
				f.h.mail.deliver(f.h.record(f.id).WSKey, "peer report")
			}
			eventually(t, "new external turn", func() bool { return f.h.state(f.id).Status == StatusRunning })
			f.end(120_000)
			f.assertArmed(true)
			f.fire()
			if got := len(f.h.userInputs(f.holder)); got != 4 {
				t.Fatalf("new stretch inputs = %d, want 4", got)
			}
		})
	}
}

func TestIdleCompactionNudgeParkedAndManualSleepWakeOnce(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"auto park", "manual rail sleep"} {
		t.Run(mode, func(t *testing.T) {
			f := newIdleNudgeRig(t)
			f.end(105_000)
			ch := f.timer()
			if ch == nil {
				t.Fatal("missing initial timer")
			}
			f.c.do(func() {
				if mode == "manual rail sleep" {
					f.c.stopProcess("")
				} else {
					if f.c.idle == nil {
						t.Error("normal IdleAfter timer not armed")
						return
					}
					// Drive the existing production idle timer through its loop
					// select without waiting fifteen real minutes.
					f.c.idle.Reset(0)
				}
			})
			eventually(t, "lead parked", func() bool {
				var parked bool
				f.c.do(func() { parked = f.c.proc == nil })
				return parked
			})
			f.c.do(func() {
				if f.c.compactUsageFresh || !f.c.idleNudge.snapshotValid || f.c.idleNudge.snapshotTokens != 105_000 || f.c.idleNudge.timerC != ch {
					t.Error("process stop discarded timer or captured usage")
				}
			})
			f.fire()
			woken := f.h.holder(f.id)
			if woken == f.holder {
				t.Fatal("parked process did not restart")
			}
			if got := f.h.userInputs(woken); len(got) != 1 || !strings.Contains(got[0], "105k tokens") {
				t.Fatalf("wake input = %q", got)
			}
			f.end(105_000)
			f.assertArmed(false)
			f.c.do(func() {
				if f.c.idle == nil {
					t.Error("nudge end did not rearm normal idle parking")
					return
				}
				f.c.idle.Reset(0)
			})
			eventually(t, "woken lead reparked", func() bool {
				var parked bool
				f.c.do(func() { parked = f.c.proc == nil })
				return parked
			})
			f.c.do(func() {
				f.c.maybeArmIdleCompactionNudge()
				f.c.idleCompactionNudgeTimedOut()
				if f.c.proc != nil {
					t.Error("latched parked lead woke twice")
				}
			})
		})
	}
}

func TestIdleCompactionNudgeThresholdConfigAndSoftSuppression(t *testing.T) {
	t.Parallel()
	t.Run("below threshold", func(t *testing.T) {
		f := newIdleNudgeRig(t)
		f.end(99_000)
		f.assertArmed(false)
	})
	for _, when := range []string{"before arm", "after arm"} {
		t.Run("disabled "+when, func(t *testing.T) {
			f := newIdleNudgeRig(t)
			if when == "after arm" {
				f.end(100_000)
				f.assertArmed(true)
			}
			r := wsconfig.NewResolver(f.h.opts.Config, nil, nil, nil)
			if err := r.Set(wsconfig.ItemCompactionIdleNudgeTokens, "0", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
				t.Fatal(err)
			}
			NotifyCompactionConfigChanged()
			if when == "after arm" {
				f.fire()
			} else {
				f.end(100_000)
			}
			f.assertArmed(false)
			if got := len(f.h.userInputs(f.holder)); got != 1 {
				t.Fatalf("disabled nudge delivered: %d inputs", got)
			}
		})
	}
	t.Run("regular soft advisory wins stretch", func(t *testing.T) {
		f := newIdleNudgeRig(t)
		f.end(210_000)
		if got := f.h.userInputs(f.holder); len(got) != 2 {
			t.Fatalf("regular soft advisory missing: %q", got)
		}
		f.c.do(func() {
			if !f.c.idleNudge.softAdvised {
				t.Error("regular advisory was not recorded")
			}
		})
		f.end(210_000)
		f.assertArmed(false)
		f.c.do(func() { f.c.idleCompactionNudgeTimedOut() })
		if got := len(f.h.userInputs(f.holder)); got != 2 {
			t.Fatalf("duplicate idle advisory: %d", got)
		}
	})
	t.Run("duration and threshold reload", func(t *testing.T) {
		f := newIdleNudgeRig(t)
		r := wsconfig.NewResolver(f.h.opts.Config, nil, nil, nil)
		if err := r.Set(wsconfig.ItemCompactionIdleNudgeSeconds, "60", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		NotifyCompactionConfigChanged()
		f.end(100_000)
		f.fire()
		if got := f.h.userInputs(f.holder); !strings.Contains(got[1], "1 minute") {
			t.Fatalf("duration reload prompt: %q", got)
		}
		f.end(100_000)
		if err := r.Set(wsconfig.ItemCompactionIdleNudgeTokens, "130000", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		NotifyCompactionConfigChanged()
		f.c.do(func() {
			f.c.ensureIdleCompactionNudgeConfig()
			if f.c.idleNudge.latched {
				t.Error("raised threshold did not reset latch")
			}
		})
	})
	t.Run("seconds upper bound and overflow fallback", func(t *testing.T) {
		f := newIdleNudgeRig(t)
		r := wsconfig.NewResolver(f.h.opts.Config, nil, nil, nil)
		maxSec := wsconfig.MaxCompactionIdleNudgeSeconds
		if err := r.Set(wsconfig.ItemCompactionIdleNudgeSeconds, strconv.FormatInt(maxSec, 10), wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		NotifyCompactionConfigChanged()
		f.end(100_000)
		f.assertArmed(true)
		f.timers.mu.Lock()
		gotMax := f.timers.durs[len(f.timers.durs)-1]
		f.timers.mu.Unlock()
		wantMax := time.Duration(maxSec) * time.Second
		if gotMax != wantMax || gotMax <= 0 {
			t.Fatalf("max seconds delay = %v, want positive %v", gotMax, wantMax)
		}
		if err := r.Set(wsconfig.ItemCompactionIdleNudgeSeconds, strconv.FormatInt(maxSec+1, 10), wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		NotifyCompactionConfigChanged()
		f.h.send(f.id, "overflow fallback task")
		eventually(t, "overflow turn running", func() bool { return f.h.state(f.id).Status == StatusRunning })
		f.end(100_000)
		f.assertArmed(true)
		f.timers.mu.Lock()
		gotFallback := f.timers.durs[len(f.timers.durs)-1]
		f.timers.mu.Unlock()
		if gotFallback != 25*time.Minute {
			t.Fatalf("overflow seconds delay = %v, want default 25m0s", gotFallback)
		}
	})
}

func TestIdleCompactionNudgePostCompactionLatch(t *testing.T) {
	t.Parallel()
	for _, post := range []int64{110_000, 40_000} {
		for _, external := range []string{"user", "mail"} {
			t.Run(fmt.Sprintf("%d/%s", post, external), func(t *testing.T) {
				f := newIdleNudgeRig(t)
				f.end(100_000)
				f.fire()
				if result := f.h.runner.Compact(f.h.record(f.id).WSKey, "", nil); result.Status != "queued" {
					t.Fatal(result)
				}
				f.end(110_000)
				if got := f.h.userInputs(f.holder); len(got) < 3 || got[2] != "/compact" {
					t.Fatalf("native compaction missing: %q", got)
				}
				compactBoundary(f.h, f.id, f.holder)
				f.c.do(func() {
					if !f.c.idleNudge.latched || f.c.idleNudge.snapshotValid {
						t.Error("CompactEnd reset latch or retained stale snapshot")
					}
					if !f.c.idleNudge.continuationTurn {
						t.Error("compaction continuation not marked")
					}
				})
				f.end(post)
				f.assertArmed(false) // An internal continuation cannot establish new idle eligibility.
				f.c.do(func() {
					want := post >= 100_000
					if f.c.idleNudge.latched != want {
						t.Errorf("post %d latch=%v, want %v", post, f.c.idleNudge.latched, want)
					}
					f.c.maybeArmIdleCompactionNudge()
					f.c.idleCompactionNudgeTimedOut()
				})
				f.assertArmed(false)
				if got := len(f.h.userInputs(f.holder)); got != 4 {
					t.Fatalf("post-compaction idle loop fired duplicate nudge: inputs=%d", got)
				}
				if external == "user" {
					f.h.send(f.id, "later real work")
				} else {
					f.h.mail.deliver(f.h.record(f.id).WSKey, "later peer report")
				}
				eventually(t, "external turn after compaction", func() bool { return f.h.state(f.id).Status == StatusRunning })
				f.end(120_000)
				f.assertArmed(true)
				f.fire()
				if got := len(f.h.userInputs(f.holder)); got != 6 {
					t.Fatalf("external turn after compaction did not rearm: inputs=%d, want 6", got)
				}
			})
		}
	}
}

func TestIdleCompactionNudgeActivityCancelsAndRestartsWindow(t *testing.T) {
	t.Parallel()
	for _, activity := range []string{"child", "exec", "background"} {
		t.Run(activity, func(t *testing.T) {
			f := newIdleNudgeRig(t)
			f.end(100_000)
			old := f.timer()
			var stop func()
			switch activity {
			case "child":
				child := &conv{r: f.h.runner, rec: Record{ReplyID: "fixture-child", Parent: &ParentRef{Kind: ParentLead, ReplyID: f.id}}, turn: true}
				f.h.runner.mu.Lock()
				f.h.runner.convs["fixture-child"] = child
				f.h.runner.mu.Unlock()
				stop = func() { f.h.runner.mu.Lock(); delete(f.h.runner.convs, "fixture-child"); f.h.runner.mu.Unlock() }
			case "exec":
				jobs := f.h.execJobs.(*fakeExecJobs)
				jobs.set(f.id, 1)
				f.h.runner.ExecJobsChanged()
				stop = func() { jobs.set(f.id, 0); f.h.runner.ExecJobsChanged() }
			case "background":
				f.c.do(func() { n := 1; f.c.handle(Event{BackgroundTasks: &n}) })
				stop = func() { f.c.do(func() { n := 0; f.c.handle(Event{BackgroundTasks: &n}) }) }
			}
			t.Cleanup(stop)
			if activity == "child" {
				f.c.spawnC <- struct{}{}
			}
			eventually(t, "activity event cancels idle countdown", func() bool { return f.timer() == nil })
			f.c.do(func() {
				f.c.maybeArmIdleCompactionNudge()
				if f.c.idleNudge.timerC != nil {
					t.Error("activity retained timer")
				}
				// Model expiry racing with activity must recheck all idle guards.
				f.c.idleCompactionNudgeTimedOut()
				if !f.c.idleNudge.eligibleForIdle || f.c.idleNudge.latched {
					t.Error("active expiry consumed eligibility")
				}
			})
			if got := len(f.h.userInputs(f.holder)); got != 1 {
				t.Fatalf("nudge fired during %s: %d", activity, got)
			}
			stop()
			if activity == "child" {
				f.c.spawnC <- struct{}{}
			}
			eventually(t, "activity completion rearms idle countdown", func() bool { return f.timer() != nil })
			if now := f.timer(); now == nil || now == old {
				t.Fatal("activity completion did not start full fresh window")
			}
			f.fire()
		})
	}
}

func TestIdleCompactionNudgePendingWorkAndSessionGuards(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		block func(*conv) func()
	}{
		{"worker", func(c *conv) func() { c.rec.Lead = false; return func() { c.rec.Lead = true } }},
		{"hidden", func(c *conv) func() { c.hidden = true; return func() { c.hidden = false } }},
		{"closed", func(c *conv) func() { c.closed = true; return func() { c.closed = false } }},
		{"quitting", func(c *conv) func() { c.quitting = true; return func() { c.quitting = false } }},
		{"replaying", func(c *conv) func() { c.replaying = true; return func() { c.replaying = false } }},
		{"body companion", func(c *conv) func() {
			c.rec.CompanionRole = companionRoleBody
			return func() { c.rec.CompanionRole = "" }
		}},
		{"foreign", func(c *conv) func() { c.foreignRow.Store(true); return func() { c.foreignRow.Store(false) } }},
		{"active turn", func(c *conv) func() { c.turn = true; return func() { c.turn = false } }},
		{"compacting", func(c *conv) func() { c.compacting = true; return func() { c.compacting = false } }},
		{"compact command", func(c *conv) func() { c.compactCommand = true; return func() { c.compactCommand = false } }},
		{"summary rotation", func(c *conv) func() { c.summaryPending = &pendingRotation{}; return func() { c.summaryPending = nil } }},
		{"steered", func(c *conv) func() { c.steered = []steeredReport{{}}; return func() { c.steered = nil } }},
		{"quota continuation", func(c *conv) func() { c.quotaC = make(chan time.Time); return func() { c.quotaC = nil } }},
		{"pending compact", func(c *conv) func() { c.compactPending = &compactRequest{}; return func() { c.compactPending = nil } }},
		{"resume", func(c *conv) func() { c.compactResume = true; return func() { c.compactResume = false } }},
		{"stage one", func(c *conv) func() { c.compactStage1Active = true; return func() { c.compactStage1Active = false } }},
		{"regular nudge", func(c *conv) func() {
			c.compactNudge = compactionNudge{standalone: true, level: 1}
			return func() { c.compactNudge = compactionNudge{} }
		}},
		{"wrap hold", func(c *conv) func() { c.wrapHold = true; return func() { c.wrapHold = false } }},
		{"approval", func(c *conv) func() { c.approvals = []ApprovalRequest{{}}; return func() { c.approvals = nil } }},
		{"inbox", func(c *conv) func() { c.held = 1; return func() { c.held = 0 } }},
		{"queued", func(c *conv) func() {
			c.rec.Queued = []QueuedInput{{Text: "waiting"}}
			return func() { c.rec.Queued = nil }
		}},
		{"mail", func(c *conv) func() { c.rec.Mail = []string{"waiting"}; return func() { c.rec.Mail = nil } }},
		{"report", func(c *conv) func() { c.rec.Reports = []string{"waiting"}; return func() { c.rec.Reports = nil } }},
		{"durable turn", func(c *conv) func() {
			c.rec.DurableTurn = &durableTurnInput{}
			return func() { c.rec.DurableTurn = nil }
		}},
		{"backoff", func(c *conv) func() {
			c.modelWaitBackoffC = make(chan time.Time)
			return func() { c.modelWaitBackoffC = nil }
		}},
	}
	f := newIdleNudgeRig(t)
	f.end(100_000)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f.c.do(func() {
				restore := tc.block(f.c)
				defer restore()
				f.c.maybeArmIdleCompactionNudge()
				if f.c.idleNudge.timerC != nil {
					t.Error("blocked session retained timer")
				}
				f.c.idleCompactionNudgeTimedOut()
				if f.c.idleNudge.latched {
					t.Error("blocked session fired")
				}
			})
			if got := len(f.h.userInputs(f.holder)); got != 1 {
				t.Fatalf("guard sent nudge: %d", got)
			}
			f.c.do(func() { f.c.maybeArmIdleCompactionNudge() })
			f.assertArmed(true)
		})
	}
}

func TestIdleCompactionNudgeResetCloseHide(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"reset", "close", "hide"} {
		t.Run(action, func(t *testing.T) {
			f := newIdleNudgeRig(t)
			f.end(100_000)
			f.assertArmed(true)
			f.c.do(func() {
				switch action {
				case "reset":
					f.c.idleNudge.latched, f.c.idleNudge.nudgeTurn, f.c.idleNudge.continuationTurn = true, true, true
					f.c.apply(wslive.Event{Kind: wslive.KindReset})
					n := f.c.idleNudge
					if n.snapshotValid || n.snapshotTokens != 0 || n.snapshotWindow != 0 || n.latched || n.nudgeTurn || n.continuationTurn || n.softAdvised || n.eligibleForIdle {
						t.Error("reset retained idle nudge state")
					}
				case "close":
					if err := f.c.close(); err != nil {
						t.Error(err)
					}
				case "hide":
					if err := f.c.setHidden(true); err != nil {
						t.Error(err)
					}
				}
				if f.c.idleNudge.timerC != nil {
					t.Error("lifecycle cleanup retained timer")
				}
			})
		})
	}
}

func TestIdleCompactionNudgeWerkConsentAndDurableDelivery(t *testing.T) {
	t.Parallel()
	for _, parked := range []bool{false, true} {
		for _, allowed := range []bool{false, true} {
			t.Run(fmt.Sprintf("parked=%v/consent=%v", parked, allowed), func(t *testing.T) {
				requests := make(chan cronModelRequest, 4)
				release := make(chan struct{}, 1)
				t.Cleanup(func() { close(release) })
				model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){
					werkMessage("external done"),
					func(ctx context.Context, req werk.Request) (*werk.Response, error) {
						requests <- cronModelRequest{werk.InteractiveTurn(ctx), req.Input}
						select {
						case <-release:
						case <-ctx.Done():
							return nil, ctx.Err()
						}
						return werkMessage("ignored")(ctx, req)
					},
				}}
				h, _, _ := werkHarnessWithBackend(t, model, WerkBackend{credentials: cronPlanStatus{allowed: allowed}})
				timers := &leverTimers{}
				h.runner.opts.Timer = timers.start // No conversations exist yet.
				id := h.lead(BackendWerk, LeadOptions{Provider: string(wscred.ProviderOpenAI), Model: "fixture-model"}).ID
				h.send(id, "external task")
				h.idle(id)
				c := h.runner.conv(id)
				f := &idleNudgeRig{h: h, c: c, id: id, timers: timers}
				var before Process
				c.do(func() {
					c.handle(idleNudgeUsage(100_000))
					// Initial model completion was below threshold; its external
					// end already established eligibility for this idle stretch.
					c.maybeArmIdleCompactionNudge()
					if parked {
						c.stopProcess("")
					}
					before = c.proc
				})
				f.assertArmed(true)
				f.fire()
				if !allowed {
					c.do(func() {
						if c.proc != before || !c.idleNudge.latched || c.idleNudge.eligibleForIdle || c.lastErr != "" || c.rec.DurableTurn != nil {
							t.Error("denied consent woke process, admitted input or dirtied state")
						}
					})
					if model.requestCount() != 1 {
						t.Error("denied nudge reached model history")
					}
					return
				}
				req := nextCronModelRequest(t, requests)
				if req.interactive || !req.contains("ws/compact") || !req.contains("100k tokens") {
					t.Fatalf("durable nudge interactive=%v input=%q", req.interactive, req.input)
				}
				c.do(func() {
					if c.rec.DurableTurn == nil || c.rec.DurableTurn.Operator || !c.idleNudge.latched || !c.idleNudge.nudgeTurn || !c.compactInternalTurn {
						t.Error("durable nudge did not use noninteractive internal admission")
					}
				})
				release <- struct{}{}
				h.idle(id)
				c.do(func() {
					if c.rec.DurableTurn != nil {
						t.Error("completed internal nudge left durable input pending")
					}
					if c.idleNudge.eligibleForIdle || c.idleNudge.timerC != nil {
						t.Error("completed durable nudge rearmed itself")
					}
				})
				if model.requestCount() != 2 {
					t.Errorf("durable nudge replayed: %d model requests", model.requestCount())
				}
			})
		}
	}
}

func TestIdleCompactionNudgePromptDurations(t *testing.T) {
	t.Parallel()
	c := &conv{}
	c.idleNudge.snapshotTokens = 100_500
	for seconds, want := range map[int64]string{1500: "25 minutes", 60: "1 minute", 30: "30s", 61: "1m 1s"} {
		c.idleNudge.delaySeconds = seconds
		if got := c.idleCompactionNudgePrompt(); !strings.Contains(got, want) || !strings.Contains(got, "100.5k") {
			t.Errorf("duration %d: %q", seconds, got)
		}
	}
}

type startGateClaudeBackend struct {
	ClaudeBackend
	mu      sync.Mutex
	armed   bool
	entered chan struct{}
	release chan struct{}
}

func (b *startGateClaudeBackend) arm() (<-chan struct{}, func()) {
	b.mu.Lock()
	b.armed = true
	b.entered = make(chan struct{})
	b.release = make(chan struct{})
	entered, release := b.entered, b.release
	b.mu.Unlock()
	var once sync.Once
	return entered, func() { once.Do(func() { close(release) }) }
}

func (b *startGateClaudeBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	b.mu.Lock()
	armed, entered, release := b.armed, b.entered, b.release
	b.armed = false
	b.mu.Unlock()
	if armed {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return b.ClaudeBackend.Start(ctx, spec)
}

func TestIdleCompactionNudgePostWakeRechecksPendingWorkAndIdle(t *testing.T) {
	t.Parallel()
	for _, tc := range []string{"user", "mail", "exec"} {
		t.Run(tc, func(t *testing.T) {
			h := newLeadHarness(t)
			h.globalProfile(LeadProfileClaude, `{"backend":"claude","lead":true,"idle_timeout_seconds":900}`)
			setNativeLeadCompaction(t, h)
			gate := &startGateClaudeBackend{ClaudeBackend: ClaudeBackend{Command: fakeHarness("claude")}}
			reg := h.opts.Backends[BackendClaude]
			reg.Backend = gate
			reg.Catalog = ClaudeCatalog()
			h.opts.Backends[BackendClaude] = reg
			timers := &leverTimers{}
			h.opts.Timer = timers.start
			h.execJobs = newFakeExecJobs()
			h.start()

			id, holder := h.runLead("initial work")
			c := h.runner.conv(id)
			f := &idleNudgeRig{h: h, c: c, id: id, holder: holder, timers: timers}
			f.end(100_000)
			f.assertArmed(true)

			// Park the lead so the idle nudge must wake it via startProcess().
			c.do(func() { c.stopProcess("") })
			eventually(t, "lead parked", func() bool {
				var parked bool
				c.do(func() { parked = c.proc == nil })
				return parked
			})

			entered, release := gate.arm()
			t.Cleanup(release)

			ch := f.timer()
			timers.mu.Lock()
			idx := -1
			for i, cand := range timers.chans {
				if (<-chan time.Time)(cand) == ch {
					idx = i
				}
			}
			timers.mu.Unlock()
			if idx < 0 {
				t.Fatal("idle nudge timer not found")
			}
			timers.fire(t, idx)
			wstestutil.WaitSignal(t, "idle nudge entered startProcess", entered)

			// Inject competing work or activity while startProcess is blocked.
			switch tc {
			case "user":
				if _, err := h.runner.Send(id, "urgent user task"); err != nil {
					t.Fatal(err)
				}
			case "mail":
				h.mail.deliver(h.record(id).WSKey, "urgent peer mail")
			case "exec":
				jobs := h.execJobs.(*fakeExecJobs)
				jobs.set(id, 1)
				h.runner.ExecJobsChanged()
				t.Cleanup(func() { jobs.set(id, 0); h.runner.ExecJobsChanged() })
			}
			release()

			eventually(t, "wake finished", func() bool {
				var done bool
				c.do(func() { done = c.proc != nil && c.idleNudge.timerC != ch })
				return done
			})
			h.quiesce(id)

			woken := h.holder(id)
			if woken == holder {
				t.Fatal("expected new woken holder")
			}
			inputs := h.userInputs(woken)
			for _, in := range inputs {
				if strings.Contains(in, "ws/compact") {
					t.Fatalf("background idle nudge overtook %s during wake: %q", tc, inputs)
				}
			}
			switch tc {
			case "user":
				if len(inputs) != 1 || !strings.Contains(inputs[0], "urgent user task") {
					t.Fatalf("expected only user task after wake, got %q", inputs)
				}
			case "mail":
				if len(inputs) != 1 || !strings.Contains(inputs[0], "urgent peer mail") {
					t.Fatalf("expected only mail after wake, got %q", inputs)
				}
			case "exec":
				if len(inputs) != 0 {
					t.Fatalf("expected no turn during active exec, got %q", inputs)
				}
				c.do(func() {
					if c.idleNudge.latched || !c.idleNudge.eligibleForIdle || c.idle == nil {
						t.Errorf("exec abort state: latched=%v eligible=%v idleTimer=%v", c.idleNudge.latched, c.idleNudge.eligibleForIdle, c.idle != nil)
					}
				})
			}
		})
	}
}

type idleNudgeSlot2aBackend struct {
	*wsCompactBackend
}

func (b *idleNudgeSlot2aBackend) slotAuthPreflight(string) error          { return nil }
func (b *idleNudgeSlot2aBackend) migrateSlotSession(_, _, _ string) error { return nil }
func (b *idleNudgeSlot2aBackend) isSlot2aTurnRejection(error) bool        { return false }

func TestIdleCompactionNudgeQuotaFailoverPreservesInternalLatch(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"2a-claude", "2b-agy"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			home := t.TempDir()
			now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

			backendName := BackendClaude
			if mode == "2b-agy" {
				backendName = BackendAgy
			}
			slotBDir := filepath.Join(t.TempDir(), mode+"-slot-b")
			if backendName == BackendAgy {
				writeTestAgyAuth(t, slotBDir, "ya29.tok-b")
			}

			reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
			t.Cleanup(reg.Close)
			if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: backendName, Label: "B", ConfigDir: slotBDir, Managed: true}); err != nil {
				t.Fatal(err)
			}

			base := &wsCompactBackend{}
			var b Backend = base
			if backendName == BackendClaude {
				b = &idleNudgeSlot2aBackend{wsCompactBackend: base}
			}
			timers := &leverTimers{}
			runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{backendName: b}, func(opts *Options) {
				opts.Now = func() time.Time { return now }
				opts.Timer = timers.start
			})
			st, err := runner.CreateLead(backendName, root, LeadOptions{Model: "fixture-model"})
			if err != nil {
				t.Fatal(err)
			}
			c := runner.conv(st.ID)

			// Run one external turn ending above the idle compaction threshold.
			if _, err := runner.Send(st.ID, "external task"); err != nil {
				t.Fatal(err)
			}
			waitWSCompact(t, "external prompt sent", func() bool {
				p := base.latest()
				if p == nil {
					return false
				}
				sends, _ := p.sent()
				return len(sends) == 1
			})
			p1 := base.latest()
			p1.events <- Event{SessionID: "sess-1", TurnStart: true}
			p1.events <- idleNudgeUsage(105_000)
			p1.events <- Event{TurnEnd: true}
			waitWSCompact(t, "idle nudge timer armed", func() bool {
				var armed bool
				c.do(func() { armed = c.idleNudge.timerC != nil })
				return armed
			})

			// Fire the idle compaction nudge.
			var ch <-chan time.Time
			c.do(func() { ch = c.idleNudge.timerC })
			timers.mu.Lock()
			idx := -1
			for i, cand := range timers.chans {
				if (<-chan time.Time)(cand) == ch {
					idx = i
				}
			}
			timers.mu.Unlock()
			if idx < 0 {
				t.Fatal("idle nudge timer missing")
			}
			timers.fire(t, idx)
			waitWSCompact(t, "idle nudge delivered", func() bool {
				sends, _ := p1.sent()
				return len(sends) == 2
			})

			// Hit 429 during the idle compaction nudge -> auto-failover to slot-b.
			p1.events <- Event{TurnStart: true}
			p1.events <- Event{Alert: &wslive.Notice{
				Kind:     wslive.NoticeUsageLimit,
				Text:     "HTTP 429 rate limit exceeded",
				ResetsAt: now.Add(2 * time.Hour).UnixMilli(),
			}}
			p1.events <- Event{TurnEnd: true, TurnError: "HTTP 429 rate limit exceeded"}

			waitWSCompact(t, "failover successor started on slot-b", func() bool {
				starts, _, _ := base.snapshot()
				if len(starts) < 2 {
					return false
				}
				sends, _ := base.latest().sent()
				return len(sends) == 1
			})

			// The failover successor turn MUST preserve internal/continuation classification.
			c.do(func() {
				if !c.compactInternalTurn || !c.idleNudge.continuationTurn || !c.idleNudge.latched {
					t.Errorf("failover successor lost internal classification: compactInternal=%v cont=%v latched=%v",
						c.compactInternalTurn, c.idleNudge.continuationTurn, c.idleNudge.latched)
				}
			})

			// Complete the failover successor still above threshold: must NOT unlatch or re-arm.
			p2 := base.latest()
			p2.events <- Event{TurnStart: true}
			p2.events <- idleNudgeUsage(110_000)
			p2.events <- Event{TurnEnd: true}
			waitWSCompact(t, "failover successor finished", func() bool {
				var done bool
				c.do(func() { done = !c.turn })
				return done
			})
			c.do(func() {
				c.maybeArmIdleCompactionNudge()
				if !c.idleNudge.latched || c.idleNudge.eligibleForIdle || c.idleNudge.timerC != nil {
					t.Errorf("failover successor cleared latch or rearmed: latched=%v eligible=%v timer=%v",
						c.idleNudge.latched, c.idleNudge.eligibleForIdle, c.idleNudge.timerC != nil)
				}
			})

			// A later real external turn MUST clear the latch and re-arm the idle timer.
			if _, err := runner.Send(st.ID, "new external work"); err != nil {
				t.Fatal(err)
			}
			waitWSCompact(t, "new external work sent", func() bool {
				sends, _ := p2.sent()
				return len(sends) == 2
			})
			p2.events <- Event{TurnStart: true}
			p2.events <- idleNudgeUsage(115_000)
			p2.events <- Event{TurnEnd: true}
			waitWSCompact(t, "external turn rearmed idle nudge", func() bool {
				var armed bool
				c.do(func() {
					armed = !c.turn && !c.idleNudge.latched && c.idleNudge.eligibleForIdle && c.idleNudge.timerC != nil
				})
				return armed
			})
		})
	}
}
