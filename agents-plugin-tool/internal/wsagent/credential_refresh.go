package wsagent

import (
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
)

var (
	_ wsdashboard.AgentSignInHost        = (*Runner)(nil)
	_ wsdashboard.AgentOpenRouterKeyHost = (*Runner)(nil)
)

func (r *Runner) credSlotEligible(backend string) bool {
	if r == nil {
		return false
	}
	backend = strings.TrimSpace(backend)
	return wscred.SupportedSlotHarness(backend) && !r.durableProcess(backend)
}

// openRouterKeyGeneration returns the RAM-only shared OpenRouter key-change
// generation. Prefers opts.OpenRouterKeyGeneration, falling back to inspecting
// PiRPCBackend's bound credential source when unset.
func (r *Runner) openRouterKeyGeneration() uint64 {
	if r == nil {
		return 0
	}
	if r.opts.OpenRouterKeyGeneration != nil {
		return r.opts.OpenRouterKeyGeneration()
	}
	if reg, ok := r.opts.Backends[BackendPiRPC]; ok {
		type keyGenSource interface{ OpenRouterKeyGeneration() uint64 }
		switch b := reg.Backend.(type) {
		case PiRPCBackend:
			if src, ok := b.credentials.(keyGenSource); ok && src != nil {
				return src.OpenRouterKeyGeneration()
			}
		case *PiRPCBackend:
			if b != nil {
				if src, ok := b.credentials.(keyGenSource); ok && src != nil {
					return src.OpenRouterKeyGeneration()
				}
			}
		}
	}
	return 0
}

// slotCredGen returns the current in-memory credential generation for
// (harness, slotID). For pi-rpc, composes the key-change-only shared OpenRouter
// generation so every reader and shard drain share one value. Safe to call
// under conv.mu (acquires credMu.RLock only).
func (r *Runner) slotCredGen(harness, slotID string) uint64 {
	harness = strings.TrimSpace(harness)
	if !r.credSlotEligible(harness) {
		return 0
	}
	key := [2]string{harness, wscred.NormalizeAccountSlotID(slotID)}
	r.credMu.RLock()
	gen := r.credGen[key]
	r.credMu.RUnlock()
	if harness == BackendPiRPC {
		gen += r.openRouterKeyGeneration()
	}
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
	if harness == BackendPiRPC {
		gen += r.openRouterKeyGeneration()
	}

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

// OpenRouterKeyChanged implements wsdashboard.AgentOpenRouterKeyHost. It
// clears cached Pi RPC model choices, drains every affected pi-rpc shard slot
// outside runner and credential locks using the composite slotCredGen, and
// wakes stale live pi-rpc lead sessions (zero disk I/O).
func (r *Runner) OpenRouterKeyChanged() {
	if !r.credSlotEligible(BackendPiRPC) {
		return
	}
	ClearPiRPCChoices("")

	slotSet := map[string]struct{}{
		wscred.NormalizeAccountSlotID(""): {},
	}
	if r.opts.AccountSlots != nil {
		for _, slot := range r.opts.AccountSlots.Slots(BackendPiRPC) {
			slotSet[wscred.NormalizeAccountSlotID(slot.ID)] = struct{}{}
		}
	}
	r.credMu.RLock()
	for k := range r.credGen {
		if k[0] == BackendPiRPC {
			slotSet[wscred.NormalizeAccountSlotID(k[1])] = struct{}{}
		}
	}
	r.credMu.RUnlock()

	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	r.mu.Unlock()

	for _, c := range convs {
		c.mu.Lock()
		if c.rec.Backend == BackendPiRPC {
			slotSet[wscred.NormalizeAccountSlotID(c.rec.AccountSlotID)] = struct{}{}
		}
		c.mu.Unlock()
	}

	slots := make([]string, 0, len(slotSet))
	for slot := range slotSet {
		slots = append(slots, slot)
	}
	slices.Sort(slots)

	if sh, ok := r.opts.Holders.(wsholder.ShardHost); ok {
		for _, slot := range slots {
			sh.DrainShards(BackendPiRPC, slot, r.slotCredGen(BackendPiRPC, slot))
		}
	}

	type notifyTarget struct {
		id, root string
	}
	var targets []notifyTarget
	for _, c := range convs {
		c.mu.Lock()
		affected := c.rec.Lead &&
			!c.closed &&
			!c.parkedOut &&
			c.rec.ClosedAt == "" &&
			!c.rec.handedOff() &&
			c.rec.Backend == BackendPiRPC &&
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
