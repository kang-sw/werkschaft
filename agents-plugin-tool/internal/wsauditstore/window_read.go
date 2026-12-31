package wsauditstore

import (
	"context"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

// WindowReadLimits bounds stored encoded line bytes, not decoded body bytes.
// Nonpositive bounds are unlimited; Kinds empty selects every event kind.
type WindowReadLimits struct {
	Kinds      []wsaudit.Kind
	MaxRecords int
	MaxBytes   int64
}

type CompactionWindow struct {
	HistoryUnknown bool
	Available      bool
	Compaction     *wsaudit.Envelope
	Events         []wsaudit.Envelope
	Truncated      bool
	Cut            bool
	Archived       bool
	Lost           bool
}

type windowRecords struct {
	records    recordSelection
	compaction *recordRef
	start      uint64
	history    *historyEvidence
	lost       bool
	gap        bool
	covered    []segment
}

func (w *windowRecords) close() {
	w.records.clear()
	if w.compaction != nil {
		w.compaction.release()
		w.compaction = nil
	}
}
func (lim WindowReadLimits) matches(kind wsaudit.Kind) bool {
	if len(lim.Kinds) == 0 {
		return true
	}
	for _, k := range lim.Kinds {
		if k == kind {
			return true
		}
	}
	return false
}
func (w *windowRecords) accept(ref recordRef, summaryOnly bool) {
	if ref.entry.Kind == wsaudit.KindCompaction {
		w.records.clear()
		w.records.truncated = false
		if w.compaction != nil {
			w.compaction.release()
		}
		ref.retain()
		w.compaction = &ref
		w.start = ref.entry.segment
		w.lost = false
		return
	}
	if !summaryOnly && w.records.limits.matches(ref.entry.Kind) {
		w.records.add(ref)
	}
}

// CurrentWindow observes all previously accepted appends via the writer
// barrier, then selects offsets before decoding any envelope. Freeze/unload
// releases only the ring's handle reference, so a selected RAW snapshot lives
// independently of subsequent retention. Cold reads are generation-fenced.
func (s *Store) CurrentWindow(ctx context.Context, session string, lim WindowReadLimits) (CompactionWindow, error) {
	return s.currentWindow(ctx, session, lim, false, true)
}

// LatestCompaction never opens gzip. The latest cut is the first event in
// the protected RAW window, regardless of how much prior history is frozen.
func (s *Store) LatestCompaction(ctx context.Context, session string) (wsaudit.Envelope, bool, error) {
	w, err := s.currentWindow(ctx, session, WindowReadLimits{}, true, false)
	if err != nil {
		return wsaudit.Envelope{}, false, err
	}
	if w.Compaction == nil {
		return wsaudit.Envelope{}, false, nil
	}
	ev := *w.Compaction
	if w.HistoryUnknown {
		if ev.Meta == nil {
			ev.Meta = map[string]any{}
		}
		ev.Meta[MetaHistoryUnknown] = true
	}
	return ev, true, nil
}

func (s *Store) currentWindow(ctx context.Context, session string, lim WindowReadLimits, summaryOnly, allowArchive bool) (CompactionWindow, error) {
	if err := s.Flush(ctx); err != nil {
		return CompactionWindow{}, err
	}
	dir := sessionDirName(wsaudit.NormalizeID(session))
	wait := time.Millisecond
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return CompactionWindow{}, err
		}
		s.mu.Lock()
		info := s.sessions[dir]
		s.mu.Unlock()
		if info == nil {
			return CompactionWindow{}, nil
		}
		gen := info.gen.Load()
		entries, rev := s.segments.snapshot(dir)
		w := windowRecords{records: recordSelection{limits: lim}}
		stable := true
		cold := false
		archiveRead := false
		var err error
		if r := info.view.Load(); r != nil {
			err = w.loaded(r, summaryOnly)
			stable = !retrySegmentRead(err)
		} else {
			cold = true
			viewColdGap()
			if !info.scannedAtomic.Load() {
				if err := s.WaitInventory(ctx); err != nil {
					return CompactionWindow{}, err
				}
			}
			// Publication may race the earlier snapshot and readiness check.
			// Always capture cold entries after establishing inventory readiness.
			entries, rev = s.segments.snapshot(dir)
			err = w.cold(ctx, s, info, entries, summaryOnly)
			stable = coldCurrent(info, gen)
		}
		if stable && err == nil && allowArchive && w.compaction == nil && (w.start != 0 || len(rawSegments(entries)) == 0) {
			// A closed session may have frozen its latest window. Alive sessions
			// never need this branch unless storage has already lost protection.
			if s.opts.IsAlive != nil && !s.opts.IsAlive(wsaudit.NormalizeID(session)) {
				archiveRead = true
				err = w.archived(ctx, s, info, entries, summaryOnly)
				stable = info.gen.Load() == gen && s.InventoryRevision() == rev
			}
		}
		if allowArchive && err == nil && !archiveRead && len(rawSegments(entries)) == 0 && len(entries) > 0 {
			err = ErrUnavailable
		}
		var out CompactionWindow
		if stable && err == nil {
			unknown := historyCoverageUnknown(entries, w.history)
			out = CompactionWindow{HistoryUnknown: unknown, Available: true, Cut: w.start != 0, Truncated: w.records.truncated, Lost: w.lost || (!unknown && w.gap)}
			refs := w.records.list()
			if w.compaction != nil {
				refs = append(append([]recordRef(nil), refs...), *w.compaction)
			}
			var events []wsaudit.Envelope
			events, err = s.decodeRefs(ctx, refs, nil, nil)
			if err == nil {
				for _, ref := range refs {
					out.Archived = out.Archived || ref.origin.Archived
				}
				if w.compaction != nil {
					ev := events[len(events)-1]
					out.Compaction = &ev
					events = events[:len(events)-1]
				}
				out.Events = events
			}
		}
		if cold {
			stable = stable && coldCurrent(info, gen)
		}
		if archiveRead {
			stable = stable && info.gen.Load() == gen && info.busy.Load() == 0 && s.InventoryRevision() == rev
		}
		missingCut := w.start != 0 && w.compaction == nil
		w.close()
		stable = stable && !retrySegmentRead(err)
		if stable {
			if err != nil {
				return CompactionWindow{}, unavailable(err)
			}
			if missingCut && !out.HistoryUnknown {
				out.Lost = true
			}
			return out, nil
		}
		if err := s.waitReadRetry(ctx, session, attempt, wait, err); err != nil {
			return CompactionWindow{}, err
		}
		wait = min(2*wait, 64*time.Millisecond)
	}
}

func (w *windowRecords) loaded(r *ring, summaryOnly bool) error {
	r.view.RLock()
	defer r.view.RUnlock()
	if r.unloaded {
		return errRingUnloaded
	}
	w.start = r.windowSeq
	w.history = cloneHistory(r.history)
	cut := -1
	for i := len(r.events) - 1; i >= 0; i-- {
		if r.events[i].Kind == wsaudit.KindCompaction {
			cut = i
			break
		}
	}
	if cut >= 0 {
		e := r.events[cut]
		rd := r.readers[e.segment]
		if rd == nil {
			return errRingUnloaded
		}
		ref := recordRef{entry: e, reader: rd}
		ref.retain()
		w.compaction = &ref
	}
	// Walk metadata newest-first and stop at the first binding bound. Bodies
	// of older records are never read, even when one body alone exceeds it.
	var newest []recordRef
	var bytes int64
	for i := len(r.events) - 1; !summaryOnly && i > cut; i-- {
		e := r.events[i]
		if w.start != 0 && e.segment < w.start {
			break
		}
		if !w.records.limits.matches(e.Kind) {
			continue
		}
		if (w.records.limits.MaxRecords > 0 && len(newest) >= w.records.limits.MaxRecords) || (w.records.limits.MaxBytes > 0 && bytes+int64(e.size) > w.records.limits.MaxBytes) {
			w.records.truncated = true
			break
		}
		rd := r.readers[e.segment]
		if rd == nil {
			for _, ref := range newest {
				ref.release()
			}
			return errRingUnloaded
		}
		ref := recordRef{entry: e, reader: rd}
		ref.retain()
		newest = append(newest, ref)
		bytes += int64(e.size)
	}
	for i, j := 0, len(newest)-1; i < j; i, j = i+1, j-1 {
		newest[i], newest[j] = newest[j], newest[i]
	}
	w.records.useList(newest)
	w.records.bytes = bytes
	w.lost = r.windowLost
	w.gap = windowGap(r.segs, w.start)
	return nil
}

func windowGap(segs []segment, start uint64) bool {
	// Read only seq: the writer updates segment sizes and counts outside view.
	next := max(uint64(1), start)
	for i := range segs {
		seq := segs[i].seq
		if seq < next {
			continue
		}
		if seq != next {
			return true
		}
		next = seq + 1
	}
	return false
}

func (w *windowRecords) cold(ctx context.Context, s *Store, info *sessionInfo, entries []retainedSegment, summaryOnly bool) error {
	raw := rawSegments(entries)
	start, known := info.window()
	if !info.historyKnown.Load() {
		known = false
	}
	if known {
		w.start = start
	}
	segs := append([]segment(nil), w.covered...)
	for _, seg := range raw {
		segs = append(segs, segment{seq: seg.id.seq})
		if known && start != 0 && seg.id.seq < start {
			continue
		}
		err := s.inspectRaw(ctx, info.dir, seg, func(m readMetadata, ref recordRef) (bool, error) {
			if m.State != nil {
				w.lost = m.State.WindowLost
			}
			if m.State != nil && m.State.History != nil {
				w.history = cloneHistory(m.State.History)
				indexed := info.history.Load()
				if indexed != nil && indexed.Generation == w.history.Generation && indexed.Revision >= w.history.Revision {
					w.history = cloneHistory(indexed)
				}
				if w.history.Window != nil {
					w.start = max(w.start, *w.history.Window)
				}
			}
			if m.T == lineEvent && m.Event != nil {
				w.accept(ref, summaryOnly)
			}
			if m.T == lineLoss {
				w.lost = true
			}
			return true, nil
		})
		if err != nil {
			return err
		}
	}
	sort.Slice(segs, func(i, j int) bool { return segs[i].seq < segs[j].seq })
	w.gap = windowGap(segs, w.start)
	return nil
}

func (w *windowRecords) archived(ctx context.Context, s *Store, info *sessionInfo, entries []retainedSegment, summaryOnly bool) error {
	h := cloneHistory(w.history)
	var archives []retainedSegment
	for _, seg := range entries {
		if !seg.raw && seg.archiveName != "" {
			archives = append(archives, seg)
		}
	}
	if len(archives) == 0 {
		return nil
	}
	// Establish provenance from the newest archive only when there is no RAW
	// generation. With RAW present, absence of validated history is unknown.
	if len(rawSegments(entries)) > 0 && h == nil {
		return nil
	}
	if h == nil {
		err := s.inspectArchive(ctx, archives[len(archives)-1], nil, func(m readMetadata, _ recordRef) (bool, error) {
			if m.State != nil {
				h = cloneHistory(m.State.History)
			}
			return false, nil
		})
		if err != nil {
			return err
		}
		if h == nil {
			return ErrUnavailable
		}
	}
	w.close()
	w.records.truncated = false
	w.start = 0
	w.lost = false
	w.history = h
	sort.Slice(archives, func(i, j int) bool { return archives[i].id.seq < archives[j].id.seq })
	for _, seg := range archives {
		if h.Window != nil && seg.id.seq < *h.Window {
			continue
		}
		include := false
		err := s.inspectArchive(ctx, seg, nil, func(m readMetadata, ref recordRef) (bool, error) {
			if m.T == lineHeader {
				include = m.State != nil && m.State.History != nil && m.State.History.Generation == h.Generation
				for _, origin := range h.Legacy {
					include = include || origin == (historyOrigin{Seq: seg.id.seq, Seal: seg.id.seal})
				}
				if include {
					w.covered = append(w.covered, segment{seq: seg.id.seq})
				}
				return include, nil
			}
			if m.T == lineEvent && m.Event != nil {
				w.accept(ref, summaryOnly)
			}
			if m.T == lineLoss {
				w.lost = true
			}
			return true, nil
		})
		if err != nil {
			return err
		}
	}
	// RAW follows the frozen prefix; its header may carry a newer cut.
	return w.cold(ctx, s, info, entries, summaryOnly)
}
