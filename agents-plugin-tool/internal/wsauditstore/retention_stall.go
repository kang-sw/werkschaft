package wsauditstore

import "time"

// These caches belong to the single writer. Neither survives Open: recovery
// must validate a restarted store before trusting any cached recovery point.
type retentionStall struct {
	revision uint64
	limits   Limits
	ageDue   time.Time
}

type retentionMetadataKey struct {
	revision, window uint64
	bytes            int64
	windowKnown      bool
	alive            bool
	session          string
	forceRotate      bool
	pending          bool
	limits           Limits
}

type retentionMetadata struct {
	key   retentionMetadataKey
	state retentionSession
}

// changed is called with inventory.mu held. Tail byte growth is accounted
// separately; only inventory/representation changes advance these revisions.
func (i *segmentInventory) changed(dir string) {
	i.revision++
	i.sessionRevisions[dir]++
}

// retentionRevision is writer-only, just like the mutations it tracks.
func (i *segmentInventory) retentionRevision(dir string) uint64 {
	if dir == "" {
		return i.revision
	}
	return i.sessionRevisions[dir]
}

func (s *Store) retentionStalled() bool {
	stall := s.retentionStall
	if stall == nil {
		return false
	}
	if stall.limits != s.limits || stall.revision != s.segments.retentionRevision("") ||
		s.overTotal() || (!stall.ageDue.IsZero() && !s.opts.Now().Before(stall.ageDue)) {
		s.retentionStall = nil
		return false
	}
	return true
}

func (s *Store) rearmRetention() {
	s.retentionStall = nil
	s.scheduleRetention()
}

// Touch observes registry lifecycle without making every heartbeat a pass.
// Callback changes without a Touch are still observed by every sweep.
func (s *Store) observeRetentionLifecycle(info *sessionInfo) {
	if cached := info.retentionMetadata; cached != nil && cached.key.alive != s.alive(info) {
		info.retentionMetadata = nil
		s.rearmRetention()
	}
}

func (s *Store) retentionKey(info *sessionInfo, alive bool) retentionMetadataKey {
	window, known := info.window()
	key := retentionMetadataKey{revision: s.segments.retentionRevision(info.dir),
		bytes: info.bytes, window: window, windowKnown: known, alive: alive,
		session: info.session, limits: s.limits}
	if r := info.ring; r != nil {
		key.forceRotate = r.forceRotate || r.readOnly != nil
		key.pending = len(r.pendingLoss) > 0 || len(r.pendingFin) > 0
	}
	return key
}

func (s *Store) retentionState(info *sessionInfo) (retentionSession, error) {
	alive := s.alive(info)
	if cached := info.retentionMetadata; cached != nil && cached.key == s.retentionKey(info, alive) {
		return cached.state, nil
	}
	info.retentionMetadata = nil
	// Resolve hashed identities before checking protection. Failed validation
	// never populates the cache, and sweeps invalidate failed sessions only.
	if info.session == "" && info.bytes > 0 {
		if err := s.resolveRetentionSession(info); err != nil {
			return retentionSession{}, err
		}
		alive = s.alive(info)
	}
	if !alive && info.bytes > 0 {
		if err := s.sealClosedTail(info); err != nil {
			return retentionSession{}, err
		}
	}
	state, err := s.retentionRecoveryPoint(info, alive)
	if err == nil {
		info.retentionMetadata = &retentionMetadata{key: s.retentionKey(info, alive), state: state}
	}
	return state, err
}

func (s *Store) stallRetention(states map[string]retentionSession) {
	stall := &retentionStall{revision: s.segments.retentionRevision(""), limits: s.limits}
	entries, _ := s.segments.snapshot("")
	for _, seg := range entries {
		state, ok := states[seg.id.dir]
		if !ok || state.info.evictFailed || state.keeps(seg) || protectedSegment(seg, state.info, state.alive) {
			continue
		}
		// Age eviction uses strictly Before(cutoff), so equality is not due.
		due := seg.sealTime().Add(s.limits.Retention).Add(time.Nanosecond)
		if stall.ageDue.IsZero() || due.Before(stall.ageDue) {
			stall.ageDue = due
		}
	}
	s.retentionStall = stall
}
