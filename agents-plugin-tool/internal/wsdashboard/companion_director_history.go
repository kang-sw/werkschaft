package wsdashboard

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

type companionDirectorHistoryEntry struct {
	at                            time.Time
	clip, section, overlay, pop   string
	scenario, gesture, expression string
}

// Transient, Director-only history bounds both memory and prompt work.
type companionDirectorHistory struct {
	mu          sync.Mutex
	packID, rev string
	entries     [8]companionDirectorHistoryEntry
	next, count int
}

func (h *companionDirectorHistory) resolveLocked(cat *companionDirectorCatalog) {
	if h.packID != cat.PackID || h.rev != cat.Rev {
		h.packID, h.rev = cat.PackID, cat.Rev
		h.entries = [8]companionDirectorHistoryEntry{}
		h.next, h.count = 0, 0
	}
}

func (h *companionDirectorHistory) record(cat *companionDirectorCatalog, cmd CompanionCommand, at time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.resolveLocked(cat)
	e := companionDirectorHistoryEntry{
		at: at, clip: cmd.Clip, section: cmd.Section, overlay: cmd.Overlay,
		scenario: cmd.Scenario, gesture: cmd.Gesture, expression: cmd.Expression,
	}
	if cmd.Pop != nil {
		e.pop = cmd.Pop.ID
	}
	h.entries[h.next] = e
	h.next = (h.next + 1) % len(h.entries)
	h.count = min(h.count+1, len(h.entries))
}

func (h *companionDirectorHistory) recent(cat *companionDirectorCatalog, now time.Time) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.resolveLocked(cat)
	var items []string
	for i := 0; i < h.count; i++ {
		e := h.entries[(h.next-1-i+len(h.entries))%len(h.entries)]
		var fields []string
		for _, field := range []struct{ name, value string }{
			{"clip", e.clip}, {"section", e.section}, {"overlay", e.overlay}, {"pop", e.pop},
			{"scenario", e.scenario}, {"gesture", e.gesture}, {"expression", e.expression},
		} {
			if field.value != "" {
				fields = append(fields, field.name+":"+field.value)
			}
		}
		// A speech-only command is retained but has no repeatable visual ID.
		if len(fields) > 0 {
			items = append(items, fmt.Sprintf("%s %ds ago", strings.Join(fields, " "), max(0, int(now.Sub(e.at)/time.Second))))
		}
	}
	if len(items) == 0 {
		return ""
	}
	return "recent: " + strings.Join(items, "; ")
}
