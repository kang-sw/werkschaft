package wsauditstore

import (
	"errors"
	"math"
	"time"
)

// retentionStallBackoff bounds how long a soft-excess stall trusts that no
// retention candidate appeared. Candidate events rearm sooner; this backoff
// catches a registry close observed only through the IsAlive callback.
const retentionStallBackoff = time.Minute

// These caches belong to the single writer. Neither survives Open: recovery
// must validate a restarted store before trusting any cached recovery point.
type retentionStall struct {
	candidates uint64 // segmentInventory.candidateRevision at the latch
	limits     Limits
	ageDue     time.Time
	recheck    time.Time // safety backoff deadline on Options.Now
}

type retentionMetadataKey struct {
	revision, window uint64
	bytes            int64
	windowKnown      bool
	alive            bool
	dormant          bool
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
// Every such change may create a retention candidate unless its caller proved
// otherwise (syncRawFloor).
func (i *segmentInventory) changed(dir string) { i.changedFor(dir, true) }

// changedFor always advances the global and per-session revisions: page
// fences and per-session retention metadata depend on them. Only candidate
// changes advance candidateRevision, which alone invalidates a stall.
func (i *segmentInventory) changedFor(dir string, candidate bool) {
	i.revision++
	i.sessionRevisions[dir]++
	if candidate {
		i.candidateRevision++
	}
}

// retentionRevision is writer-only, just like the mutations it tracks.
func (i *segmentInventory) retentionRevision(dir string) uint64 {
	if dir == "" {
		return i.revision
	}
	return i.sessionRevisions[dir]
}

// candidateFloor bounds which RAW inventory changes of info can create a
// retention candidate, from writer-owned state only: the IsAlive callback
// must not run under info.mu. A session the last pass saw alive protects
// every sealed segment at or after its window start, so its own rotations and
// reloads cannot unprotect anything (protectedSegment). Failed sessions wait
// for a sweep. A close seen only through the callback is caught by the stall's
// safety backoff.
func (s *Store) candidateFloor(info *sessionInfo) uint64 {
	if info.evictFailed {
		return 0
	}
	if m := info.retentionMetadata; m == nil || !m.key.alive || m.state.dormant {
		return math.MaxUint64
	}
	start, known := info.window()
	if !known {
		return 0
	}
	return start
}

func (s *Store) refreshCandidateFloor(info *sessionInfo) {
	s.segments.setCandidateFloor(info.dir, s.candidateFloor(info))
}

// retentionStalled keeps an unchanged latch or re-latches candidate events
// with zero freezable candidates in O(1), without snapshots, sorting, session
// walks or header reads. Backoff expiry bypasses both fast paths.
func (s *Store) retentionStalled() bool {
	stall := s.retentionStall
	if stall == nil {
		return false
	}
	now := s.opts.Now()
	if stall.limits != s.limits ||
		s.overTotal() || (!stall.ageDue.IsZero() && !now.Before(stall.ageDue)) || !now.Before(stall.recheck) {
		s.retentionStall = nil
		return false
	}
	if stall.candidates != s.segments.candidateRevision {
		if s.segments.freezableCandidates() > 0 {
			s.retentionStall = nil
			return false
		}
		stall.candidates = s.segments.candidateRevision
		s.retentionFastLatches++ // preserve ageDue and the last full pass's recheck
	}
	return true
}

func (s *Store) candidateRearm() {
	s.segments.mu.Lock()
	s.segments.candidateRevision++
	s.segments.mu.Unlock()
	s.scheduleRetention()
}

func (s *Store) rearmRetention() {
	s.retentionStall = nil
	s.scheduleRetention()
}

// Touch observes registry lifecycle without making every heartbeat a pass.
// Callback changes without a Touch are observed by the stall's safety backoff
// and every sweep.
func (s *Store) observeRetentionLifecycle(info *sessionInfo) {
	if cached := info.retentionMetadata; cached != nil && (cached.key.alive != s.alive(info) || cached.key.dormant != s.dormant(info, s.alive(info))) {
		info.retentionMetadata = nil
		s.refreshCandidateFloor(info)
		s.rearmRetention()
	}
}

func (s *Store) retentionKey(info *sessionInfo, alive bool) retentionMetadataKey {
	window, known := info.window()
	key := retentionMetadataKey{revision: s.segments.retentionRevision(info.dir),
		bytes: info.bytes, window: window, windowKnown: known, alive: alive, dormant: s.dormant(info, alive),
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
	dormant := s.dormant(info, alive)
	deferred := false
	if (!alive || dormant) && info.bytes > 0 {
		if err := s.sealClosedTail(info); errors.Is(err, errDormantUncovered) {
			deferred = true
		} else if err != nil {
			return retentionSession{}, err
		}
	}
	// A coverage deferral is a valid protected state cached under its candidate
	// key, so later passes neither recover nor scan its RAW identities again.
	state, err := s.retentionRecoveryPoint(info, alive)
	if err == nil {
		key := s.retentionKey(info, alive)
		state.dormant = dormant && !deferred && key.dormant
		info.retentionMetadata = &retentionMetadata{key: key, state: state}
	}
	return state, err
}

func (s *Store) stallRetention(states map[string]retentionSession) {
	now := s.opts.Now()
	stall := &retentionStall{candidates: s.segments.candidateRevision, limits: s.limits,
		recheck: now.Add(retentionStallBackoff)}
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
