package wsauditstore

import (
	"fmt"
	"path/filepath"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

// maintainIdleReads keeps segment expiry independent of ring residency, capture
// pins and the ring TTL. Ring unload alone still retains immutable metadata.
func (s *Store) maintainIdleReads() {
	s.evictIdleRings(true, nil)
	s.reads.mu.Lock()
	s.reads.trimSegments(cacheTime(s.opts.Now))
	s.reads.mu.Unlock()
}

func (s *Store) run() {
	defer close(s.done)
	var tick <-chan time.Time
	if s.opts.SweepInterval > 0 {
		t := time.NewTicker(s.opts.SweepInterval)
		defer t.Stop()
		tick = t.C
	}
	var idleTick <-chan time.Time
	if s.opts.IdleCheckInterval > 0 {
		t := time.NewTicker(s.opts.IdleCheckInterval)
		defer t.Stop()
		idleTick = t.C
	}
	for {
		// Non-blocking self-wake: if a previous retention slice paused with
		// work still pending, resume on the next turn without stranding even
		// when no further writes arrive and both timers are disabled.
		if s.hasPendingRetention() {
			select {
			case s.wake <- struct{}{}:
			default:
			}
		}
		select {
		case <-s.wake:
		case <-tick:
			s.sweep()
		case <-idleTick:
			s.maintainIdleReads()
		}
		ranSlice := false
		for {
			batch := s.take()
			if len(batch) == 0 {
				break
			}
			for i := 0; i < len(batch); {
				if batch[i].kind == jobAppend && i+1 < len(batch) && (batch[i+1].kind == jobAppend || batch[i+1].kind == jobFinalize) && batch[i+1].session == batch[i].session {
					i += s.appendReady(batch[i:])
				} else {
					s.handle(batch[i])
					i++
				}
			}
			if s.runRetention() {
				ranSlice = true
			}
			// A steady stream of work must not starve retention or idle
			// handle eviction: ticks that came due run between batches.
			select {
			case <-tick:
				s.sweep()
			default:
			}
			select {
			case <-idleTick:
				s.maintainIdleReads()
			default:
			}
		}
		if n := s.queueDrops.Swap(0); n > 0 {
			s.logf("dropped %d audit events: write queue full", n)
		}
		s.flushPending()
		if s.isClosed() {
			s.drainRetention()
			if s.opts.MaxLoadedRings > 0 && s.loadedCount() > s.opts.MaxLoadedRings {
				s.evictIdleRings(false, nil)
			}
			s.shutdown()
			return
		}
		if !ranSlice {
			s.runRetention()
		}
		if s.opts.MaxLoadedRings > 0 && s.loadedCount() > s.opts.MaxLoadedRings {
			s.evictIdleRings(false, nil)
		}
		if s.isClosed() {
			s.drainRetention()
			s.shutdown()
			return
		}
	}
}

// flushPending writes the queued control lines (losses, boundaries) of every
// ring that has them, once the writer idles, so a boundary or loss does not
// wait for a record that may never come.
func (s *Store) flushPending() {
	for info := range s.dirty {
		delete(s.dirty, info)
		info.mu.Lock()
		if r := info.ring; r != nil && r.readOnly == nil {
			if payload := r.pendingLines(); len(payload) > 0 {
				if s.writeLocked(info, payload, nil) == nil {
					r.clearPending()
				}
			}
		}
		info.mu.Unlock()
	}
}

func (s *Store) shutdown() {
	s.refreshLastSeen()
	s.mu.Lock()
	infos := make([]*sessionInfo, 0, len(s.sessions))
	for _, info := range s.sessions {
		infos = append(infos, info)
	}
	s.mu.Unlock()
	for _, info := range infos {
		info.mu.Lock()
		if r := info.ring; r != nil {
			if payload := r.pendingLines(); len(payload) > 0 && r.readOnly == nil {
				if s.writeLocked(info, payload, nil) == nil {
					r.clearPending()
				}
			}
			r.retire()
		}
		info.mu.Unlock()
	}
	s.idx.close()
}

func (s *Store) handle(j job) {
	var res jobResult
	switch j.kind {
	case jobAppend:
		_ = s.appendEvent(j.ev, j.id, j.rec, false)
	case jobCheckpoint:
		if j.cancelState != nil && !j.cancelState.CompareAndSwap(jobStateQueued, jobStateRunning) {
			return
		}
		if s.opts.checkpointClaimed != nil {
			s.opts.checkpointClaimed()
		}
		res.err = s.appendEvent(j.ev, j.id, j.rec, true)
		if res.err == nil {
			s.finalize(j.session, j.id.Source, j.id.Seq)
		}
	case jobFinalize:
		s.finalize(j.session, j.source, j.seq)
	case jobLoss:
		s.recordLoss(j.session, *j.id, j.reason)
	case jobRunnersKnown:
		if !s.runnersKnown {
			s.runnersKnown = true
			s.rearmRetention()
		}
	case jobTouch:
		s.touch(j.session, j.at)
	case jobDelete:
		res.err = s.deleteSession(j.session)
		s.scheduleRetention() // Decision (3383): sample the episode at the RAW-decrease boundary.
	case jobLoad:
		var info *sessionInfo
		info, res.err = s.info(wsaudit.NormalizeID(j.session), false)
		if info != nil {
			res.ring = info.view.Load()
			info.loading.Store(false)
		}
	case jobApplyScanResult:
		s.applyScanResult(j.scan)
	case jobScanComplete:
		s.inventoryReady = true
		if s.sweepDeferred {
			s.sweepDeferred = false
			s.sweep()
		} else if s.retentionStarted {
			s.enforceCaps()
		}
	case jobSweep:
		s.retentionStarted = true
		s.sweep()
	case jobUnloadIdle:
		if j.reply == nil {
			s.idleQueued.Store(false)
		}
		s.maintainIdleReads()
	case jobReadHistory:
		if j.fn != nil {
			j.fn()
		}
	case jobBarrier:
		s.flushPending()
		s.drainRetention()
		if j.fn != nil {
			j.fn()
		}
	case jobFlushRead:
		// Read visibility only: the batch boundary still services retention
		// after this reply, never ahead of it.
		s.flushPending()
	}
	if j.reply != nil {
		j.reply <- res
	}
}

// info returns the session's entry with its ring recovered, creating the
// entry when create is set. It returns nil without error for an unknown
// session when create is unset.
func (s *Store) info(session string, create bool) (*sessionInfo, error) {
	dir := sessionDirName(session)
	now := s.opts.Now()
	s.mu.Lock()
	info := s.sessions[dir]
	if info == nil {
		if !create {
			s.mu.Unlock()
			return nil, nil
		}
		info = &sessionInfo{dir: dir, session: session}
		s.sessions[dir] = info
	}
	info.lastActive = maxTime(info.lastActive, now)
	s.mu.Unlock()
	if info.ring != nil {
		return info, nil
	}
	end := info.changing() // recovery may truncate a torn tail
	s.clearPageReads(info, true)
	info.retentionHeaders = nil
	r := newRing(session, filepath.Join(s.opts.Root, dir))
	r.cacheSlots = &s.viewCacheSlots
	r.readerPool = &s.readers
	r.appendIdle = appendIdleHandle{queue: &s.appendIdle, info: info, now: s.opts.Now}
	s.attachSegmentInventory(info, r)
	if err := r.recover(); err != nil {
		end()
		return nil, err
	}
	// A completed recovery reloads the ring, pre-existing or newly created;
	// cold-view replays (coldRead/replayCold) do not pass here and do not count.
	s.ringReloads.Add(1)
	s.restoreHistory(info, r, r.segs)
	if r.readOnly != nil {
		s.logf("session %s: %v; writes refused", session, r.readOnly)
	}
	info.markScanned()
	// A reload re-identifies the live tail; it does not rearm a stall.
	s.segments.syncRawFloor(info.dir, session, r.segs, s.candidateFloor(info))
	info.lastSeen = maxTime(info.lastSeen, r.inventoryNewest)
	info.mu.Lock()
	info.ring = r
	info.tailWritten = time.Time{} // recovered tail age comes from its listed mtime
	info.history.Store(r.historySnapshot())
	info.historyKnown.Store(true)
	seq, known := info.window()
	info.setWindow(r.windowSeq)
	s.refreshCandidateFloor(info)
	if !known || seq != r.windowSeq {
		s.candidateRearm()
	}
	info.view.Store(r)
	info.session = session
	info.mu.Unlock()
	info.led.Store(r.led)
	s.mu.Lock()
	s.total += r.bytes - info.bytes
	info.bytes = r.bytes
	info.lastActive = maxTime(info.lastActive, s.opts.Now())
	s.resident[info] = struct{}{}
	if s.pins[info.dir] > 0 {
		s.pinnedResident++
	}
	overCap := s.opts.MaxLoadedRings > 0 && len(s.resident) > s.opts.MaxLoadedRings
	s.mu.Unlock()
	end()
	if overCap {
		s.evictIdleRings(false, info)
	}
	return info, nil
}

// account syncs the store total with the ring's byte count.
func (s *Store) account(info *sessionInfo) {
	if info.ring == nil {
		return
	}
	info.history.Store(info.ring.historySnapshot())
	s.segments.syncRaw(info.dir, info.session, info.ring.segs)
	s.mu.Lock()
	s.total += info.ring.bytes - info.bytes
	info.bytes = info.ring.bytes
	s.mu.Unlock()
}

func (s *Store) appendEvent(raw wsaudit.Envelope, id *wsaudit.SourceID, rec wsaudit.SourceID, checkpoint bool) error {
	ev, err := prepare(raw, s.limits, s.opts.LiveTokens)
	if err != nil {
		s.dropped.Add(1)
		s.logf("drop %s event of session %s: %v", raw.Kind, raw.Session, err)
		if raw.Session == "" || id == nil || checkpoint {
			return err
		}
		// A dropped record with an identity is finalized as lost.
		if info, err := s.info(wsaudit.NormalizeID(raw.Session), true); err == nil {
			info.mu.Lock()
			s.loseLocked(info, *id, wsaudit.LossAppendFailed)
			info.mu.Unlock()
		}
		return err
	}
	info, err := s.info(ev.Session, true)
	if err != nil {
		s.dropped.Add(1)
		s.logf("drop %s event of session %s: recover ring: %v", ev.Kind, ev.Session, err)
		return err
	}
	info.mu.Lock()
	defer info.mu.Unlock()
	r := info.ring
	if r.readOnly != nil {
		s.dropped.Add(1)
		return r.readOnly
	}
	switch r.admit(id, rec) {
	case admitDuplicate:
		return nil
	case admitLoss:
		if !checkpoint {
			s.loseLocked(info, *id, wsaudit.LossAppendFailed)
		}
		return nil
	}
	if ev.Seq <= r.led.maxSeq {
		ev.Seq = r.led.maxSeq + 1
	}
	evLine, err := encodeLine(line{T: lineEvent, Event: &ev, ID: id})
	if err == nil && int64(len(evLine)) > s.limits.MaxRecordBytes() {
		err = fmt.Errorf("record of %d bytes exceeds the %d-byte record bound", len(evLine), s.limits.MaxRecordBytes())
	}
	if err != nil {
		s.dropped.Add(1)
		s.logf("drop %s event of session %s: %v", ev.Kind, ev.Session, err)
		if id != nil && !checkpoint {
			s.loseLocked(info, *id, wsaudit.LossAppendFailed)
		}
		return err
	}
	if werr := s.writeEventLocked(info, evLine, ev.Kind == wsaudit.KindCompaction); werr != nil {
		s.dropped.Add(1)
		s.logf("drop %s event of session %s: write: %v", ev.Kind, ev.Session, werr)
		if id != nil && !checkpoint {
			s.loseLocked(info, *id, wsaudit.LossAppendFailed)
		}
		return werr
	}
	r.clearPending()
	delete(s.dirty, info)
	r.segs[len(r.segs)-1].events++
	r.index(ev, id, eventIndex{segment: r.writeSeq, offset: r.segs[len(r.segs)-1].size - int64(len(evLine)), size: len(evLine)})
	info.lastSeen = maxTime(info.lastSeen, s.opts.Now())
	if ev.Kind == wsaudit.KindCompaction {
		s.recordWindow(info)
	}
	return nil
}

// writeLocked applies the hard session cap and schedules store retention.
// Store retention runs after the batch, with no session lock held.
// info.mu is held.
func (s *Store) writeLocked(info *sessionInfo, payload []byte, protect *sessionInfo) error {
	defer info.changing()()
	info.markScanned()
	r := info.ring
	err := r.writeBounded(payload, s.limits.SegmentBytes(), s.limits.EffectiveSessionBytes(), nil)
	if err == nil && len(payload) > 0 {
		info.tailWritten = s.opts.Now()
	}
	s.noteEvictErr(info)
	// A live session's own rotation seals segments inside its protected
	// window: it must not clear a soft-excess stall.
	s.segments.syncRawFloor(info.dir, info.session, r.segs, s.candidateFloor(info))
	s.mu.Lock()
	s.total += r.bytes - info.bytes
	info.bytes = r.bytes
	info.tombstone = false
	s.mu.Unlock()
	// A closed or dormant session can receive late capture data in its
	// header-only tail. New bytes invalidate a seal or gate deferral even
	// without an inventory rotation.
	if cached := info.retentionMetadata; cached != nil && (!cached.key.alive || cached.key.dormant) && cached.key.bytes != info.bytes {
		s.rearmRetention()
	} else {
		s.scheduleRetention()
	}
	return err
}

// noteEvictErr logs a segment deletion the ring could not make; the segment
// stays accounted, so the caps are retried on later writes. info.mu is held.
func (s *Store) noteEvictErr(info *sessionInfo) {
	if r := info.ring; r != nil && r.evictErr != nil {
		s.logf("session %s: %v; the ring stays over its cap until a later write retries", info.dir, r.evictErr)
		r.evictErr = nil
	}
}

// loseLocked records a source record finalized without being retained; the
// loss line is written ahead of the ring's next record, or when the writer
// idles. info.mu is held.
func (s *Store) loseLocked(info *sessionInfo, id wsaudit.SourceID, reason string) {
	r := info.ring
	if !r.markLost(id) {
		return
	}
	s.noteLedgerTrims(info)
	reason = truncateUTF8(reason, maxReasonBytes)
	r.led.mu.Lock()
	n := r.led.loss
	r.led.mu.Unlock()
	if ln, err := encodeLine(line{T: lineLoss, ID: &id, Reason: reason, N: n}); err == nil {
		r.pendingLoss = append(r.pendingLoss, ln)
		s.dirty[info] = struct{}{}
	}
}

// noteLedgerTrims logs what bounding the ring's header state dropped since
// the store last looked. info.mu is held.
func (s *Store) noteLedgerTrims(info *sessionInfo) {
	l := info.ring.led
	l.mu.Lock()
	forgot, dropped := l.forgot, l.dropped
	l.forgot, l.dropped = 0, 0
	l.mu.Unlock()
	if forgot > 0 {
		s.logf("session %s: lost-identity list over %d bytes; %d lost identities forgotten (a replay of one after its loss line is gone may count again)", info.dir, lostBudget, forgot)
	}
	if dropped > 0 {
		s.logf("session %s: source state over %d bytes; the %d least recently finalized sources dropped (their replays are no longer refused as finalized)", info.dir, sourceBudget, dropped)
	}
}

// truncateUTF8 cuts s to at most n bytes on a rune boundary.
func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func (s *Store) recordLoss(session string, id wsaudit.SourceID, reason string) {
	session = wsaudit.NormalizeID(session)
	info, err := s.info(session, true)
	if err != nil {
		s.logf("record loss in session %s: %v", session, err)
		return
	}
	info.mu.Lock()
	defer info.mu.Unlock()
	if info.ring.readOnly == nil {
		s.loseLocked(info, normalizeSourceID(id), reason)
		info.lastSeen = maxTime(info.lastSeen, s.opts.Now())
	}
}

func (s *Store) finalize(session, source string, boundary uint64) {
	session = wsaudit.NormalizeID(session)
	source = wsaudit.NormalizeID(source)
	info, err := s.info(session, true)
	if err != nil {
		s.logf("finalize session %s: %v", session, err)
		return
	}
	info.mu.Lock()
	defer info.mu.Unlock()
	r := info.ring
	if r.readOnly != nil || !r.finalize(source, boundary) {
		return
	}
	s.noteLedgerTrims(info)
	r.pendingFin[source] = boundary
	s.dirty[info] = struct{}{}
	// A ring holding only control lines is still in use.
	info.lastSeen = maxTime(info.lastSeen, s.opts.Now())
}
