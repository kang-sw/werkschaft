package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func overflowFixtureError() error {
	return &werk.FailedError{Code: "context_length_exceeded", Message: "secret-body-token"}
}

func TestCompactionOverflowClassifier(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"codex-enum", &CodexRPCError{Info: "ContextWindowExceeded"}, true},
		{"codex-tagged", &CodexRPCError{RawInfo: json.RawMessage(`{"contextWindowExceeded":{}}`)}, true},
		{"codex-code", &CodexRPCError{RawInfo: json.RawMessage(`{"code":"context_length_exceeded"}`)}, true},
		{"codex-numeric", &CodexRPCError{Code: 400, HasCode: true, Message: "200000 tokens"}, false},
		{"codex-quoted", &CodexRPCError{RawInfo: json.RawMessage(`{"message":"context_length_exceeded"}`)}, false},
		{"werk-http", &werk.HTTPError{Status: 400, Code: "context_length_exceeded"}, true},
		{"werk-stream", overflowFixtureError(), true},
		{"werk-generic400", &werk.HTTPError{Status: 400, Message: "200000 tokens"}, false},
		{"werk-auth", &werk.HTTPError{Status: 401, Code: "invalid_api_key"}, false},
		{"werk-5xx", &werk.HTTPError{Status: 503, Message: "too many tokens"}, false},
		{"claude-subtype", &backendTurnError{Code: "prompt_too_long"}, true},
		{"claude-result", claudeResultCause(claudeLine{Subtype: "error_during_execution", IsError: true, Result: "Prompt is too long: 210000 tokens > 200000 maximum"}), true},
		{"claude-structured", claudeResultCause(claudeLine{Subtype: "error_during_execution", Error: json.RawMessage(`{"type":"context_length_exceeded"}`)}), true},
		{"claude-quoted", &backendTurnError{Message: "historical output says prompt is too long"}, false},
		{"claude-auth", claudeResultCause(claudeLine{Subtype: "error_during_execution", Result: "API Error: 401 invalid credentials"}), false},
		{"agy-data", &backendTurnError{Data: json.RawMessage(`{"code":"context_length_exceeded"}`)}, true},
		{"agy-400", &backendTurnError{Data: json.RawMessage(`{"status":400,"message":"200000 tokens"}`)}, false},
		{"network", errors.New("dial tcp: connection refused"), false},
		{"schema", ErrSchemaViolation, false}, {"invalid-json", ErrInvalidJSONResponse, false},
		{"free-text", errors.New("context_length_exceeded 400"), false},
		{"wrapped", fmt.Errorf("wrapped: %w", overflowFixtureError()), true},
		{"canceled", context.Canceled, false}, {"deadline", context.DeadlineExceeded, false},
		{"nil", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isCompactionOverflow(tc.err); got != tc.want {
				t.Fatalf("overflow=%v want %v", got, tc.want)
			}
			_, _, class := classifyPooledSummary(context.Background(), "{}", tc.err, nil, nil)
			if (class == "context overflow") != tc.want {
				t.Fatalf("class=%s", class)
			}
			if strings.Contains(pooledSummaryFailureDetail(class, tc.err), "secret-body") {
				t.Fatal("leaked error")
			}
		})
	}
}

func TestCompactionOverflowPoolPreservesCause(t *testing.T) {
	t.Parallel()
	causes := []error{
		&CodexRPCError{Info: "ContextWindowExceeded"}, overflowFixtureError(),
		claudeResultCause(claudeLine{Subtype: "prompt_too_long"}),
		&backendTurnError{Data: json.RawMessage(`{"code":"context_length_exceeded"}`)},
	}
	for i, cause := range causes {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			b := &fakeEphemeralBackend{newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
				p := newFakeEphemeralProcess(idx, true)
				p.onSend = func(p *fakeEphemeralProcess, _ string) {
					p.events <- Event{TurnEnd: true, TurnError: "display error", TurnErrorVal: cause}
				}
				return p
			}}
			pool := NewEphemeralPool(EphemeralPoolOptions{Backends: map[string]Backend{BackendCodex: b}, ScratchRoot: t.TempDir(), SweepInterval: -1})
			defer pool.Close()
			_, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: AcquireSpec{Harness: BackendCodex, Model: "fixture", Mode: PureOneShot}, Prompt: "historical"})
			if !errors.Is(err, cause) || !isCompactionOverflow(err) {
				t.Fatalf("lost typed cause: %T %v", err, err)
			}
		})
	}
	events := newWerkMapper("session").mapEvent(werk.Line{T: werk.LineTurnEnd, Reason: werk.ReasonError, ErrorCode: "context_length_exceeded", Error: "display"})
	if !isCompactionOverflow(events[len(events)-1].TurnErrorVal) {
		t.Fatal("Werk mapper lost code")
	}
}

func ladderTestSpecs() (AcquireSpec, AcquireSpec) {
	return AcquireSpec{Harness: BackendWerk, Model: "primary"}, AcquireSpec{Harness: BackendWerk, Model: "large"}
}

// ladderTestRender labels each share and reports a fixed omitted range for
// trimmed shares, mirroring rotationSummaryStream's notice placement.
func ladderTestRender(share int) (string, *wscompact.OmittedRange) {
	if share == 1 {
		return "share=1", nil
	}
	o := &wscompact.OmittedRange{FirstID: "old-1", LastID: fmt.Sprintf("old-%d", share), FirstSource: wscompact.FlatSourceAudit, LastSource: wscompact.FlatSourceRing, Count: share}
	return fmt.Sprintf("share=%d\n%s", share, wscompact.OmittedNotice(o)), o
}

type ladderCall struct{ model, role, prompt string }

func (c ladderCall) label() string {
	share, _, _ := strings.Cut(strings.TrimPrefix(c.prompt, "share="), "\n")
	label := c.model + ":1/" + share
	if strings.Contains(c.prompt, "Repair summary:") {
		label += "+repair"
	}
	return label
}

// runLadderFixture drives runSummaryLadder with fail(n, call) deciding each
// attempt's outcome; a nil error from fail means the default overflow.
func runLadderFixture(t *testing.T, ctx context.Context, primary, large *AcquireSpec, fail func(n int, c ladderCall) (string, error)) (summaryLadderResult, []ladderCall, []string) {
	t.Helper()
	var calls []ladderCall
	var logs []string
	r := runSummaryLadder(ctx, summaryLadder{
		Primary: primary, Large: large, Render: ladderTestRender,
		Log: func(step, class string) { logs = append(logs, step+":"+class) },
		Attempt: func(_ context.Context, s AcquireSpec, prompt, role string) (string, error) {
			if !s.summaryConsumer {
				t.Fatal("raw summary boundary missing")
			}
			call := ladderCall{s.Model, role, prompt}
			calls = append(calls, call)
			if fail != nil {
				if raw, err := fail(len(calls), call); raw != "" || err != nil {
					return raw, err
				}
			}
			return "", overflowFixtureError()
		},
	})
	return r, calls, logs
}

func ladderLabels(calls []ladderCall) []string {
	out := make([]string, len(calls))
	for i, c := range calls {
		out[i] = c.label()
	}
	return out
}

func TestSummaryLadderSequence(t *testing.T) {
	t.Parallel()
	primarySpec, largeSpec := ladderTestSpecs()
	start := fmt.Errorf("spawn: %w", ErrEphemeralStartFailed)
	full := []string{"primary:1/1", "primary:1/2", "primary:1/4", "large:1/1", "large:1/2"}
	var repaired []string
	for _, label := range full {
		repaired = append(repaired, label, label+"+repair")
	}
	for _, tc := range []struct {
		name               string
		noPrimary, noLarge bool
		fail               func(n int, c ladderCall) (string, error)
		want               []string
		class              string
		skipped            bool
	}{
		{name: "overflow", want: full, class: "context overflow"},
		{name: "no-primary", noPrimary: true, want: full[3:], class: "context overflow", skipped: true},
		{name: "no-large", noLarge: true, want: full[:3], class: "context overflow", skipped: true},
		{name: "none", noPrimary: true, noLarge: true, class: "unavailable", skipped: true},
		{name: "primary-start-failed", fail: func(n int, _ ladderCall) (string, error) {
			if n == 1 {
				return "", start
			}
			return "", nil
		}, want: []string{"primary:1/1", "large:1/1", "large:1/2"}, class: "context overflow", skipped: true},
		{name: "large-start-failed-ends", fail: func(_ int, c ladderCall) (string, error) {
			if c.model == "large" {
				return "", start
			}
			return "", nil
		}, want: full[:4], class: "start_failed", skipped: true},
		{name: "per-pass-timeout", fail: func(n int, _ ladderCall) (string, error) {
			if n%2 == 1 {
				return "", ErrResponseStartTimeout
			}
			return "", ErrInferenceTimeout
		}, want: full, class: "phase1_timeout"},
		{name: "turn-failures-advance", fail: func(n int, _ ladderCall) (string, error) {
			return "", []error{&werk.HTTPError{Status: 401}, errors.New("connection refused"), &werk.HTTPError{Status: 400}, &werk.HTTPError{Status: 503}, errors.New("x")}[n-1]
		}, want: full, class: "turn_failed"},
		{name: "rejected-one-repair-per-pass", fail: func(n int, _ ladderCall) (string, error) {
			if n%2 == 1 {
				return "", ErrSchemaViolation
			}
			return "", ErrInvalidJSONResponse
		}, want: repaired, class: "invalid_json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var primary, large *AcquireSpec
			if !tc.noPrimary {
				primary = &primarySpec
			}
			if !tc.noLarge {
				large = &largeSpec
			}
			r, calls, logs := runLadderFixture(t, context.Background(), primary, large, tc.fail)
			if got := ladderLabels(calls); r.Accepted || r.Outcome != "mechanical" || r.Pass != 0 || r.Omitted != nil || r.Attempts != len(tc.want) || r.Class != tc.class || !reflect.DeepEqual(got, tc.want) && len(tc.want)+len(got) > 0 {
				t.Fatalf("got=%v result=%+v want=%v", got, r, tc.want)
			}
			for _, c := range calls {
				wantRole := map[string]string{"primary": summaryRolePrimary, "large": summaryRoleLarge}[c.model]
				if c.role != wantRole {
					t.Fatalf("call %+v role=%q", c, c.role)
				}
				trimmed := !strings.HasPrefix(c.prompt, "share=1")
				if trimmed != strings.Contains(c.prompt, "omitted from this view") {
					t.Fatalf("omitted-range pointer mismatch: %q", c.prompt)
				}
			}
			text := strings.Join(logs, "\n")
			if strings.Contains(text, "secret-body") || tc.skipped != strings.Contains(text, "skipped:unavailable") {
				t.Fatalf("logs=%s", text)
			}
			if tc.name == "overflow" && (!strings.Contains(text, "pass1:context overflow attempt=1 share=1/1") || !strings.Contains(text, "pass5:context overflow attempt=5 share=1/2") || !isCompactionOverflow(r.Err)) {
				t.Fatalf("logs=%s err=%v", text, r.Err)
			}
		})
	}
}

func TestSummaryLadderAcceptsOnPass(t *testing.T) {
	t.Parallel()
	primarySpec, largeSpec := ladderTestSpecs()
	const ok = `{"current_work":"ready"}`
	for _, tc := range []struct {
		name    string
		accept  int // 1-based call that succeeds
		fail    func(n int) error
		pass    int
		outcome string
		share   int
	}{
		{name: "pass1", accept: 1, pass: 1, outcome: "pooled", share: 1},
		{name: "pass2-trimmed", accept: 2, pass: 2, outcome: "pooled", share: 2},
		{name: "pass4-large-whole", accept: 4, pass: 4, outcome: "pooled_large", share: 1},
		{name: "pass5-large-trimmed", accept: 5, pass: 5, outcome: "pooled_large", share: 2},
		{name: "repair-accepted", accept: 2, fail: func(int) error { return ErrSchemaViolation }, pass: 1, outcome: "pooled", share: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, calls, _ := runLadderFixture(t, context.Background(), &primarySpec, &largeSpec, func(n int, _ ladderCall) (string, error) {
				if n == tc.accept {
					return ok, nil
				}
				if tc.fail != nil {
					return "", tc.fail(n)
				}
				return "", nil
			})
			if !r.Accepted || r.Pass != tc.pass || r.Outcome != tc.outcome || r.Attempts != tc.accept || len(calls) != tc.accept {
				t.Fatalf("result=%+v calls=%v", r, ladderLabels(calls))
			}
			if (tc.share > 1) != (r.Omitted != nil) || r.Omitted != nil && r.Omitted.Count != tc.share {
				t.Fatalf("omitted=%+v", r.Omitted)
			}
		})
	}
}

func TestSummaryLadderStopsOnLadderContext(t *testing.T) {
	t.Parallel()
	primarySpec, largeSpec := ladderTestSpecs()
	for _, reason := range []string{"canceled", "superseded", "ladder_deadline"} {
		t.Run(reason, func(t *testing.T) {
			base, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			var ctx context.Context = base
			if reason == "ladder_deadline" {
				ctx = ladderDeadlineContext{base}
			}
			r, calls, logs := runLadderFixture(t, ctx, &primarySpec, &largeSpec, func(n int, _ ladderCall) (string, error) {
				if n == 2 {
					// The ladder context ends while Pass 2 is in flight.
					cause := error(context.Canceled)
					if reason == "superseded" {
						cause = errSummarySuperseded
					}
					cancel(cause)
					return "", ctx.Err()
				}
				return "", nil
			})
			text := strings.Join(logs, "\n")
			if r.Accepted || r.Class != "canceled" || r.Attempts != 2 || len(calls) != 2 || r.Outcome != "mechanical" || !strings.Contains(text, "pass3:stopped:"+reason) || strings.Contains(text, "pass4") {
				t.Fatalf("result=%+v logs=%s", r, text)
			}
		})
	}
}

func ladderTranscript() *wscompact.Transcript {
	return wscompact.BuildTranscript(wscompact.TranscriptInput{
		Dialog:      []wscompact.DialogItem{{Kind: wscompact.DialogUser, Text: "unchanged dialog", Order: 1}},
		SharedOrder: true, Tools: wscompact.ToolEvidenceSet{Status: wscompact.EvidenceAvailable, Records: []wscompact.ToolEvidence{
			{Kind: wscompact.ToolEvidenceResult, ID: "old", Seq: 2, Body: strings.Repeat("A", 1000), Failed: true},
			{Kind: wscompact.ToolEvidenceResult, ID: "new", Seq: 3, Failed: true, Body: strings.Repeat("B", 1000)},
		}},
	})
}

// Werk ladder passes render the unified flattened delta: the non-transcript
// payload and the prior compaction output stay fixed across passes, trimmed
// shares keep the newest events whole and name the omitted range, and
// rendering touches no files.
func TestWerkSummaryPromptPayloadIdentity(t *testing.T) {
	// Serial: asserts process-wide file-operation counters, which parallel
	// tests would perturb.
	prior := &wscompact.LeadSummary{Prose: []string{"sticky prior"}}
	req := werk.CompactionSummaryRequest{Transcript: ladderTranscript(), PriorSummary: prior}
	span := wscompact.FlattenSpan(wscompact.FlattenInput{AuditOK: true,
		PriorCut: &wsaudit.Envelope{ID: "cut-prev", Seq: 1, At: time.Unix(1, 0), Kind: wsaudit.KindCompaction, Out: "PRIOR-CUT-OUTPUT"},
		Audit: []wsaudit.Envelope{
			{ID: "old", Seq: 2, At: time.Unix(2, 0), Kind: wsaudit.KindToolResult, Subkind: "read", Out: strings.Repeat("A", 1000)},
			{ID: "new", Seq: 3, At: time.Unix(3, 0), Kind: wsaudit.KindToolResult, Subkind: "read", Out: strings.Repeat("B", 1000)},
		}})
	var fixed map[string]json.RawMessage
	before := wsstate.FileIOCounters()
	for _, share := range []int{1, 2, 4} {
		prompt, omitted := werkSummaryPrompt(req, span, "fixed state", "", share)
		raw, transcript := summaryPromptParts(t, prompt)
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &fields); err != nil {
			t.Fatal(err)
		}
		if fixed == nil {
			fixed = fields
		} else if !reflect.DeepEqual(fixed, fields) {
			t.Fatal("non-transcript payload changed")
		}
		if !strings.HasPrefix(transcript, `<prior-compaction-output id="cut-prev">`+"\nPRIOR-CUT-OUTPUT\n") {
			t.Fatalf("share=%d lost prior output: %s", share, transcript)
		}
		if !strings.Contains(transcript, strings.Repeat("B", 1000)) {
			t.Fatalf("share=%d clipped the newest event", share)
		}
		switch {
		case share == 1 && (omitted != nil || !strings.Contains(transcript, strings.Repeat("A", 1000)) || strings.Contains(transcript, "<omitted-range>")):
			t.Fatalf("share=1 trimmed: %+v", omitted)
		case share > 1 && (omitted == nil || omitted.FirstID != "old" || strings.Contains(transcript, strings.Repeat("A", 10)) ||
			!strings.Contains(transcript, "<omitted-range>\n"+wscompact.OmittedNotice(omitted))):
			t.Fatalf("share=%d omitted=%+v transcript=%s", share, omitted, transcript)
		}
	}
	if !reflect.DeepEqual(before, wsstate.FileIOCounters()) {
		t.Fatal("render added file operations")
	}
}

func TestPooledSummaryOverflowRotationLifecycle(t *testing.T) {
	pool := newControlledSummaryPool()
	pool.err = overflowFixtureError()
	r, b, id, c := pooledTestRunner(t, pool)
	logs := pooledSummaryLogs(t, c)
	c.do(func() { c.update(func(rec *Record) { rec.Model = "self-overflow" }) })
	if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
		t.Fatal(res)
	}
	_ = awaitSummaryRequest(t, pool)
	var p *pendingRotation
	c.do(func() { p = c.summaryPending })
	close(pool.release)
	wstestutil.WaitSignal(t, "mechanical rotation after overflow", p.done)
	if err := awaitRotation(p); err != nil {
		t.Fatal(err)
	}
	c.do(func() {})
	pool.mu.Lock()
	requests := append([]EphemeralRequest(nil), pool.requests...)
	pool.mu.Unlock()
	var roles []string
	for _, req := range requests {
		if req.Acquire.Model == "self-overflow" {
			t.Fatal("ladder used the session self tuple")
		}
		roles = append(roles, req.Attribution.Role)
	}
	if want := []string{summaryRolePrimary, summaryRolePrimary, summaryRolePrimary, summaryRoleLarge, summaryRoleLarge}; !reflect.DeepEqual(roles, want) {
		t.Fatalf("roles=%v want=%v", roles, want)
	}
	starts, _, _ := b.snapshot()
	if len(starts) != 2 {
		t.Fatalf("starts=%d", len(starts))
	}
	_, audit := b.latest().audits()
	if len(audit) != 1 {
		t.Fatalf("checkpoint count=%d", len(audit))
	}
	assertSummaryLog(t, logs, id, "outcome", "mechanical")
	if strings.Contains(logs.String(), "secret-body") {
		t.Fatal("error leaked")
	}
}

// A fixture signal expires the parent without measuring elapsed wall time.
type ladderDeadlineContext struct{ context.Context }

func (c ladderDeadlineContext) Err() error {
	if c.Context.Err() != nil {
		return context.DeadlineExceeded
	}
	return nil
}
func (c ladderDeadlineContext) Deadline() (time.Time, bool) {
	return time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC), true
}

func TestCompactionOverflowWireMappers(t *testing.T) {
	t.Parallel()
	terminal := func(events []Event) Event {
		for _, ev := range events {
			if ev.TurnEnd {
				return ev
			}
		}
		t.Fatal("no terminal event")
		return Event{}
	}
	codex := newCodexMapper("session")
	ev := terminal(codex.endTurn(codexTurn{Status: "failed", Error: &codexError{Info: json.RawMessage("\"contextWindowExceeded\""), Message: "private"}}, 1))
	if !isCompactionOverflow(ephemeralTurnError(ev)) {
		t.Fatal("Codex wire info lost")
	}

	for _, delayed := range []bool{false, true} {
		m := newClaudeMapper(StartSpec{SessionState: delayed})
		m.states = delayed
		line, _ := json.Marshal(map[string]any{"type": "result", "subtype": "error_during_execution", "is_error": true,
			"result": "Prompt is too long: 210000 tokens > 200000 maximum"})
		events := m.mapLine(line, nopReplies{})
		if delayed {
			idle, _ := json.Marshal(map[string]any{"type": "system", "subtype": "session_state_changed", "state": "idle"})
			events = m.mapLine(idle, nopReplies{})
		}
		ev = terminal(events)
		if !isCompactionOverflow(ephemeralTurnError(ev)) {
			t.Fatal("Claude terminal cause lost")
		}
	}
	var msg acpMessage
	raw, _ := json.Marshal(map[string]any{"error": map[string]any{"code": -32603, "message": "private", "data": map[string]any{"code": "context_length_exceeded"}}})
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatal(err)
	}
	ev = terminal(newAgyMapper("session").endTurn(msg, 1))
	var cause *backendTurnError
	if !errors.As(ev.TurnErrorVal, &cause) || !cause.HasRPCCode || cause.RPCCode != -32603 || !isCompactionOverflow(ephemeralTurnError(ev)) {
		t.Fatalf("ACP error lost: %+v", cause)
	}

	for _, shape := range []map[string]any{
		{"type": "invalid_request_error", "message": "prompt is too long: 210000 tokens > 200000 maximum"},
		{"error": map[string]any{"type": "invalid_request_error", "message": "prompt is too long: 210000 tokens > 200000 maximum"}},
	} {
		raw, _ := json.Marshal(shape)
		if !isCompactionOverflow(claudeResultCause(claudeLine{Subtype: "error_during_execution", APIError: raw})) {
			t.Fatal("Anthropic API error lost")
		}
	}
	raw, _ = json.Marshal(map[string]any{"type": "invalid_request_error", "message": "invalid tool schema"})
	if isCompactionOverflow(claudeResultCause(claudeLine{Subtype: "error_during_execution", APIError: raw})) {
		t.Fatal("Anthropic schema failure classified as overflow")
	}
}
