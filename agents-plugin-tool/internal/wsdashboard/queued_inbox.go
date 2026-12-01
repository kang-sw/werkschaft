package wsdashboard

import "github.com/kang-sw/devenv/internal/wsinbox"

// QueuedInboxState is process-local delivery evidence; it has no wire or
// recovery representation. IDs belong to exact unsent inbox entries.
type QueuedInboxState struct {
	IDs                 []string
	HasQueued, Draining bool
}

func (s QueuedInboxState) Pending() bool { return s.HasQueued || s.Draining || len(s.IDs) > 0 }

func queuedInboxState(host AgentHost, id string) QueuedInboxState {
	if h, ok := host.(interface{ QueuedInboxState(string) QueuedInboxState }); ok {
		return h.QueuedInboxState(id)
	}
	return QueuedInboxState{}
}

func withQueuedInboxIdle(host AgentHost, id string, commit func()) {
	if h, ok := host.(interface{ WithQueuedInboxIdle(string, func()) bool }); ok {
		h.WithQueuedInboxIdle(id, commit)
	} else if !queuedInboxState(host, id).Pending() {
		commit()
	}
}

func queuedInboxMarks(drained, held []wsinbox.Record, state QueuedInboxState) ([]wsinbox.Record, []wsinbox.Record) {
	if !state.Pending() {
		return drained, held
	}
	// A restart has text but no process-local identity. Do not infer delivery
	// or assign held status to older identical answers. The queue still gates
	// the watermark; marks become available after actual delivery.
	if state.Draining || (state.HasQueued && len(state.IDs) == 0) {
		return nil, held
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
		} else {
			delivered = append(delivered, record)
		}
	}
	return delivered, waiting
}
