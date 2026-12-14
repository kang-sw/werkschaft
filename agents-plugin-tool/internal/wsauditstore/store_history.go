package wsauditstore

import (
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"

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
	if s.opts.retentionRecover != nil {
		s.opts.retentionRecover()
	}
	r := recoverTail(info.session, dir, info.history.Load())
	if r != nil {
		s.restoreHistory(info, r, r.segs)
	}
	return r
}

func (s *Store) recoverHistoryTailMetadata(info *sessionInfo, dir string) *ring {
	if s.opts.retentionRecover != nil {
		s.opts.retentionRecover()
	}
	var r *ring
	if info.scanned {
		if segs := s.inventoryRawSegments(info.dir); len(segs) > 0 {
			var notExist bool
			r, notExist = recoverTailMetadataFromSegments(info.session, dir, segs, true, info.history.Load())
			if r == nil && notExist {
				r = recoverTailMetadata(info.session, dir, info.history.Load())
			}
		} else {
			r = recoverTailMetadata(info.session, dir, info.history.Load())
		}
	} else {
		r = recoverTailMetadata(info.session, dir, info.history.Load())
	}
	if r != nil {
		s.restoreHistory(info, r, r.segs)
	}
	return r
}

func (s *Store) inventoryRawSegments(dir string) []segment {
	entries, _ := s.segments.snapshot(dir)
	var segs []segment
	for _, entry := range entries {
		if !entry.raw {
			continue
		}
		segs = append(segs, segment{
			seq:      entry.id.seq,
			size:     entry.rawSize,
			modified: entry.sealTime(),
		})
	}
	sort.Slice(segs, func(i, j int) bool { return segs[i].seq < segs[j].seq })
	return segs
}

// historyRing obtains a transient tail for a cold writer operation. It never
// loads archive source watermarks and never publishes a resident ring.
func (s *Store) historyRing(info *sessionInfo) (*ring, func(), error) {
	if r := info.ring; r != nil {
		return r, func() {}, nil
	}
	dir := filepath.Join(s.opts.Root, info.dir)
	var r *ring
	if info.scanned {
		if segs := s.inventoryRawSegments(info.dir); len(segs) > 0 {
			r = recoverTailFromSegments(info.session, dir, segs, info.history.Load())
			if r != nil {
				s.restoreHistory(info, r, r.segs)
			}
		}
	}
	if r == nil {
		r = s.recoverHistoryTail(info, dir)
	}
	if r == nil {
		return nil, func() {}, errors.New("cannot read RAW recovery history")
	}
	return r, r.retire, nil
}

func (s *Store) recordHistory(info *sessionInfo, r *ring, h *historyEvidence) error {
	h.Revision++
	old := info.history.Load()
	oldWindow := info.windowStart.Load()
	info.history.Store(h)
	if h.Window != nil {
		if cur, known := info.window(); !known || *h.Window > cur {
			info.setWindow(*h.Window)
		}
	}
	if err := s.idx.record(info.indexEntry(), s.snapshot); err != nil {
		info.history.Store(old)
		info.windowStart.Store(oldWindow)
		return err
	}
	if r != nil {
		r.view.Lock()
		r.history = h
		r.view.Unlock()
	}
	info.historyKnown.Store(true)
	return nil
}

func (s *Store) cachedArchiveHistory(info *sessionInfo, seg retainedSegment) (*historyEvidence, error) {
	if entry, ok := info.cachedRawHeader(seg); ok {
		return cloneHistory(entry.history), nil
	}
	return s.archiveHistory(seg.id.dir, seg.archiveName)
}

func (s *Store) checkpointColdFreezeFast(info *sessionInfo, seg retainedSegment) (bool, error) {
	if info.ring != nil || !info.scanned || !info.historyKnown.Load() {
		return false, nil
	}
	h := cloneHistory(info.history.Load())
	// Require a previously checkpointed revision (> 0): memoReadCoverage can
	// set historyKnown with Revision == 0 without replaying the tail for
	// unseen compaction windows or recovering archive coverage on cuts.
	if h == nil || h.Generation == "" || h.Revision == 0 || h.Pending != nil {
		return false, nil
	}
	window, windowKnown := info.window()
	if !windowKnown {
		return false, nil
	}
	archivedEntry, ok := info.cachedRawHeader(seg)
	if !ok || archivedEntry.history == nil || archivedEntry.history.Generation != h.Generation {
		return false, nil
	}
	entries, _ := s.segments.snapshot(info.dir)
	var (
		rawSegs []segment
		newest  retainedSegment
	)
	for _, entry := range entries {
		if !entry.raw {
			continue
		}
		rawSegs = append(rawSegs, segment{
			seq:      entry.id.seq,
			size:     entry.rawSize,
			modified: entry.sealTime(),
		})
		if !newest.raw || entry.id.seq > newest.id.seq {
			newest = entry
		}
	}
	if !newest.raw || newest.id.seq <= seg.id.seq {
		return false, nil
	}
	newestEntry, ok := info.cachedRawHeader(newest)
	if !ok || newestEntry.history == nil || newestEntry.history.Generation != h.Generation || newestEntry.history.Revision > h.Revision {
		return false, nil
	}
	sort.Slice(rawSegs, func(i, j int) bool { return rawSegs[i].seq < rawSegs[j].seq })
	h.Cut = h.Cut || newestEntry.history.Cut || historyHasGap(rawSegs, h)
	if err := h.freeze(seg.id.seq); err != nil {
		return true, err
	}
	h.Pending = nil
	seq := window
	if h.Window != nil && *h.Window > seq {
		seq = *h.Window
	}
	if newestEntry.history.Window != nil && *newestEntry.history.Window > seq {
		seq = *newestEntry.history.Window
	}
	h.Window = &seq
	return true, s.recordHistory(info, nil, h)
}

// checkpointFreeze runs after archive rename and before RAW unlink. Failure
// leaves RAW authoritative. A legacy ring gets a generation-bearing snapshot
// first; no index record alone can identify a recreated RAW generation.
func (s *Store) checkpointFreeze(info *sessionInfo, seg retainedSegment) error {
	if handled, err := s.checkpointColdFreezeFast(info, seg); handled {
		return err
	}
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
	archived, err := s.cachedArchiveHistory(info, seg)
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
