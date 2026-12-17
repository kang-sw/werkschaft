package wsagent

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wslive"
)

const degenerationAbortedError = "degeneration_aborted"

// degenerationToolStarted reports whether a tool_execution_start was observed
// during the current logical Pi agent run. It is safe to call from the actor
// goroutine after disposal or settlement; the latch clears only when a real
// agent_start begins the next run.
func (m *pirpcMapper) degenerationToolStarted() bool {
	return m.degenerationTool.Load()
}

// resetDegenerationSegmentsLocked clears the per-segment counters at a model
// step/tool/turn boundary while no trip is latched. A latched trip disarms
// these resets until the next real agent_start.
func (m *pirpcMapper) resetDegenerationSegmentsLocked() {
	if m.degeneration != nil {
		return
	}
	m.textDegeneration.Reset()
	m.thinkingDegeneration.Reset()
}

func (m *pirpcMapper) resetDegenerationForAgentStartLocked() {
	if m.degeneration != nil && !m.degenerationSettled {
		// The previous run has not truly settled; keep the trip latched and
		// keep the tool-execution latch visible to the actor.
		return
	}
	m.degeneration = nil
	m.degenerationSettled = false
	m.textDegeneration.Reset()
	m.thinkingDegeneration.Reset()
	m.degenerationTool.Store(false)
}

// degenerationMarkerSourceLocked gives the marker a deterministic reply Source
// that follows the message_end identity scheme so reattach seeding understands
// it. A live marker on a fresh mapper for the same SDK session must not collide
// with an already-persisted reply identity, so it advances the message sequence
// until the source is unused.
func (m *pirpcMapper) degenerationMarkerSourceLocked() string {
	source := fmt.Sprintf("pi-rpc/%s/%d/%d", m.sessionID, m.turnSeq, m.msgSeq)
	if m.lineReplaying {
		return source
	}
	if m.persisted == nil {
		m.persisted = map[string]bool{}
	}
	for m.persisted[source] {
		m.msgSeq++
		source = fmt.Sprintf("pi-rpc/%s/%d/%d", m.sessionID, m.turnSeq, m.msgSeq)
	}
	m.persisted[source] = true
	return source
}

func (m *pirpcMapper) tripDegenerationLocked(trip *degenerationTrip) []Event {
	if m.degeneration != nil {
		return nil
	}
	m.degeneration = trip
	m.degenerationSettled = false
	m.replyBuf.Reset()
	source := m.degenerationMarkerSourceLocked()
	// The trip itself stays off the serialized event surface; the actor reads
	// Event.degeneration. The final marker replaces any outstanding partial
	// reply in wslive, including when the trip happened in thinking.
	// Deliver the final truncation marker before the trip event so an actor
	// that reacts to the trip can never escalate teardown ahead of the marker
	// entering the ring/live state.
	return []Event{
		{Live: &wslive.Event{Kind: wslive.KindReply, Text: degenerationMarker, Final: true, Source: source}},
		{degeneration: trip},
	}
}

// degenerationAuditTrip emits the independent audit marker once per run. The
// failed output and sample never enter the audit record; only the shared
// marker does.
func (a *pirpcAudit) degenerationAuditTrip(at time.Time, trip *degenerationTrip) []auditEvent {
	if a.degeneration != nil {
		return nil
	}
	a.degeneration = trip
	a.degenerationSettled = false
	ev := a.env(wsaudit.KindSystem, at)
	ev.Subkind = degenerationAbortedError
	ev.Out = degenerationMarker
	return slotted([]wsaudit.Envelope{ev})
}

func (a *pirpcAudit) resetDegenerationSegments() {
	if a.degeneration != nil {
		return
	}
	a.textDegeneration.Reset()
	a.thinkingDegeneration.Reset()
}

func (a *pirpcAudit) resetDegenerationForAgentStart() {
	if a.degeneration != nil && !a.degenerationSettled {
		return
	}
	a.degeneration = nil
	a.degenerationSettled = false
	a.textDegeneration.Reset()
	a.thinkingDegeneration.Reset()
}

func (a *pirpcAudit) mapMessageUpdate(raw json.RawMessage, at time.Time) (bool, []auditEvent, []auditEvent) {
	var delta struct {
		Type  string `json:"type"`
		Delta string `json:"delta"`
	}
	if json.Unmarshal(raw, &delta) != nil {
		return true, nil, nil
	}
	if a.degeneration != nil {
		return true, nil, nil
	}
	switch delta.Type {
	case "text_delta":
		if delta.Delta != "" {
			if trip := a.textDegeneration.Feed(delta.Delta); trip != nil {
				return true, nil, a.degenerationAuditTrip(at, trip)
			}
		}
	case "thinking_delta":
		if delta.Delta != "" {
			if trip := a.thinkingDegeneration.Feed(delta.Delta); trip != nil {
				return true, nil, a.degenerationAuditTrip(at, trip)
			}
		}
	}
	return true, nil, nil
}
