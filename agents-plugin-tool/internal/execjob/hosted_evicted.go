package execjob

const hostedEvictedCap = 512

// recordEvictedLocked retains a bounded FIFO of pruned IDs without disk I/O.
// Clear an earlier slot on ID reuse so it cannot erase a later eviction.
func (h *Hosted) recordEvictedLocked(id, owner string) {
	if h.evicted == nil {
		h.evicted = make(map[string]string)
	}
	for i, old := range h.evictedIDs {
		if old == id {
			h.evictedIDs[i] = ""
		}
	}
	delete(h.evicted, h.evictedIDs[h.evictedNext])
	h.evictedIDs[h.evictedNext] = id
	h.evicted[id] = owner
	h.evictedNext = (h.evictedNext + 1) % hostedEvictedCap
}
