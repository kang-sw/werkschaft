package wsagent

import (
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
)

var _ wsdashboard.AgentSignInHost = (*Runner)(nil)

func (r *Runner) credSlotEligible(backend string) bool {
	if r == nil {
		return false
	}
	backend = strings.TrimSpace(backend)
	return wscred.SupportedSlotHarness(backend) && !r.durableProcess(backend)
}

// slotCredGen returns the current in-memory credential generation for
// (harness, slotID). Safe to call under conv.mu (acquires credMu.RLock only).
func (r *Runner) slotCredGen(harness, slotID string) uint64 {
	harness = strings.TrimSpace(harness)
	if !r.credSlotEligible(harness) {
		return 0
	}
	key := [2]string{harness, wscred.NormalizeAccountSlotID(slotID)}
	r.credMu.RLock()
	gen := r.credGen[key]
	r.credMu.RUnlock()
	return gen
}

// AccountSignedIn implements wsdashboard.AgentSignInHost. It advances the
// in-memory credential generation for (harness, slotID), drains older shard
// hosts outside locks, and wakes affected live lead sessions via the RAM
// notification path (zero disk I/O).
func (r *Runner) AccountSignedIn(harness, slotID string) {
	harness = strings.TrimSpace(harness)
	if !r.credSlotEligible(harness) {
		return
	}
	normSlot := wscred.NormalizeAccountSlotID(slotID)
	key := [2]string{harness, normSlot}

	r.credMu.Lock()
	if r.credGen == nil {
		r.credGen = map[[2]string]uint64{}
	}
	r.credGen[key]++
	gen := r.credGen[key]
	r.credMu.Unlock()

	if sh, ok := r.opts.Holders.(wsholder.ShardHost); ok {
		sh.DrainShards(harness, normSlot, gen)
	}

	type notifyTarget struct {
		id, root string
	}
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	r.mu.Unlock()

	var targets []notifyTarget
	for _, c := range convs {
		c.mu.Lock()
		affected := c.rec.Lead &&
			!c.closed &&
			!c.parkedOut &&
			c.rec.ClosedAt == "" &&
			!c.rec.handedOff() &&
			c.rec.Backend == harness &&
			wscred.NormalizeAccountSlotID(c.rec.AccountSlotID) == normSlot &&
			c.credentialStaleLocked()
		if affected {
			targets = append(targets, notifyTarget{id: c.rec.ReplyID, root: c.rec.Root})
		}
		c.mu.Unlock()
	}
	if r.notify != nil {
		for _, t := range targets {
			r.notify(t.id, t.root)
		}
	}
}

// credentialStaleLocked reports whether c holds a live non-Werk process whose
// start credential generation predates the current slot generation. Caller
// holds c.mu or runs on c's loop goroutine.
func (c *conv) credentialStaleLocked() bool {
	if c == nil || c.r == nil || c.closedMirror.Load() || c.proc == nil {
		return false
	}
	if !c.r.credSlotEligible(c.rec.Backend) {
		return false
	}
	return c.startCredGen < c.r.slotCredGen(c.rec.Backend, c.rec.AccountSlotID)
}
