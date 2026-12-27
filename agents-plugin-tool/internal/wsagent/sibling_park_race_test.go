package wsagent

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func siblingParkFixture(t *testing.T, hook func(string, *conv)) (*harness, *conv) {
	t.Helper()
	h, _ := agentHarness(t, func(o *Options) {
		o.ParkIdleChildren = true
		o.Now = time.Now
		o.heartbeat = time.Hour
		o.parkRace = hook
	})
	id, proc := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
	proc.reply("done")
	wstestutil.Wait(t, "turn settled", func() (bool, string) { r := h.record(id); return r.LastTurn != nil && !r.TurnOpen, "turn open" })
	h.asleep(id)
	c := h.runner.conv(id)
	waitParkEligible(t, c)
	return h, c
}

func TestParkRaceSiblingCompact(t *testing.T) {
	for _, point := range []string{"compactUnpark", "compact"} {
		t.Run(point, func(t *testing.T) {
			var hit atomic.Bool
			h, c := siblingParkFixture(t, func(p string, c *conv) {
				if p == point && hit.CompareAndSwap(false, true) {
					waitParkEligible(t, c)
					if !tryParkOnLoop(t, c) {
						t.Fatal("target did not park")
					}
				}
			})
			key := c.record().WSKey
			if point == "compactUnpark" && !tryParkOnLoop(t, c) {
				t.Fatal("initial park refused")
			}
			out := h.runner.Compact(key, AgentAddress(c.id), nil)
			if !hit.Load() {
				t.Fatal("boundary not reached")
			}
			if out != (CompactResult{Status: "unsupported", Reason: "native compaction lifecycle is unsupported by this harness descriptor"}) {
				t.Fatalf("compaction result = %+v", out)
			}
		})
	}
}

func TestParkRaceSiblingCompactOwnedChild(t *testing.T) {
	var reparks atomic.Int32
	var firstRehydration *conv
	h, parent := siblingParkFixture(t, func(point string, c *conv) {
		if point != "compactUnpark" {
			return
		}
		if reparks.Add(1) != 1 {
			t.Fatal("child repark boundary reached more than once")
		}
		firstRehydration = c
		waitParkEligible(t, c)
		if !tryParkOnLoop(t, c) {
			t.Fatal("rehydrated child did not repark")
		}
	})
	childID, proc := h.agentRunning(h.holderOf(parent.id), AgentSpawnRequest{Prompt: "child work", Tier: "small", Authority: "read-only"})
	proc.reply("done")
	wstestutil.Wait(t, "child turn settled", func() (bool, string) {
		r := h.record(childID)
		return r.LastTurn != nil && !r.TurnOpen, "child turn open"
	})
	h.asleep(childID)
	child := h.runner.conv(childID)
	waitParkEligible(t, child)
	if !tryParkOnLoop(t, child) {
		t.Fatal("initial child park refused")
	}
	out := h.runner.Compact(parent.record().WSKey, AgentAddress(childID), nil)
	if reparks.Load() != 1 {
		t.Fatalf("child reparks = %d, want 1", reparks.Load())
	}
	if out != (CompactResult{Status: "unsupported", Reason: "native compaction lifecycle is unsupported by this harness descriptor"}) {
		t.Fatalf("compaction result = %+v", out)
	}
	secondRehydration := h.runner.resident(childID)
	if firstRehydration == nil || firstRehydration == child || secondRehydration == nil || secondRehydration == firstRehydration || secondRehydration == child {
		t.Fatal("child did not rehydrate twice into distinct resident conversations")
	}
	if h.runner.resident(parent.id) != parent {
		t.Fatal("distinct parent did not remain resident")
	}
}

func TestParkRaceSiblingSupervisor(t *testing.T) {
	for _, exhaust := range []bool{false, true} {
		t.Run(map[bool]string{false: "delivered once", true: "bounded exhaustion"}[exhaust], func(t *testing.T) {
			var calls atomic.Int32
			h, c := siblingParkFixture(t, func(p string, c *conv) {
				if p != "supervisor" {
					return
				}
				n := calls.Add(1)
				if n == 1 || exhaust {
					waitParkEligible(t, c)
					if !tryParkOnLoop(t, c) {
						t.Fatal("alert target did not park")
					}
					// Hold admitted input in the record instead of starting another turn.
				} else if !c.do(func() { c.replaying = true }) {
					t.Error("replacement loop unavailable")
				}
			})
			text := "unique supervisor regression alert"
			h.runner.deliverSupervisorAlert(ParentRef{Kind: ParentConversation, ReplyID: c.id}, text)
			if exhaust {
				if calls.Load() != 4 {
					t.Fatalf("attempts=%d, want 4", calls.Load())
				}
			} else {
				if calls.Load() != 2 {
					t.Fatalf("attempts=%d, want 2", calls.Load())
				}
				rec := h.record(c.id)
				if strings.Count(strings.Join(rec.Reports, "\n"), text) != 1 {
					t.Fatalf("reports=%q", rec.Reports)
				}
			}
		})
	}
}
