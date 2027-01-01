package wsauditstore

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path/filepath"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

// trimRingLocked drops a ring's oldest whole segments until it holds at most
// capBytes, keeping its newest. What remains must still seed the recovery
// state: it opens with a segment whose complete header snapshots everything
// before it. An empty or torn newest segment (a crash right after rotation)
// carries none, so the newest segment with a complete header is kept with
// everything after it, even over the cap, and nothing is deleted when no
// such segment can be read. A loaded ring whose newest segment lacks a header
// writes one first. info.mu is held.
func (s *Store) trimRingLocked(info *sessionInfo, capBytes int64) {
	defer info.changing()()
	defer s.clearPageReads(info, true)
	info.markScanned()
	if r := info.ring; r != nil {
		if r.forceRotate && r.readOnly == nil && r.bytes > capBytes && len(r.segs) > 1 && r.hasState() {
			if _, err := r.write(nil, s.limits.SegmentBytes(), math.MaxInt64, nil); err != nil {
				s.logf("session %s: persist its recovery state before trimming: %v; nothing trimmed", info.dir, err)
				s.account(info)
				return
			}
			r.clearPending()
			delete(s.dirty, info)
		}
		r.trimTo(capBytes)
		s.noteEvictErr(info)
		s.account(info)
		return
	}
	dir := filepath.Join(s.opts.Root, info.dir)
	segs, _, err := listSegments(dir)
	if err != nil {
		return
	}
	var size int64
	for _, seg := range segs {
		size += seg.size
	}
	// The first segment the cap allows to remain, then the nearest one at or
	// after it — else before it — that opens with a complete header.
	fit, left := 0, size
	for fit < len(segs)-1 && left > capBytes {
		left -= segs[fit].size
		fit++
	}
	keep := -1
	if fit > 0 {
		valid := func(i int) bool {
			head, err := readHead(filepath.Join(dir, segmentName(segs[i].seq)), int(HeaderBound)+1)
			return err == nil && completeHeader(head)
		}
		for i := fit; i < len(segs) && keep < 0; i++ {
			if valid(i) {
				keep = i
			}
		}
		for i := fit - 1; i >= 0 && keep < 0; i-- {
			if valid(i) {
				keep = i
			}
		}
		switch {
		case keep < 0:
			s.logf("session %s: no segment opens with a readable complete header; nothing trimmed", info.dir)
		case keep < fit:
			s.logf("session %s: the newest segment with a complete header is %d; kept over the cap", info.dir, segs[keep].seq)
		}
	}
	for i := 0; i < keep; i++ {
		if err := removeFile(filepath.Join(dir, segmentName(segs[0].seq))); err != nil && !errors.Is(err, fs.ErrNotExist) {
			s.logf("session %s: delete segment %d: %v; the ring stays over its cap until a later sweep retries", info.dir, segs[0].seq, err)
			break
		}
		size -= segs[0].size
		segs = segs[1:]
	}
	s.segments.syncRaw(info.dir, info.session, segs)
	s.mu.Lock()
	s.total += size - info.bytes
	info.bytes = size
	s.mu.Unlock()
}

// enforceCaps applies hard per-session caps before store-wide segment retention.
// Writer goroutine only, after registry and inventory readiness.
func (s *Store) enforceCaps() {
	if !s.inventoryReady || !s.retentionStarted {
		return
	}
	capBytes := s.limits.EffectiveSessionBytes()
	s.mu.Lock()
	var over []*sessionInfo
	for _, info := range s.sessions {
		if info.bytes > capBytes {
			over = append(over, info)
		}
	}
	s.mu.Unlock()
	sort.Slice(over, func(i, j int) bool { return over[i].dir < over[j].dir })
	for _, info := range over {
		if s.foreign(info) {
			continue
		}
		s.logf("session cap: trim audit ring of session %s (%d bytes, cap %d)", info.dir, info.bytes, capBytes)
		info.mu.Lock()
		s.trimRingLocked(info, capBytes)
		info.mu.Unlock()
	}
	s.reconcileArchives()
	s.retentionCycle = nil
	s.retentionPass()
}

// forgetRing deletes a ring's whole directory and, once it is gone, the
// entry. A failed deletion leaves what remains accounted, to be reloaded
// from on next use.
func (s *Store) forgetRing(info *sessionInfo) error {
	info.mu.Lock()
	defer info.changing()()
	defer s.clearSessionReads(info.dir)
	info.retentionHeaders = nil
	info.markScanned()
	if r := info.ring; r != nil {
		r.retire()
	}
	dir := filepath.Join(s.opts.Root, info.dir)
	err := removeAll(dir)
	info.ring = nil
	info.view.Store(nil)
	info.led.Store(nil)
	delete(s.dirty, info)
	info.mu.Unlock()
	var left int64
	if err != nil {
		// Relisted outside s.mu: every session's Recover, Retained and
		// AppendSourced take it, and must not wait on this disk.
		left, _ = s.remainingRaw(info)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removeResidentLocked(info)
	if err != nil {
		s.total += left - info.bytes
		info.bytes = left
		return fmt.Errorf("remove audit ring of session %s: %w (%d bytes remain)", info.dir, err, left)
	}
	s.total -= info.bytes
	info.bytes = 0
	s.segments.syncRaw(info.dir, info.session, nil)
	archives, _ := s.segments.snapshot(info.dir)
	if s.sessions[info.dir] == info && len(archives) == 0 {
		delete(s.sessions, info.dir)
	}
	return nil
}

// ringBytes is the bytes of the ring's segments left on disk.
func ringBytes(dir string) (int64, error) {
	segs, _, err := listSegments(dir)
	var n int64
	for _, seg := range segs {
		n += seg.size
	}
	return n, err
}

func (s *Store) deleteSession(session string) error {
	dir := sessionDirName(wsaudit.NormalizeID(session))
	s.archiveDeleted[dir] = true
	if s.retentionCycle != nil {
		s.retentionCycle.dropSession(dir)
	}
	s.mu.Lock()
	info := s.sessions[dir]
	s.mu.Unlock()
	var err error
	if info == nil {
		err = removeAll(filepath.Join(s.opts.Root, dir))
	} else {
		err = s.forgetRing(info)
	}
	if err != nil {
		return err
	}
	return s.deleteArchives(dir)
}

func (s *Store) touch(session string, at time.Time) {
	s.touchNormalized(wsaudit.NormalizeID(session), at)
}

// touchNormalized is touch for an already normalized session ID.
func (s *Store) touchNormalized(session string, at time.Time) {
	dir := sessionDirName(session)
	s.mu.Lock()
	info := s.sessions[dir]
	s.mu.Unlock()
	if info == nil {
		return
	}
	s.observeRetentionLifecycle(info)
	if at.IsZero() {
		info.retentionMetadata = nil
		s.refreshCandidateFloor(info)
		s.rearmRetention()
		return
	}
	info.lastSeen = maxTime(info.lastSeen, at)
	if !at.After(info.recorded) {
		return
	}
	info.recorded = at
	info.session = session
	if err := s.idx.record(info.indexEntry(), s.snapshot); err != nil {
		s.logf("record last seen of session %s: %v", session, err)
	}
}

func (s *Store) snapshot() []indexEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]indexEntry, 0, len(s.sessions))
	for _, info := range s.sessions {
		if _, known := info.window(); !info.recorded.IsZero() || known || info.history.Load() != nil {
			out = append(out, info.indexEntry())
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Dir < out[j].Dir })
	return out
}

// sweep records lifecycle timestamps independently from segment data age. Only a
// sweep resets deletion backoff; pressure appends cannot repeatedly probe failures.
func (s *Store) sweep() {
	s.rearmRetention()
	s.retentionStarted = true
	s.refreshLastSeen()
	if !s.inventoryReady {
		s.sweepDeferred = true
		return
	}
	s.mu.Lock()
	for _, info := range s.sessions {
		if info.evictFailed {
			info.retentionMetadata = nil
			info.retentionHeaders = nil
		}
		info.evictFailed = false
	}
	s.mu.Unlock()
	s.enforceCaps()
	s.evictIdleRings(true, nil)
}

// evictIdleRings unloads idle unpinned rings to release segment file handles
// and in-memory indexes without deleting any data on disk. When includeTTL is
// set and IdleTTL > 0, every unpinned ring whose in-memory lastActive is at
// least IdleTTL old is unloaded regardless of total count. Then, when
// MaxLoadedRings > 0 and total loaded rings (pinned + unpinned) still exceed
// MaxLoadedRings, the least-recently-active unpinned rings are unloaded even
// within IdleTTL until total loaded rings <= MaxLoadedRings or none remain.
// protect, when non-nil, is skipped (for the ring s.info just loaded).
// Writer goroutine only.
func (s *Store) evictIdleRings(includeTTL bool, protect *sessionInfo) {
	if includeTTL {
		s.readers.expire()
		s.expireIdleAppends()
	}
	type candidate struct {
		info       *sessionInfo
		lastActive time.Time
	}
	sortCandidates := func(cs []candidate) {
		sort.Slice(cs, func(i, j int) bool {
			if !cs[i].lastActive.Equal(cs[j].lastActive) {
				return cs[i].lastActive.Before(cs[j].lastActive)
			}
			return cs[i].info.dir < cs[j].info.dir
		})
	}
	now := s.opts.Now()
	if includeTTL && s.opts.IdleTTL > 0 {
		s.mu.Lock()
		var ttlDue []candidate
		for info := range s.resident {
			if info == protect || s.pins[info.dir] > 0 {
				continue
			}
			if now.Sub(info.lastActive) >= s.opts.IdleTTL {
				ttlDue = append(ttlDue, candidate{info: info, lastActive: info.lastActive})
			}
		}
		s.mu.Unlock()
		sortCandidates(ttlDue)
		for _, c := range ttlDue {
			s.unloadRing(c.info, true, now, protect)
		}
	}
	if s.opts.MaxLoadedRings <= 0 {
		return
	}
	s.mu.Lock()
	if len(s.resident) <= s.opts.MaxLoadedRings {
		s.mu.Unlock()
		return
	}
	lru := make([]candidate, 0, len(s.resident))
	for info := range s.resident {
		if info == protect || s.pins[info.dir] > 0 {
			continue
		}
		lru = append(lru, candidate{info: info, lastActive: info.lastActive})
	}
	s.mu.Unlock()
	sortCandidates(lru)
	for _, c := range lru {
		if s.loadedCount() <= s.opts.MaxLoadedRings {
			break
		}
		s.unloadRing(c.info, false, now, protect)
	}
}

// unloadRing flushes any buffered control lines on info's ring, coordinates
// with concurrent cold View readers via info.changing(), drops info's
// in-memory ring/view/ledger references, and closes its newest-segment handle.
// It deletes no data and leaves info.lastSeen untouched. If flushing
// pendingLines fails, it aborts the unload and keeps the ring dirty. Flushing
// schedules retention without running it under the session lock.
// Writer goroutine only.
func (s *Store) unloadRing(info *sessionInfo, checkTTL bool, now time.Time, protect *sessionInfo) bool {
	info.mu.Lock()
	r := info.ring
	if r == nil {
		info.mu.Unlock()
		return false
	}
	s.mu.Lock()
	skip := s.pins[info.dir] > 0 || (checkTTL && s.opts.IdleTTL > 0 && now.Sub(info.lastActive) < s.opts.IdleTTL)
	s.mu.Unlock()
	if skip {
		info.mu.Unlock()
		return false
	}
	if r.readOnly == nil {
		if payload := r.pendingLines(); len(payload) > 0 {
			if err := s.writeLocked(info, payload, protect); err != nil {
				s.dirty[info] = struct{}{}
				s.logf("session %s: flush pending control lines before idle unload: %v; keeping ring loaded", info.dir, err)
				info.mu.Unlock()
				return false
			}
			r.clearPending()
			delete(s.dirty, info)
		}
	}
	// Re-check pin and TTL under s.mu in case a caller pinned or touched
	// lastActive while pendingLines was flushing. Start info.changing() under
	// s.mu before clearing view/led so no concurrent View can sample the old
	// generation and then observe view==nil as a stable cold state.
	s.mu.Lock()
	if s.pins[info.dir] > 0 || (checkTTL && s.opts.IdleTTL > 0 && now.Sub(info.lastActive) < s.opts.IdleTTL) {
		s.mu.Unlock()
		info.mu.Unlock()
		return false
	}
	end := info.changing()
	info.ring = nil
	info.view.Store(nil)
	info.led.Store(nil)
	s.removeResidentLocked(info)
	s.mu.Unlock()
	r.retire()
	end()
	info.mu.Unlock()
	return true
}

// refreshLastSeen records each ring's registry last-seen time when it moved
// past the recorded one. It runs at the periodic sweep and at Close — never
// per heartbeat — so a quiet session's latest heartbeat survives a registry
// prune the daemon did not witness, at most one sweep interval stale.
func (s *Store) refreshLastSeen() {
	if s.opts.LastSeen == nil {
		return
	}
	s.mu.Lock()
	infos := make([]*sessionInfo, 0, len(s.sessions))
	for _, info := range s.sessions {
		if info.session != "" {
			infos = append(infos, info)
		}
	}
	s.mu.Unlock()
	sort.Slice(infos, func(i, j int) bool { return infos[i].dir < infos[j].dir })
	for _, info := range infos {
		if t, ok := s.opts.LastSeen(info.session); ok && t.After(info.recorded) {
			s.touchNormalized(info.session, t)
		}
	}
}

// foreign reports whether info's ring holds a newer format: a loaded ring
// refusing writes, or an unloaded one whose segment headers say so — or whose
// headers cannot be read, so automatic retention fails closed. A newer format
// is remembered; a read failure is asked again. Writer goroutine only.
func (s *Store) foreign(info *sessionInfo) bool {
	info.mu.Lock()
	defer info.mu.Unlock()
	return s.foreignLocked(info)
}

// foreignLocked is foreign with info.mu held.
func (s *Store) foreignLocked(info *sessionInfo) bool {
	if info.newer {
		return true
	}
	if r := info.ring; r != nil {
		info.newer = errors.Is(r.readOnly, ErrNewerFormat)
		return info.newer
	}
	newer, err := newerRingOnDisk(filepath.Join(s.opts.Root, info.dir))
	if err != nil {
		// Fail closed, and ask again next time.
		s.logf("session %s: cannot read its segment headers: %v; it is not removed automatically", info.dir, err)
		return true
	}
	info.newer = newer
	return newer
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
