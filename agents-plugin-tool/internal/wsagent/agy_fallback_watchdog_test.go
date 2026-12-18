package wsagent

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestAgyFallbackCoversGapsInShortCutoff(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"post-tool", "model content", "unknown log"} {
		t.Run(name, func(t *testing.T) {
			r := newStallRig(t, 600, 1, nil)
			switch name {
			case "post-tool":
				r.out(agyToolStartLine)
				r.until("tool is pending", func(c *conv) bool { return c.modelWaitPending == 1 })
				r.advanceSilence(11*time.Minute, 0)
				r.out(agyToolDoneLine)
				r.until("tool finished", func(c *conv) bool { return c.modelWaitPending == 0 })
				r.advanceSilence(10*time.Minute, 0)
			case "model content":
				r.out(agyTextLine)
				r.until("output reached the model wait", func(c *conv) bool { return c.modelWaitContent })
				r.advanceSilence(10*time.Minute, 0)
			case "unknown log":
				r.advanceSilence(10*time.Minute, 1)
			}
			if got := r.cancels(); got != 0 {
				t.Fatalf("short wait sent %d cancels, want 0", got)
			}
			r.advanceSilence(time.Minute, 1)
			if got := r.cancels(); got != 1 {
				t.Fatalf("fallback sent %d cancels, want 1", got)
			}
		})
	}
}

func TestAgyFallbackRenewsOnPulseAndSteer(t *testing.T) {
	t.Parallel()
	r := newStallRig(t, 45, 1, map[string]string{wsconfig.ItemAgyStallLogCheck: "false"})
	r.advanceSilence(10*time.Minute, 0)
	var previous <-chan time.Time
	c := r.conv()
	c.do(func() { previous = c.modelWaitFallbackC })
	r.out(agyRingPulse)
	r.until("pulse renewed the fallback", func(c *conv) bool {
		return c.modelWaitFallbackC != nil && c.modelWaitFallbackC != previous
	})
	r.advanceSilence(10*time.Minute, 0)
	r.h.send(r.id, "more context")
	r.h.steerHeld(r.id)
	r.h.runner.InboxChanged(r.id)
	eventually(t, "the steer reached agy", func() bool { return len(agyPromptIDs(r.h, r.holder)) == 2 })
	r.advanceSilence(10*time.Minute, 0)
	r.advanceSilence(time.Minute, 1)
	if got := r.cancels(); got != 1 {
		t.Fatalf("renewed fallback sent %d cancels, want 1", got)
	}
}

func TestAgyFallbackPausesForToolsApprovalsAndOwnedExec(t *testing.T) {
	t.Parallel()
	r := newStallRig(t, 45, 1, map[string]string{wsconfig.ItemAgyStallLogCheck: "false"})
	jobs := newFakeExecJobs()
	r.h.runner.BindExecJobs(jobs)
	r.advanceSilence(10*time.Minute, 0)
	r.out(agyToolStartLine, agyApprovalReqLine)
	r.until("tool and approval paused the fallback", func(c *conv) bool {
		return c.modelWaitPending == 1 && len(c.approvals) == 1 && c.modelWaitFallbackC == nil
	})
	r.advanceSilence(11*time.Minute, 0)
	r.out(agyToolDoneLine)
	r.until("approval alone keeps the fallback paused", func(c *conv) bool {
		return c.modelWaitPending == 0 && len(c.approvals) == 1 && c.modelWaitFallbackC == nil
	})
	r.advanceSilence(11*time.Minute, 0)
	c := r.conv()
	c.do(func() { c.dropApproval(c.approvals[0].ID, false) })
	r.advanceSilence(10*time.Minute, 0)
	jobs.set(r.id, 1)
	r.h.runner.ExecJobsChanged()
	r.until("owned exec alone keeps the fallback paused", func(c *conv) bool {
		return len(c.approvals) == 0 && c.ownsLiveExec() && c.modelWaitFallbackC == nil
	})
	r.advanceSilence(11*time.Minute, 0)
	jobs.set("another-owner", 1)
	jobs.set(r.id, 0)
	r.h.runner.ExecJobsChanged()
	r.until("fallback restarted after owned exec settled", func(c *conv) bool {
		return c.modelWaitFallbackC != nil
	})
	r.advanceSilence(10*time.Minute, 0)
	r.advanceSilence(time.Minute, 1)
	if got := r.cancels(); got != 1 {
		t.Fatalf("fallback sent %d cancels, want 1", got)
	}
}

func TestAgyWorkerFallbackUsesBackoffAndReportsExhaustion(t *testing.T) {
	h, timers, reports := agyWatchdogHarnessWithSilence(t, "45", "1", false)
	h.runner.Close()
	h.config.AgyModelWaitBackoff = func(int) time.Duration { return time.Second }
	h.start()
	id, proc := startAgyWatchdogTurn(t, h, true)
	fireWatchdog(t, timers, 0)
	wstestutil.Wait(t, "worker fallback interrupt", func() (bool, string) {
		n := procInterrupts(proc)
		return n == 1, fmt.Sprintf("interrupts=%d", n)
	})
	proc.events <- Event{TurnEnd: true, TurnReason: wslive.TurnAborted}
	wstestutil.Wait(t, "worker retry backoff", func() (bool, string) {
		started, _ := timers.counts()
		return started == 3, fmt.Sprintf("started=%d", started)
	})
	requireNoProcSend(t, h, id, proc, "continue was sent before backoff expired")
	fireWatchdog(t, timers, 2)
	if sent := proc.nextSent(t); sent != "continue" {
		t.Fatalf("worker retry sent %q, want continue", sent)
	}
	fireWatchdog(t, timers, 3)
	wstestutil.Wait(t, "worker exhaustion interrupt", func() (bool, string) {
		n := procInterrupts(proc)
		return n == 2, fmt.Sprintf("interrupts=%d", n)
	})
	proc.events <- Event{TurnEnd: true, TurnReason: wslive.TurnAborted}
	mail, res := waitAgyWatchdogChildMail(t, h, reports, id)
	if mail.hold != nil || !strings.HasPrefix(mail.env.Content, "turn "+TurnFailed+": ") || !strings.Contains(mail.env.Content, "660s after 1 automatic continue attempts") {
		t.Fatalf("worker exhaustion child mail = %+v", mail)
	}
	if res.Status != TurnFailed || !strings.Contains(res.Error, "660s after 1 automatic continue attempts") {
		t.Fatalf("worker exhaustion Wait = %+v", res)
	}
}

func TestAgyFallbackExternalSteersKeepOriginalDeadline(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"mail", "companion"} {
		t.Run(mode, func(t *testing.T) {
			r := newStallRig(t, 45, 1, nil)
			r.out(agyTextLine)
			r.until("model content disabled short cutoff", func(c *conv) bool { return c.modelWaitContent && c.modelWaitC == nil })
			c := r.conv()
			var fallback <-chan time.Time
			c.do(func() { fallback = c.modelWaitFallbackC })
			src := newLiveSource(liveSnap(wsdashboard.CompanionFocus{View: "home"}))
			r.h.runner.SetCompanionPromptSource(src)
			for i := 0; i < 3; i++ {
				r.advanceSilence(3*time.Minute, 0)
				c.do(func() {
					if mode == "mail" {
						if !c.steerMail(ClaimedMail{Text: "peer mail", Sender: "peer"}) {
							t.Error("mail was not submitted")
						}
					} else {
						// AgY's real replacement process holds ambient steers. A
						// non-replacing process fixture exercises the shared live
						// steer path while retaining AgY's real watchdog policy.
						original, role := c.proc, c.rec.CompanionRole
						p := &fakeProc{}
						c.proc, c.rec.CompanionRole = fakeSteerProc{p}, companionRoleWork
						src.set(liveSnap(wsdashboard.CompanionFocus{View: "session", ReplyID: string(rune('a' + i))}))
						c.steerCompanionLive()
						c.proc, c.rec.CompanionRole = original, role
						if steers, _ := p.steered(); len(steers) != 1 {
							t.Error("ambient steer was not submitted")
						}
					}
					if c.modelWaitFallbackC != fallback {
						t.Error("external steer renewed fallback deadline")
					}
				})
			}
			r.advanceSilence(2*time.Minute, 1)
			if n := r.cancels(); n != 1 {
				t.Fatalf("external steers deferred fallback, cancels=%d", n)
			}
		})
	}
}

func TestAgyFallbackFreshMailWakeStartsNewDeadline(t *testing.T) {
	t.Parallel()
	r := newStallRig(t, 45, 1, map[string]string{wsconfig.ItemAgyStallLogCheck: "false"})
	r.advanceSilence(10*time.Minute, 0)
	c := r.conv()
	c.do(func() {
		previous := c.modelWaitFallbackC
		sentAt := r.clock.Now()
		c.startModelWait(sentAt)
		if c.modelWaitFallbackC == previous || !c.modelWaitBoundary.Equal(sentAt) {
			t.Error("fresh wake did not start a fresh deadline")
		}
	})
	r.advanceSilence(10*time.Minute, 0)
	r.advanceSilence(time.Minute, 1)
	if r.cancels() != 1 {
		t.Fatal("fresh deadline did not expire")
	}
}
