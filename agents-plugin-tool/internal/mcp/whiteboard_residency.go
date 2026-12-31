package mcp

import "container/list"

const (
	whiteboardIdleSlotCap     = 8
	whiteboardClosedMirrorCap = 128
)

// Recovery evidence is published with the slot locked, then read together
// under the store lock. Hygiene epochs survive SQLite's RAM-only counter reset.
// A lost baseline stays unknown until checked or mutated; reopening it alone
// must neither announce a mutation nor hide the overflow high-water fence.
type whiteboardRecovery struct {
	revision, hygiene uint64
	mutatedAtSeq      uint64
	baselineAtSeq     uint64 // possible lost mutation when this RAM baseline was opened
	storeChangeSeq    uint64
	highWater         uint64
	known             bool
	hygieneKnown      bool
	asks, acks        int
}

type whiteboardClosedEntry struct {
	dir string
	whiteboardRecovery
}

type whiteboardIdleEntry struct {
	dir  string
	slot *whiteboardSlot
}

func (s *WhiteboardStores) takeSlotLocked(slot *whiteboardSlot) {
	s.removeIdleLocked(slot)
	slot.users++
}

func (s *WhiteboardStores) removeIdleLocked(slot *whiteboardSlot) {
	if slot.idleElement != nil {
		s.idleLRU.Remove(slot.idleElement)
		slot.idleElement = nil
	}
}

// A single worker drains the incremental idle LRU. It never holds a slot
// while selecting or closing another, and rechecks each candidate under lock.
func (s *WhiteboardStores) scheduleTrimLocked() {
	if s.trimming || s.closed || s.idleLRU.Len() <= whiteboardIdleSlotCap {
		return
	}
	s.trimming = true
	go s.trimIdle()
}

func (s *WhiteboardStores) trimIdle() {
	for {
		s.mu.Lock()
		if s.closed || s.idleLRU.Len() <= whiteboardIdleSlotCap {
			s.trimming = false
			s.mu.Unlock()
			return
		}
		candidate := s.idleLRU.Front().Value.(whiteboardIdleEntry)
		s.mu.Unlock()
		s.expireSlot(candidate.dir, candidate.slot, true)
	}
}

func (s *WhiteboardStores) removeClosedLocked(dir string) {
	if entry := s.closedMirrors[dir]; entry != nil {
		s.closedLRU.Remove(entry)
		delete(s.closedMirrors, dir)
	}
}

func (s *WhiteboardStores) rememberClosedLocked(dir string, mirror whiteboardRecovery) {
	if s.closedMirrors == nil {
		s.closedMirrors = make(map[string]*list.Element)
	}
	s.removeClosedLocked(dir)
	s.closedMirrors[dir] = s.closedLRU.PushBack(whiteboardClosedEntry{dir, mirror})
	if s.closedLRU.Len() > whiteboardClosedMirrorCap {
		old := s.closedLRU.Front().Value.(whiteboardClosedEntry)
		s.evictedMutationHighWater = max(s.evictedMutationHighWater, old.mutatedAtSeq)
		s.removeClosedLocked(old.dir)
	}
}

func (s *WhiteboardStores) recoverySnapshot(root, key string) whiteboardRecovery {
	return s.recoverySnapshotDir(s.boardDirForKey(key))
}

func (s *WhiteboardStores) recoverySnapshotDir(dir string) whiteboardRecovery {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recoverySnapshotLocked(dir)
}

func (s *WhiteboardStores) recoverySnapshotLocked(dir string) whiteboardRecovery {
	var out whiteboardRecovery
	if slot := s.slots[dir]; slot != nil && slot.resident.known {
		out = slot.resident
	} else if entry := s.closedMirrors[dir]; entry != nil {
		out = entry.Value.(whiteboardClosedEntry).whiteboardRecovery
		s.closedLRU.MoveToBack(entry)
	}
	out.storeChangeSeq, out.highWater = s.changeSeq, s.evictedMutationHighWater
	return out
}

// publishOpenedSlot establishes raw baselines before staged replay. A retained
// mirror supplies the old hygiene epoch, never the reopened raw counter.
func (s *WhiteboardStores) publishOpenedSlot(dir string, slot *whiteboardSlot, imported bool) {
	// Replay staged actions before publishing classifier metadata for this open.
	slot.routerIndex.Store(nil)
	r, h := slot.revisions()
	instance, full := slot.board.Instance(), slot.board.FullHistoryLoaded()
	s.mu.Lock()
	mirror := s.recoverySnapshotLocked(dir)
	_, seen := s.agentRelations[dir]
	if mirror.known || seen {
		s.reopens++
	}
	s.removeClosedLocked(dir)
	slot.resident = mirror
	if !mirror.known {
		slot.resident.baselineAtSeq = s.evictedMutationHighWater
	}
	slot.resident.known = true
	slot.resident.revision = r
	if imported || mirror.known && mirror.revision != r {
		s.markMutationLocked(slot, true)
	}
	s.publishGaugesLocked(slot, true, full)
	s.mu.Unlock()
	slot.instance, slot.observedRevision, slot.observedHygiene = instance, r, h
	slot.rev.Store(r)
	slot.hygieneRev.Store(h)
}

// publishSlot is also the fence for direct held readers and callbacks that
// create/import a board. Read board state before taking the store lock.
func (s *WhiteboardStores) publishSlot(dir string, slot *whiteboardSlot) {
	slot.publishRouterIndex()
	r, h := slot.revisions()
	var instance uint64
	full := false
	if slot.board != nil {
		instance, full = slot.board.Instance(), slot.board.FullHistoryLoaded()
	}
	s.mu.Lock()
	if instance != 0 {
		replaced := instance != slot.instance
		if replaced || r != slot.observedRevision || h != slot.observedHygiene {
			s.markMutationLocked(slot, replaced || h != slot.observedHygiene)
		}
		slot.resident.revision, slot.resident.known = r, true
		// A callback-created board supersedes any previous closed summary.
		s.removeClosedLocked(dir)
	}
	s.publishGaugesLocked(slot, instance != 0, full)
	s.mu.Unlock()
	slot.instance, slot.observedRevision, slot.observedHygiene = instance, r, h
	slot.rev.Store(r)
	slot.hygieneRev.Store(h)
}

func (s *WhiteboardStores) markMutationLocked(slot *whiteboardSlot, hygiene bool) {
	s.changeSeq++
	slot.resident.mutatedAtSeq = s.changeSeq
	if hygiene {
		s.hygieneSeq++
		slot.resident.hygiene, slot.resident.hygieneKnown = s.hygieneSeq, true
	}
}

func (s *WhiteboardStores) publishGaugesLocked(slot *whiteboardSlot, open, full bool) {
	if slot.openPublished != open {
		if open {
			s.openBoards++
		} else {
			s.openBoards--
		}
		slot.openPublished = open
	}
	if slot.fullPublished != full {
		if full {
			s.fullBoards++
		} else {
			s.fullBoards--
		}
		slot.fullPublished = full
	}
}

func (s *WhiteboardStores) residencyCounters(out map[string]int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out["whiteboard_open"], out["whiteboard_full"] = s.openBoards, s.fullBoards
	out["whiteboard_evictions"], out["whiteboard_reopens"] = s.evictions, s.reopens
}

// Disk removal destroys even a lost baseline. Publish that fact globally and
// discard existing relation-index evidence so a future creation is not a reopen.
func (s *WhiteboardStores) invalidateDirLocked(dir string) {
	s.changeSeq++
	s.evictedMutationHighWater = s.changeSeq
	s.removeClosedLocked(dir)
	for id := range s.agentRelations[dir] {
		delete(s.agentBoards[id], dir)
		if len(s.agentBoards[id]) == 0 {
			delete(s.agentBoards, id)
		}
	}
	delete(s.agentRelations, dir)
	if slot := s.slots[dir]; slot != nil {
		slot.routerIndex.Store(nil)
		slot.resident = whiteboardRecovery{}
	}
}

func (s *WhiteboardStores) forgetClosedMirror(replyID string) {
	dir := s.boardDirForReplyID(replyID)
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry := s.closedMirrors[dir]; entry != nil {
		mirror := entry.Value.(whiteboardClosedEntry)
		s.evictedMutationHighWater = max(s.evictedMutationHighWater, mirror.mutatedAtSeq)
		s.removeClosedLocked(dir)
	}
}
