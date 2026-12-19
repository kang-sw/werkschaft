package wsagent

import (
	"fmt"
	"strings"
	"testing"
)

// Terminal-evidence mapper coverage for pi-rpc effort fallback beyond the
// 56cffee6ba classifier pins: only the newest terminal assistant
// message_end carrying the host's authoritative wsHttpStatus/wsBaseUrl
// stamps (top-level envelope fields, never inside the native message)
// may install Event.piEffortFailure, and only when the logical run
// emitted nothing, nothing aborted or replayed, and no compaction or
// retry boundary intervened. All envelopes below use the real host
// shapes (message_end / agent_end / agent_settled / message_update /
// tool_execution_* / extension_ui_request notify).

const (
	piEffortEvEndpoint = "https://openrouter.ai/api/v1"
	piEffortEvModel    = "meta/muse-ember-1.1"
	piEffortEvReject   = "reasoning.effort must be one of [low, medium, high]"
)

func piEffortEvAssistantMsg(respID string, ts int64, errText, thinkingLevel, content string) string {
	return fmt.Sprintf(`{"role":"assistant","responseId":%q,"provider":"openrouter","model":%q,`+
		`"timestamp":%d,"stopReason":"error","errorMessage":%q,"thinkingLevel":%q,"content":%s}`,
		respID, piEffortEvModel, ts, errText, thinkingLevel, content)
}

// piEffortEvMessageEnd builds a stamped message_end envelope. status<=0
// omits wsHttpStatus and baseURL=="" omits wsBaseUrl, mirroring the host
// on missing/ambiguous attribution.
func piEffortEvMessageEnd(status int, baseURL, msg string) string {
	stamps := ""
	if status > 0 {
		stamps += fmt.Sprintf(`"wsHttpStatus":%d,`, status)
	}
	if baseURL != "" {
		stamps += fmt.Sprintf(`"wsBaseUrl":%q,`, baseURL)
	}
	return fmt.Sprintf(`{"type":"message_end",%s"message":%s}`, stamps, msg)
}

func piEffortEvAgentEnd(msgs ...string) string {
	return fmt.Sprintf(`{"type":"agent_end","messages":[%s]}`, strings.Join(msgs, ","))
}

func piEffortEvMapper(t *testing.T, live string) *pirpcMapper {
	t.Helper()
	m := newPiRPCMapper("effort-evidence", "", true)
	m.notePiEffortIdentity("openrouter", piEffortEvModel, piEffortEvEndpoint, piEffortAllLevels, true)
	m.notePiLiveThinking(live)
	return m
}

func piEffortEvFeed(t *testing.T, m *pirpcMapper, lines ...string) []Event {
	t.Helper()
	var out []Event
	for _, line := range lines {
		out = append(out, m.mapLine([]byte(line), nopReplies{})...)
	}
	return out
}

func piEffortEvTurnEnd(t *testing.T, events []Event) Event {
	t.Helper()
	for _, ev := range events {
		if ev.TurnEnd {
			return ev
		}
	}
	t.Fatalf("no TurnEnd in events %+v", events)
	return Event{}
}

func piEffortEvSettle(t *testing.T, m *pirpcMapper, settled string) Event {
	t.Helper()
	return piEffortEvTurnEnd(t, piEffortEvFeed(t, m, settled))
}

const piEffortEvSettled = `{"type":"agent_settled"}`

func TestPiRPCEffortEvidenceTerminalPositiveAndOffOnly(t *testing.T) {
	msg := piEffortEvAssistantMsg("resp-1", 1000, piEffortEvReject, "xhigh", `[]`)
	m := piEffortEvMapper(t, "xhigh")
	piEffortEvFeed(t, m, `{"type":"agent_start"}`,
		piEffortEvMessageEnd(400, piEffortEvEndpoint, msg),
		piEffortEvAgentEnd(msg))
	end := piEffortEvSettle(t, m, piEffortEvSettled)
	if end.piEffortFailure == nil {
		t.Fatalf("stamped 400 effort rejection produced no evidence; TurnError=%q", end.TurnError)
	}
	f := end.piEffortFailure
	if f.key.Provider != "openrouter" || f.key.Endpoint != piEffortEvEndpoint || f.key.Model != piEffortEvModel {
		t.Fatalf("failure key = %+v, want selected (openrouter, %s, %s)", f.key, piEffortEvEndpoint, piEffortEvModel)
	}
	if f.level != "xhigh" || !equalStringsForTest(f.supported, []string{"low", "medium", "high"}) {
		t.Fatalf("failure = level %q supported %v", f.level, f.supported)
	}
	if end.piSideEffects {
		t.Fatal("clean terminal reported side effects")
	}
	if target, ok := piEffortRetryTarget(f, piEffortAllLevels, 0, false); !ok || target != "high" {
		t.Fatalf("retry target = %q,%v, want the explicit-list jump to high", target, ok)
	}

	// Provider-prefixed message model spelling correlates to the
	// selection's own model spelling.
	prefixed := strings.Replace(msg, `"model":"`+piEffortEvModel+`"`, `"model":"openrouter/`+piEffortEvModel+`"`, 1)
	m2 := piEffortEvMapper(t, "xhigh")
	piEffortEvFeed(t, m2, `{"type":"agent_start"}`, piEffortEvMessageEnd(400, piEffortEvEndpoint, prefixed))
	if end2 := piEffortEvSettle(t, m2, piEffortEvSettled); end2.piEffortFailure == nil || end2.piEffortFailure.key.Model != piEffortEvModel {
		t.Fatalf("provider-prefixed model correlation = %+v, want failure keyed %s", end2.piEffortFailure, piEffortEvModel)
	}

	// Off may be carried as evidence only, to settle the logical turn's
	// first failure: the retry selector must never retry it.
	offMsg := piEffortEvAssistantMsg("resp-off", 1000, "This model does not support reasoning", "off", `[]`)
	m3 := piEffortEvMapper(t, "off")
	piEffortEvFeed(t, m3, `{"type":"agent_start"}`, piEffortEvMessageEnd(400, piEffortEvEndpoint, offMsg))
	end3 := piEffortEvSettle(t, m3, piEffortEvSettled)
	if end3.piEffortFailure == nil || end3.piEffortFailure.level != "off" ||
		end3.piEffortFailure.supported == nil || len(end3.piEffortFailure.supported) != 0 {
		t.Fatalf("off evidence = %+v, want carried off/off-only failure", end3.piEffortFailure)
	}
	if _, ok := piEffortRetryTarget(end3.piEffortFailure, piEffortAllLevels, 0, false); ok {
		t.Fatal("off evidence produced a retry target, want settle-only")
	}
}

func TestPiRPCEffortEvidenceMixedStatusSequencesNewestTerminalWins(t *testing.T) {
	reject400 := piEffortEvAssistantMsg("resp-400", 1000, piEffortEvReject, "xhigh", `[]`)
	auth401 := piEffortEvAssistantMsg("resp-401", 2000, "401 Unauthorized: invalid API key", "xhigh", `[]`)

	// Earlier stamped 400, then a newer terminal 401 message_end:
	// no evidence, and auth recovery sees the newest diagnostic.
	m := piEffortEvMapper(t, "xhigh")
	piEffortEvFeed(t, m, `{"type":"agent_start"}`,
		piEffortEvMessageEnd(400, piEffortEvEndpoint, reject400),
		piEffortEvMessageEnd(401, piEffortEvEndpoint, auth401))
	end := piEffortEvSettle(t, m, piEffortEvSettled)
	if end.piEffortFailure != nil {
		t.Fatalf("400-then-401 produced evidence %+v, want none", end.piEffortFailure)
	}
	if !strings.Contains(end.TurnError, "401 Unauthorized") {
		t.Fatalf("400-then-401 TurnError = %q, want newest 401 diagnostic", end.TurnError)
	}

	// Reverse order: only the terminal attributed failure counts.
	m2 := piEffortEvMapper(t, "xhigh")
	piEffortEvFeed(t, m2, `{"type":"agent_start"}`,
		piEffortEvMessageEnd(401, piEffortEvEndpoint, auth401),
		piEffortEvMessageEnd(400, piEffortEvEndpoint, reject400))
	end2 := piEffortEvSettle(t, m2, piEffortEvSettled)
	if end2.piEffortFailure == nil || end2.piEffortFailure.level != "xhigh" {
		t.Fatalf("401-then-400 evidence = %+v, want terminal 400 failure", end2.piEffortFailure)
	}

	// A newer 401 repeated only in agent_end supersedes the stamped 400
	// message_end: candidate dropped, 401 diagnostic preserved as the
	// turn error even though a turn error was already recorded.
	m3 := piEffortEvMapper(t, "xhigh")
	piEffortEvFeed(t, m3, `{"type":"agent_start"}`,
		piEffortEvMessageEnd(400, piEffortEvEndpoint, reject400),
		piEffortEvAgentEnd(auth401))
	end3 := piEffortEvSettle(t, m3, piEffortEvSettled)
	if end3.piEffortFailure != nil {
		t.Fatalf("agent_end-superseding 401 kept evidence %+v, want dropped", end3.piEffortFailure)
	}
	if !strings.Contains(end3.TurnError, "401 Unauthorized") {
		t.Fatalf("agent_end supersede TurnError = %q, want newer 401 diagnostic over the stamped 400", end3.TurnError)
	}

	// A later successful terminal supersedes the failed attempt.
	success := strings.Replace(reject400, `"stopReason":"error","errorMessage":"`+piEffortEvReject+`"`,
		`"stopReason":"stop","errorMessage":""`, 1)
	m4 := piEffortEvMapper(t, "xhigh")
	piEffortEvFeed(t, m4, `{"type":"agent_start"}`,
		piEffortEvMessageEnd(400, piEffortEvEndpoint, reject400),
		piEffortEvMessageEnd(0, "", success))
	end4 := piEffortEvSettle(t, m4, piEffortEvSettled)
	if end4.piEffortFailure != nil || end4.TurnError != "" {
		t.Fatalf("success-superseded end = failure %+v TurnError %q, want clean", end4.piEffortFailure, end4.TurnError)
	}
}

func TestPiRPCEffortEvidenceMissingAmbiguousAndMismatchedAttribution(t *testing.T) {
	base := piEffortEvAssistantMsg("resp-1", 1000, piEffortEvReject, "xhigh", `[]`)
	cases := []struct {
		name string
		line string
	}{
		{name: "missing wsHttpStatus despite effort text and 400 prefix",
			line: piEffortEvMessageEnd(0, piEffortEvEndpoint,
				piEffortEvAssistantMsg("resp-1", 1000, "400 Bad Request: reasoning.effort is not supported: xhigh", "xhigh", `[]`))},
		{name: "missing wsBaseUrl despite selected endpoint",
			line: piEffortEvMessageEnd(400, "", base)},
		{name: "wsBaseUrl mismatch",
			line: piEffortEvMessageEnd(400, "https://other.example/v1", base)},
		{name: "wsBaseUrl credentialed",
			line: piEffortEvMessageEnd(400, "https://user:secret@openrouter.ai/api/v1", base)},
		{name: "wsBaseUrl template",
			line: piEffortEvMessageEnd(400, "https://{host}/api/v1", base)},
		{name: "provider mismatch",
			line: piEffortEvMessageEnd(400, piEffortEvEndpoint,
				strings.Replace(base, `"provider":"openrouter"`, `"provider":"anthropic"`, 1))},
		{name: "model mismatch",
			line: piEffortEvMessageEnd(400, piEffortEvEndpoint,
				strings.Replace(base, `"model":"`+piEffortEvModel+`"`, `"model":"vendor/other"`, 1))},
		{name: "thinkingLevel mismatch vs live",
			line: piEffortEvMessageEnd(400, piEffortEvEndpoint,
				piEffortEvAssistantMsg("resp-1", 1000, piEffortEvReject, "high", `[]`))},
		{name: "generic 400 without effort signal",
			line: piEffortEvMessageEnd(400, piEffortEvEndpoint,
				piEffortEvAssistantMsg("resp-1", 1000, "400 Bad Request: malformed request", "xhigh", `[]`))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := piEffortEvMapper(t, "xhigh")
			piEffortEvFeed(t, m, `{"type":"agent_start"}`, tc.line)
			end := piEffortEvSettle(t, m, piEffortEvSettled)
			if end.piEffortFailure != nil {
				t.Fatalf("evidence %+v installed under %s, want fail-closed none", end.piEffortFailure, tc.name)
			}
		})
	}
}

func TestPiRPCEffortEvidenceResetsReplayCompactionAndSideEffectVetoes(t *testing.T) {
	msg := piEffortEvAssistantMsg("resp-1", 1000, piEffortEvReject, "xhigh", `[]`)
	stamped := piEffortEvMessageEnd(400, piEffortEvEndpoint, msg)

	// auto_retry_start supersedes the failed attempt; only the new
	// attempt's own stamp may install evidence.
	m := piEffortEvMapper(t, "xhigh")
	piEffortEvFeed(t, m, `{"type":"agent_start"}`, stamped,
		`{"type":"auto_retry_start","attempt":1,"maxAttempts":3,"errorMessage":"overloaded"}`)
	if end := piEffortEvSettle(t, m, piEffortEvSettled); end.piEffortFailure != nil {
		t.Fatalf("evidence survived auto_retry_start reset: %+v", end.piEffortFailure)
	}
	m2 := piEffortEvMapper(t, "xhigh")
	retryMsg := piEffortEvAssistantMsg("resp-2", 2000, piEffortEvReject, "xhigh", `[]`)
	piEffortEvFeed(t, m2, `{"type":"agent_start"}`, stamped,
		`{"type":"auto_retry_start","attempt":1,"maxAttempts":3,"errorMessage":"overloaded"}`,
		piEffortEvMessageEnd(400, piEffortEvEndpoint, retryMsg))
	if end := piEffortEvSettle(t, m2, piEffortEvSettled); end.piEffortFailure == nil {
		t.Fatal("retry attempt's own stamped 400 produced no evidence")
	}

	// Compaction boundaries never carry attribution.
	for _, boundary := range []string{
		`{"type":"compaction_start","reason":"threshold"}`,
		`{"type":"compaction_end","reason":"threshold"}`,
	} {
		mc := piEffortEvMapper(t, "xhigh")
		piEffortEvFeed(t, mc, `{"type":"agent_start"}`, stamped, boundary)
		if end := piEffortEvSettle(t, mc, piEffortEvSettled); end.piEffortFailure != nil {
			t.Fatalf("evidence survived %s: %+v", boundary, end.piEffortFailure)
		}
	}

	// Replay reconstruction (silent replies) never installs evidence.
	mr := piEffortEvMapper(t, "xhigh")
	for _, line := range []string{`{"type":"agent_start"}`, stamped, piEffortEvAgentEnd(msg)} {
		mr.mapLineSeq([]byte(line), silentReplies{}, 0)
	}
	if end := piEffortEvTurnEnd(t, mr.mapLineSeq([]byte(piEffortEvSettled), silentReplies{}, 0)); end.piEffortFailure != nil {
		t.Fatalf("replayed evidence installed: %+v", end.piEffortFailure)
	}

	// Any emitted output vetoes: text, thinking, toolcall updates,
	// tool execution (start or bare update), and a terminal message
	// carrying its own content blocks.
	vetoes := []struct {
		name  string
		lines []string
	}{
		{name: "text delta", lines: []string{
			`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"partial"}}`}},
		{name: "thinking delta", lines: []string{
			`{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","delta":"hmm"}}`}},
		{name: "thinking end", lines: []string{
			`{"type":"message_update","assistantMessageEvent":{"type":"thinking_end","content":"hmm"}}`}},
		{name: "toolcall update", lines: []string{
			`{"type":"message_update","assistantMessageEvent":{"type":"toolcall_delta","index":0}}`}},
		{name: "tool execution start", lines: []string{
			`{"type":"tool_execution_start","toolCallId":"tc-1","toolName":"bash","args":{}}`}},
		{name: "tool execution update alone", lines: []string{
			`{"type":"tool_execution_update","toolCallId":"tc-1","toolName":"bash","args":{"partialOutput":"x"}}`}},
	}
	for _, tc := range vetoes {
		t.Run("veto/"+tc.name, func(t *testing.T) {
			mv := piEffortEvMapper(t, "xhigh")
			lines := append([]string{`{"type":"agent_start"}`}, tc.lines...)
			lines = append(lines, stamped)
			piEffortEvFeed(t, mv, lines...)
			end := piEffortEvSettle(t, mv, piEffortEvSettled)
			if end.piEffortFailure != nil {
				t.Fatalf("%s kept evidence %+v, want vetoed", tc.name, end.piEffortFailure)
			}
			if !end.piSideEffects {
				t.Fatalf("%s did not latch piSideEffects on TurnEnd", tc.name)
			}
		})
	}
	blocked := piEffortEvAssistantMsg("resp-1", 1000, piEffortEvReject, "xhigh",
		`[{"type":"text","text":"partial answer"}]`)
	mb := piEffortEvMapper(t, "xhigh")
	piEffortEvFeed(t, mb, `{"type":"agent_start"}`, piEffortEvMessageEnd(400, piEffortEvEndpoint, blocked))
	endB := piEffortEvSettle(t, mb, piEffortEvSettled)
	if endB.piEffortFailure != nil || !endB.piSideEffects {
		t.Fatalf("own-blocks terminal = failure %+v sideEffects=%v, want vetoed+latched", endB.piEffortFailure, endB.piSideEffects)
	}

	// The latch clears only at a real agent_start: the next logical run
	// with a clean stamped 400 installs evidence again.
	mv := piEffortEvMapper(t, "xhigh")
	piEffortEvFeed(t, mv, `{"type":"agent_start"}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"old"}}`, stamped)
	_ = piEffortEvSettle(t, mv, piEffortEvSettled)
	piEffortEvFeed(t, mv, `{"type":"agent_start"}`, stamped)
	if end := piEffortEvSettle(t, mv, piEffortEvSettled); end.piEffortFailure == nil {
		t.Fatal("clean run after vetoed run produced no evidence; side-effect latch leaked across agent_start")
	}
}

func TestPiRPCEffortEvidenceAbortedEnvelopeDespiteTurnError(t *testing.T) {
	msg := piEffortEvAssistantMsg("resp-1", 1000, piEffortEvReject, "xhigh", `[]`)
	m := piEffortEvMapper(t, "xhigh")
	piEffortEvFeed(t, m, `{"type":"agent_start"}`,
		piEffortEvMessageEnd(400, piEffortEvEndpoint, msg), piEffortEvAgentEnd(msg))
	// turnErr is already recorded, so the computed aborted flag stays
	// false — but the settled envelope's own aborted:true still vetoes.
	end := piEffortEvSettle(t, m, `{"type":"agent_settled","aborted":true}`)
	if end.piEffortFailure != nil {
		t.Fatalf("aborted settled kept evidence %+v, want vetoed by ev.Aborted", end.piEffortFailure)
	}
	if !strings.Contains(end.TurnError, "reasoning.effort") {
		t.Fatalf("aborted settled TurnError = %q, want the recorded terminal diagnostic preserved", end.TurnError)
	}
}

func TestPiRPCEffortEvidenceProviderNotices429And529Only(t *testing.T) {
	notice := func(status int) string {
		payload := fmt.Sprintf(`{"ws_pi_event":"provider_response","status":%d,"provider":"openrouter","model":%q}`,
			status, piEffortEvModel)
		return fmt.Sprintf(`{"type":"extension_ui_request","id":"ui-%d","method":"notify","notifyType":"warning","message":%q}`,
			status, payload)
	}
	// Non-429/529 statuses are dropped entirely: the message_end stamp,
	// never this notice, is authoritative, and a notice alone can
	// neither create evidence nor disturb the turn error.
	for _, status := range []int{400, 401, 403, 500, 502} {
		m := piEffortEvMapper(t, "xhigh")
		events := piEffortEvFeed(t, m, `{"type":"agent_start"}`, notice(status))
		if len(events) != 1 || !events[0].TurnStart { // only the agent_start event
			t.Fatalf("provider_response %d surfaced events %+v, want none", status, events)
		}
		if end := piEffortEvSettle(t, m, piEffortEvSettled); end.piEffortFailure != nil {
			t.Fatalf("provider_response %d alone created evidence %+v", status, end.piEffortFailure)
		}
	}
	for _, status := range []int{429, 529} {
		m := piEffortEvMapper(t, "xhigh")
		events := piEffortEvFeed(t, m, notice(status))
		var sawNotice, sawRetry bool
		for _, ev := range events {
			if strings.Contains(ev.Notice, "rate/overload") && strings.Contains(ev.Notice, fmt.Sprint(status)) {
				sawNotice = true
			}
			if ev.Retry != nil && ev.Retry.Status == status {
				sawRetry = true
			}
		}
		if !sawNotice || !sawRetry {
			t.Fatalf("provider_response %d events %+v, want rate notice + retry status", status, events)
		}
	}

	// A 429 notice mid-run does not veto or create evidence: the
	// following stamped terminal 400 still installs it.
	msg := piEffortEvAssistantMsg("resp-1", 1000, piEffortEvReject, "xhigh", `[]`)
	m := piEffortEvMapper(t, "xhigh")
	piEffortEvFeed(t, m, `{"type":"agent_start"}`, notice(429),
		piEffortEvMessageEnd(400, piEffortEvEndpoint, msg))
	if end := piEffortEvSettle(t, m, piEffortEvSettled); end.piEffortFailure == nil {
		t.Fatal("429 notice disturbed a following stamped 400's evidence")
	}

	// Auth/server/rate terminal statuses with effort-flavoured text
	// never learn: status gate is exactly 400, and the diagnostic is
	// preserved for the normal recovery routing.
	for _, status := range []int{401, 403, 429, 500, 529} {
		mt := piEffortEvMapper(t, "xhigh")
		line := piEffortEvMessageEnd(status, piEffortEvEndpoint, msg)
		piEffortEvFeed(t, mt, `{"type":"agent_start"}`, line)
		end := piEffortEvSettle(t, mt, piEffortEvSettled)
		if end.piEffortFailure != nil {
			t.Fatalf("terminal %d created evidence %+v, want none", status, end.piEffortFailure)
		}
		if !strings.Contains(end.TurnError, "reasoning.effort") {
			t.Fatalf("terminal %d TurnError = %q, want diagnostic preserved for recovery routing", status, end.TurnError)
		}
	}
}
