package wsauditstore

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"time"
)

// These caches belong to the single writer. Neither survives Open: recovery
// must validate a restarted store before trusting any cached recovery point.
type retentionStall struct {
	candidates uint64 // segmentInventory.candidateRevision at the latch
	limits     Limits
	ageDue     time.Time
	recheck    time.Time // earliest age/dormancy deadline on Options.Now; zero means none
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
// for a sweep. Pushed lifecycle changes and dormancy deadlines rearm the
// latch before reevaluating these floors (decision 3629).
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
// walks or header reads. Age/dormancy expiry bypasses both fast paths.
// Wake sources (decision 3629): candidate changes with a positive count,
// age/dormancy deadlines, pushed lifecycle flips, runner readiness, changed
// limits, total-cap pressure, and explicit sweeps. Expiry is lazy on a trigger.
func (s *Store) retentionStalled() bool {
	stall := s.retentionStall
	if stall == nil {
		return false
	}
	now := s.opts.Now()
	if stall.limits != s.limits ||
		s.overTotal() || (!stall.ageDue.IsZero() && !now.Before(stall.ageDue)) || (!stall.recheck.IsZero() && !now.Before(stall.recheck)) {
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
	if s.retentionCycle != nil {
		s.retentionCycle.rearmAfter = true
	}
	s.scheduleRetention()
}

// Touch observes registry lifecycle without making every heartbeat a pass.
// IsAlive flips must be pushed with Touch; explicit sweeps also reobserve them.
// A missed park is observed at the next dormancy deadline (decision 3629).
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

// tryColdStubRetentionState resolves a cold dead session whose sole RAW file is
// already a single-line complete recovery header stub in one small read,
// skipping ReadDir, sealClosedTail, and recoverHistoryTail.
func (s *Store) tryColdStubRetentionState(info *sessionInfo) (retentionSession, bool) {
	if info.ring != nil || info.bytes <= 0 || info.evictFailed || info.newer {
		return retentionSession{}, false
	}
	rawSegs, _ := s.segments.rawSnapshot(info.dir)
	if len(rawSegs) != 1 || rawSegs[0].rawSize <= 0 || rawSegs[0].rawSize > HeaderBound {
		return retentionSession{}, false
	}
	seg := rawSegs[0]
	head, err := readHead(filepath.Join(s.opts.Root, info.dir, segmentName(seg.id.seq)), int(HeaderBound)+1)
	if err != nil || int64(len(head)) != seg.rawSize {
		return retentionSession{}, false
	}
	nl := bytes.IndexByte(head, '\n')
	if nl < 0 || nl != len(head)-1 {
		return retentionSession{}, false
	}
	var ln line
	if json.Unmarshal(head[:nl], &ln) != nil || ln.T != lineHeader || ln.V != RingSchemaVersion ||
		ln.State == nil || ln.Session == "" || sessionDirName(ln.Session) != info.dir {
		return retentionSession{}, false
	}
	if info.session == "" {
		info.session = ln.Session
	}
	if s.alive(info) {
		return retentionSession{}, false
	}
	info.markScanned()
	state := retentionSession{info: info, alive: false, dormant: false, rawData: false, keepRAW: seg.id.seq}
	info.retentionMetadata = &retentionMetadata{key: s.retentionKey(info, false), state: state}
	return state, true
}

func (s *Store) retentionState(info *sessionInfo) (retentionSession, error) {
	return s.retentionStateFor(info, s.alive(info))
}

func (s *Store) retentionStateFor(info *sessionInfo, alive bool) (retentionSession, error) {
	if cached := info.retentionMetadata; cached != nil && cached.key == s.retentionKey(info, alive) {
		return cached.state, nil
	}
	return s.computeRetentionState(info, alive)
}

func (s *Store) computeRetentionState(info *sessionInfo, alive bool) (retentionSession, error) {
	defer info.beginValidationPass()()
	info.retentionMetadata = nil
	if state, ok := s.tryColdStubRetentionState(info); ok {
		return state, nil
	}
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
	var sealed sealedTailState
	if (!alive || dormant) && info.bytes > 0 {
		var err error
		if sealed, err = s.sealClosedTailState(info); errors.Is(err, errDormantUncovered) {
			deferred = true
		} else if err != nil {
			return retentionSession{}, err
		}
	}
	// A coverage deferral is a valid protected state cached under its candidate
	// key, so later passes neither recover nor scan its RAW identities again.
	state, err := s.retentionRecoveryPointWithTail(info, alive, sealed)
	if err == nil {
		key := s.retentionKey(info, alive)
		state.dormant = dormant && !deferred && key.dormant
		info.retentionMetadata = &retentionMetadata{key: key, state: state}
	}
	return state, err
}

func (s *Store) stallRetention(states map[string]retentionSession) {
	now := s.opts.Now()
	stall := &retentionStall{candidates: s.segments.candidateRevision, limits: s.limits}
	// Decision 3629 replaces blind retries with eligibility deadlines. Only
	// future deadlines count: a past deadline would expire on every trigger.
	if s.runnersKnown && s.opts.IsRunning != nil {
		for _, state := range states {
			info := state.info
			m := info.retentionMetadata
			if !state.alive || info.evictFailed || !state.rawData || m == nil || m.key.dormant {
				continue // includes deferred seals and already-dormant stubs
			}
			due := s.lastRetentionActivity(info).Add(dormancyGrace)
			if due.After(now) && (stall.recheck.IsZero() || due.Before(stall.recheck)) {
				stall.recheck = due
			}
		}
	}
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
	if !stall.ageDue.IsZero() && (stall.recheck.IsZero() || stall.ageDue.Before(stall.recheck)) {
		stall.recheck = stall.ageDue
	}
	s.retentionStall = stall
}
