package wsagent

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestWorkerSelfCompactionBudgetCannotReset(t *testing.T) {
	r, _, c := rotationWorker(t, BackendCodex, wsconfig.CompactionModeNative)
	c.doT(t, func(failf func(string, ...any)) {
		c.compactTurnRotations = compactTurnRotationCap - 1
		c.compactOrigin = wslive.TriggerManual
		c.compacting = true
		c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd})
		if c.compactTurnRotations != compactTurnRotationCap || c.compactTokens != 0 {
			failf("manual completion lost budget or retained tokens: rotations=%d tokens=%v", c.compactTurnRotations, c.compactTokens)
		}
	})
	out := r.Compact(c.record().WSKey, "", nil)
	if out.Status != "error" || !strings.Contains(out.Reason, "report retained findings") {
		t.Fatalf("self compaction at cap: %+v", out)
	}
	c.doT(t, func(failf func(string, ...any)) {
		if c.compactPending != nil || c.compactTurnRotations != compactTurnRotationCap {
			failf("refused request modified budget or queued rotation")
		}
	})
}

func TestWorkerSelfRotationsUseConsecutiveBudget(t *testing.T) {
	r, b, c := rotationWorker(t, BackendCodex, wsconfig.CompactionModeWS)
	for rotation := 1; rotation <= compactTurnRotationCap; rotation++ {
		if out := r.Compact(c.record().WSKey, "", nil); out.Status != "queued" {
			t.Fatal(out)
		}
		c.do(func() { c.handle(Event{TurnEnd: true}) })
		waitWSCompact(t, "worker rotation continuation", func() bool {
			starts, _, _ := b.snapshot()
			sends, _ := b.latest().sent()
			return len(starts) == rotation+1 && len(sends) > 0
		})
		c.doT(t, func(failf func(string, ...any)) {
			if c.compactTurnRotations != rotation {
				failf("rotation %d has count %d", rotation, c.compactTurnRotations)
			}
		})
		sends, _ := b.latest().sent()
		if !strings.Contains(sends[0], "Do not restart exploration or re-read files already inspected") {
			t.Fatal("missing worker convergence directive")
		}
	}
	if out := r.Compact(c.record().WSKey, "", nil); out.Status != "error" {
		t.Fatalf("fourth self rotation admitted: %+v", out)
	}
}
