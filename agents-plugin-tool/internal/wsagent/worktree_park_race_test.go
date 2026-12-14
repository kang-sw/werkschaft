package wsagent

import (
	"errors"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"testing"
	"time"
)

// tryParkOnLoop exercises the real transition and joins the departing loop.
// Assertions stay outside do, where Goexit would strand its caller.
func tryParkOnLoop(t *testing.T, c *conv) bool {
	t.Helper()
	parked := false
	if !c.do(func() { parked = c.maybePark() }) {
		t.Fatal("parking request missed loop")
	}
	if parked {
		wstestutil.WaitSignal(t, "parked loop exited", c.done)
	}
	return parked
}

func worktreeParkFixture(t *testing.T, n int) (*harness, string, []*conv) {
	t.Helper()
	h, _, wt, _ := releaseHarness(t)
	h.runner.Close()
	h.config.ParkIdleChildren = true
	h.config.heartbeat = time.Hour
	h.start()
	var children []*conv
	for i := 0; i < n; i++ {
		caller := h.leadCaller()
		caller.Parent.ReplyID = wsmailbox.ReplyID("quiet-owner")
		id, proc := h.agentRunning(caller, AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only", Worktree: wt})
		proc.reply("done")
		wstestutil.Wait(t, "turn settled", func() (bool, string) { rec := h.record(id); return rec.LastTurn != nil && !rec.TurnOpen, "turn open" })
		c := h.runner.conv(id)
		c.mu.Lock()
		c.noPark++
		c.mu.Unlock()
		h.asleep(id)
		c.mu.Lock()
		c.noPark--
		c.mu.Unlock()
		children = append(children, c)
	}
	return h, wt, children
}

func TestParkRaceWorktreeCheckout(t *testing.T) {
	for _, mode := range []string{"release", "concurrent close", "runner close"} {
		t.Run(mode, func(t *testing.T) {
			h, wt, cs := worktreeParkFixture(t, 1)
			c := cs[0]
			hit := false
			h.runner.opts.parkRace = func(point string, got *conv) {
				if point != "checkout" {
					return
				}
				hit = true
				if tryParkOnLoop(t, got) {
					t.Fatal("parked after release noting")
				}
				switch mode {
				case "concurrent close":
					if _, err := h.runner.closeOne(got.id); err != nil {
						t.Fatal(err)
					}
				case "runner close":
					h.runner.Close()
				}
			}
			out := h.runner.CheckoutReleased(wt, h.runner.opts.Now().Add(time.Second), false)
			if !hit || len(out) != 1 {
				t.Fatalf("hook=%v release=%+v", hit, out)
			}
			if mode != "runner close" && (out[0].State != AgentClosed || !c.closedMirror.Load()) {
				t.Fatalf("release=%+v closed=%v", out, c.closedMirror.Load())
			}
		})
	}
}

func TestParkRaceWorktreeQuiet(t *testing.T) {
	h, wt, _ := worktreeParkFixture(t, 1)
	key := "quiet-owner"
	hit := false
	h.runner.opts.parkRace = func(point string, c *conv) {
		if point == "quiet" && !hit {
			hit = true
			if !tryParkOnLoop(t, c) {
				t.Fatal("quiet child did not park")
			}
		}
	}
	if err := h.runner.CloseIdleWorktreeChildren(wt, key); err != nil {
		t.Fatal(err)
	}
	if !hit {
		t.Fatal("quiet hook not reached")
	}
}

func TestParkRaceWorktreeDelete(t *testing.T) {
	for _, mode := range []string{"success", "remove failure", "fresh running", "different owner"} {
		t.Run(mode, func(t *testing.T) {
			h, wt, _ := worktreeParkFixture(t, 2)
			jobs := newFakeExecJobs()
			h.runner.BindExecJobs(jobs)
			var first, second *conv
			retried, closed := false, false
			replaced := false
			defer func() {
				if replaced {
					h.runner.liveOwners.Store(second.id, parkedOwnerSentinel)
				}
			}()
			h.runner.opts.parkRace = func(point string, c *conv) {
				switch point {
				case "deleteSnapshot":
					if first == nil {
						first = c
						return
					}
					second = c
					if !tryParkOnLoop(t, c) {
						c.mu.Lock()
						t.Logf("eligible=%v rec=%+v proc=%v idle=%v timers=%v/%v pending=%v foreign=%v", c.parkEligibleLocked(), c.rec, c.proc, c.idle, c.actionTimer, c.bgGraceTimer, c.spawnPending, c.isForeign())
						c.mu.Unlock()
						t.Fatal("second snapshot child did not park")
					}
					if mode == "different owner" {
						replaced = true
						h.runner.liveOwners.Store(c.id, &conv{})
					}
				case "deleteRetry":
					retried = true
					first.mu.Lock()
					pin := first.noPark
					first.mu.Unlock()
					if pin != 1 {
						t.Fatalf("sibling pin=%d", pin)
					}
					if tryParkOnLoop(t, first) {
						t.Fatal("unlocked pinned sibling parked")
					}
					if mode == "fresh running" {
						jobs.set(c.id, 1)
						if h.runner.execLive(c.id) != 0 {
							t.Fatal("notification count should lag")
						}
					}
				case "deleteClose":
					closed = true
					c.mu.Lock()
					pin := c.noPark
					c.mu.Unlock()
					if pin != 0 {
						t.Fatalf("post-remove pin=%d", pin)
					}
					if tryParkOnLoop(t, c) {
						t.Fatal("released child parked after pin cleared")
					}
				}
			}
			failed := errors.New("remove failed")
			removed := false
			busy, err := h.runner.DeleteIdleWorktree(wt, func() error {
				removed = true
				jobs.mu.Lock()
				fenced := jobs.fenced[second.id]
				jobs.mu.Unlock()
				if !fenced {
					t.Error("rehydrated second child not fenced before remove")
				}
				if mode == "remove failure" {
					return failed
				}
				return nil
			})
			switch mode {
			case "success":
				if busy || err != nil || !removed || !retried || !closed {
					t.Fatalf("busy=%v err=%v removed=%v retry=%v close=%v", busy, err, removed, retried, closed)
				}
				for _, c := range []*conv{first, h.runner.conv(second.id)} {
					if c != nil && !c.closedMirror.Load() {
						t.Error("child survived deletion")
					}
				}
			case "remove failure":
				if busy || !errors.Is(err, failed) || !removed || !retried || closed {
					t.Fatalf("busy=%v err=%v removed=%v retry=%v close=%v", busy, err, removed, retried, closed)
				}
				jobs.mu.Lock()
				fences := len(jobs.fenced)
				jobs.mu.Unlock()
				if fences != 0 {
					t.Fatalf("failure retained %d fences", fences)
				}
				for _, c := range []*conv{first, h.runner.conv(second.id)} {
					c.mu.Lock()
					pin := c.noPark
					c.mu.Unlock()
					if pin != 0 || c.released() != "" {
						t.Fatalf("failure retained pin=%d release=%q", pin, c.released())
					}
					if !tryParkOnLoop(t, c) {
						t.Fatal("failure cleanup left child unable to park")
					}
				}
			default:
				if !busy || err != nil || removed {
					t.Fatalf("busy=%v err=%v removed=%v", busy, err, removed)
				}
				if mode == "fresh running" && !retried {
					t.Fatal("fresh running check missed retry")
				}
			}
		})
	}
}
