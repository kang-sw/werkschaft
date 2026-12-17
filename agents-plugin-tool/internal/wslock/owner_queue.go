package wslock

func ownerBucketKey(owner, domainID string) string {
	if owner != "" {
		return "owner:" + owner
	}
	return "id:" + domainID
}

// ownerQueue collects peers in list order. Held slots in either ticket band
// affect every round, even when their records follow the last waiter.
type ownerQueue struct {
	heldByOwner map[string]int
	waiters     []ownerWaiter
	fallback    bool // Any unmarked waiter requires the old ordering for this scan.
}

type waiterRole uint8

const (
	ordinaryWaiter waiterRole = iota
	yieldingExclusive
	fullBarrier
)

type ownerWaiter struct {
	entry entry
	owner string
	role  waiterRole
}

func (q *ownerQueue) addHeld(other entry, meta slotMeta) {
	if q.heldByOwner == nil {
		q.heldByOwner = make(map[string]int)
	}
	q.heldByOwner[ownerBucketKey(meta.Owner, other.id)] += max(1, len(meta.Slots))
}

func (q *ownerQueue) addWaiter(other entry, meta slotMeta) {
	if !meta.YieldCapable {
		q.fallback = true
	}
	role := ordinaryWaiter
	switch {
	case meta.Legacy || (meta.Exclusive && meta.Priority == PriorityUser):
		role = fullBarrier
	case meta.Exclusive:
		role = yieldingExclusive
	}
	q.waiters = append(q.waiters, ownerWaiter{other, meta.Owner, role})
}

// A normal exclusive waits for earlier exclusives and all ordinary work
// up to the next drain barrier. Work beyond that barrier waits for us
// indirectly, so yielding to it would deadlock the queue.
func (q *ownerQueue) exclusiveAhead(self *Lease) int {
	ahead := 0
	for _, w := range q.waiters {
		if w.role == ordinaryWaiter {
			ahead++
		} else if w.entry.less(self.entry) {
			ahead += self.Capacity
		} else if w.role == fullBarrier {
			break
		}
	}
	return ahead
}

// ahead ranks the local lease separately so a missed directory entry cannot
// drop self from its owner's round. Only self's segment needs round numbers.
func (q *ownerQueue) ahead(self *Lease) int {
	if !q.fallback && self.Exclusive && self.Priority != PriorityUser {
		return q.exclusiveAhead(self)
	}
	// User exclusives drain in filename order even on priority overflow.
	// Only ordinary waiters can omit yielding peers from both passes.
	skipYielding := !q.fallback && !self.Exclusive
	var ahead, start, named, selfRound int
	end := len(q.waiters)
	for i, w := range q.waiters {
		if skipYielding && w.role == yieldingExclusive {
			continue
		}
		before := w.entry.less(self.entry)
		// The filename determines the effective band, including legacy
		// tickets and user requests that overflow into the normal band.
		sameBand := (w.entry.ticket < normalTicketBase) == (self.entry.ticket < normalTicketBase)
		if sameBand && !self.Exclusive && self.Owner != "" && w.role == ordinaryWaiter && w.owner != "" {
			named++
			if before && w.owner == self.Owner {
				selfRound++
			}
			continue
		}
		if !before {
			end = i
			break
		}
		// Every preceding segment contributes one per named waiter.
		// Ownerless FIFO peers reserve one slot, full barriers drain all.
		ahead += named
		if w.role != ordinaryWaiter {
			ahead += self.Capacity
		} else {
			ahead++
		}
		start, named, selfRound = i+1, 0, 0
	}

	selfKey := ownerBucketKey(self.Owner, self.entry.id)
	selfRank := q.heldByOwner[selfKey] + selfRound
	rounds := make(map[string]int)
	for _, w := range q.waiters[start:end] {
		if skipYielding && w.role == yieldingExclusive {
			continue
		}
		key := ownerBucketKey(w.owner, w.entry.id)
		before := w.entry.less(self.entry)
		rank := q.heldByOwner[key] + rounds[key]
		if !before && key == selfKey {
			rank++ // Self precedes every later waiter of its owner.
		}
		rounds[key]++
		if rank < selfRank || rank == selfRank && before {
			ahead++
		}
	}
	return ahead
}
