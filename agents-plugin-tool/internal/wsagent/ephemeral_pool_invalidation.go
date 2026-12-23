package wsagent

import "strings"

// currentEpochLocked is the invalidation epoch a proc of harness must have
// been started under; it only ever grows. p.mu must be held.
func (p *EphemeralPool) currentEpochLocked(harness string) uint64 {
	return p.epochAll + p.epochs[harness]
}

func (p *EphemeralPool) currentEpoch(harness string) uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.currentEpochLocked(harness)
}

func (p *EphemeralPool) slotStale(slot *ephemeralSlot) bool {
	return slot.epoch != p.currentEpoch(slot.key.harness)
}

// slotStaleLocked is slotStale for callers already holding p.mu.
func (p *EphemeralPool) slotStaleLocked(slot *ephemeralSlot) bool {
	return slot.epoch != p.currentEpochLocked(slot.key.harness)
}

// InvalidateHarness drops every warm process of harness, or of all harnesses
// when harness is empty, because something its processes bound at start (an
// account slot, a credential home, the runtime binary) changed. Idle slots are
// evicted and closed now and the count is returned. A busy slot finishes its
// in-flight call but is never reused afterward: the next call on it, queued or
// new, closes the stale process and starts a fresh one.
func (p *EphemeralPool) InvalidateHarness(harness string) int {
	if p == nil {
		return 0
	}
	harness = strings.TrimSpace(harness)
	var evicted []*ephemeralSlot
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return 0
	}
	if harness == "" {
		p.epochAll++
	} else {
		if p.epochs == nil {
			p.epochs = map[string]uint64{}
		}
		p.epochs[harness]++
	}
	for slot := p.idleIndex.head; slot != nil; {
		next := slot.idleNext
		if harness == "" || slot.key.harness == harness {
			p.unindexIdleLocked(slot)
			delete(p.slots, slot.key)
			evicted = append(evicted, slot)
		}
		slot = next
	}
	p.wg.Add(len(evicted))
	p.mu.Unlock()

	waitEphemeralCleanup(p.closeEvicted(evicted), len(evicted), p.recoveryTimeout)
	return len(evicted)
}
