package wsauditstore

import (
	"sort"
)

// retentionPending is set by byte accounting, never by a query. The writer
// services it at batch/barrier boundaries, coalescing all writes in a batch.
func (s *Store) scheduleRetention() {
	s.mu.Lock()
	over := s.total > s.limits.TotalBytes
	s.mu.Unlock()
	rawOver := s.segments.rawSize() > s.limits.EffectiveRawBytes()
	if !rawOver {
		s.rawCapReported = false // the RAW cap episode ended
	}
	if (over || rawOver) && !s.retentionStalled() {
		s.retentionPending = true
	}
}

func (s *Store) runRetention() {
	// Deadlines and config changes can invalidate a stall without a write.
	if s.retentionStall != nil && !s.retentionStalled() {
		s.scheduleRetention()
	}
	if s.retentionPending && !s.retentionStalled() {
		s.retentionPass()
	}
}

type retentionSession struct {
	info    *sessionInfo
	alive   bool
	dormant bool
	rawData bool
	keepRAW uint64
	keepZip segmentIdentity
}

// retentionPass is the replacement store-wide retention policy. RAW pressure
// freezes old windows first; age runs before physical total eviction, and
// protected windows are eligible only after all unprotected data was tried.
// Failed victims remain accounted and are retried only by a later sweep.
func (s *Store) retentionPass() {
	if !s.inventoryReady || !s.retentionStarted {
		return
	}
	s.retentionStall = nil
	s.retentionPending = false
	s.retentionPasses.Add(1)
	progress := false
	s.mu.Lock()
	infos := make([]*sessionInfo, 0, len(s.sessions))
	for _, info := range s.sessions {
		infos = append(infos, info)
	}
	s.mu.Unlock()
	sort.Slice(infos, func(i, j int) bool { return infos[i].dir < infos[j].dir })
	defer s.beginValidationPass(infos)()
	states := make(map[string]retentionSession, len(infos))
	for _, info := range infos {
		if !info.scanned || info.evictFailed || info.newer {
			continue
		}
		state, err := s.retentionState(info)
		if err != nil {
			s.retentionFailure(info, err)
			continue
		}
		states[info.dir] = state
	}
	var entries []retainedSegment
	if len(states) > 0 {
		entries, _ = s.segments.snapshot("")
	}
	froze := false
	if s.segments.rawSize() > s.limits.EffectiveRawBytes() {
		for _, seg := range entries {
			if s.segments.rawSize() <= s.limits.EffectiveRawBytes() {
				break
			}
			state, ok := states[seg.id.dir]
			if !ok || state.info.evictFailed || !seg.raw || !seg.sealed ||
				protectedSegment(seg, state.info, state.alive && !state.dormant) || state.keeps(seg) {
				continue
			}
			if err := s.freezeSegment(seg.id); err != nil {
				s.retentionFailure(state.info, err)
			} else {
				progress = true
				froze = true
				// This writer-owned representation change preserves the seal
				// gate; allow the remaining data segments in the same pass.
				if m := state.info.retentionMetadata; m != nil && state.dormant {
					m.key = s.retentionKey(state.info, state.alive)
				}
			}
		}
	}
	// Freezing changes representation and physical size, never the seal age.
	if froze {
		entries, _ = s.segments.snapshot("")
	}
	cutoff := s.opts.Now().Add(-s.limits.Retention)
	aged := false
	for _, seg := range entries {
		state, ok := states[seg.id.dir]
		if !ok || state.info.evictFailed || state.keeps(seg) ||
			protectedSegment(seg, state.info, state.alive) || !seg.sealTime().Before(cutoff) {
			continue
		}
		if err := s.evictRetainedSegment(state.info, seg); err != nil {
			s.retentionFailure(state.info, err)
		} else {
			progress = true
			aged = true
		}
	}
	if s.overTotal() {
		if aged {
			entries, _ = s.segments.snapshot("")
		}
		for i, protected := range []bool{false, true} {
			if !s.overTotal() {
				break
			}
			if i > 0 {
				entries, _ = s.segments.snapshot("")
			}
			for _, seg := range entries {
				if !s.overTotal() {
					break
				}
				state, ok := states[seg.id.dir]
				if !ok || state.info.evictFailed || state.keeps(seg) ||
					protectedSegment(seg, state.info, state.alive) != protected {
					continue
				}
				if err := s.evictRetainedSegment(state.info, seg); err != nil {
					s.retentionFailure(state.info, err)
				} else {
					progress = true
				}
			}
		}
	}
	// One line per episode: a continuous span above target. Rearms, sweeps
	// and deadline passes that leave RAW above target do not repeat it.
	if raw, target := s.segments.rawSize(), s.limits.EffectiveRawBytes(); raw <= target {
		s.rawCapReported = false
	} else if !s.rawCapReported {
		s.rawCapReported = true
		s.logf("RAW cap: %d excess bytes (%d total vs %d target); protected or unavailable segments are kept", raw-target, raw, target)
	}
	s.mu.Lock()
	total := s.total
	s.mu.Unlock()
	for _, info := range infos {
		s.refreshCandidateFloor(info)
	}
	if !progress && total <= s.limits.TotalBytes && s.segments.rawSize() > s.limits.EffectiveRawBytes() {
		s.stallRetention(states)
	}
	if total > s.limits.TotalBytes {
		s.logf("store total cap: %d bytes remain above the %d-byte cap; recovery points or unavailable segments are kept", total, s.limits.TotalBytes)
	}
}

func (state retentionSession) keeps(seg retainedSegment) bool {
	return (seg.raw && seg.id.seq >= state.keepRAW && state.keepRAW != 0) ||
		(state.keepRAW == 0 && seg.id == state.keepZip)
}

func (s *Store) overTotal() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.total > s.limits.TotalBytes
}

func (s *Store) retentionFailure(info *sessionInfo, err error) {
	info.evictFailed = true
	s.logf("retention session %s: %v; retry deferred until the next sweep", info.dir, err)
}
