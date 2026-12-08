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
	if over || s.segments.rawSize() > s.limits.EffectiveRawBytes() {
		s.retentionPending = true
	}
}

func (s *Store) runRetention() {
	if s.retentionPending {
		s.retentionPass()
	}
}

type retentionSession struct {
	info    *sessionInfo
	alive   bool
	keepRAW uint64
	keepZip segmentIdentity
}

// retentionPass is the replacement store-wide retention policy. RAW pressure
// freezes old windows first; age runs before physical total eviction, and
// protected windows are eligible only after all unprotected data was tried.
// Failed victims remain accounted and are retried only by a later sweep.
// Activation replaces makeRoom/enforceCaps/sweep together, after their legacy
// whole-session expectations and archive-aware loss recovery are migrated.
func (s *Store) retentionPass() {
	if !s.inventoryReady || !s.retentionStarted {
		return
	}
	s.retentionPending = false
	s.retentionPasses++
	s.mu.Lock()
	infos := make([]*sessionInfo, 0, len(s.sessions))
	for _, info := range s.sessions {
		infos = append(infos, info)
	}
	s.mu.Unlock()
	sort.Slice(infos, func(i, j int) bool { return infos[i].dir < infos[j].dir })
	states := make(map[string]retentionSession, len(infos))
	for _, info := range infos {
		if !info.scanned || info.evictFailed || info.newer {
			continue
		}
		// Resolve hashed identities from RAW before consulting liveness. A nil
		// callback remains conservative, even when an identity is unavailable.
		if info.session == "" && info.bytes > 0 {
			if err := s.resolveRetentionSession(info); err != nil {
				s.retentionFailure(info, err)
				continue
			}
		}
		alive := s.alive(info)
		if !alive && info.bytes > 0 {
			if err := s.sealClosedTail(info); err != nil {
				s.retentionFailure(info, err)
				continue
			}
		}
		state, err := s.retentionRecoveryPoint(info, alive)
		if err != nil {
			s.retentionFailure(info, err)
			continue
		}
		states[info.dir] = state
	}
	entries, _ := s.segments.snapshot("")
	for _, seg := range entries {
		if s.segments.rawSize() <= s.limits.EffectiveRawBytes() {
			break
		}
		state, ok := states[seg.id.dir]
		if !ok || state.info.evictFailed || !seg.raw || !seg.sealed ||
			protectedSegment(seg, state.info, state.alive) || state.keeps(seg) {
			continue
		}
		if err := s.freezeSegment(seg.id); err != nil {
			s.retentionFailure(state.info, err)
		}
	}
	// Freezing changes representation and physical size, never the seal age.
	entries, _ = s.segments.snapshot("")
	cutoff := s.opts.Now().Add(-s.limits.Retention)
	for _, seg := range entries {
		state, ok := states[seg.id.dir]
		if !ok || state.info.evictFailed || state.keeps(seg) ||
			protectedSegment(seg, state.info, state.alive) || !seg.sealTime().Before(cutoff) {
			continue
		}
		if err := s.evictRetainedSegment(state.info, seg); err != nil {
			s.retentionFailure(state.info, err)
		}
	}
	for _, protected := range []bool{false, true} {
		entries, _ = s.segments.snapshot("")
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
			}
		}
	}
	if raw := s.segments.rawSize(); raw > s.limits.EffectiveRawBytes() {
		s.logf("RAW cap: %d bytes remain above the %d-byte target; protected or unavailable segments are kept", raw, s.limits.EffectiveRawBytes())
	}
	s.mu.Lock()
	total := s.total
	s.mu.Unlock()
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
