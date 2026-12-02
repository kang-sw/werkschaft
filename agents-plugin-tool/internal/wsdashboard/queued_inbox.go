package wsdashboard

import "github.com/kang-sw/devenv/internal/wsinbox"

// QueuedInboxState is process-local delivery evidence; it has no wire or
// recovery representation. IDs belong to exact unsent inbox entries.
type QueuedInboxState struct {
	IDs                          []string
	HasQueued, Draining, Running bool
	Epoch                        uint64
}

func (s QueuedInboxState) Pending() bool {
	return s.HasQueued || s.Draining || s.Running || len(s.IDs) > 0
}

func queuedInboxState(host AgentHost, id string) QueuedInboxState {
	if h, ok := host.(interface{ QueuedInboxState(string) QueuedInboxState }); ok {
		return h.QueuedInboxState(id)
	}
	return QueuedInboxState{}
}

func queuedInboxMarks(drained, held []wsinbox.Record, state QueuedInboxState, through ...int64) ([]wsinbox.Record, []wsinbox.Record) {
	if !state.Pending() {
		return drained, held
	}
	// Without identity only the prefix covered by a confirmed watermark is
	// safe. Never guess delivery for the trailing ambiguous window.
	ambiguous := state.Draining || (state.HasQueued && len(state.IDs) == 0)
	var watermark int64
	if len(through) > 0 {
		watermark = through[0]
	}
	ids := make(map[string]bool, len(state.IDs))
	for _, id := range state.IDs {
		ids[id] = true
	}
	delivered := make([]wsinbox.Record, 0, len(drained))
	waiting := append([]wsinbox.Record(nil), held...)
	for _, record := range drained {
		if ids[record.ID()] {
			waiting = append(waiting, record)
		} else if !ambiguous || inboxRecordBefore(record, watermark) {
			delivered = append(delivered, record)
		}
	}
	return delivered, waiting
}

// inboxRecordBefore requires evidence for every chip; unknown times stay hidden.
func inboxRecordBefore(record wsinbox.Record, through int64) bool {
	if through <= 0 || len(record.Entry.Chips) == 0 {
		return false
	}
	for _, chip := range record.Entry.Chips {
		at := chip.SentAt
		if at == 0 {
			at = record.Entry.SentAt
		}
		if at <= 0 || at >= through {
			return false
		}
	}
	return true
}
