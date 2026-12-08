package wsauditstore

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"time"
)

// sealClosedTail leaves a complete RAW recovery snapshot after the final data
// segment, making that data eligible for the ordinary freeze path. It runs on
// the writer, after registry startup, with no store locks held. Cold sessions
// remain cold: their transient ledger and handles are retired before returning.
func (s *Store) sealClosedTail(info *sessionInfo) error {
	if !s.inventoryReady || !s.retentionStarted || info.bytes == 0 || s.alive(info) {
		return nil
	}
	if info.evictFailed || info.newer {
		return errors.New("session retention is deferred")
	}
	if info.session == "" {
		if err := s.resolveRetentionSession(info); err != nil {
			info.evictFailed = true
			return err
		}
		if s.alive(info) {
			return nil
		}
	}
	if err := s.freezeRingReadable(info); err != nil {
		info.evictFailed = true
		return err
	}
	info.mu.Lock()
	defer info.mu.Unlock()
	defer info.changing()()
	r := info.ring
	cold := r == nil
	if cold {
		r = s.recoverHistoryTail(info, filepath.Join(s.opts.Root, info.dir))
		if r == nil {
			info.evictFailed = true
			return errors.New("cannot recover the closed session tail")
		}
		defer r.retire()
	}
	if len(r.segs) == 0 {
		return nil
	}
	// A delayed registry close must not give old data a new retention age.
	// Loaded tails have no persisted seal yet; their last writer activity is
	// the age evidence. Cold tails already carry the original file mtime.
	tail := r.segs[len(r.segs)-1]
	at := info.tailWritten
	if cold || at.IsZero() {
		at = tail.modified
	}
	if at.IsZero() {
		info.evictFailed = true
		return errors.New("closed session tail has no age evidence")
	}
	at = at.Truncate(100 * time.Nanosecond)
	seal := r.seal
	var sealErr error
	r.seal = func(seg *segment) {
		if err := sealSegmentTime(filepath.Join(r.dir, segmentName(seg.seq)), at); err != nil {
			sealErr = err
			seg.modified = time.Time{}
			s.logf("session %s: cannot seal closed segment %d: %v", info.dir, seg.seq, err)
			return
		}
		seg.modified = at
	}
	defer func() { r.seal = seal }()
	// The header snapshots pending boundaries and losses as well as events.
	// It must land before clearing pending state or unlinking any data.
	if tail.content || r.forceRotate || len(r.pendingLines()) > 0 {
		r.forceRotate = true
		_, err := r.write(nil, s.limits.SegmentBytes(), math.MaxInt64, nil)
		if err == nil {
			r.clearPending()
			delete(s.dirty, info)
		}
		if cold {
			s.segments.syncRaw(info.dir, info.session, r.segs)
			s.mu.Lock()
			s.total += r.bytes - info.bytes
			info.bytes = r.bytes
			s.mu.Unlock()
		} else {
			s.account(info)
		}
		if err != nil {
			info.evictFailed = true
			return fmt.Errorf("persist closed session recovery snapshot: %w", err)
		}
		if sealErr != nil {
			info.evictFailed = true
			return fmt.Errorf("seal closed session data: %w", sealErr)
		}
	}
	r.close()
	info.markScanned()
	return nil
}
