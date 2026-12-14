package wsauditstore

// defaultRetentionSliceBudget caps cold disk retentionState recoveries per
// Store.run() slice so a large cold-session backlog yields between batches
// without starving concurrent appends or reads. Barriers (Flush/Close/Sweep)
// pass budget=0 and drain synchronously unbounded.
const defaultRetentionSliceBudget = 16

func (s *Store) sliceBudget() int {
	if s.retentionSliceBudget > 0 {
		return s.retentionSliceBudget
	}
	return defaultRetentionSliceBudget
}

// hasPendingRetention reports whether a retention slice is runnable right now.
// Writer goroutine only.
func (s *Store) hasPendingRetention() bool {
	return s.retentionPending && s.inventoryReady && s.retentionStarted && !s.retentionStalled()
}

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
		if s.retentionCycle != nil {
			s.retentionCycle.rearmAfter = true
		}
	}
}

func (s *Store) runRetention() bool {
	return s.runRetentionBudget(s.sliceBudget())
}

func (s *Store) drainRetention() {
	s.runRetentionBudget(0)
}

func (s *Store) runRetentionBudget(budget int) bool {
	// Deadlines and config changes can invalidate a stall without a write.
	if s.retentionStall != nil && !s.retentionStalled() {
		s.scheduleRetention()
	}
	if s.retentionPending && s.inventoryReady && s.retentionStarted && !s.retentionStalled() {
		s.retentionPassBudget(budget)
		return true
	}
	return false
}

type retentionSession struct {
	info    *sessionInfo
	alive   bool
	dormant bool
	rawData bool
	keepRAW uint64
	keepZip segmentIdentity
}

type retentionPhase int

const (
	retPhaseRaw1 retentionPhase = iota
	retPhaseRaw2
	retPhaseAge
	retPhaseTotalUnprotected
	retPhaseTotalProtected
	retPhaseDone
)

// retentionCycle carries the phase, snapshot, segment cursor, and per-cycle
// progress across time slices of a single retentionPassBudget cycle so a
// multi-slice pass stays O(S + M log M) total instead of rescanning from zero
// on every slice. Detached from Store.retentionCycle while a slice executes
// and reattached only when a slice pauses on budget exhaustion, so external
// writer mutations between slices can mark rearmAfter without internal
// freeze/evict accounting triggering false rearms.
type retentionCycle struct {
	phase          retentionPhase
	idx            int
	limits         Limits
	entries        []retainedSegment
	dirSegCount    map[string]int
	byDir          map[string]*sessionInfo
	states         map[string]retentionSession
	recovered      map[string]struct{}
	sealedUnsealed bool
	froze          bool
	aged           bool
	progress       bool
	rearmAfter     bool
}

func (s *Store) newRetentionCycle() *retentionCycle {
	s.mu.Lock()
	byDir := make(map[string]*sessionInfo, len(s.sessions))
	for _, info := range s.sessions {
		if info.scanned && !info.evictFailed && !info.newer {
			byDir[info.dir] = info
		}
	}
	s.mu.Unlock()
	c := &retentionCycle{
		phase:       retPhaseRaw1,
		limits:      s.limits,
		dirSegCount: make(map[string]int, len(byDir)),
		byDir:       byDir,
		states:      make(map[string]retentionSession),
		recovered:   make(map[string]struct{}),
	}
	c.refreshSnapshot(s)
	return c
}

func (c *retentionCycle) refreshSnapshot(s *Store) {
	c.entries, _ = s.segments.snapshot("")
	s.retentionSnapshots.Add(1)
	clear(c.dirSegCount)
	for _, seg := range c.entries {
		c.dirSegCount[seg.id.dir]++
	}
}

func (c *retentionCycle) dropSession(dir string) {
	delete(c.byDir, dir)
	delete(c.states, dir)
	delete(c.dirSegCount, dir)
	c.rearmAfter = true
}

// retentionPass is the replacement store-wide retention policy. RAW pressure
// freezes old windows first; age runs before physical total eviction, and
// protected windows are eligible only after all unprotected data was tried.
// Failed victims remain accounted and are retried only by a later sweep.
// Direct callers (enforceCaps, sweeps, barriers, tests) run unbounded.
func (s *Store) retentionPass() {
	s.retentionPassBudget(0)
}

// retentionPassBudget executes one slice of the store-wide retention policy.
// When budget > 0, it caps cold disk retentionState recoveries per slice while
// guaranteeing at least one new session recovery not yet recovered in the
// current pass cycle. Returns true when the full pass completed, or false when
// paused at the slice boundary with retentionPending kept set.
func (s *Store) retentionPassBudget(budget int) bool {
	if !s.inventoryReady || !s.retentionStarted {
		return true
	}
	s.retentionStall = nil
	cycle := s.retentionCycle
	s.retentionCycle = nil
	if cycle != nil && cycle.limits != s.limits {
		cycle = nil
	}
	if cycle == nil {
		cycle = s.newRetentionCycle()
	}
	// Compute retentionState lazily on demand for sessions that actually have
	// candidate segments (RAW cap freeze, age-expired non-sole segments, or
	// total-byte cap pressure) instead of recovering all historical directories
	// up front on startup and sweeps.
	var validationEnds []func()
	releaseValidation := func() {
		for i := len(validationEnds) - 1; i >= 0; i-- {
			validationEnds[i]()
		}
		validationEnds = nil
	}
	defer releaseValidation()
	validationScoped := make(map[string]bool)
	ensureValidationPass := func(info *sessionInfo) {
		if !validationScoped[info.dir] {
			validationScoped[info.dir] = true
			validationEnds = append(validationEnds, info.beginValidationPass())
		}
	}
	sliceVisited := make(map[string]bool)
	sliceAttempted := make(map[string]bool)
	sliceStates := make(map[string]retentionSession)
	coldRecoveries := 0
	newCycleRecoveries := 0
	exhausted := false
	getState := func(dir string) (retentionSession, bool, bool) {
		if sliceVisited[dir] {
			return cycle.states[dir], true, false
		}
		if sliceAttempted[dir] {
			return retentionSession{}, false, false
		}
		info, known := cycle.byDir[dir]
		if !known {
			s.mu.Lock()
			cur := s.sessions[dir]
			s.mu.Unlock()
			if cur != nil && cur.scanned && !cur.evictFailed && !cur.newer {
				info = cur
				cycle.byDir[dir] = info
			}
		}
		if info == nil || info.evictFailed || info.newer || !info.scanned {
			sliceAttempted[dir] = true
			return retentionSession{}, false, false
		}
		alive := s.alive(info)
		key := s.retentionKey(info, alive)
		if cached := info.retentionMetadata; cached != nil && cached.key == key {
			cycle.states[dir] = cached.state
			sliceStates[dir] = cached.state
			sliceVisited[dir] = true
			return cached.state, true, false
		}
		coldDisk := info.ring == nil
		if coldDisk && budget > 0 && coldRecoveries >= budget && newCycleRecoveries >= 1 {
			return retentionSession{}, false, true
		}
		ensureValidationPass(info)
		state, err := s.computeRetentionState(info, alive)
		if coldDisk {
			coldRecoveries++
			if budget > 0 {
				if _, seen := cycle.recovered[dir]; !seen {
					cycle.recovered[dir] = struct{}{}
					newCycleRecoveries++
				}
			}
		}
		if err != nil {
			sliceAttempted[dir] = true
			s.retentionFailure(info, err)
			return retentionSession{}, false, false
		}
		cycle.states[dir] = state
		sliceStates[dir] = state
		sliceVisited[dir] = true
		return state, true, false
	}

	if cycle.phase == retPhaseRaw1 {
		if s.segments.rawSize() > s.limits.EffectiveRawBytes() {
			for cycle.idx < len(cycle.entries) {
				if s.segments.rawSize() <= s.limits.EffectiveRawBytes() {
					break
				}
				seg := cycle.entries[cycle.idx]
				if !seg.raw {
					cycle.idx++
					continue
				}
				state, ok, budgeted := getState(seg.id.dir)
				if budgeted {
					exhausted = true
					break
				}
				cycle.idx++
				if !ok || state.info.evictFailed {
					continue
				}
				if !seg.sealed {
					// getState may have called sealClosedTail, turning this tail
					// into a sealed segment in s.segments; pick it up in a second
					// pass if RAW pressure remains.
					cycle.sealedUnsealed = true
					continue
				}
				current, exists := s.segments.lookupRaw(seg.id)
				if !exists || !current.raw || !current.sealed {
					continue
				}
				if protectedSegment(current, state.info, state.alive && !state.dormant) || state.keeps(current) {
					continue
				}
				ensureValidationPass(state.info)
				if err := s.freezeSegment(current.id); err != nil {
					s.retentionFailure(state.info, err)
				} else {
					cycle.progress = true
					cycle.froze = true
					// Preserve cached metadata across writer-owned representation
					// changes so later segments and resumed slices hit RAM cache.
					if !s.refreshRetentionMetadataKey(state) {
						delete(sliceVisited, state.info.dir)
						delete(sliceAttempted, state.info.dir)
					}
				}
			}
		}
		if !exhausted {
			if cycle.sealedUnsealed && s.segments.rawSize() > s.limits.EffectiveRawBytes() {
				cycle.refreshSnapshot(s)
				cycle.phase = retPhaseRaw2
				cycle.idx = 0
			} else {
				// Freezing changes representation and physical size, never the seal age.
				if cycle.froze {
					cycle.refreshSnapshot(s)
				}
				cycle.phase = retPhaseAge
				cycle.idx = 0
			}
		}
	}

	if !exhausted && cycle.phase == retPhaseRaw2 {
		if s.segments.rawSize() > s.limits.EffectiveRawBytes() {
			for cycle.idx < len(cycle.entries) {
				if s.segments.rawSize() <= s.limits.EffectiveRawBytes() {
					break
				}
				seg := cycle.entries[cycle.idx]
				if !seg.raw || !seg.sealed {
					cycle.idx++
					continue
				}
				state, ok, budgeted := getState(seg.id.dir)
				if budgeted {
					exhausted = true
					break
				}
				cycle.idx++
				if !ok || state.info.evictFailed {
					continue
				}
				current, exists := s.segments.lookupRaw(seg.id)
				if !exists || !current.raw || !current.sealed {
					continue
				}
				if protectedSegment(current, state.info, state.alive && !state.dormant) || state.keeps(current) {
					continue
				}
				ensureValidationPass(state.info)
				if err := s.freezeSegment(current.id); err != nil {
					s.retentionFailure(state.info, err)
				} else {
					cycle.progress = true
					cycle.froze = true
					if !s.refreshRetentionMetadataKey(state) {
						delete(sliceVisited, state.info.dir)
						delete(sliceAttempted, state.info.dir)
					}
				}
			}
		}
		if !exhausted {
			if cycle.froze {
				cycle.refreshSnapshot(s)
			}
			cycle.phase = retPhaseAge
			cycle.idx = 0
		}
	}

	if !exhausted && cycle.phase == retPhaseAge {
		cutoff := s.opts.Now().Add(-s.limits.Retention)
		for cycle.idx < len(cycle.entries) {
			seg := cycle.entries[cycle.idx]
			if !seg.sealTime().Before(cutoff) {
				// cycle.entries is sorted ascending by seal; no remaining entry is older.
				break
			}
			// A session's sole archive segment is always its keepZip recovery point.
			if !seg.raw && cycle.dirSegCount[seg.id.dir] <= 1 {
				cycle.idx++
				continue
			}
			state, ok, budgeted := getState(seg.id.dir)
			if budgeted {
				exhausted = true
				break
			}
			cycle.idx++
			if !ok || state.info.evictFailed {
				continue
			}
			// Lazy validation may seal this tail and replace its zero/old mtime
			// identity, or concurrent mutations between slices may change it.
			// Age decisions must use the live inventory entry, not the stale snapshot.
			current, exists := s.segments.lookupLive(seg)
			if !exists {
				continue
			}
			if !current.sealTime().Before(cutoff) || state.keeps(current) ||
				protectedSegment(current, state.info, state.alive) {
				continue
			}
			if !current.raw && cycle.dirSegCount[current.id.dir] <= 1 {
				continue
			}
			if err := s.evictRetainedSegment(state.info, current); err != nil {
				s.retentionFailure(state.info, err)
			} else {
				cycle.progress = true
				cycle.aged = true
				cycle.dirSegCount[current.id.dir]--
				if !s.refreshRetentionMetadataKey(state) {
					delete(sliceVisited, state.info.dir)
				}
			}
		}
		if !exhausted {
			if s.overTotal() {
				if cycle.aged {
					cycle.refreshSnapshot(s)
				}
				cycle.phase = retPhaseTotalUnprotected
				cycle.idx = 0
			} else {
				cycle.phase = retPhaseDone
			}
		}
	}

	for !exhausted && (cycle.phase == retPhaseTotalUnprotected || cycle.phase == retPhaseTotalProtected) {
		if !s.overTotal() {
			cycle.phase = retPhaseDone
			break
		}
		protected := cycle.phase == retPhaseTotalProtected
		for cycle.idx < len(cycle.entries) {
			if !s.overTotal() {
				break
			}
			seg := cycle.entries[cycle.idx]
			if !seg.raw && cycle.dirSegCount[seg.id.dir] <= 1 {
				cycle.idx++
				continue
			}
			state, ok, budgeted := getState(seg.id.dir)
			if budgeted {
				exhausted = true
				break
			}
			cycle.idx++
			if !ok || state.info.evictFailed {
				continue
			}
			current, exists := s.segments.lookupLive(seg)
			if !exists {
				continue
			}
			if !current.raw && cycle.dirSegCount[current.id.dir] <= 1 {
				continue
			}
			if state.keeps(current) || protectedSegment(current, state.info, state.alive) != protected {
				continue
			}
			if err := s.evictRetainedSegment(state.info, current); err != nil {
				s.retentionFailure(state.info, err)
			} else {
				cycle.progress = true
				cycle.dirSegCount[current.id.dir]--
				if !s.refreshRetentionMetadataKey(state) {
					delete(sliceVisited, state.info.dir)
				}
			}
		}
		if !exhausted {
			if cycle.phase == retPhaseTotalUnprotected && s.overTotal() {
				cycle.refreshSnapshot(s)
				cycle.phase = retPhaseTotalProtected
				cycle.idx = 0
			} else {
				cycle.phase = retPhaseDone
			}
		}
	}

	s.retentionSlices.Add(1)
	if exhausted {
		s.retentionPending = true
		s.retentionCycle = cycle
		for _, state := range sliceStates {
			s.refreshCandidateFloor(state.info)
		}
		return false
	}
	s.retentionPasses.Add(1)
	progress := cycle.progress
	s.mu.Lock()
	total := s.total
	infos := make([]*sessionInfo, 0, len(s.sessions))
	for _, info := range s.sessions {
		infos = append(infos, info)
	}
	s.mu.Unlock()
	for _, info := range infos {
		s.refreshCandidateFloor(info)
	}
	overTotal := total > s.limits.TotalBytes
	raw, target := s.segments.rawSize(), s.limits.EffectiveRawBytes()
	rawOver := raw > target
	if !rawOver {
		s.rawCapReported = false
	}
	if cycle.rearmAfter && (overTotal || rawOver) {
		s.retentionPending = true
		if budget == 0 {
			// Release pass-scoped rawHeaderCache proofs before starting the
			// follow-up pass so info.retentionHeaders never spans two passes.
			releaseValidation()
			return s.retentionPassBudget(0)
		}
		return true
	}
	// One line per episode: a continuous span above target. Rearms, sweeps
	// and deadline passes that leave RAW above target do not repeat it.
	if rawOver && !s.rawCapReported {
		s.rawCapReported = true
		s.logf("RAW cap: %d excess bytes (%d total vs %d target); protected or unavailable segments are kept", raw-target, raw, target)
	}
	s.retentionPending = false
	if !progress && !overTotal && rawOver {
		s.stallRetention(cycle.states)
	}
	if overTotal {
		s.logf("store total cap: %d bytes remain above the %d-byte cap; recovery points or unavailable segments are kept", total, s.limits.TotalBytes)
	}
	return true
}

// refreshRetentionMetadataKey updates a session's cached metadata key after a
// writer-owned freeze or eviction inside a retention pass so resumed slices
// reuse its RAM metadata instead of re-probing disk. Returns false and drops
// the cached metadata if keepRAW, alive, or dormancy state transitioned so
// callers never fabricate an unvalidated dormant/deferred signature.
func (s *Store) refreshRetentionMetadataKey(state retentionSession) bool {
	m := state.info.retentionMetadata
	if m == nil {
		return false
	}
	if state.keepRAW != 0 {
		maxSeq, ok := s.segments.maxRawSeq(state.info.dir)
		if !ok || (maxSeq != state.keepRAW && !state.dormant) {
			state.info.retentionMetadata = nil
			return false
		}
	}
	alive := s.alive(state.info)
	key := s.retentionKey(state.info, alive)
	if m.key.dormant != key.dormant || m.key.alive != key.alive {
		state.info.retentionMetadata = nil
		return false
	}
	m.key = key
	return true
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
