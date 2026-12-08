package wsauditstore

func (r *ring) historySnapshot() *historyEvidence {
	r.view.RLock()
	defer r.view.RUnlock()
	h := cloneHistory(r.history)
	if h != nil {
		h.Cut = r.cut
	}
	return h
}

func (r *ring) headerHistory() (*historyEvidence, error) {
	r.view.Lock()
	defer r.view.Unlock()
	if r.history == nil {
		generation, err := historyGeneration()
		if err != nil {
			return nil, err
		}
		r.history = &historyEvidence{Generation: generation}
	}
	h := cloneHistory(r.history)
	h.Cut = r.cut
	if h.Window != nil {
		seq := r.windowSeq
		h.Window = &seq
	}
	return h, nil
}

func (r *ring) seedHistory(h *historyEvidence) {
	if h == nil || h.Generation == "" {
		return
	}
	r.view.Lock()
	defer r.view.Unlock()
	if r.history != nil && r.history.Generation != h.Generation {
		return
	}
	if r.history == nil || h.Revision >= r.history.Revision {
		r.history = cloneHistory(h)
	}
	r.historyAnchored = true
	if h.Window != nil {
		r.windowSeq = max(r.windowSeq, *h.Window)
	}
}

// restoreHistory uses all listed RAW sequences even for a partially replayed
// tail. Sequence gaps covered by a freeze are not losses. Index metadata is
// admitted only by a generation token from a retained RAW header.
func (r *ring) restoreHistory(segs []segment, indexed *historyEvidence) {
	r.view.Lock()
	defer r.view.Unlock()
	if r.history != nil && indexed != nil && indexed.Generation == r.history.Generation && indexed.Revision >= r.history.Revision {
		r.history = cloneHistory(indexed)
	}
	h := r.history
	r.cut = historyHasGap(segs, h) || (h != nil && h.Cut)
	r.archived = h != nil && len(h.Frozen) > 0
	if h != nil && h.Window != nil {
		r.windowSeq = max(r.windowSeq, *h.Window)
	}
}
