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
	progress := false
	s.mu.Lock()
	infos := make([]*sessionInfo, 0, len(s.sessions))
	byDir := make(map[string]*sessionInfo, len(s.sessions))
	for _, info := range s.sessions {
		infos = append(infos, info)
		if info.scanned && !info.evictFailed && !info.newer {
			byDir[info.dir] = info
		}
	}
	s.mu.Unlock()
	// Compute retentionState lazily on demand for sessions that actually have
	// candidate segments (RAW cap freeze, age-expired non-sole segments, or
	// total-byte cap pressure) instead of recovering all historical directories
	// up front on startup and sweeps.
	var validationEnds []func()
	defer func() {
		for i := len(validationEnds) - 1; i >= 0; i-- {
			validationEnds[i]()
		}
	}()
	states := make(map[string]retentionSession)
	attempted := make(map[string]bool)
	coldRecoveries := 0
	newCycleRecoveries := 0
	exhausted := false
	getState := func(dir string) (retentionSession, bool, bool) {
		if st, ok := states[dir]; ok {
			return st, true, false
		}
		if attempted[dir] {
			return retentionSession{}, false, false
		}
		info := byDir[dir]
		if info == nil || info.evictFailed {
			attempted[dir] = true
			return retentionSession{}, false, false
		}
		alive := s.alive(info)
		cachedHit := info.retentionMetadata != nil && info.retentionMetadata.key == s.retentionKey(info, alive)
		coldDisk := !cachedHit && info.ring == nil
		if coldDisk && budget > 0 && coldRecoveries >= budget && newCycleRecoveries >= 1 {
			return retentionSession{}, false, true
		}
		attempted[dir] = true
		validationEnds = append(validationEnds, info.beginValidationPass())
		state, err := s.retentionStateFor(info, alive)
		if coldDisk {
			coldRecoveries++
			if budget > 0 {
				if s.retentionCycleRecovered == nil {
					s.retentionCycleRecovered = make(map[string]struct{})
				}
				if _, seen := s.retentionCycleRecovered[dir]; !seen {
					s.retentionCycleRecovered[dir] = struct{}{}
					newCycleRecoveries++
				}
			}
		}
		if err != nil {
			s.retentionFailure(info, err)
			return retentionSession{}, false, false
		}
		states[dir] = state
		return state, true, false
	}
	entries, _ := s.segments.snapshot("")
	dirSegCount := make(map[string]int, len(byDir))
	for _, seg := range entries {
		dirSegCount[seg.id.dir]++
	}
	froze := false
	if s.segments.rawSize() > s.limits.EffectiveRawBytes() {
		sealedUnsealed := false
		for _, seg := range entries {
			if s.segments.rawSize() <= s.limits.EffectiveRawBytes() {
				break
			}
			if !seg.raw {
				continue
			}
			state, ok, budgeted := getState(seg.id.dir)
			if budgeted {
				exhausted = true
				break
			}
			if !ok || state.info.evictFailed {
				continue
			}
			if !seg.sealed {
				// getState may have called sealClosedTail, turning this tail
				// into a sealed segment in s.segments; pick it up in a second
				// pass if RAW pressure remains.
				sealedUnsealed = true
				continue
			}
			if protectedSegment(seg, state.info, state.alive && !state.dormant) || state.keeps(seg) {
				continue
			}
			if err := s.freezeSegment(seg.id); err != nil {
				s.retentionFailure(state.info, err)
			} else {
				progress = true
				froze = true
				// Preserve cached metadata across writer-owned representation
				// changes so later segments and resumed slices hit RAM cache.
				s.refreshRetentionMetadataKey(state)
			}
		}
		if !exhausted && sealedUnsealed && s.segments.rawSize() > s.limits.EffectiveRawBytes() {
			entries, _ = s.segments.snapshot("")
			for _, seg := range entries {
				if s.segments.rawSize() <= s.limits.EffectiveRawBytes() {
					break
				}
				if !seg.raw || !seg.sealed {
					continue
				}
				state, ok, budgeted := getState(seg.id.dir)
				if budgeted {
					exhausted = true
					break
				}
				if !ok || state.info.evictFailed ||
					protectedSegment(seg, state.info, state.alive && !state.dormant) || state.keeps(seg) {
					continue
				}
				if err := s.freezeSegment(seg.id); err != nil {
					s.retentionFailure(state.info, err)
				} else {
					progress = true
					froze = true
					s.refreshRetentionMetadataKey(state)
				}
			}
		}
	}
	// Freezing changes representation and physical size, never the seal age.
	if !exhausted && froze {
		entries, _ = s.segments.snapshot("")
		clear(dirSegCount)
		for _, seg := range entries {
			dirSegCount[seg.id.dir]++
		}
	}
	cutoff := s.opts.Now().Add(-s.limits.Retention)
	aged := false
	if !exhausted {
		for _, seg := range entries {
			if !seg.sealTime().Before(cutoff) {
				continue
			}
			// A session's sole archive segment is always its keepZip recovery point.
			if !seg.raw && dirSegCount[seg.id.dir] <= 1 {
				continue
			}
			state, ok, budgeted := getState(seg.id.dir)
			if budgeted {
				exhausted = true
				break
			}
			// Lazy validation may seal this tail and replace its zero/old mtime
			// identity. Age decisions must use that committed seal, not the
			// pre-validation snapshot (zero would expire even brand-new data).
			if ok && seg.raw {
				s.segments.mu.RLock()
				id, exists := s.segments.raw[seg.id.dir][seg.id.seq]
				current := s.segments.entries[id]
				s.segments.mu.RUnlock()
				if !exists {
					continue
				}
				seg = current
			}
			if !ok || state.info.evictFailed || !seg.sealTime().Before(cutoff) || state.keeps(seg) ||
				protectedSegment(seg, state.info, state.alive) {
				continue
			}
			if err := s.evictRetainedSegment(state.info, seg); err != nil {
				s.retentionFailure(state.info, err)
			} else {
				progress = true
				aged = true
				dirSegCount[seg.id.dir]--
				s.refreshRetentionMetadataKey(state)
			}
		}
	}
	if !exhausted && s.overTotal() {
		if aged {
			entries, _ = s.segments.snapshot("")
			clear(dirSegCount)
			for _, seg := range entries {
				dirSegCount[seg.id.dir]++
			}
		}
		for i, protected := range []bool{false, true} {
			if exhausted || !s.overTotal() {
				break
			}
			if i > 0 {
				entries, _ = s.segments.snapshot("")
				clear(dirSegCount)
				for _, seg := range entries {
					dirSegCount[seg.id.dir]++
				}
			}
			for _, seg := range entries {
				if !s.overTotal() {
					break
				}
				if !seg.raw && dirSegCount[seg.id.dir] <= 1 {
					continue
				}
				state, ok, budgeted := getState(seg.id.dir)
				if budgeted {
					exhausted = true
					break
				}
				if !ok || state.info.evictFailed || state.keeps(seg) ||
					protectedSegment(seg, state.info, state.alive) != protected {
					continue
				}
				if err := s.evictRetainedSegment(state.info, seg); err != nil {
					s.retentionFailure(state.info, err)
				} else {
					progress = true
					dirSegCount[seg.id.dir]--
					s.refreshRetentionMetadataKey(state)
				}
			}
		}
	}
	s.retentionSlices.Add(1)
	if exhausted {
		s.retentionPending = true
		s.retentionCycleProgress = s.retentionCycleProgress || progress
		for _, state := range states {
			s.refreshCandidateFloor(state.info)
		}
		return false
	}
	s.retentionPending = false
	s.retentionPasses.Add(1)
	progress = progress || s.retentionCycleProgress
	s.retentionCycleProgress = false
	s.retentionCycleRecovered = nil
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
	return true
}

// refreshRetentionMetadataKey updates a session's cached metadata key after a
// writer-owned freeze or eviction inside a retention pass so resumed slices
// reuse its RAM metadata instead of re-probing disk.
func (s *Store) refreshRetentionMetadataKey(state retentionSession) {
	m := state.info.retentionMetadata
	if m == nil {
		return
	}
	if state.keepRAW != 0 {
		rawSegs, _ := s.segments.rawSnapshot(state.info.dir)
		if len(rawSegs) == 0 || rawSegs[len(rawSegs)-1].id.seq != state.keepRAW {
			if !state.dormant {
				return
			}
		}
	}
	key := s.retentionKey(state.info, state.alive)
	if state.dormant && !key.dormant {
		return
	}
	m.key = key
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
