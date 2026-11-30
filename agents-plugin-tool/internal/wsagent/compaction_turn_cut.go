package wsagent

import (
	"fmt"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// compactBoundaryClock advances before mapped events enter the process queue.
// The conversation can be behind that queue while the adapter has already
// seen the next tool start, model output, or the natural end of the turn.
type compactBoundaryClock struct{ atomic.Uint64 }

type compactBoundaryStamp struct {
	clock *compactBoundaryClock
	step  uint64
}

func (clock *compactBoundaryClock) observe(events []Event, replay bool) {
	for i := range events {
		ev := &events[i]
		switch {
		case ev.toolStarted, ev.TurnStart, ev.TurnEnd, ev.turnEnding, ev.Fatal != nil,
			ev.ModelContent, ev.ReasoningSummary != nil, ev.Live != nil && ev.Live.Kind == wslive.KindReply:
			clock.Add(1)
		case ev.ToolBoundary && !replay:
			ev.boundary = compactBoundaryStamp{clock, clock.Add(1)}
		}
	}
}

func (b compactBoundaryStamp) stale() bool {
	return b.clock != nil && b.clock.Load() != b.step
}

func (b compactBoundaryStamp) claim() bool {
	return b.clock != nil && b.clock.CompareAndSwap(b.step, b.step+1)
}

type compactTurnCut struct {
	attempted bool
	issued    *compactRequest
}

func (c *conv) allowsCompactCut() bool {
	c.mu.Lock()
	caps := c.caps
	c.mu.Unlock()
	return caps != nil && caps.Allows(ItemInterrupt)
}

func (c *conv) compactQueuedGuidance(self bool) string {
	if self && c.compactPending != nil && c.compactPending.selfQueued && c.allowsCompactCut() {
		return ". Compaction waits for the current tool batch to finish, then requests an end to this turn. Make no further tool calls"
	}
	if self {
		return ". Stop calling tools and end your turn now: compaction runs after the turn ends"
	}
	return ". It runs once the target's current turn ends"
}

func (c *conv) compactInterruptOwned() bool {
	return c.compactCut.issued != nil || c.interruptAsked || c.modelWaitCancelling ||
		c.modelWaitFailErr != "" || c.compactHardInterrupt || c.compactHardAbort
}

// cutAtToolBoundary reports whether the boundary was handled by the self-cut
// path, including a previously issued cut still waiting for its turn end.
func (c *conv) cutAtToolBoundary(ev Event) bool {
	if c.compactCut.issued != nil {
		return true
	}
	req := c.compactPending
	if req == nil || !req.selfQueued || c.compactCut.attempted || c.compactInterruptOwned() ||
		!c.turn || c.proc == nil || c.replaying || c.wrapHold || c.closed || c.hidden || c.quitting ||
		c.compacting || c.compactCommand || !c.allowsCompactCut() || c.released() != "" ||
		!ev.boundary.claim() {
		return false
	}
	c.compactCut.attempted = true
	c.disarmModelWait()
	if err := c.proc.Interrupt(); err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: compaction turn cut failed: %v\n", c.rec.ReplyID, err)
		return true
	}
	c.compactCut.issued = req
	fmt.Fprintf(c.r.opts.Log, "agent %s: compaction turn cut issued at completed tool batch\n", c.rec.ReplyID)
	return true
}

func (c *conv) consumeCompactCut(turnErr string, quiet bool) bool {
	req := c.compactCut.issued
	c.compactCut = compactTurnCut{}
	cut := !quiet && req != nil && req == c.compactPending && c.summaryReason == wslive.TurnAborted && turnErr == ""
	if cut {
		c.compactCutResume = req.resume
	}
	return cut
}

// leverHoldCap bounds how long queued input waits, after a turn that
// carried a successful compaction lever call, for that compaction to start.
const leverHoldCap = 5 * time.Second

// holdForLever lifts the lever hold, ending its cap timer, and with arm
// starts it anew. Lifting submits nothing itself: the caller's own kick
// (a turn end's) or the compaction turn's end does.
func (c *conv) holdForLever(arm bool) {
	if c.leverStop != nil {
		c.leverStop()
	}
	c.leverC, c.leverStop = nil, nil
	if arm {
		c.leverC, c.leverStop = c.r.opts.Timer(leverHoldCap)
	}
}
