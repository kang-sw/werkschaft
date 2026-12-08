package wsauditstore

import (
	"fmt"
	"math"
	"path/filepath"
)

// Legacy whole-session operations are retained only for downgrade and reader safety fixtures.
// makeRoom makes need more bytes fit the store total, in this order: whole
// least-recently-used rings other than the active one (and protect, when
// non-nil, for a ring just loaded by Store.info before evictIdleRings) lose
// their data (keeping their recovery state as a tombstone); then the active ring
// drops its own oldest segments, keeping its newest; only then do tombstones
// go, least recently used first, recovery state and all. A tombstone is never
// evicted into another tombstone. A ring whose eviction fails is passed over by
// later calls until the next sweep (sessionInfo.evictFailed).
// active.mu is held.
func (s *Store) makeRoom(active *sessionInfo, need int64, protect *sessionInfo) {
	if !s.inventoryReady || !s.retentionStarted {
		return
	}
	trimmed := false
	for {
		s.mu.Lock()
		if s.total+need <= s.limits.TotalBytes {
			s.mu.Unlock()
			return
		}
		pick := func(tombstones bool) *sessionInfo {
			var victim *sessionInfo
			for _, info := range s.sessions {
				if info == active || info == protect || info.bytes == 0 || info.evictFailed || info.newer || info.tombstone != tombstones {
					continue
				}
				if victim == nil || info.lastSeen.Before(victim.lastSeen) ||
					(info.lastSeen.Equal(victim.lastSeen) && info.dir < victim.dir) {
					victim = info
				}
			}
			return victim
		}
		victim := pick(false)
		forget := false
		if victim == nil && trimmed {
			victim, forget = pick(true), true
		}
		room := s.limits.TotalBytes - (s.total - active.bytes) - need
		s.mu.Unlock()
		if victim == nil {
			if trimmed {
				return
			}
			trimmed = true
			if !s.foreignLocked(active) {
				s.trimRingLocked(active, max(room, 0))
			}
			continue
		}
		if s.foreign(victim) {
			s.logf("store total cap: keep audit ring of session %s: it holds a newer format", victim.dir)
			s.mu.Lock()
			victim.evictFailed = true
			s.mu.Unlock()
			continue
		}
		var err error
		if forget {
			s.logf("store total cap: forget the recovery state of session %s (%d bytes, last seen %s)", victim.dir, victim.bytes, formatTime(victim.lastSeen))
			err = s.removeRing(victim, true)
		} else {
			s.logf("store total cap: evict audit ring of session %s (%d bytes, last seen %s)", victim.dir, victim.bytes, formatTime(victim.lastSeen))
			err = s.removeRing(victim, false)
		}
		if err != nil {
			s.logf("store total cap: %v; not retried before the next sweep", err)
			s.mu.Lock()
			victim.evictFailed = true
			s.mu.Unlock()
		}
	}
}

// removeRing deletes a ring's data. A ring that loses its data to
// store-wide eviction keeps its recovery state — read from its newest
// segments first when it was not loaded — and persists it as a header-only
// segment written after every existing one BEFORE any of them is deleted, so
// a crash at any point leaves the boundary on disk and a later record cannot
// replay what was already finalized. forget (retention, explicit deletion)
// drops the whole directory and the entry. A deletion that fails is reported
// and leaves what remains on disk accounted.
func (s *Store) removeRing(info *sessionInfo, forget bool) error {
	if forget {
		return s.forgetRing(info)
	}
	info.mu.Lock()
	defer info.changing()()
	info.markScanned()
	r := info.ring
	cold := r == nil
	dir := filepath.Join(s.opts.Root, info.dir)
	if cold {
		r = s.recoverHistoryTail(info, dir)
		if r == nil {
			info.mu.Unlock()
			return fmt.Errorf("evict audit ring of session %s: its segments cannot be listed or read; nothing deleted", info.dir)
		}
	}
	if r.hasState() {
		// The header below carries the queued loss and boundary lines' state;
		// they are dropped only once it is written, so a failed snapshot
		// leaves them for the idle flush or Close to persist.
		r.forceRotate = true
		if _, err := r.write(nil, s.limits.SegmentBytes(), math.MaxInt64, nil); err != nil {
			if cold {
				r.retire()
				left, _ := s.remainingRaw(info) // a torn header segment may have landed
				s.mu.Lock()
				s.total += left - info.bytes
				info.bytes = left
				s.mu.Unlock()
			} else {
				s.account(info)
			}
			info.mu.Unlock()
			return fmt.Errorf("evict audit ring of session %s: persist its recovery state first: %w; nothing deleted", info.dir, err)
		}
		r.clearPending()
		delete(s.dirty, info)
	}
	var err error
	if r.hasState() {
		for len(r.segs) > 1 {
			if _, derr := r.dropOldest(); derr != nil {
				err = fmt.Errorf("evict audit ring of session %s: %w (%d bytes remain)", info.dir, r.evictErr, r.bytes)
				r.evictErr = nil
				break
			}
		}
		if cold {
			// Cold eviction never leaves the ring loaded or holding an open
			// segment handle (whether it completed as a tombstone or failed
			// mid-drop): close r.file, account bytes and tombstone state, and
			// keep info unloaded so the next use replays what remains.
			s.segments.syncRaw(info.dir, info.session, r.segs)
			r.retire()
			left := r.bytes
			if err != nil {
				left, _ = s.remainingRaw(info)
			}
			s.mu.Lock()
			s.total += left - info.bytes
			info.bytes = left
			if info.session == "" {
				info.session = r.session
			}
			info.tombstone = err == nil
			delete(s.resident, info)
			s.mu.Unlock()
			r = nil
		}
	} else {
		// No state worth keeping: the data goes whole.
		r.retire()
		if rerr := removeAll(dir); rerr != nil {
			err = fmt.Errorf("evict audit ring of session %s: %w", info.dir, rerr)
		}
		left, _ := s.remainingRaw(info)
		if cold || left > 0 {
			r = nil // cold stays unloaded; failed removal reloads from what remains
		} else {
			r = newRing(r.session, dir)
			r.cacheSlots = &s.viewCacheSlots
		}
		s.mu.Lock()
		s.total += left - info.bytes
		info.bytes = left
		if r == nil {
			delete(s.resident, info)
		}
		s.mu.Unlock()
	}
	if r != nil {
		info.ring = r
		info.view.Store(r)
		info.led.Store(r.led)
		if info.session == "" {
			info.session = r.session
		}
		s.account(info)
		s.mu.Lock()
		info.tombstone = err == nil && r.hasState()
		s.resident[info] = struct{}{}
		s.mu.Unlock()
	} else {
		info.ring = nil
		info.view.Store(nil)
		info.led.Store(nil)
		s.mu.Lock()
		delete(s.resident, info)
		s.mu.Unlock()
	}
	info.mu.Unlock()
	return err
}
