package wsagent

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWorktreeReleaseOwnedIdleChildren(t *testing.T) {
	for _, mode := range []string{"idle", "waiting", "running", "foreign_idle", "foreign_waiting", "mixed_running", "mixed_foreign", "parked"} {
		t.Run(mode, func(t *testing.T) {
			h, _ := agentHarness(t, func(o *Options) { o.ParkIdleChildren = mode == "parked" })
			parent, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
			key := h.record(parent).WSKey
			caller := h.holderOf(parent)
			if mode == "foreign_idle" || mode == "foreign_waiting" {
				caller = h.leadCaller()
			}
			child, proc := h.agentRunning(caller, AgentSpawnRequest{Prompt: "child", Tier: "small", Authority: "workdir-write"})
			// Put only the child in the checkout; the sublead remains active elsewhere.
			c := h.runner.conv(parent)
			outside := canonicalWorktreePath(t.TempDir())
			c.mu.Lock()
			c.canonRoot, c.canonCwd = outside, outside
			c.mu.Unlock()
			if mode != "running" {
				proc.reply("done")
				wstestutil.Wait(t, "child quiet", func() (bool, string) {
					rec := h.record(child)
					return rec.LastTurn != nil && !rec.TurnOpen, "turn not settled"
				})
				if mode == "waiting" || mode == "foreign_waiting" || mode == "parked" {
					h.asleep(child)
				}
			}
			if mode == "mixed_running" || mode == "mixed_foreign" {
				laterCaller := h.holderOf(parent)
				if mode == "mixed_foreign" {
					laterCaller = h.leadCaller()
				}
				_, _ = h.agentRunning(laterCaller, AgentSpawnRequest{Prompt: "later active occupant", Tier: "small", Authority: "workdir-write"})
			}
			if mode == "parked" {
				wstestutil.Wait(t, "child parked", func() (bool, string) {
					return h.runner.isParked(child) && !h.runner.residentConv(child), "loop still resident"
				})
			}
			err := h.runner.CloseIdleWorktreeChildren(h.root, key)
			wantClose := mode == "idle" || mode == "waiting" || mode == "parked"
			if (err == nil) != wantClose {
				t.Fatalf("close err=%v want success=%v", err, wantClose)
			}
			if wantClose && !proc.isClosed() {
				t.Fatal("idle child process leaked")
			}
			if closed := h.record(child).ClosedAt != ""; closed != wantClose {
				t.Fatalf("closed=%v want=%v", closed, wantClose)
			}
		})
	}
}
