package mcp

import (
	"slices"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// recordWhiteboardEffects is a best-effort projection, never a second board
// transaction. Call only with evidence that this call's board intent committed,
// after releasing its locks. A crash here or append failure loses this entry;
// reads/recovery never replay it and the board remains the source of truth.
func (s *Server) recordWhiteboardEffects(key string, effects []wswhiteboard.Effect) {
	if len(effects) == 0 {
		return // semantic no-op/render-only, independent of tool summaries
	}
	dir, ok := s.liveSessionDir(key)
	if !ok {
		return // unchanged dashboard-enabled and top-level-lead policy
	}
	entry := boardEffectsEntry(key, effects)
	var appended bool
	if ls := s.live.existing(key); ls != nil {
		release, ownerErr := s.lockLiveRingOwner(key, ls.dir, ls.slot)
		ls.mu.Lock()
		ring := ls.state.FlushTools()
		if len(ring) > 0 {
			ls.dirty = true
			ls.scheduleLocked(currentLiveSeams().debounce)
		}
		ls.ringMu.Lock()
		ls.mu.Unlock()
		appended = s.appendSessionRingOwned(key, ls, append(ring, entry), ownerErr == nil)
		ls.ringMu.Unlock()
		if release != nil {
			release()
		}
	} else {
		_, appended = s.appendHostedRing(key, dir, []wslive.RingEntry{entry})
	}
	s.debugEvent("whiteboard.conversation_projection", map[string]any{"appended": appended})
}

func boardEffectsEntry(key string, effects []wswhiteboard.Effect) wslive.RingEntry {
	effects = slices.Clone(effects)
	for i := range effects {
		e := &effects[i]
		e.Topic = wslive.ScrubSessionKeys(e.Topic, key)
		e.ForPanel = wslive.ScrubSessionKeys(e.ForPanel, key)
		e.Before = wslive.ScrubSessionKeys(e.Before, key)
		e.After = wslive.ScrubSessionKeys(e.After, key)
	}
	entry, _ := wslive.NewWhiteboardEffects(effects)
	return entry
}
