package mcp

import "time"

const whiteboardRecoveryMissBatch = 16

// stampNudgeCheck publishes mutations and captures the check's fence in the
// same admission that evaluated it. Taking a later unlocked snapshot could
// acknowledge a mutation the scheduler has never actually evaluated.
func (s *WhiteboardStores) stampNudgeCheck(t nudgeTarget, slot *whiteboardSlot) nudgeBoardCheck {
	s.publishSlot(s.boardDirForKey(t.key), slot)
	s.mu.Lock()
	if !slot.resident.hygieneKnown {
		// Evaluation establishes a new RAM-counter baseline after metadata
		// loss. This is evidence, not a mutation, so changeSeq stays still.
		s.hygieneSeq++
		slot.resident.hygiene, slot.resident.hygieneKnown = s.hygieneSeq, true
	}
	check := nudgeBoardCheck{
		revision:       slot.resident.revision,
		hygiene:        slot.resident.hygiene,
		storeChangeSeq: s.changeSeq,
		instance:       slot.instance, rawRevision: slot.observedRevision, rawHygiene: slot.observedHygiene,
	}
	s.mu.Unlock()
	return check
}

func (check nudgeBoardCheck) matches(slot *whiteboardSlot) bool {
	if slot.board == nil || slot.board.Instance() != check.instance {
		return false
	}
	r, h := slot.revisions()
	return r == check.rawRevision && h == check.rawHygiene
}

func (n *WhiteboardNudges) ticketsChanged(t nudgeTarget, check nudgeBoardCheck) bool {
	if len(check.tickets) == 0 {
		return false
	}
	var inner interface{ TicketStatus(string) (string, bool) }
	if n.tickets != nil {
		inner = n.tickets(t.root)
	}
	for stem, old := range check.tickets {
		var current memoTicketStatus
		if inner != nil {
			current.status, current.ok = inner.TicketStatus(stem)
		}
		if current != old {
			return true
		}
	}
	return false
}

func nudgeTargetLess(a, b nudgeTarget) bool {
	if a.root != b.root {
		return a.root < b.root
	}
	return a.key < b.key
}

// recoverSchedule probes cached ticket observations outside admission. Closed
// metadata loss alone is not a change: only a newer possible mutation spends
// the bounded unknown-refresh budget. Keep only the smallest sixteen targets,
// independent of map order, without sorting or retaining the full collection.
func (n *WhiteboardNudges) recoverSchedule(found, boards map[nudgeTarget]time.Time, presence map[nudgeTarget]nudgePresence, pending map[nudgeTarget]bool) map[nudgeTarget]bool {
	refresh := map[nudgeTarget]bool{}
	for t := range presence {
		if _, ok := found[t]; !ok {
			delete(presence, t)
		}
	}
	for t := range n.checks {
		if _, ok := found[t]; !ok {
			delete(n.checks, t)
		}
	}
	unknown := make([]nudgeTarget, 0, whiteboardRecoveryMissBatch)
	for t := range found {
		if presence[t] == nudgeAbsent && !pending[t] {
			delete(found, t)
			continue
		}
		deadline, scheduled := boards[t]
		if !scheduled {
			// New boards already have an immediate deadline.
			continue
		}
		found[t] = deadline
		checked, known := n.checks[t]
		if !known || pending[t] || n.ticketsChanged(t, checked) {
			refresh[t] = true
			continue
		}
		current := n.stores.recoverySnapshot(t.root, t.key)
		// Every revision/hygiene mutation advances mutatedAtSeq. An epoch
		// alone may differ after a lost baseline was established by a read.
		if current.known && (current.revision != checked.revision || current.mutatedAtSeq > checked.storeChangeSeq) {
			refresh[t] = true
			continue
		}
		if current.highWater <= checked.storeChangeSeq || current.known && current.baselineAtSeq <= checked.storeChangeSeq {
			continue
		}
		// Insertion into this fixed-size buffer is O(batch), never O(roster).
		index := 0
		for index < len(unknown) && nudgeTargetLess(unknown[index], t) {
			index++
		}
		if index == whiteboardRecoveryMissBatch {
			continue
		}
		if len(unknown) < whiteboardRecoveryMissBatch {
			unknown = append(unknown, t)
		}
		copy(unknown[index+1:], unknown[index:len(unknown)-1])
		unknown[index] = t
	}
	for _, t := range unknown {
		refresh[t] = true
	}
	return refresh
}
