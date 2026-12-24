package holderhub

// HolderSuperseded reports whether holder id currently belongs to a Core
// generation that the retirement worker treats as superseded: a drain-only
// namespace, or a binary hash that differs from the Core manager's expected
// executable hash (the same predicate as the Core retirement candidate scan).
// Unknown ids, non-Core generations, a nil Core manager and an unavailable
// expected hash all report false, so callers stay inert when unsure.
//
// The expected hash comes from Manager.ExpectedExecutable, which is
// identityOnce-cached; it is read before taking Hub.mu, so no file I/O ever
// runs under the Hub lock and steady-state calls perform none at all.
func (h *Hub) HolderSuperseded(id string) bool {
	var expected string
	if h.opts.Core != nil {
		if identity, err := h.opts.Core.ExpectedExecutable(); err == nil {
			expected = identity.Hash
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.entries[id]
	if e == nil || e.generation == nil {
		return false
	}
	g := e.generation
	if g.record.Kind != "core" || h.generations[g.record.ID] != g {
		return false
	}
	if h.drainOnly[g.record.ID] {
		return true
	}
	return expected != "" && g.record.BinaryHash != "" && g.record.BinaryHash != expected
}
