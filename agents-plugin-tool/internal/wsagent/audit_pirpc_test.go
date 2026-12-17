package wsagent

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

// Fixture lines in the shape Pi v1.5.2 writes on its RPC stdout.
const (
	piAuditUserEnd = `{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"fix the build"}],"timestamp":1700000000000}}`

	piAuditAssistantEnd = `{"type":"message_end","message":{"role":"assistant","responseId":"resp-1","provider":"anthropic","model":"claude-x",` +
		`"content":[{"type":"thinking","thinking":"plan the fix","thinkingSignature":"sig"},` +
		`{"type":"text","text":"on it"},` +
		`{"type":"toolCall","id":"call-1","name":"bash","arguments":{"command":"make"}}],` +
		`"usage":{"input":900,"output":40,"cacheRead":100,"cacheWrite":20,"totalTokens":1060,"cost":{"total":0.0123}},` +
		`"stopReason":"toolUse","timestamp":1700000001000}}`

	piAuditToolStart = `{"type":"tool_execution_start","toolCallId":"call-1","toolName":"bash","args":{"command":"make"}}`
	piAuditToolEnd   = `{"type":"tool_execution_end","toolCallId":"call-1","toolName":"bash","result":{"content":[{"type":"text","text":"ok built"}],"details":{}},"isError":false}`

	piAuditFinalEnd = `{"type":"message_end","message":{"role":"assistant","responseId":"resp-2","provider":"anthropic","model":"claude-x",` +
		`"content":[{"type":"text","text":"done"}],` +
		`"usage":{"input":1000,"output":10,"cacheRead":0,"cacheWrite":0,"totalTokens":1010,"cost":{"total":0.002}},` +
		`"stopReason":"stop","timestamp":1700000005000}}`
)

func piAuditOne(t *testing.T, a auditAdapter, line string) wsaudit.Envelope {
	t.Helper()
	evs := piAuditMany(t, a, line)
	if len(evs) != 1 {
		t.Fatalf("%.80s: events %d, want 1: %+v", line, len(evs), evs)
	}
	return evs[0]
}

func piAuditMany(t *testing.T, a auditAdapter, line string) []wsaudit.Envelope {
	t.Helper()
	ok, carried, evs := a.mapLine([]byte(line), time.Unix(1_700_000_100, 0))
	if !ok || len(carried) != 0 {
		t.Fatalf("%.80s: recognized %v, carried %d", line, ok, len(carried))
	}
	out := make([]wsaudit.Envelope, len(evs))
	for i, e := range evs {
		if err := e.ev.Validate(); err != nil {
			t.Fatalf("%.80s: %v", line, err)
		}
		if e.ev.Harness != BackendPiRPC || e.ev.Session != "s1" {
			t.Fatalf("%.80s: envelope = %+v", line, e.ev)
		}
		out[i] = e.ev
	}
	return out
}

func piAuditBySubkind(evs []wsaudit.Envelope, kind wsaudit.Kind, sub string) *wsaudit.Envelope {
	for i := range evs {
		if evs[i].Kind == kind && evs[i].Subkind == sub {
			return &evs[i]
		}
	}
	return nil
}

// TestPiRPCAuditMapsEveryLineKindToItsEnvelope pins the adapter per kind: one
// fixture line of each type of the protocol and the envelopes it yields.
func TestPiRPCAuditMapsEveryLineKindToItsEnvelope(t *testing.T) {
	t.Parallel()
	harness, a := newPiRPCMapper("pi-sess", "", false).newAudit("s1")
	if harness != BackendPiRPC {
		t.Fatalf("harness = %q", harness)
	}

	if ev := piAuditOne(t, a, piAuditUserEnd); ev.Kind != wsaudit.KindUser || ev.Out != "fix the build" {
		t.Errorf("user = %+v", ev)
	}
	reminder := `{"type":"message_end","message":{"role":"user","content":"<system-reminder>be careful</system-reminder>"}}`
	if ev := piAuditOne(t, a, reminder); ev.Kind != wsaudit.KindSystemReminder {
		t.Errorf("reminder = %+v", ev)
	}

	// An assistant message: its text, its thinking, then the usage; the
	// toolCall block is left to tool_execution_start.
	evs := piAuditMany(t, a, piAuditAssistantEnd)
	if len(evs) != 3 {
		t.Fatalf("assistant message events = %d: %+v", len(evs), evs)
	}
	thinking, text := evs[0], evs[1]
	usage := piAuditBySubkind(evs, wsaudit.KindSystem, "usage")
	if thinking.Kind != wsaudit.KindThinking || thinking.Out != "plan the fix" || thinking.Meta[wsaudit.MetaSignatureOnly] != nil {
		t.Errorf("thinking = %+v", thinking)
	}
	if text.Kind != wsaudit.KindAssistantText || text.Out != "on it" {
		t.Errorf("text = %+v", text)
	}
	if usage == nil {
		t.Fatalf("no usage event: %+v", evs)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(usage.Out), &body); err != nil {
		t.Fatalf("usage out = %q: %v", usage.Out, err)
	}
	for k, want := range map[string]float64{"input": 900, "output": 40, "cache_read": 100, "cache_write": 20, "total_tokens": 1060, "cost_usd": 0.0123} {
		if body[k] != want {
			t.Errorf("usage %s = %v, want %v (%s)", k, body[k], want, usage.Out)
		}
	}
	if body["response_id"] != "resp-1" || body["model"] != "claude-x" || body["provider"] != "anthropic" || body["stop_reason"] != "toolUse" {
		t.Errorf("usage identity = %s", usage.Out)
	}
	for _, ev := range evs {
		req, _ := ev.Meta[wsaudit.MetaRequest].(map[string]any)
		if req["id"] != "resp-1" || req["ctx"] != int64(1020) || req["prev_id"] != nil {
			t.Errorf("%s/%s request = %+v", ev.Kind, ev.Subkind, ev.Meta)
		}
	}

	// The call and its result, the call carrying the response's request.
	call := piAuditOne(t, a, piAuditToolStart)
	if call.Kind != wsaudit.KindToolCall || call.Subkind != "bash" || call.CallID != "call-1" || call.In != `{"command":"make"}` {
		t.Errorf("tool call = %+v", call)
	}
	if req, _ := call.Meta[wsaudit.MetaRequest].(map[string]any); req["id"] != "resp-1" {
		t.Errorf("tool call request = %+v", call.Meta)
	}
	res := piAuditOne(t, a, piAuditToolEnd)
	if res.Kind != wsaudit.KindToolResult || res.CallID != "call-1" || res.Subkind != "bash" || res.Out != "ok built" || res.Meta["failed"] != nil {
		t.Errorf("tool result = %+v", res)
	}
	failed := piAuditOne(t, a, `{"type":"tool_execution_end","toolCallId":"call-2","toolName":"read","result":{"content":[{"type":"text","text":"no such file"}]},"isError":true,"parentToolCallId":"call-0"}`)
	if failed.Meta["failed"] != true || failed.Out != "no such file" || failed.Meta["parent_call_id"] != "call-0" {
		t.Errorf("failed tool result = %+v", failed)
	}
	// A bare string result and a result with no text keep what the model had.
	if bare := piAuditOne(t, a, `{"type":"tool_execution_end","toolCallId":"c3","toolName":"x","result":"plain"}`); bare.Out != "plain" {
		t.Errorf("string result = %+v", bare)
	}
	if odd := piAuditOne(t, a, `{"type":"tool_execution_end","toolCallId":"c4","toolName":"x","result":{"value":7}}`); odd.Out != `{"value":7}` {
		t.Errorf("structured result = %+v", odd)
	}

	// The next response chains on the first.
	final := piAuditMany(t, a, piAuditFinalEnd)
	for _, ev := range final {
		req, _ := ev.Meta[wsaudit.MetaRequest].(map[string]any)
		if req["id"] != "resp-2" || req["prev_id"] != "resp-1" || req["ctx"] != int64(1000) {
			t.Errorf("%s request chain = %+v", ev.Kind, ev.Meta)
		}
	}
}

func TestPiRPCAuditThinkingWithoutBodyIsSignatureOnly(t *testing.T) {
	t.Parallel()
	_, a := newPiRPCMapper("p", "", false).newAudit("s1")
	for name, block := range map[string]string{
		"empty":    `{"type":"thinking","thinking":"","thinkingSignature":"opaque"}`,
		"redacted": `{"type":"thinking","thinking":"hidden","redacted":true,"thinkingSignature":"opaque"}`,
	} {
		line := `{"type":"message_end","message":{"role":"assistant","content":[` + block + `],"stopReason":"stop"}}`
		evs := piAuditMany(t, a, line)
		if len(evs) != 1 || evs[0].Kind != wsaudit.KindThinking || evs[0].Meta[wsaudit.MetaSignatureOnly] != true {
			t.Errorf("%s thinking = %+v", name, evs)
		}
		if strings.Contains(evs[0].Out, "opaque") {
			t.Errorf("%s thinking records the signature: %q", name, evs[0].Out)
		}
	}
}

func TestPiRPCAuditMapsLifecycleAndSystemLines(t *testing.T) {
	t.Parallel()
	_, a := newPiRPCMapper("p", "", false).newAudit("s1")
	system := func(line, sub string) wsaudit.Envelope {
		t.Helper()
		ev := piAuditOne(t, a, line)
		if ev.Kind != wsaudit.KindSystem || ev.Subkind != sub {
			t.Fatalf("%.60s -> %s/%s, want system/%s", line, ev.Kind, ev.Subkind, sub)
		}
		return ev
	}
	system(`{"type":"agent_start"}`, "agent_start")
	system(`{"type":"turn_start"}`, "turn_start")
	system(`{"type":"turn_end","message":{"role":"assistant"},"toolResults":[]}`, "turn_end")
	if ev := system(`{"type":"agent_end","messages":[{"role":"user"},{"role":"assistant"}],"willRetry":true}`, "agent_end"); ev.Out != `{"messages":2,"will_retry":true}` {
		t.Errorf("agent_end out = %q", ev.Out)
	}
	if ev := system(`{"type":"agent_settled","aborted":true}`, "agent_settled"); ev.Out != `{"aborted":true}` {
		t.Errorf("agent_settled out = %q", ev.Out)
	}
	retry := system(`{"type":"auto_retry_start","attempt":2,"maxAttempts":5,"delayMs":4000,"errorMessage":"overloaded"}`, "auto_retry_start")
	for _, want := range []string{`"attempt":2`, `"max_attempts":5`, `"delay_ms":4000`, `"error":"overloaded"`} {
		if !strings.Contains(retry.Out, want) {
			t.Errorf("auto_retry_start out = %q lacks %s", retry.Out, want)
		}
	}
	if ev := system(`{"type":"auto_retry_end","success":false,"attempt":5,"finalError":"gave up"}`, "auto_retry_end"); !strings.Contains(ev.Out, `"final_error":"gave up"`) {
		t.Errorf("auto_retry_end out = %q", ev.Out)
	}
	if ev := system(`{"type":"thinking_level_changed","level":"high"}`, "thinking_level_changed"); ev.Out != `{"level":"high"}` {
		t.Errorf("thinking_level_changed out = %q", ev.Out)
	}
	system(`{"type":"session_info_changed","name":"x"}`, "session_info_changed")
	system(`{"type":"summarization_retry_scheduled","attempt":1,"maxAttempts":3,"delayMs":10,"errorMessage":"e"}`, "summarization_retry_scheduled")

	// Extension requests: a notify is a system event, the provider's rate
	// warning is parsed, a prompt is recorded without its body.
	notify := system(`{"type":"extension_ui_request","id":"x1","method":"notify","message":"heads up","notifyType":"warning"}`, "notify")
	if notify.Out != "heads up" || notify.Meta["notify_type"] != "warning" {
		t.Errorf("notify = %+v", notify)
	}
	pr := `{"ws_pi_event":"provider_response","status":429,"retry_after":"7","provider":"anthropic","model":"claude-x"}`
	prLine, _ := json.Marshal(map[string]any{"type": "extension_ui_request", "method": "notify", "message": pr})
	if ev := system(string(prLine), "provider_response"); !strings.Contains(ev.Out, `"status":429`) || !strings.Contains(ev.Out, `"retry_after":"7"`) {
		t.Errorf("provider_response = %+v", ev)
	}
	if ev := system(`{"type":"extension_ui_request","id":"q","method":"select","title":"pick","options":["a","b"]}`, "extension_ui_request"); ev.Out != `{"method":"select"}` {
		t.Errorf("prompt request = %+v", ev)
	}
	// UI-only requests carry nothing to audit.
	for _, line := range []string{
		`{"type":"extension_ui_request","method":"setStatus","statusKey":"k"}`,
		`{"type":"extension_ui_request","method":"notify","message":""}`,
	} {
		if ok, _, evs := a.mapLine([]byte(line), time.Now()); !ok || len(evs) != 0 {
			t.Errorf("%s: recognized %v, events %d", line, ok, len(evs))
		}
	}
}

func TestPiRPCAuditCompactionBoundaries(t *testing.T) {
	t.Parallel()
	_, a := newPiRPCMapper("p", "", false).newAudit("s1")
	start := piAuditOne(t, a, `{"type":"compaction_start","reason":"threshold"}`)
	if start.Kind != wsaudit.KindSystem || start.Subkind != "compaction_start" || !strings.Contains(start.Out, `"trigger":"auto"`) {
		t.Errorf("compaction_start = %+v", start)
	}
	end := piAuditOne(t, a, `{"type":"compaction_end","reason":"manual","aborted":false,"willRetry":false,"result":{"summary":"the story so far","firstKeptEntryId":"e9","tokensBefore":52000}}`)
	if end.Kind != wsaudit.KindCompaction || end.Out != "the story so far" || end.Meta["trigger"] != "manual" || end.Meta["tokens_before"] != int64(52000) || end.Meta["will_retry"] != false {
		t.Errorf("compaction_end = %+v", end)
	}
	// A compaction that failed or was aborted cut no boundary.
	for line, aborted := range map[string]bool{
		`{"type":"compaction_end","reason":"overflow","aborted":false,"willRetry":false,"errorMessage":"summary model failed"}`: false,
		`{"type":"compaction_end","reason":"manual","aborted":true,"willRetry":false}`:                                          true,
	} {
		ev := piAuditOne(t, a, line)
		if ev.Kind != wsaudit.KindSystem || ev.Subkind != "compaction_failed" || ev.Meta["aborted"] != aborted {
			t.Errorf("failed compaction = %+v", ev)
		}
	}
}

func TestPiRPCAuditRecordsAssistantErrors(t *testing.T) {
	t.Parallel()
	_, a := newPiRPCMapper("p", "", false).newAudit("s1")
	evs := piAuditMany(t, a, `{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"529 overloaded","usage":{"input":5,"output":0,"cacheRead":0,"cacheWrite":0,"totalTokens":5,"cost":{"total":0}}}}`)
	errEv := piAuditBySubkind(evs, wsaudit.KindSystem, "error")
	if errEv == nil || errEv.Out != "529 overloaded" || errEv.Meta["stop_reason"] != "error" {
		t.Fatalf("error event = %+v (all: %+v)", errEv, evs)
	}
	if piAuditBySubkind(evs, wsaudit.KindSystem, "usage") == nil {
		t.Errorf("a failed response still reports its usage: %+v", evs)
	}
	// A stop reason of error with no text still records the failure.
	evs = piAuditMany(t, a, `{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"error"}}`)
	if e := piAuditBySubkind(evs, wsaudit.KindSystem, "error"); e == nil || e.Out == "" {
		t.Errorf("bare error = %+v", evs)
	}
	// An aborted response is a usage figure with its stop reason, not an error.
	evs = piAuditMany(t, a, `{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"aborted","usage":{"input":1,"output":1,"cacheRead":0,"cacheWrite":0,"totalTokens":2,"cost":{"total":0}}}}`)
	if piAuditBySubkind(evs, wsaudit.KindSystem, "error") != nil {
		t.Errorf("abort recorded as error: %+v", evs)
	}
	if u := piAuditBySubkind(evs, wsaudit.KindSystem, "usage"); u == nil || !strings.Contains(u.Out, `"stop_reason":"aborted"`) {
		t.Errorf("aborted usage = %+v", evs)
	}
}

func piAuditDiagnostic(id, text string) string {
	return fmt.Sprintf(`{"type":"message_end","message":{"role":"assistant","responseId":%q,"content":[],"usage":{"input":7,"cacheRead":2},"timestamp":1794101948324,"stopReason":"error","errorMessage":%q}}`, id, text)
}

func checkPiAuditDiagnostic(t *testing.T, ev wsaudit.Envelope, text, attribution string) {
	t.Helper()
	if err := ev.Validate(); err != nil {
		t.Fatal(err)
	}
	if ev.V != 1 || ev.Kind != wsaudit.KindSystem || ev.Out != text || ev.At.UnixMilli() != 1794101948324 || ev.Meta["stop_reason"] != "error" {
		t.Fatalf("diagnostic = %+v, want original %q", ev, text)
	}
	if attribution == "" {
		_, owned := ev.Meta["daemon_owned"]
		_, attributed := ev.Meta["abort_attribution"]
		if ev.Subkind != "error" || owned || attributed {
			t.Fatalf("expected provider error without ownership: %+v", ev)
		}
		return
	}
	if ev.Subkind != "interrupted" || ev.Meta["daemon_owned"] != true || ev.Meta["abort_attribution"] != attribution {
		t.Fatalf("expected %s interruption: %+v", attribution, ev)
	}
	for _, key := range []string{"is_error", "error"} {
		if _, ok := ev.Meta[key]; ok {
			t.Errorf("interruption carries error badge key %q: %+v", key, ev)
		}
	}
}

func TestPiRPCAuditAbortAttribution(t *testing.T) {
	t.Parallel()
	observed := piAbortEvidence{observed: true}
	replay := piAbortEvidence{replay: true}
	for _, tc := range []struct {
		name, text string
		evidence   piAbortEvidence
		want       string
	}{
		{"live without dispatch", "Request aborted", piAbortEvidence{}, ""},
		{"dispatch wins over fallback", "Request aborted", piAbortEvidence{observed: true, replay: true}, "observed"},
		{"owned cancellation", "context canceled", observed, "observed"},
		{"provider", "401 authentication failed", observed, ""},
		{"near miss", "Request aborted by proxy", observed, ""},
		{"replayed operation", " This Operation Was Aborted ", replay, "replay_exact_fallback"},
		{"replayed near miss", "This operation was aborted: quota exceeded", replay, ""},
		{"generic replay", "context canceled", replay, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newPiRPCAudit("s1", "")
			piAuditMany(t, a, piAuditAssistantEnd)
			ok, carried, mapped := a.mapLineWithEvidence([]byte(piAuditDiagnostic("resp-2", tc.text)), time.Unix(1, 0), tc.evidence)
			if !ok || len(carried) != 0 || len(mapped) != 2 || mapped[0].ev.Subkind != "usage" {
				t.Fatalf("want usage and one diagnostic, got %+v", mapped)
			}
			ev := mapped[1].ev
			checkPiAuditDiagnostic(t, ev, tc.text, tc.want)
			req, _ := ev.Meta[wsaudit.MetaRequest].(map[string]any)
			if req["id"] != "resp-2" || req["prev_id"] != "resp-1" || req["ctx"] != int64(9) {
				t.Errorf("request chain = %+v", req)
			}
			rows := []wsaudit.Envelope{mapped[0].ev, ev}
			if got := piAuditBySubkind(rows, wsaudit.KindSystem, "error"); (got != nil) != (tc.want == "") {
				t.Errorf("error query returned %+v for %q", got, tc.text)
			}
		})
	}
}

func TestPiRPCAuditResponseIDFallbackChainsPerMessage(t *testing.T) {
	t.Parallel()
	_, a := newPiRPCMapper("p", "", false).newAudit("s1")
	line := `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"x"}],"usage":{"input":10,"output":1,"cacheRead":0,"cacheWrite":0,"totalTokens":11,"cost":{"total":0}},"stopReason":"stop"}}`
	first := piAuditMany(t, a, line)
	second := piAuditMany(t, a, line)
	r1, _ := first[0].Meta[wsaudit.MetaRequest].(map[string]any)
	r2, _ := second[0].Meta[wsaudit.MetaRequest].(map[string]any)
	if r1["id"] == nil || r2["id"] == nil || r1["id"] == r2["id"] || r2["prev_id"] != r1["id"] {
		t.Errorf("fallback chain = %+v then %+v", r1, r2)
	}
}

func TestPiRPCAuditDropsStreamBookkeepingAndLeavesUnknownRaw(t *testing.T) {
	t.Parallel()
	_, a := newPiRPCMapper("p", "", false).newAudit("s1")
	for _, line := range []string{
		`{"type":"response","id":"1","command":"prompt","success":true}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"x"}}`,
		`{"type":"tool_execution_update","toolCallId":"c","partialResult":{}}`,
		`{"type":"queue_update","steering":[],"followUp":[]}`,
		`{"type":"entry_appended","entry":{}}`,
		`{"type":"message_end","message":{"role":"toolResult","content":[{"type":"text","text":"dup"}]}}`,
		`{"type":"message_end","message":{"role":"user","content":""}}`,
		`{"type":"tool_execution_start","toolName":"no-id"}`,
		`{"type":"tool_execution_end","toolName":"no-id"}`,
	} {
		ok, carried, evs := a.mapLine([]byte(line), time.Now())
		if !ok || len(carried) != 0 || len(evs) != 0 {
			t.Errorf("%.70s: recognized %v, carried %d, events %d", line, ok, len(carried), len(evs))
		}
	}
	for _, junk := range []string{"", "   ", "not json", `{"no_type":1}`, `{"type":"never_heard_of_it"}`, `[1,2]`} {
		if ok, _, evs := a.mapLine([]byte(junk), time.Now()); ok || len(evs) != 0 {
			t.Errorf("%q: recognized %v, events %d", junk, ok, len(evs))
		}
	}
	if a.markLoss(3, wsaudit.LossDropped) {
		t.Error("markLoss claimed an open assembly")
	}
	if evs := a.flush(time.Now()); len(evs) != 0 {
		t.Errorf("flush = %+v", evs)
	}
}

// A replay maps a line again: its events keep their slots, so a retained
// event's identity never shifts with which other events are rebuilt.
func TestPiRPCAuditSlotsAreStableAcrossRemapping(t *testing.T) {
	t.Parallel()
	_, a := newPiRPCMapper("p", "", false).newAudit("s1")
	slots := func() []int {
		_, _, evs := a.mapLine([]byte(piAuditAssistantEnd), time.Now())
		out := make([]int, len(evs))
		for i, e := range evs {
			out[i] = e.slot
		}
		return out
	}
	first, second := slots(), slots()
	if len(first) != 3 || !slices.Equal(first, second) {
		t.Fatalf("slots %v then %v", first, second)
	}
	seen := map[int]bool{}
	for _, s := range first {
		if seen[s] {
			t.Fatalf("slot %d reused in %v", s, first)
		}
		seen[s] = true
	}
}
