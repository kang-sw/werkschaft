package wsauditstore

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"time"
)

type sealedTailState struct {
	recovered bool
	rawData   bool
	keepRAW   uint64
}

// sealClosedTail leaves a complete RAW recovery snapshot after the final data
// segment, making that data eligible for the ordinary freeze path. It runs on
// the writer, after registry startup, with no store locks held. Cold sessions
// remain cold: their transient ledger and handles are retired before returning.
func (s *Store) sealClosedTail(info *sessionInfo) error {
	_, err := s.sealClosedTailState(info)
	return err
}

func (s *Store) sealClosedTailState(info *sessionInfo) (sealedTailState, error) {
	alive := s.alive(info)
	dormant := s.dormant(info, alive)
	if !s.inventoryReady || !s.retentionStarted || info.bytes == 0 || (alive && !dormant) {
		return sealedTailState{}, nil
	}
	if info.evictFailed || info.newer {
		return sealedTailState{}, errors.New("session retention is deferred")
	}
	if info.session == "" {
		if err := s.resolveRetentionSession(info); err != nil {
			info.evictFailed = true
			return sealedTailState{}, err
		}
		alive = s.alive(info)
		dormant = s.dormant(info, alive)
		if alive && !dormant {
			return sealedTailState{}, nil
		}
	}
	if err := s.freezeRingReadable(info); err != nil {
		info.evictFailed = true
		return sealedTailState{}, err
	}
	info.mu.Lock()
	defer info.mu.Unlock()
	defer info.changing()()
	r := info.ring
	cold := r == nil
	if cold {
		r = s.recoverHistoryTailMetadata(info, filepath.Join(s.opts.Root, info.dir))
		if r == nil {
			info.evictFailed = true
			return sealedTailState{}, errors.New("cannot recover the closed session tail")
		}
		defer r.retire()
	}
	if dormant {
		if err := s.dormantSealCovered(info, r); err != nil {
			if errors.Is(err, errDormantUncovered) {
				// freezeRingReadable already validated all RAW headers into
				// info.retentionHeaders and r already holds the tail's metadata.
				return sealedTailState{
					recovered: true,
					rawData:   len(r.segs) > 1 || (len(r.segs) == 1 && r.segs[0].content),
				}, err
			}
			return sealedTailState{}, err
		}
	}
	if len(r.segs) == 0 {
		return sealedTailState{}, nil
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
		return sealedTailState{}, errors.New("closed session tail has no age evidence")
	}
	if dormant {
		at = s.lastRetentionActivity(info)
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
	var keepRAW uint64
	if tail.content || r.forceRotate || len(r.pendingLines()) > 0 {
		r.forceRotate = true
		_, err := r.write(nil, s.limits.SegmentBytes(), math.MaxInt64, nil)
		if err == nil {
			r.clearPending()
			delete(s.dirty, info)
		}
		if err == nil && dormant {
			// A header-only snapshot is not activity. Its mtime must keep
			// cold inventory after Open at the real last activity time.
			r.close()
			stub := &r.segs[len(r.segs)-1]
			err = sealSegmentTime(filepath.Join(r.dir, segmentName(stub.seq)), at)
			stub.modified = at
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
			return sealedTailState{}, fmt.Errorf("persist closed session recovery snapshot: %w", err)
		}
		if sealErr != nil {
			info.evictFailed = true
			return sealedTailState{}, fmt.Errorf("seal closed session data: %w", sealErr)
		}
		keepRAW = r.segs[len(r.segs)-1].seq
	}
	res := sealedTailState{
		recovered: true,
		rawData:   len(r.segs) > 1 || (len(r.segs) == 1 && r.segs[0].content),
		keepRAW:   keepRAW,
	}
	r.close()
	info.markScanned()
	return res, nil
}
