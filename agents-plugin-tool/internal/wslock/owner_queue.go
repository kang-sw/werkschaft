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
}

type ownerWaiter struct {
	entry entry
	owner string
	full  bool
}

func (q *ownerQueue) addHeld(other entry, meta slotMeta) {
	if q.heldByOwner == nil {
		q.heldByOwner = make(map[string]int)
	}
	q.heldByOwner[ownerBucketKey(meta.Owner, other.id)] += max(1, len(meta.Slots))
}

func (q *ownerQueue) addWaiter(other entry, meta slotMeta) {
	q.waiters = append(q.waiters, ownerWaiter{other, meta.Owner, meta.Legacy || meta.Exclusive})
}

// ahead ranks the local lease separately so a missed directory entry cannot
// drop self from its owner's round. Only self's segment needs round numbers.
func (q *ownerQueue) ahead(self *Lease) int {
	var ahead, start, selfRound int
	end := len(q.waiters)
	for i, w := range q.waiters {
		before := w.entry.less(self.entry)
		// The filename determines the effective band, including legacy
		// tickets and user requests that overflow into the normal band.
		sameBand := (w.entry.ticket < normalTicketBase) == (self.entry.ticket < normalTicketBase)
		if sameBand && !self.Exclusive && self.Owner != "" && !w.full && w.owner != "" {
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
		ahead += i - start
		if w.full {
			ahead += self.Capacity
		} else {
			ahead++
		}
		start, selfRound = i+1, 0
	}

	selfKey := ownerBucketKey(self.Owner, self.entry.id)
	selfRank := q.heldByOwner[selfKey] + selfRound
	rounds := make(map[string]int)
	for _, w := range q.waiters[start:end] {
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
