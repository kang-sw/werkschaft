package wsagent

// choiceCacheContext keeps slot changes from reusing a harness's outer cache.
// It contains only in-memory registry state and resolved homes, with no I/O.
type choiceCacheContext struct {
	home     string
	slot     string
	revision uint64
}

func (s *Support) choiceContext(harness string, backend Backend) choiceCacheContext {
	var key choiceCacheContext
	if slots := s.opts.Runner.opts.AccountSlots; slots != nil {
		key.slot, key.revision = slots.ActiveSlotState(harness)
	}
	switch b := backend.(type) {
	case AgyBackend:
		key.home = b.choicesSlotHome()
	case CodexBackend:
		key.home = b.resolvedCodexHome()
	case PiRPCBackend:
		key.home = b.resolvedPiHome()
	}
	return key
}
