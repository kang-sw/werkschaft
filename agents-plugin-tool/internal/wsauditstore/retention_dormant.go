package wsauditstore

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const dormancyGrace = 24 * time.Hour

var errDormantUncovered = errors.New("dormant source identities are not finalized")

// lastRetentionActivity uses writer-known append evidence and inventory stamps;
// eligibility never opens a cold session's files.
func (s *Store) lastRetentionActivity(info *sessionInfo) time.Time {
	at := maxTime(info.tailWritten, info.runningObserved)
	s.segments.mu.RLock()
	for _, id := range s.segments.raw[info.dir] {
		if id.seal != 0 {
			at = maxTime(at, time.Unix(0, id.seal))
		}
	}
	s.segments.mu.RUnlock()
	return at
}

// dormant runs on the writer with no store locks, just like IsAlive.
// Provisional running protection must never refresh activity at boot.
func (s *Store) dormant(info *sessionInfo, alive bool) bool {
	if !alive || !s.runnersKnown || s.opts.IsRunning == nil {
		return false
	}
	if s.opts.IsRunning(info.session) {
		info.runningObserved = s.opts.Now()
		return false
	}
	at := s.lastRetentionActivity(info)
	return !at.IsZero() && !s.opts.Now().Before(at.Add(dormancyGrace))
}

// dormantSealCovered validates every RAW identity against END-state boundaries.
// recoverTail replays only from the newest complete header, whose snapshot has
// no retained identities. Its ledger alone cannot cover older RAW segments.
//
// Capture emit assigns non-keyed identities from rec plus Ordinal, which
// Covered ignores (wsagent/audit_capture.go). RAW persists ID, not rec; keyed
// identities cannot reconstruct that yielding position and fail conservatively.
//
// This cold-path scan runs once per candidate key, with one bounded line in
// memory and at most the RAW bytes freeze would read. Deferrals are cached by
// retentionState; loaded and cold rings use the same authority.
func (s *Store) dormantSealCovered(info *sessionInfo, r *ring) error {
	if s.opts.dormantSealScan != nil {
		s.opts.dormantSealScan()
	}
	entries, _ := s.segments.snapshot(info.dir)
	sort.Slice(entries, func(i, j int) bool { return entries[i].id.seq < entries[j].id.seq })
	for _, seg := range entries {
		if !seg.raw {
			continue
		}
		if err := s.dormantSegmentCovered(seg, r); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) dormantSegmentCovered(seg retainedSegment, r *ring) error {
	f, err := openSegmentReader(filepath.Join(s.opts.Root, seg.id.dir, segmentName(seg.id.seq)))
	if err != nil {
		return err
	}
	defer closeFile(f)
	check := func() error {
		wsstate.CountFileIO("stat")
		st, err := f.Stat()
		if err != nil {
			return err
		}
		// An unsealed tail retains its recovery mtime in inventory while
		// appends grow it; only sealed generation stamps must match exactly.
		if st.Size() != seg.rawSize || (seg.sealed && seg.id.seal != 0 && st.ModTime().UnixNano() != seg.id.seal) {
			return errors.New("RAW segment changed since inventory")
		}
		return nil
	}
	if err := check(); err != nil {
		return err
	}
	err = scanLines(context.Background(), retentionReader{f}, s.readLineBound(), func(raw []byte, _ int64) (bool, error) {
		var ln struct {
			T  string            `json:"t"`
			ID *wsaudit.SourceID `json:"id"`
		}
		if err := json.Unmarshal(raw, &ln); err != nil {
			return false, err
		}
		if ln.T == lineEvent && ln.ID != nil {
			id := *ln.ID
			if id.Key != "" || !id.Covered(r.led.bounds[id.Source]) {
				return false, errDormantUncovered
			}
		}
		return true, nil
	})
	if err != nil {
		return err
	}
	return check()
}

// freezeAlive lifts protection only after retentionState validated the dormant
// seal gate. Direct freeze callers cannot bypass coverage validation.
func (s *Store) freezeAlive(info *sessionInfo) bool {
	alive := s.alive(info)
	m := info.retentionMetadata
	return alive && (m == nil || !m.key.dormant || !m.state.dormant || m.key != s.retentionKey(info, alive))
}
