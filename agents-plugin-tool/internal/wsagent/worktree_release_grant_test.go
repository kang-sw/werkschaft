package wsagent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// releaseGrantedTree creates an older granter and younger granted reviewers
// in the same checkout. The grant is real, and the reviewers have completed a
// turn before release validation begins.
func releaseGrantedTree(t *testing.T, parked bool) (*harness, string, string, string) {
	t.Helper()
	h, parent, granter, _, granterProc := releaseRunningFixture(t, func(o *Options) { o.ParkIdleChildren = parked })
	// Settle the granter before creating its child. Its next genuine turn is
	// then reserved for the real child-completion mail, which we drain below.
	granterProc.reply("granter ready")
	waitReleaseChildPublished(t, h, granter)
	grantee, granteeProc := h.agentRunning(h.holderOf(granter), AgentSpawnRequest{
		Prompt: "grantee", Tier: "small", Authority: "read-only",
	})
	mustCapabilityGrant(t, h, h.holderOf(granter), grantee, AgentGrantRequest{
		ExtraCommands: []string{"make"}, Note: "release ordering probe",
	})
	takeGrantSteer(t, h.runner.conv(grantee), granteeProc)
	granteeProc.reply("grantee complete")
	waitReleaseChildPublished(t, h, grantee)
	h.asleep(grantee)

	if mail := granterProc.nextSent(t); !strings.Contains(mail, "(child) grantee complete") {
		t.Fatalf("granter child mail = %q", mail)
	}
	granterProc.reply("granter child acknowledged")
	waitReleaseChildPublished(t, h, granter)
	h.asleep(granter)
	if parked {
		for _, id := range []string{grantee, granter} {
			c := h.runner.conv(id)
			waitParkEligible(t, c)
			if !tryParkOnLoop(t, c) {
				t.Fatalf("%s did not park", id)
			}
			wstestutil.Wait(t, id+" parked", func() (bool, string) {
				return h.runner.isParked(id) && !h.runner.residentConv(id), "loop still resident"
			})
		}
	}
	bound := h.runner.ActiveChildrenInWorktree(h.root)
	positions := map[string]int{}
	for i, child := range bound {
		positions[strings.TrimPrefix(string(child.Address), "id:")] = i
	}
	if _, ok := positions[granter]; !ok {
		t.Fatalf("ActiveChildrenInWorktree omitted granter: %+v", bound)
	}
	if _, ok := positions[grantee]; !ok {
		t.Fatalf("ActiveChildrenInWorktree omitted grantee: %+v", bound)
	}
	granterRec, _ := h.runner.memoryRecordOf(granter)
	granteeRec, _ := h.runner.memoryRecordOf(grantee)
	if granterRec.CreatedUnixNano > granteeRec.CreatedUnixNano ||
		(granterRec.CreatedUnixNano == granteeRec.CreatedUnixNano && granterRec.CreatedAt > granteeRec.CreatedAt) {
		t.Fatalf("creation order reversed: granter=%+v grantee=%+v", granterRec, granteeRec)
	}
	return h, parent, grantee, granter
}

func TestWorktreeReleaseGrantBottomUp(t *testing.T) {
	for _, parked := range []bool{false, true} {
		t.Run(fmt.Sprintf("parked=%v", parked), func(t *testing.T) {
			h, parent, grantee, granter := releaseGrantedTree(t, parked)
			starts := h.backend.startCount()
			var mu sync.Mutex
			var closed []string
			h.runner.opts.beforeWorktreeIdleClose = func(id string) {
				mu.Lock()
				closed = append(closed, id)
				mu.Unlock()
			}
			err := h.runner.CloseIdleWorktreeChildren(context.Background(), h.root, h.record(parent).WSKey)
			if err != nil {
				t.Fatalf("bottom-up release: %v", err)
			}
			if len(closed) != 2 || closed[0] != grantee || closed[1] != granter {
				t.Fatalf("close order = %v, want [%s %s]", closed, grantee, granter)
			}
			if h.backend.startCount() != starts {
				t.Fatalf("release started a process: before=%d after=%d", starts, h.backend.startCount())
			}
		})
	}
}

func TestWorktreeReleaseReplayBarrier(t *testing.T) {
	h, parent, child, _ := releaseIdleFixture(t, nil)
	c := h.runner.conv(child)
	if c == nil || !c.do(func() { c.replaying = true }) {
		t.Fatal("could not enter replaying state")
	}
	wait := startSettlementWait(t, nil, func(ctx context.Context) error {
		return h.runner.CloseIdleWorktreeChildren(ctx, h.root, h.record(parent).WSKey)
	})
	wait.cancel()
	if err := wait.result(t); !errors.Is(err, context.Canceled) {
		t.Fatalf("release while replaying returned %v", err)
	}
	if h.record(child).ClosedAt != "" {
		t.Fatal("cancellation closed the replaying child")
	}
	if !c.do(func() { c.replaying = false }) {
		t.Fatal("could not clear replaying state")
	}
	if err := h.runner.CloseIdleWorktreeChildren(context.Background(), h.root, h.record(parent).WSKey); err != nil {
		t.Fatalf("release after replay settled: %v", err)
	}
}
