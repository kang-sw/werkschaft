package wsauditstore

// windowState is immutable after publication. A single atomic pointer keeps
// the sequence and its known/unknown status consistent for future readers.
type windowState struct{ seq uint64 }

func (info *sessionInfo) window() (seq uint64, known bool) {
	if state := info.windowStart.Load(); state != nil {
		return state.seq, true
	}
	return 0, false
}

func (info *sessionInfo) setWindow(seq uint64) {
	info.windowStart.Store(&windowState{seq: seq})
}

// indexEntry carries the window on later touches and index rotations too.
// An old writer may drop it when rotating its fixed-shape snapshot; absent
// window then stays unknown until a full ring recovery. Known zero means
// recovery found no retained compaction, so the entire ring is one window.
func (info *sessionInfo) indexEntry() indexEntry {
	e := indexEntry{Dir: info.dir, Session: info.session, Seen: formatTime(info.recorded), History: info.history.Load()}
	if seq, known := info.window(); known {
		e.Window = &seq
	}
	return e
}

// recordWindow runs only after a cut landed and was indexed. An index write
// failure cannot turn a committed checkpoint into a failed append (which
// would invite a duplicate retry); RAW recovery still reconstructs the cut.
func (s *Store) recordWindow(info *sessionInfo) {
	info.setWindow(info.ring.windowSeq)
	s.refreshCandidateFloor(info)
	s.candidateRearm()
	info.recorded = maxTime(info.recorded, info.lastSeen)
	if err := s.idx.record(info.indexEntry(), s.snapshot); err != nil {
		s.logf("record compaction window of session %s: %v", info.session, err)
	}
}

// writeEventLocked separates pre-cut control lines from the cut itself.
// The bounded drain may size-rotate, but all of it must land before the cut
// opens its own segment. Failed drains keep their pending ledgers, just as
// the ordinary write failure path does. info.mu is held by the writer.
func (s *Store) writeEventLocked(info *sessionInfo, evLine []byte, cut bool) error {
	r := info.ring
	if !cut {
		return s.writeLocked(info, append(r.pendingLines(), evLine...), nil)
	}
	if pending := r.pendingLines(); len(pending) > 0 {
		if err := s.writeLocked(info, pending, nil); err != nil {
			return err
		}
		r.clearPending()
		delete(s.dirty, info)
	}
	if cur := len(r.segs) - 1; cur >= 0 && r.segs[cur].content {
		r.forceRotate = true
	}
	// Never clear a forceRotate left by a torn header or payload: a retry
	// needs another fresh header even when no full record was indexed.
	return s.writeLocked(info, evLine, nil)
}
