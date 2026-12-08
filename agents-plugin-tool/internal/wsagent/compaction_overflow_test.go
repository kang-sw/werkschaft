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
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func overflowFixtureError() error {
	return &werk.FailedError{Code: "context_length_exceeded", Message: "secret-body-token"}
}

func TestCompactionOverflowClassifier(t *testing.T) {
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

func TestCompactionLadderSequence(t *testing.T) {
	primary := AcquireSpec{Harness: BackendWerk, Model: "tier"}
	self := AcquireSpec{Harness: BackendWerk, Model: "session"}
	for _, mode := range []string{"distinct", "identical", "unsupported", "no-primary", "nonoverflow-primary"} {
		t.Run(mode, func(t *testing.T) {
			l := summaryLadder{Primary: &primary, Self: &self, RetrySelfOnFailure: true, Render: func(p int) string { return fmt.Sprint(p) }}
			want := []string{"tier:100", "session:100", "session:80", "session:60", "session:40", "session:20", "session:0"}
			switch mode {
			case "identical":
				l.Self = &primary
				want = []string{"tier:100", "tier:80", "tier:60", "tier:40", "tier:20", "tier:0"}
			case "unsupported":
				l.Self = nil
				l.SkipSelfReason = "unsupported_harness"
				want = []string{"tier:100", "tier:80", "tier:60", "tier:40", "tier:20", "tier:0"}
			case "no-primary":
				l.Primary = nil
				want = want[1:]
			}
			var got, logs []string
			l.Log = func(step, class string) { logs = append(logs, step+":"+class) }
			l.Attempt = func(ctx context.Context, s AcquireSpec, prompt, role string) (string, error) {
				if _, ok := ctx.Deadline(); ok {
					t.Fatal("external ladder added deadline")
				}
				got = append(got, s.Model+":"+prompt)
				if mode == "nonoverflow-primary" && len(got) == 1 {
					return "", ErrSchemaViolation
				}
				return "", overflowFixtureError()
			}
			r := runSummaryLadder(context.Background(), l)
			if r.Accepted || r.Outcome != "mechanical" || !isCompactionOverflow(r.Err) || r.Attempts != len(want) || !reflect.DeepEqual(got, want) {
				t.Fatalf("got=%v result=%+v want=%v", got, r, want)
			}
			text := strings.Join(logs, "\n")
			if strings.Contains(text, "secret-body") || !strings.Contains(text, "context overflow attempt=") {
				t.Fatalf("logs=%s", text)
			}
		})
	}
}

func TestCompactionLadderStopsAtEveryStage(t *testing.T) {
	primary := AcquireSpec{Harness: BackendWerk, Model: "tier"}
	self := AcquireSpec{Harness: BackendWerk, Model: "self"}
	for stage := 1; stage <= 7; stage++ {
		for _, reason := range []string{"success", "empty", "clear", "auth", "network", "400", "5xx", "schema", "invalid-json", "canceled", "superseded"} {
			t.Run(fmt.Sprintf("%d/%s", stage, reason), func(t *testing.T) {
				ctx, cancel := context.WithCancelCause(context.Background())
				defer cancel(nil)
				entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
				count := 0
				t.Cleanup(func() {
					cancel(nil)
					select {
					case <-release:
					default:
						close(release)
					}
					wstestutil.WaitSignal(t, "ladder joined", done)
				})
				l := summaryLadder{Primary: &primary, Self: &self, Render: func(p int) string { return fmt.Sprint(p) }}
				l.Attempt = func(ctx context.Context, _ AcquireSpec, _, _ string) (string, error) {
					count++
					if count != stage {
						return "", overflowFixtureError()
					}
					close(entered)
					<-release
					switch reason {
					case "success":
						return `{"current_work":"ready"}`, nil
					case "empty":
						return "{}", nil
					case "clear":
						return `{"current_work":""}`, nil
					case "auth":
						return "", &werk.HTTPError{Status: 401}
					case "network":
						return "", errors.New("connection refused")
					case "400":
						return "", &werk.HTTPError{Status: 400}
					case "5xx":
						return "", &werk.HTTPError{Status: 503}
					case "schema":
						return "", ErrSchemaViolation
					case "invalid-json":
						return "", ErrInvalidJSONResponse
					default:
						return "", ctx.Err()
					}
				}
				var result summaryLadderResult
				go func() { defer close(done); result = runSummaryLadder(ctx, l) }()
				// The fake reaches the chosen attempt before cancellation is delivered.
				wstestutil.WaitSignal(t, "chosen attempt", entered)
				if reason == "canceled" {
					cancel(context.Canceled)
				}
				if reason == "superseded" {
					cancel(errSummarySuperseded)
				}
				close(release)
				wstestutil.WaitSignal(t, "ladder stopped", done)
				if count != stage || result.Attempts != stage {
					t.Fatalf("calls=%d result=%+v", count, result)
				}
				success := reason == "success" || reason == "empty" || reason == "clear"
				if result.Accepted != success {
					t.Fatalf("result=%+v", result)
				}
			})
		}
	}
}

func ladderTranscript() *wscompact.Transcript {
	return wscompact.BuildTranscript(wscompact.TranscriptInput{
		Dialog:      []wscompact.DialogItem{{Kind: wscompact.DialogUser, Text: "unchanged dialog", Order: 1}},
		SharedOrder: true, Tools: wscompact.ToolEvidenceSet{Status: wscompact.EvidenceAvailable, Records: []wscompact.ToolEvidence{
			{Kind: wscompact.ToolEvidenceResult, ID: "old", Seq: 2, Body: strings.Repeat("A", 1000), Failed: true},
			{Kind: wscompact.ToolEvidenceResult, ID: "new", Seq: 3, Body: strings.Repeat("B", 1000)},
		}},
	})
}

func TestCompactionLadderPayloadIdentity(t *testing.T) {
	r := NewRunner(Options{})
	c := &conv{r: r}
	in := externalRotationInput{summaryTranscript: ladderTranscript(), summaryState: "fixed state", initialPrompt: "fixed task",
		priorSummary: &wscompact.LeadSummary{Prose: []string{"sticky prior"}}}
	req := werk.CompactionSummaryRequest{Transcript: in.summaryTranscript, PriorSummary: in.priorSummary}
	for _, render := range []func(int) string{
		func(p int) string { return c.summaryPrompt(in, p) },
		func(p int) string { return werkSummaryPrompt(req, "fixed state", "", p) },
	} {
		var fixed map[string]json.RawMessage
		var originalDialog json.RawMessage
		before := wsstate.FileIOCounters()
		for _, p := range []int{100, 80, 60, 40, 20, 0} {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal([]byte(strings.SplitN(render(p), "\n", 2)[1]), &fields); err != nil {
				t.Fatal(err)
			}
			var transcript string
			if err := json.Unmarshal(fields["transcript"], &transcript); err != nil {
				t.Fatal(err)
			}
			delete(fields, "transcript")
			if fixed == nil {
				fixed = fields
			} else if !reflect.DeepEqual(fixed, fields) {
				t.Fatal("non-tool payload changed")
			}
			var oldBody, newBody int
			for _, line := range strings.Split(strings.TrimSpace(transcript), "\n") {
				var record struct{ Type, ID, Body string }
				if err := json.Unmarshal([]byte(line), &record); err != nil {
					t.Fatal(err)
				}
				if strings.Contains(line, "unchanged dialog") {
					if originalDialog == nil {
						originalDialog = json.RawMessage(line)
					} else if string(originalDialog) != line {
						t.Fatal("dialog changed")
					}
				}
				if record.ID == "old" {
					oldBody = len(record.Body)
				}
				if record.ID == "new" {
					newBody = len(record.Body)
				}
			}
			if oldBody+newBody != 2000*p/100 {
				t.Fatalf("p=%d old=%d new=%d", p, oldBody, newBody)
			}
			if oldBody > 0 && newBody != 1000 {
				t.Fatalf("new body shed before old p=%d", p)
			}
		}
		if !reflect.DeepEqual(before, wsstate.FileIOCounters()) {
			t.Fatal("render added file operations")
		}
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
	for range 6 {
		_ = awaitSummaryRequest(t, pool)
	}
	wstestutil.WaitSignal(t, "mechanical rotation after overflow", p.done)
	if err := awaitRotation(p); err != nil {
		t.Fatal(err)
	}
	c.do(func() {})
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

func TestCompactionOverflowDestinationTuple(t *testing.T) {
	c := &conv{rec: Record{Backend: BackendClaude, Model: "source"}, r: NewRunner(Options{})}
	req := &compactRequest{target: &harnessTarget{backend: BackendWerk, model: "destination", provider: "endpoint"}}
	self := c.summarySelfTuple(req, "historical")
	tier := AcquireSpec{Harness: BackendCodex, Model: "tier"}
	var models []string
	result := runSummaryLadder(context.Background(), summaryLadder{Primary: &tier, Self: &self, Render: func(int) string { return "same" },
		Attempt: func(_ context.Context, s AcquireSpec, _, _ string) (string, error) {
			models = append(models, s.Model)
			if len(models) == 1 {
				return "", overflowFixtureError()
			}
			return "{}", nil
		},
	})
	if !result.Accepted || !reflect.DeepEqual(models, []string{"tier", "destination"}) {
		t.Fatalf("%v %+v", models, result)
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
