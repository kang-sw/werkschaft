package wsauditstore

import "context"

// HistoryUnknown is exposed instead of inferring loss from a RAW gap when an
// old index rewrite removed the generation's freeze coverage. Names alone
// cannot prove that a surviving archive belongs to this RAW generation.
func historyCoverageUnknown(entries []retainedSegment, h *historyEvidence) bool {
	if h == nil || h.Revision != 0 || h.Cut {
		return false
	}
	var raw []segment
	present := map[uint64]bool{}
	for _, seg := range rawSegments(entries) {
		raw = append(raw, segment{seq: seg.id.seq})
		present[seg.id.seq] = true
	}
	if !historyHasGap(raw, h) {
		return false
	}
	for _, seg := range entries {
		if seg.archiveName != "" && !present[seg.id.seq] && seg.id.seq <= raw[len(raw)-1].seq && !historyCovers(h, seg.id.seq) {
			return true
		}
	}
	return false
}

const MetaHistoryUnknown = "history_unknown"

type archiveProof struct {
	seq        uint64
	generation string
}

// Explicit archive inspection may memoize generation-matching coverage, never
// an archived source ledger. Publication is writer-owned and RAM-only: cold
// reads create no files or index checkpoints. The next normal writer action
// can persist this evidence through the existing header/index path.
//
// Publication advances info.gen, which rejects every other reader and page of
// the old history. The publishing read alone moves fence past its own change
// and restates page's history from what it learned, so it need not scan again.
func (s *Store) memoReadCoverage(ctx context.Context, info *sessionInfo, entries []retainedSegment, fence *pageFence, h *historyEvidence, proofs []archiveProof, page *EventPage, cut bool, stats *ReadStats) error {
	if len(proofs) == 0 || !historyCoverageUnknown(entries, h) {
		return nil
	}
	next := cloneHistory(h)
	changed := false
	for _, proof := range proofs {
		if proof.generation != h.Generation || historyCovers(next, proof.seq) {
			continue
		}
		if err := next.freeze(proof.seq); err != nil {
			return nil
		}
		changed = true
	}
	if !changed {
		return nil
	}
	var adopted *pageFence
	waitStart := stats.waitStart()
	_, err := s.call(ctx, job{kind: jobReadHistory, fn: func() {
		sessionRev, _ := s.segments.sessionFence(info.dir)
		if info.gen.Load() != fence.gen || info.busy.Load() != 0 || sessionRev != fence.inventory || info.view.Load() != fence.ring {
			return
		}
		s.mu.Lock()
		current := s.sessions[info.dir] == info
		s.mu.Unlock()
		if !current {
			return
		}
		own := *fence
		end := info.changing()
		info.history.Store(next)
		info.historyKnown.Store(true)
		if r := fence.ring; r != nil {
			var segs []segment
			for _, seg := range rawSegments(entries) {
				segs = append(segs, segment{seq: seg.id.seq})
			}
			r.restoreHistory(segs, next)
			r.view.Lock()
			// A ring that moved since the scan keeps the scan's revision: the
			// page is still consistent, but not cacheable as the current one.
			same := r.revision == fence.revision
			r.invalidateView()
			if same {
				own.revision = r.revision
			}
			cut = r.cut
			r.view.Unlock()
		} else {
			cut = cut || next.Cut
		}
		end()
		own.gen = info.gen.Load()
		adopted = &own
	}})
	stats.waited(waitStart)
	if err != nil {
		return err // the job may still be running: nothing it writes is read
	}
	if adopted != nil {
		*fence = *adopted
		page.HistoryUnknown = historyCoverageUnknown(entries, next)
		page.Cut = cut && !page.HistoryUnknown
	}
	return nil
}
