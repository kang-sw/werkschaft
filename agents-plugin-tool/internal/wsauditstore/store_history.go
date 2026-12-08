package wsauditstore

import (
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// sessionHistory is the stable internal handoff to bounded archive readers.
// ArchiveSegments counts logical retained archives across all generations;
// Generation/Cut/Window refer only to the current RAW generation. Known is
// false until RAW provenance has been validated. Revision is the inventory
// revision, not a cursor or a guarantee that event bodies are available.
type sessionHistory struct {
	CoverageUnknown bool
	ArchivedPrefix  bool
	ArchiveSegments int
	Revision        uint64
	Generation      string
	Cut             bool
	Known           bool
	WindowSeq       uint64
	WindowKnown     bool
}

// historyState is RAM-only and never takes info.mu (which spans writer I/O).
// A busy/changing snapshot reports unknown rather than combining generations.
func (s *Store) historyState(session string) sessionHistory {
	dir := sessionDirName(wsaudit.NormalizeID(session))
	s.mu.Lock()
	info := s.sessions[dir]
	var gen uint64
	hasRaw := false
	if info != nil {
		gen = info.gen.Load()
		hasRaw = info.bytes > 0
	}
	s.mu.Unlock()
	if info == nil {
		return sessionHistory{}
	}
	state := sessionHistory{}
	var history *historyEvidence
	entries, stateRevision := s.segments.snapshot(dir)
	state.Revision = stateRevision
	for _, seg := range entries {
		if seg.archiveName != "" {
			state.ArchiveSegments++
		}
	}
	state.ArchivedPrefix = state.ArchiveSegments > 0
	if r := info.view.Load(); r != nil {
		r.view.RLock()
		if r.history != nil {
			state.Generation = r.history.Generation
			history = cloneHistory(r.history)
		}
		state.Cut, state.Known = r.cut, !r.unloaded
		state.WindowSeq, state.WindowKnown = r.windowSeq, true
		r.view.RUnlock()
	} else if h := info.history.Load(); h != nil {
		history = h
		state.Generation, state.Cut, state.Known = h.Generation, h.Cut, info.historyKnown.Load()
		state.WindowSeq, state.WindowKnown = info.window()
	}
	if historyCoverageUnknown(entries, history) {
		state.CoverageUnknown = true
		state.Known, state.WindowKnown, state.Cut = false, false, false
	}
	if !hasRaw || !state.Known || info.busy.Load() != 0 || info.gen.Load() != gen {
		state.Known, state.WindowKnown = false, false
	}
	return state
}

func (s *Store) restoreHistory(info *sessionInfo, r *ring, segs []segment) {
	indexed := info.history.Load()
	r.restoreHistory(segs, indexed)
	s.restoreArchiveCoverage(r, info.dir, segs)
	h := r.historySnapshot()
	if h != nil && h.Pending != nil && validHistoryDrop(info.dir, h.Pending) {
		// Only a crashed last-copy deletion requires this on-demand probe. No
		// append, inventory scan or RAM accessor stats an archive.
		wsstate.CountFileIO("stat")
		_, err := os.Stat(filepath.Join(s.opts.ArchiveRoot, info.dir, h.Pending.Archive))
		if errors.Is(err, fs.ErrNotExist) {
			h.Cut = true
			r.restoreHistory(segs, h)
		}
	}
}

func (s *Store) recoverHistoryTail(info *sessionInfo, dir string) *ring {
	r := recoverTail(info.session, dir, info.history.Load())
	if r != nil {
		s.restoreHistory(info, r, r.segs)
	}
	return r
}

// historyRing obtains a transient tail for a cold writer operation. It never
// loads archive source watermarks and never publishes a resident ring.
func (s *Store) historyRing(info *sessionInfo) (*ring, func(), error) {
	if r := info.ring; r != nil {
		return r, func() {}, nil
	}
	r := s.recoverHistoryTail(info, filepath.Join(s.opts.Root, info.dir))
	if r == nil {
		return nil, func() {}, errors.New("cannot read RAW recovery history")
	}
	return r, r.retire, nil
}

func (s *Store) recordHistory(info *sessionInfo, r *ring, h *historyEvidence) error {
	h.Revision++
	old := info.history.Load()
	info.history.Store(h)
	if err := s.idx.record(info.indexEntry(), s.snapshot); err != nil {
		info.history.Store(old)
		return err
	}
	r.view.Lock()
	r.history = h
	r.view.Unlock()
	info.historyKnown.Store(true)
	return nil
}

// checkpointFreeze runs after archive rename and before RAW unlink. Failure
// leaves RAW authoritative. A legacy ring gets a generation-bearing snapshot
// first; no index record alone can identify a recreated RAW generation.
func (s *Store) checkpointFreeze(info *sessionInfo, seg retainedSegment) error {
	r, release, err := s.historyRing(info)
	if err != nil {
		return err
	}
	defer release()
	h := r.historySnapshot()
	if h == nil {
		h, err = r.headerHistory()
		if err != nil {
			return err
		}
	}
	if err := h.freeze(seg.id.seq); err != nil {
		return err
	}
	archived, err := s.archiveHistory(seg.id.dir, seg.archiveName)
	if err != nil {
		return err
	}
	if archived == nil {
		origin := historyOrigin{Seq: seg.id.seq, Seal: seg.id.seal}
		found := false
		for _, old := range h.Legacy {
			found = found || old == origin
		}
		if !found {
			h.Legacy = append(h.Legacy, origin)
		}
		if len(h.Legacy) > 24 {
			return errors.New("archive recovery metadata is fragmented")
		}
	}
	if !r.historyAnchored || archived == nil {
		r.view.Lock()
		r.history = cloneHistory(h)
		r.view.Unlock()
		r.forceRotate = true
		_, err := r.write(nil, s.limits.SegmentBytes(), math.MaxInt64, nil)
		if info.ring != nil {
			s.account(info)
		} else {
			s.segments.syncRaw(info.dir, info.session, r.segs)
			s.mu.Lock()
			s.total += r.bytes - info.bytes
			info.bytes = r.bytes
			s.mu.Unlock()
		}
		if err != nil {
			return err
		}
	}
	h.Pending = nil
	seq := r.windowSeq
	if seq != 0 {
		h.Window = &seq
	} else if window, known := info.window(); known {
		h.Window = &window
	}
	return s.recordHistory(info, r, h)
}

// checkpointHistoryDrop returns whether this deletion affects the current
// RAW generation. Older archived generations never taint its loss ledger.
func (s *Store) checkpointHistoryDrop(info *sessionInfo, seg retainedSegment) (bool, error) {
	if len(seg.archiveCopies) == 0 {
		return seg.raw, nil
	}
	if info.bytes == 0 {
		return false, nil
	}
	r, release, err := s.historyRing(info)
	if err != nil {
		return false, err
	}
	defer release()
	h := r.historySnapshot()
	if h == nil {
		return seg.raw, nil
	}
	archived, err := s.archiveHistory(info.dir, seg.archiveName)
	if err != nil {
		return false, err
	}
	current := seg.raw || (archived != nil && archived.Generation == h.Generation)
	for _, origin := range h.Legacy {
		current = current || origin == (historyOrigin{Seq: seg.id.seq, Seal: seg.id.seal})
	}
	if !current {
		return false, nil
	}
	h.Pending = &historyDrop{Seq: seg.id.seq, Archive: seg.archiveCopies[len(seg.archiveCopies)-1].name}
	return true, s.recordHistory(info, r, h)
}

func (s *Store) finishHistoryDrop(info *sessionInfo) {
	if r := info.ring; r != nil {
		r.view.Lock()
		r.invalidateView()
		r.cut = true
		r.view.Unlock()
		info.history.Store(r.historySnapshot())
	} else if h := cloneHistory(info.history.Load()); h != nil {
		h.Cut = true
		info.history.Store(h)
	}
}

func validHistoryDrop(dir string, drop *historyDrop) bool {
	seg, ok := parseArchive(dir, drop.Archive, 0)
	return ok && seg.id.seq == drop.Seq
}
