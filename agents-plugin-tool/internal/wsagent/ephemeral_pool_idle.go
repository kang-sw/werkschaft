package wsagent

// ephemeralIdleIndex is an intrusive doubly linked list of idle slots ordered
// from oldest to newest final release. All methods require pool.mu.
type ephemeralIdleIndex struct {
	head  *ephemeralSlot
	tail  *ephemeralSlot
	count int
}

func (idx *ephemeralIdleIndex) pushBack(slot *ephemeralSlot) {
	if slot == nil {
		return
	}
	if slot.idleListed {
		idx.remove(slot)
	}
	slot.idlePrev = idx.tail
	slot.idleNext = nil
	if idx.tail != nil {
		idx.tail.idleNext = slot
	} else {
		idx.head = slot
	}
	idx.tail = slot
	slot.idleListed = true
	idx.count++
}

func (idx *ephemeralIdleIndex) remove(slot *ephemeralSlot) {
	if slot == nil || !slot.idleListed {
		return
	}
	if slot.idlePrev != nil {
		slot.idlePrev.idleNext = slot.idleNext
	} else {
		idx.head = slot.idleNext
	}
	if slot.idleNext != nil {
		slot.idleNext.idlePrev = slot.idlePrev
	} else {
		idx.tail = slot.idlePrev
	}
	slot.idlePrev = nil
	slot.idleNext = nil
	slot.idleListed = false
	idx.count--
}

func (idx *ephemeralIdleIndex) popFront() *ephemeralSlot {
	slot := idx.head
	if slot == nil {
		return nil
	}
	idx.remove(slot)
	return slot
}

func (idx *ephemeralIdleIndex) clear() {
	for idx.head != nil {
		idx.remove(idx.head)
	}
}

// indexIdleLocked appends slot as the newest idle entry. p.mu must be held.
func (p *EphemeralPool) indexIdleLocked(slot *ephemeralSlot) {
	p.idleIndex.pushBack(slot)
}

// unindexIdleLocked removes slot from the idle index if present. p.mu must be
// held.
func (p *EphemeralPool) unindexIdleLocked(slot *ephemeralSlot) {
	p.idleIndex.remove(slot)
}

// clearIdleLocked detaches every idle entry. p.mu must be held.
func (p *EphemeralPool) clearIdleLocked() {
	p.idleIndex.clear()
}

// trimIdleLocked evicts the oldest idle slots beyond maxIdleWarmSlots and
// reserves one p.wg reference per evicted slot for the caller's closeEvicted.
// It never inspects busy slots. p.mu must be held.
func (p *EphemeralPool) trimIdleLocked() []*ephemeralSlot {
	limit := p.maxIdleWarmSlots
	if limit <= 0 {
		limit = DefaultMaxIdleWarmSlots
	}
	excess := p.idleIndex.count - limit
	if excess <= 0 {
		return nil
	}
	evicted := make([]*ephemeralSlot, 0, excess)
	for len(evicted) < excess {
		slot := p.idleIndex.popFront()
		if slot == nil {
			break
		}
		delete(p.slots, slot.key)
		evicted = append(evicted, slot)
	}
	if len(evicted) > 0 {
		p.wg.Add(len(evicted))
	}
	return evicted
}
