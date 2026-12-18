package wsagent

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wslive"
)

const degenerationAbortedError = "degeneration_aborted"

// pirpcMessageUpdate is the shared decoding shape for Pi's message_update
// assistantMessageEvent payload. Both the mapper and the independent audit
// adapter decode a line once and feed the same fields into their own
// degeneration segment state.
type pirpcMessageUpdate struct {
	Type    string          `json:"type"`
	Delta   string          `json:"delta"`
	Content string          `json:"content"`
	Reason  string          `json:"reason"`
	Error   json.RawMessage `json:"error"`
}

// degenerationSegments holds one adapter's own independent text/thinking
// segment state. The mapper and audit each own a value; they never share
// detector state, but use this helper so reset boundaries and the text_end
// fallback cannot drift between them. textSeen mirrors whether the current
// text segment already received text, matching the mapper's partial reply
// buffer.
type degenerationSegments struct {
	text     degenerationDetector
	thinking degenerationDetector
	textSeen bool
}

func (s *degenerationSegments) reset() {
	s.text.Reset()
	s.thinking.Reset()
	s.textSeen = false
}

// feed consumes one message_update event. It returns the text that belongs to
// the current text segment (a delta, or the text_end content fallback) and the
// first detector trip, if any. Empty updates do not alter the segment.
func (s *degenerationSegments) feed(typ, delta, content string) (string, *degenerationTrip) {
	if s.thinking.noProgressMax == 0 {
		s.thinking.noProgressMax = degenerationThinkingNoProgressMax
	}
	switch typ {
	case "text_delta":
		if delta == "" {
			return "", nil
		}
		s.textSeen = true
		return delta, s.text.Feed(delta)
	case "text_end":
		if !s.textSeen && content != "" {
			s.textSeen = true
			return content, s.text.Feed(content)
		}
	case "thinking_delta":
		if delta != "" {
			return "", s.thinking.Feed(delta)
		}
	}
	return "", nil
}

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
	m.segments.reset()
}

func (m *pirpcMapper) resetDegenerationForAgentStartLocked() {
	if m.degeneration != nil && !m.degenerationSettled {
		// The previous run has not truly settled; keep the trip latched and
		// keep the tool-execution latch visible to the actor.
		return
	}
	m.degeneration = nil
	m.degenerationSettled = false
	m.segments.reset()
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
	a.segments.reset()
}

func (a *pirpcAudit) resetDegenerationForAgentStart() {
	if a.degeneration != nil && !a.degenerationSettled {
		return
	}
	a.degeneration = nil
	a.degenerationSettled = false
	a.segments.reset()
}

func (a *pirpcAudit) mapMessageUpdate(raw json.RawMessage, at time.Time) (bool, []auditEvent, []auditEvent) {
	// A latched trip suppresses later deltas before decoding their payload.
	if a.degeneration != nil {
		return true, nil, nil
	}
	var delta pirpcMessageUpdate
	if json.Unmarshal(raw, &delta) != nil {
		return true, nil, nil
	}
	if _, trip := a.segments.feed(delta.Type, delta.Delta, delta.Content); trip != nil {
		return true, nil, a.degenerationAuditTrip(at, trip)
	}
	return true, nil, nil
}
