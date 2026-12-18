package wsagent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func degenerationLine(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func degenerationUpdate(t *testing.T, typ, text string) []byte {
	t.Helper()
	field := "delta"
	if typ == "text_end" {
		field = "content"
	}
	return degenerationLine(t, map[string]any{
		"type":                  "message_update",
		"assistantMessageEvent": map[string]any{"type": typ, field: text},
	})
}

func degenerationTrips(events []Event) []*degenerationTrip {
	var trips []*degenerationTrip
	for _, ev := range events {
		if ev.degeneration != nil {
			trips = append(trips, ev.degeneration)
		}
	}
	return trips
}

func degenerationAssertTrip(t *testing.T, events []Event) *degenerationTrip {
	t.Helper()
	if len(events) != 2 || events[0].Live == nil || events[0].Live.Kind != wslive.KindReply ||
		!events[0].Live.Final || events[0].Live.Text != degenerationMarker || events[0].Live.Source == "" ||
		events[1].degeneration == nil {
		t.Fatalf("want marker before one trip, got %+v", events)
	}
	return events[1].degeneration
}

func TestPiRPCDegenerationTextThinkingAndFallback(t *testing.T) {
	for _, typ := range []string{"text_delta", "thinking_delta", "text_end"} {
		t.Run(typ, func(t *testing.T) {
			m := newPiRPCMapper("degeneration", "", true)
			m.mapLine([]byte(`{"type":"agent_start"}`), nopReplies{})
			m.mapLine([]byte(`{"type":"message_start","message":{"role":"assistant"}}`), nopReplies{})
			trip := degenerationAssertTrip(t, m.mapLine(degenerationUpdate(t, typ, degenerationExactShortRepeat("و")), nopReplies{}))
			if trip.signal != "repetition" || trip.bytes != degenerationShortRepeatMinMatch+len("و") || m.replyBuf.Len() != 0 || m.degenerationToolStarted() {
				t.Fatalf("bad trip/buffer/tool latch: %+v, buffer=%d, tool=%t", trip, m.replyBuf.Len(), m.degenerationToolStarted())
			}
			degenerationCheckSample(t, trip.sample)
		})
	}
}

func TestPiRPCDegenerationSeparateTextAndThinkingCounters(t *testing.T) {
	m := newPiRPCMapper("separate", "", true)
	prefix := strings.Repeat("ab", degenerationShortRepeatMinMatch/2)
	for _, typ := range []string{"text_delta", "thinking_delta"} {
		if events := m.mapLine(degenerationUpdate(t, typ, prefix), nopReplies{}); len(degenerationTrips(events)) != 0 {
			t.Fatalf("%s falsely combined counters", typ)
		}
	}
	trip := degenerationAssertTrip(t, m.mapLine(degenerationUpdate(t, "thinking_delta", "ab"), nopReplies{}))
	if trip.bytes != degenerationShortRepeatMinMatch+len("ab") {
		t.Fatalf("thinking threshold counted text bytes: %+v", trip)
	}
}

func degenerationResetBoundaries() map[string][]byte {
	return map[string][]byte{
		"tool_execution_start":      []byte(`{"type":"tool_execution_start","toolCallId":"call","toolName":"write"}`),
		"message_end":               []byte(`{"type":"message_end","message":{"role":"assistant","content":[]}}`),
		"non-assistant message_end": []byte(`{"type":"message_end","message":{"role":"user","content":"next"}}`),
		"malformed message_end":     []byte(`{"type":"message_end","message":null}`),
		"turn_end":                  []byte(`{"type":"turn_end"}`),
		"assistant message_start":   []byte(`{"type":"message_start","message":{"role":"assistant"}}`),
		"agent_start":               []byte(`{"type":"agent_start"}`),
	}
}

func TestPiRPCDegenerationResetsAtEverySegmentBoundary(t *testing.T) {
	for name, boundary := range degenerationResetBoundaries() {
		for _, typ := range []string{"text_delta", "thinking_delta"} {
			t.Run(name+"/"+typ, func(t *testing.T) {
				m := newPiRPCMapper("reset", "", true)
				prefix := strings.Repeat("ab", degenerationShortRepeatMinMatch/2)
				m.mapLine(degenerationUpdate(t, typ, prefix), nopReplies{})
				m.mapLine(boundary, nopReplies{})
				if typ == "thinking_delta" && m.segments.thinking.noProgressMax != degenerationThinkingNoProgressMax {
					t.Fatalf("boundary lost thinking cap: %d", m.segments.thinking.noProgressMax)
				}
				if events := m.mapLine(degenerationUpdate(t, typ, prefix), nopReplies{}); len(degenerationTrips(events)) != 0 {
					t.Fatalf("boundary did not reset %s", typ)
				}
				trip := degenerationAssertTrip(t, m.mapLine(degenerationUpdate(t, typ, "ab"), nopReplies{}))
				if trip.bytes != degenerationShortRepeatMinMatch+len("ab") {
					t.Fatalf("trip byte count includes previous segment: %+v", trip)
				}
			})
		}
	}
}

func TestPiRPCDegenerationTextEndFallbackFollowsSegmentState(t *testing.T) {
	m := newPiRPCMapper("fallback", "", true)
	m.mapLine(degenerationUpdate(t, "text_delta", ""), nopReplies{})
	degenerationAssertTrip(t, m.mapLine(degenerationUpdate(t, "text_end", degenerationExactShortRepeat("xy")), nopReplies{}))

	m = newPiRPCMapper("already-seen", "", true)
	m.mapLine(degenerationUpdate(t, "text_delta", "safe streamed text"), nopReplies{})
	if events := m.mapLine(degenerationUpdate(t, "text_end", degenerationExactShortRepeat("xy")), nopReplies{}); len(degenerationTrips(events)) != 0 {
		t.Fatal("text_end re-fed content after text_delta")
	}
	if got := m.replyBuf.String(); got != "safe streamed text" {
		t.Fatalf("text_end duplicated/replaced streamed reply: %q", got)
	}
	// A new assistant message makes text_end content eligible again.
	m.mapLine([]byte(`{"type":"message_start","message":{"role":"assistant"}}`), nopReplies{})
	degenerationAssertTrip(t, m.mapLine(degenerationUpdate(t, "text_end", degenerationExactShortRepeat("xy")), nopReplies{}))
}

func TestPiRPCDegenerationPerStreamNoProgressCaps(t *testing.T) {
	for _, tc := range []struct {
		typ string
		max int
	}{
		{typ: "text_delta", max: degenerationNoProgressMax},
		{typ: "thinking_delta", max: degenerationThinkingNoProgressMax},
		{typ: "text_end", max: degenerationNoProgressMax},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			payload := degenerationDistinct(tc.max)
			m := newPiRPCMapper("caps", "", true)
			m.mapLine([]byte(`{"type":"agent_start"}`), nopReplies{})
			m.mapLine([]byte(`{"type":"message_start","message":{"role":"assistant"}}`), nopReplies{})
			chunk := len(payload)
			if tc.typ != "text_end" {
				chunk = 32749 // Adapter coverage is deliberately larger than detector byte-split coverage.
			}
			var trip *degenerationTrip
			for start := 0; start < len(payload); start += chunk {
				end := min(start+chunk, len(payload))
				events := m.mapLine(degenerationUpdate(t, tc.typ, payload[start:end]), nopReplies{})
				if got := degenerationTrips(events); len(got) > 0 {
					trip = got[0]
					break
				}
			}
			if trip == nil || trip.signal != degenerationSignalNoProgress || trip.bytes != tc.max {
				t.Fatalf("cap trip=%+v, want %s at %d", trip, degenerationSignalNoProgress, tc.max)
			}
		})
	}
}

func TestPiRPCDegenerationToolArgumentsAreNotOutput(t *testing.T) {
	m := newPiRPCMapper("args", "", true)
	large := strings.Repeat("</parameter>", 10*1024)
	for _, value := range []any{
		map[string]any{"type": "tool_execution_start", "toolCallId": "write", "toolName": "write", "args": map[string]string{"content": large}},
		map[string]any{"type": "message_update", "assistantMessageEvent": map[string]string{"type": "toolcall_delta", "delta": large}},
		map[string]any{"type": "tool_execution_update", "toolCallId": "write", "result": large},
		map[string]any{"type": "tool_execution_end", "toolCallId": "write", "toolName": "write", "result": large},
	} {
		if events := m.mapLine(degenerationLine(t, value), nopReplies{}); len(degenerationTrips(events)) != 0 {
			t.Fatalf("tool args/results tripped detector: %+v", events)
		}
	}
	if !m.degenerationToolStarted() {
		t.Fatal("tool start was not latched")
	}
}

func degenerationPostTripLines(t *testing.T, failed string) [][]byte {
	t.Helper()
	return [][]byte{
		degenerationUpdate(t, "text_delta", failed),
		degenerationUpdate(t, "thinking_delta", failed),
		degenerationUpdate(t, "text_end", failed),
		degenerationLine(t, map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "error", "error": map[string]string{"errorMessage": failed}, "reason": "error"}}),
		degenerationLine(t, map[string]any{"type": "auto_retry_start", "attempt": 1, "maxAttempts": 3, "errorMessage": failed}),
		degenerationLine(t, map[string]any{"type": "auto_retry_end", "attempt": 3, "finalError": failed}),
		degenerationLine(t, map[string]any{"type": "extension_ui_request", "method": "notify", "message": failed}),
		degenerationLine(t, map[string]any{"type": "message_end", "message": map[string]any{
			"role": "assistant", "stopReason": "aborted", "errorMessage": "Request aborted",
			"content": []map[string]string{{"type": "text", "text": failed}, {"type": "thinking", "thinking": failed}},
			"usage":   map[string]int{"input": 10, "output": 20},
		}}),
		degenerationLine(t, map[string]any{"type": "agent_end", "messages": []any{map[string]string{"role": "assistant", "errorMessage": failed}}}),
		[]byte(`{"type":"turn_end"}`),
		degenerationLine(t, map[string]string{"type": "future_event", "text": failed}),
		[]byte("malformed " + failed),
	}
}

func TestPiRPCDegenerationSuppressesOutputThroughSettlement(t *testing.T) {
	m := newPiRPCMapper("suppressed", "", true)
	m.mapLine([]byte(`{"type":"agent_start"}`), nopReplies{})
	m.abortIDs = map[string]struct{}{"daemon-abort": {}}
	failed := "FAILED_PAYLOAD_" + strings.Repeat("xy", 2048)
	initial := m.mapLine(degenerationUpdate(t, "text_delta", failed), nopReplies{})
	trip := degenerationAssertTrip(t, initial)
	for i, line := range degenerationPostTripLines(t, failed) {
		events := m.mapLine(line, nopReplies{})
		raw := string(degenerationLine(t, events))
		if strings.Contains(raw, "FAILED_PAYLOAD") || strings.Contains(raw, trip.sample) || len(degenerationTrips(events)) != 0 {
			t.Fatalf("post-trip line %d leaked output/sample or another trip: %s", i, raw)
		}
		for _, ev := range events {
			if ev.Live != nil && ev.Live.Kind == wslive.KindReply || ev.Retry != nil || ev.TurnReason == wslive.TurnAborted {
				t.Fatalf("unsafe post-trip event at line %d: %+v", i, ev)
			}
		}
	}
	settled := m.mapLine([]byte(`{"type":"agent_settled","aborted":true}`), nopReplies{})
	if len(settled) != 1 || !settled[0].TurnEnd || settled[0].TurnError != "degeneration_aborted" || settled[0].TurnReason != "" {
		t.Fatalf("trip misclassified as successful/compaction abort: %+v", settled)
	}
	if got := m.mapLine(degenerationUpdate(t, "text_delta", failed), nopReplies{}); len(got) != 0 {
		t.Fatalf("settlement cleared trip before agent_start: %+v", got)
	}
	m.mapLine([]byte(`{"type":"agent_start"}`), nopReplies{})
	events := m.mapLine(degenerationUpdate(t, "text_delta", "clean retry"), nopReplies{})
	if len(events) != 1 || events[0].Live == nil || events[0].Live.Text != "clean retry" {
		t.Fatalf("new logical run did not recover: %+v", events)
	}
}

func TestPiRPCDegenerationLogicalToolLatchIncludingLateStart(t *testing.T) {
	for _, late := range []bool{false, true} {
		for _, id := range []string{"", "call"} {
			t.Run(fmt.Sprintf("late=%t/id=%s", late, id), func(t *testing.T) {
				m := newPiRPCMapper("latch", "", true)
				m.mapLine([]byte(`{"type":"agent_start"}`), nopReplies{})
				start := degenerationLine(t, map[string]string{"type": "tool_execution_start", "toolCallId": id, "toolName": "write"})
				if !late {
					m.mapLine(start, nopReplies{})
				}
				degenerationAssertTrip(t, m.mapLine(degenerationUpdate(t, "thinking_delta", degenerationExactShortRepeat("و")), nopReplies{}))
				if late {
					if m.degenerationToolStarted() {
						t.Fatal("tool latched before late start")
					}
					m.mapLine(start, nopReplies{})
				}
				for _, line := range [][]byte{
					[]byte(`{"type":"message_end","message":{"role":"assistant","content":[]}}`),
					[]byte(`{"type":"turn_end"}`),
					[]byte(`{"type":"agent_end"}`),
					[]byte(`{"type":"agent_start"}`), // no settlement yet
					[]byte(`{"type":"agent_settled","aborted":true}`),
				} {
					m.mapLine(line, nopReplies{})
					if !m.degenerationToolStarted() || m.degeneration == nil {
						t.Fatalf("logical run latch cleared at %s", line)
					}
				}
				m.mapLine([]byte(`{"type":"agent_start"}`), nopReplies{})
				if m.degenerationToolStarted() || m.degeneration != nil {
					t.Fatal("next real agent_start did not clear latches")
				}
			})
		}
	}
}

func TestPiRPCDegenerationDirectEventConsumersFailWithoutSettlement(t *testing.T) {
	m := newPiRPCMapper("direct-consumers", "", true)
	events := m.mapLine(degenerationUpdate(t, "text_delta", degenerationExactShortRepeat("و")), nopReplies{})
	degenerationAssertTrip(t, events)
	t.Run("ephemeral", func(t *testing.T) {
		pool := ephemeralFoldPool(t, events, nil)
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		reply, err := pool.Execute(ctx, EphemeralRequest{
			Acquire: AcquireSpec{Harness: BackendAgy}, Prompt: "offline fixture",
			validateReply: func(string) error { t.Error("failed reply reached validation"); return nil },
		})
		if err == nil || err.Error() != "degeneration_aborted" || reply != "" {
			t.Fatalf("Execute without settlement = (%q, %v)", reply, err)
		}
		calls := pool.CallLog().List("").Calls
		if len(calls) != 1 || calls[0].Status != EphemeralStatusFailed {
			t.Fatalf("trip did not fail ephemeral call: %+v", calls)
		}
	})
	t.Run("webResearchReply", func(t *testing.T) {
		proc := &researchTestProcess{events: make(chan Event, 4), sent: make(chan struct{}), closed: make(chan struct{})}
		t.Cleanup(func() { _ = proc.Close() })
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		proc.emit(events...)
		reply, err := webResearchReply(ctx, proc, "offline fixture", func() { _ = proc.Close() })
		if err == nil || err.Error() != "degeneration_aborted" || reply != "" {
			t.Fatalf("webResearchReply without settlement = (%q, %v)", reply, err)
		}
		wstestutil.WaitSignal(t, "research Send joined", proc.sent)
	})
}
