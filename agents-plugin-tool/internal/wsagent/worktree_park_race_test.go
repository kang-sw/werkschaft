package wsagent

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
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

// waitParkEligible reads loop-owned timers on the conversation loop.
func waitParkEligible(t *testing.T, c *conv) {
	t.Helper()
	wstestutil.Wait(t, "child eligible for parking", func() (bool, string) {
		eligible := false
		ran := c.do(func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			eligible = c.parkEligibleLocked()
		})
		return ran && eligible, fmt.Sprintf("loop ran=%v eligible=%v", ran, eligible)
	})
}

func worktreeParkFixture(t *testing.T, n int, configure ...func(*Options)) (*harness, string, []*conv) {
	t.Helper()
	h, _, wt, _ := releaseHarness(t)
	h.runner.Close()
	h.config.ParkIdleChildren = true
	h.config.heartbeat = time.Hour
	// Stream flush timers compare against Now; let their deadlines advance.
	h.config.Now = time.Now
	for _, configure := range configure {
		configure(&h.config)
	}
	h.start()
	var children []*conv
	for i := 0; i < n; i++ {
		caller := h.leadCaller()
		caller.Parent.ReplyID = wsmailbox.ReplyID("quiet-owner")
		id, proc := h.agentRunning(caller, AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only", Worktree: wt})
		proc.reply("done")
		wstestutil.Wait(t, "turn settled", func() (bool, string) { rec := h.record(id); return rec.LastTurn != nil && !rec.TurnOpen, "turn open" })
		c := h.runner.conv(id)
		h.asleep(id)
		waitParkEligible(t, c)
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
	h, wt, cs := worktreeParkFixture(t, 1)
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
	if err := h.runner.CloseIdleWorktreeChildren(context.Background(), wt, key); err != nil {
		t.Fatal(err)
	}
	if !hit {
		t.Fatal("quiet hook not reached")
	}
	if rec := h.record(cs[0].id); rec.ClosedAt == "" {
		t.Fatal("quiet child survived closure")
	}
}

func TestParkRaceWorktreeDelete(t *testing.T) {
	for _, mode := range []string{"success", "remove failure", "fresh running", "different owner snapshot", "different owner retry", "wake repark retry"} {
		t.Run(mode, func(t *testing.T) {
			h, wt, children := worktreeParkFixture(t, 2)
			jobs := newFakeExecJobs()
			h.runner.BindExecJobs(jobs)
			for _, c := range children {
				waitParkEligible(t, c)
			}
			var first, second *conv
			retried, closed := false, false
			var closing []*conv
			var replacement *conv
			h.runner.opts.parkRace = func(point string, c *conv) {
				switch point {
				case "deleteSnapshot":
					if first == nil {
						first = c
						return
					}
					second = c
					if !tryParkOnLoop(t, c) {
						t.Fatal("second snapshot child did not park")
					}
					if mode == "different owner snapshot" {
						replacement = h.runner.unpark(c.id)
						if replacement == nil || replacement == c {
							t.Fatal("unpark did not create a different owner")
						}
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
					if mode == "different owner retry" || mode == "wake repark retry" {
						replacement = h.runner.unpark(c.id)
						if replacement == nil || replacement == c {
							t.Fatal("retry wake did not replace owner")
						}
						if mode == "wake repark retry" {
							waitParkEligible(t, replacement)
							if !tryParkOnLoop(t, replacement) {
								t.Fatal("replacement did not repark")
							}
						}
					}
					if mode == "fresh running" {
						jobs.set(c.id, 1)
						if h.runner.execLive(c.id) != 0 {
							t.Fatal("notification count should lag")
						}
					}
				case "deleteClose":
					closed = true
					closing = append(closing, c)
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
				if len(closing) != 2 {
					t.Fatalf("close candidates=%d", len(closing))
				}
				for _, c := range closing {
					if c == nil || !c.closedMirror.Load() {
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
					waitParkEligible(t, c)
					if !tryParkOnLoop(t, c) {
						t.Fatal("failure cleanup left child unable to park")
					}
				}
			default:
				if !busy || err != nil || removed {
					t.Fatalf("busy=%v err=%v removed=%v", busy, err, removed)
				}
				if replacement != nil {
					if replacement.closedMirror.Load() || h.record(second.id).ClosedAt != "" {
						t.Fatal("replacement closed")
					}
					assertParkDeleteUnwound(t, h.runner, jobs, first, second, replacement)
					if mode != "different owner snapshot" && !retried {
						t.Fatal("competing wake missed retry")
					}
				}
				if mode == "fresh running" && !retried {
					t.Fatal("fresh running check missed retry")
				}
			}
		})
	}
}

// assertParkDeleteUnwound checks both fence sources and every incarnation's pin.
func assertParkDeleteUnwound(t *testing.T, r *Runner, jobs *fakeExecJobs, cs ...*conv) {
	t.Helper()
	for _, c := range cs {
		c.mu.Lock()
		pin := c.noPark
		c.mu.Unlock()
		jobs.mu.Lock()
		hosted := jobs.fenced[c.id]
		jobs.mu.Unlock()
		r.webResearch.mu.Lock()
		research := r.webResearch.fenced[c.id]
		r.webResearch.mu.Unlock()
		if pin != 0 || hosted || research {
			t.Errorf("owner %s retained pin=%d hosted=%v research=%v", c.id, pin, hosted, research)
		}
	}
}

func TestParkRaceWorktreeDeleteResearchAdmission(t *testing.T) {
	var r *Runner
	var second *conv
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	locked, started := false, false
	h, wt, children := worktreeParkFixture(t, 2, func(o *Options) {
		o.afterUnparkStartupReconcile = func(id string) {
			if second == nil || id != second.id {
				return
			}
			r.exec.mu.Lock()
			locked = true
			started = true
			go func() {
				defer close(done)
				_, _ = r.RunWebResearch(ctx, nil, WebResearchRequest{Owner: id, Prompt: "research"})
			}()
			wstestutil.Wait(t, "research admitted before late fence", func() (bool, string) {
				n := r.webResearchRunningOwners()[id]
				return n > 0, fmt.Sprintf("research count=%d", n)
			})
			if r.execLive(id) != 0 {
				t.Fatal("research count published despite publication barrier")
			}
		}
	})
	r = h.runner
	jobs := newFakeExecJobs()
	r.BindExecJobs(jobs)
	defer func() {
		cancel()
		if locked {
			r.exec.mu.Unlock()
		}
		if started {
			wstestutil.WaitSignal(t, "research caller joined", done)
		}
	}()
	for _, c := range children {
		waitParkEligible(t, c)
	}
	var first *conv
	r.opts.parkRace = func(point string, c *conv) {
		if point != "deleteSnapshot" {
			return
		}
		if first == nil {
			first = c
			return
		}
		second = c
		if !tryParkOnLoop(t, c) {
			t.Fatal("second snapshot owner did not park")
		}
	}
	removed := false
	unexpected := errors.New("unexpected remove")
	busy, err := r.DeleteIdleWorktree(wt, func() error {
		removed = true
		return unexpected
	})
	if !busy || err != nil || removed || !started {
		t.Fatalf("busy=%v err=%v removed=%v admitted=%v", busy, err, removed, started)
	}
	if n := jobs.RunningOwners()[second.id]; n != 0 || r.execLive(second.id) != 0 {
		t.Fatalf("hosted=%d published=%d", n, r.execLive(second.id))
	}
	replacement := r.conv(second.id)
	if replacement == nil || replacement == second || replacement.closedMirror.Load() {
		t.Fatal("rehydrated owner not open")
	}
	assertParkDeleteUnwound(t, r, jobs, first, second, replacement)
}
