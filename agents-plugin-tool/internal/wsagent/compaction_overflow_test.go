package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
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

// Use enough whole events that seven successive halvings still leave
// room for a preview. Tiny inputs can hit insufficient_budget first.
func foldAuditFixture(count int) wsauditstore.CompactionWindow {
	at := time.Unix(100, 0)
	window := wsauditstore.CompactionWindow{Available: true, Compaction: &wsaudit.Envelope{ID: "cut-prev", Kind: wsaudit.KindCompaction, At: at, Out: "PRIOR-CUT-OUTPUT"}}
	for i := range count {
		id := fmt.Sprintf("record-%03d", i)
		window.Events = append(window.Events, wsaudit.Envelope{ID: id, Seq: uint64(i + 1), At: at.Add(time.Duration(i+1) * time.Second), Kind: wsaudit.KindToolResult, Subkind: "read", Out: "body-" + id + strings.Repeat("x", 1600)})
	}
	return window
}

func foldTranscript() *wscompact.Transcript {
	var records []wscompact.ToolEvidence
	for _, ev := range foldAuditFixture(32).Events {
		records = append(records, wscompact.ToolEvidence{Kind: wscompact.ToolEvidenceResult, ID: ev.ID, Seq: ev.Seq, Body: ev.Out, Failed: true})
	}
	return wscompact.BuildTranscript(wscompact.TranscriptInput{SharedOrder: true, Tools: wscompact.ToolEvidenceSet{Status: wscompact.EvidenceAvailable, Records: records}})
}

func TestSummaryFoldFailureSequence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		class string
		err   error
		calls int
	}{
		{"unavailable", nil, 0},
		{"start_failed", fmt.Errorf("spawn: %w", ErrEphemeralStartFailed), summaryFoldMaxAttemptsPerWindow},
		{"phase1_timeout", ErrResponseStartTimeout, summaryFoldResponseStartMaxAttempts},
		{"phase2_timeout", ErrInferenceTimeout, summaryFoldInferenceMaxAttempts},
		{"turn_failed", &werk.HTTPError{Status: 401}, 1},
		{"invalid_json", ErrInvalidJSONResponse, summaryFoldMaxAttemptsPerWindow},
		{"schema_violation", ErrSchemaViolation, summaryFoldMaxAttemptsPerWindow},
		{"rejected_summary", nil, summaryFoldMaxAttemptsPerWindow},
		{"pass_limit", overflowFixtureError(), 7},
	} {
		t.Run(tc.class, func(t *testing.T) {
			var prompts, logs []string
			pool := werkSummaryPool{run: func(_ context.Context, req EphemeralRequest) (string, error) {
				if !req.Acquire.summaryConsumer || req.Acquire.Model != "primary" || req.Attribution.Role != summaryRolePrimary || strings.Contains(req.Prompt, "<omitted-range>") {
					t.Fatalf("wrong summary tuple or omitted range: %+v", req.Acquire)
				}
				prompts = append(prompts, req.Prompt)
				return "", tc.err
			}}
			spec := AcquireSpec{Harness: BackendWerk, Model: "primary"}
			if tc.class == "unavailable" {
				spec = AcquireSpec{}
			}
			window := foldAuditFixture(96)
			span := wscompact.FlattenSpan(wscompact.FlattenInput{AuditOK: true, Audit: window.Events})
			r := runSummaryFold(context.Background(), summaryFold{
				Pool: pool, Request: EphemeralRequest{Acquire: spec},
				Input: externalFoldInput(externalRotationInput{span: span}),
				Log:   func(step, class string) { logs = append(logs, step+":"+class) },
			})
			if r.Accepted || r.Summary != nil || r.Pass != 0 || r.Outcome != "mechanical" || r.Class != tc.class || r.Attempts != tc.calls || len(prompts) != tc.calls {
				t.Fatalf("result=%+v calls=%d logs=%v", r, len(prompts), logs)
			}
			switch tc.class {
			case "invalid_json", "schema_violation", "rejected_summary":
				// Untyped invalid_json/schema retries stay plain; the typed
				// rejected_summary retry carries a diagnostic on the same base.
				plain := tc.class != "rejected_summary"
				for _, retry := range prompts[1:] {
					base, suffix, found, valid := parseFoldRetrySuffix(retry)
					if !found || !valid || base != prompts[0] ||
						plain && suffix != summaryRepairSuffix || !plain && suffix == summaryRepairSuffix {
						t.Fatal("repair changed input or suffix shape")
					}
				}
			case "start_failed", "phase1_timeout", "phase2_timeout":
				// Transient and timeout retries resend the unchanged base prompt.
				for _, retry := range prompts[1:] {
					if retry != prompts[0] {
						t.Fatal("transient retry gained a repair suffix")
					}
				}
			}
			if tc.class == "pass_limit" && (!isCompactionOverflow(r.Err) || !strings.Contains(strings.Join(logs, " "), "pass7:context overflow")) {
				t.Fatalf("overflow cause lost: %+v logs=%v", r, logs)
			}
			if strings.Contains(strings.Join(logs, " "), "secret-body") {
				t.Fatal("error leaked")
			}
		})
	}
}

func TestSummaryFoldStopsOnContext(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"canceled", "superseded", "fold_deadline"} {
		t.Run(reason, func(t *testing.T) {
			base, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			var ctx context.Context = base
			if reason == "fold_deadline" {
				ctx = foldDeadlineContext{base}
			}
			calls := 0
			var logs []string
			pool := werkSummaryPool{run: func(context.Context, EphemeralRequest) (string, error) {
				calls++
				if calls == 1 {
					return "", overflowFixtureError()
				}
				if reason == "superseded" {
					cancel(errSummarySuperseded)
				} else {
					cancel(nil)
				}
				return `{"current_work":"late success"}`, nil
			}}
			r := runSummaryFold(ctx, summaryFold{
				Pool: pool, Request: EphemeralRequest{Acquire: AcquireSpec{Harness: BackendWerk}},
				Input: werkFoldInput(werk.CompactionSummaryRequest{Transcript: foldTranscript()}, nil, "", ""),
				Log:   func(step, class string) { logs = append(logs, step+":"+class) },
			})
			checkFoldDriverFallback(t, r, "canceled", 2)
			if calls != 2 || len(logs) != 4 ||
				!strings.HasPrefix(logs[0], "attempt:pass=1 attempt=1 observed_window=0 effective_window=128000 source=fallback ") ||
				!strings.HasSuffix(logs[0], `validation=failed rejected=false class="context overflow"`) ||
				logs[1] != "pass1:context overflow" ||
				!strings.HasPrefix(logs[2], "attempt:pass=2 attempt=1 observed_window=0 ") || !strings.Contains(logs[2], " source=overflow ") ||
				!strings.HasSuffix(logs[2], `validation=failed rejected=false class="canceled"`) ||
				logs[3] != "pass2:stopped:"+reason {
				t.Fatalf("result=%+v logs=%v", r, logs)
			}
		})
	}
}

func TestWerkSummaryPromptPayloadIdentity(t *testing.T) {
	// Serial because file operation counters are process-wide.
	span := hintDeltaSpan("PRIOR-CUT-OUTPUT")
	req := werk.CompactionSummaryRequest{Transcript: foldTranscript(), PriorSummary: &wscompact.LeadSummary{Prose: []string{"sticky prior"}}}
	before := wsstate.FileIOCounters()
	input := werkFoldInput(req, span, "fixed state", "")
	raw, stream := summaryPromptParts(t, singleFoldPrompt(t, input))
	if !strings.Contains(raw, "sticky prior") || !strings.Contains(raw, "fixed state") || strings.Contains(stream, "PRIOR-CUT-OUTPUT") || !strings.Contains(stream, strings.Repeat("A", 1000)) || !strings.Contains(stream, strings.Repeat("B", 1000)) {
		t.Fatal("incorrect prior or delta")
	}
	w, ok := input.next(0, 0, 200_000, 0, 1800)
	if !ok {
		t.Fatal("no reduced window")
	}
	retry, stream := summaryPromptParts(t, w.Prompt)
	// Two previews fit together even after halving, so this is still final.
	if !w.Final || raw != retry || strings.Contains(stream, "<omitted-range>") || !strings.Contains(stream, "omitted_bytes") {
		t.Fatal("changed final state or missing previews")
	}
	window := foldAuditFixture(3)
	input.Delta = wscompact.FlattenSpan(wscompact.FlattenInput{AuditOK: true, Audit: window.Events}).FoldInput()
	w, ok = input.next(0, 0, 200_000, 0, 1800)
	if !ok || w.Final {
		t.Fatal("three oversized records should require an intermediate window")
	}
	retry, stream = summaryPromptParts(t, w.Prompt)
	if retry != strings.Replace(raw, `,"state":"fixed state"`, "", 1) || !strings.Contains(stream, "omitted_bytes") {
		t.Fatal("intermediate preview must keep the prior and task but omit fresh state")
	}
	if !reflect.DeepEqual(before, wsstate.FileIOCounters()) {
		t.Fatal("render added file operations")
	}
}

func TestPooledSummaryOverflowRotationLifecycle(t *testing.T) {
	for _, mode := range []string{"recover", "exhaust"} {
		t.Run(mode, func(t *testing.T) {
			pool := newControlledSummaryPool()
			if mode == "exhaust" {
				pool.err = overflowFixtureError()
			} else {
				pool.results = []summaryPoolResult{{err: overflowFixtureError()}}
				for i := 1; i < summaryFoldMaxPasses; i++ {
					pool.results = append(pool.results, summaryPoolResult{raw: fmt.Sprintf(`{"current_work":"pooled unique checkpoint %d","next_step":"continue"}`, i)})
				}
			}
			r, b, id, c := pooledTestRunnerWith(t, pool, func(o *Options) { o.AuditWindow = &evidenceWindowFixture{window: foldAuditFixture(96)} }, nil)
			logs := pooledSummaryLogs(t, c)
			c.do(func() { c.update(func(rec *Record) { rec.Model = "self-overflow" }) })
			if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
				t.Fatal(res)
			}
			first := awaitSummaryRequest(t, pool)
			var p *pendingRotation
			c.do(func() { p = c.summaryPending })
			close(pool.release)
			wstestutil.WaitSignal(t, "rotation after overflow", p.done)
			if err := awaitRotation(p); err != nil {
				t.Fatal(err)
			}
			c.do(func() {})
			pool.mu.Lock()
			requests := append([]EphemeralRequest(nil), pool.requests...)
			pool.mu.Unlock()
			for _, req := range requests {
				if req.Acquire != first.Acquire || req.Acquire.Model == "self-overflow" || req.Attribution.Role != summaryRolePrimary || strings.Contains(req.Prompt, "<omitted-range>") {
					t.Fatalf("changed tuple or omitted range: %+v", req.Acquire)
				}
			}
			starts, _, _ := b.snapshot()
			_, audit := b.latest().audits()
			if len(starts) != 2 || len(audit) != 1 {
				t.Fatalf("starts=%d cuts=%d", len(starts), len(audit))
			}
			cut := audit[0]
			if cut.Meta["prev_cut_id"] != "cut-prev" || strings.Contains(cut.Out, "<omitted-range>") || strings.Contains(logs.String(), "secret-body") {
				t.Fatalf("cut metadata or log: %v %s", cut.Meta, logs.String())
			}
			for key := range cut.Meta {
				if strings.HasPrefix(key, "omitted_") {
					t.Fatalf("unexpected %q", key)
				}
			}
			pass, exists := cut.Meta["summary_pass"]
			if mode == "exhaust" {
				if len(requests) != 7 || exists || !strings.Contains(cut.Out, "<dialog>") || !strings.Contains(cut.Out, "original task") || strings.Contains(cut.Out, "pooled unique checkpoint") {
					t.Fatalf("fallback calls=%d pass=%v checkpoint=%.500s", len(requests), pass, cut.Out)
				}
				assertSummaryLog(t, logs, id, "outcome", "mechanical")
				return
			}
			if len(requests) < 3 || pass != len(requests)-1 || strings.Contains(cut.Out, "<dialog>") || !strings.Contains(cut.Out, fmt.Sprintf("pooled unique checkpoint %d", pass)) {
				t.Fatalf("success calls=%d pass=%v checkpoint=%.500s", len(requests), pass, cut.Out)
			}
			var accepted strings.Builder
			for _, req := range requests[1:] {
				_, stream := summaryPromptParts(t, req.Prompt)
				accepted.WriteString(stream)
			}
			verifyFoldRecords(t, accepted.String(), 96)
			assertSummaryLog(t, logs, id, "outcome", "pooled")
		})
	}
}

func verifyFoldRecords(t *testing.T, stream string, count int) {
	t.Helper()
	for i := range count {
		marker := fmt.Sprintf("body-record-%03d", i)
		_, rest, ok := strings.Cut(stream, marker)
		if !ok || strings.Contains(rest, marker) {
			t.Fatalf("missing, duplicated or reordered %s", marker)
		}
		stream = rest
	}
}

// A fixture signal expires the parent without measuring elapsed wall time.
type foldDeadlineContext struct{ context.Context }

func (c foldDeadlineContext) Err() error {
	if c.Context.Err() != nil {
		return context.DeadlineExceeded
	}
	return nil
}
func (c foldDeadlineContext) Deadline() (time.Time, bool) {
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

func TestPromptTooLongClassifier(t *testing.T) {
	t.Parallel()
	for msg, want := range map[string]bool{
		"Prompt is too long · the request is ~1018531 tokens (limit 1000000)...": true,
		"Prompt is too long · ~1447063 tokens (limit 1000000)":                   true,
		"Prompt is too long: 210000 tokens > 200000 maximum":                     true,
		"prompt is too long":                        true,
		"Prompt is too long - x":                    true,
		"prompt is too long(":                       true,
		"historical output says prompt is too long": false,
		"prompt is too longer":                      false,
		"prompt is too long2":                       false,
	} {
		if got := promptTooLong(msg); got != want {
			t.Errorf("promptTooLong(%q)=%v want %v", msg, got, want)
		}
	}
}

func TestOverflowTokenCarrier(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		msg           string
		actual, limit int
	}{
		{"Prompt is too long · the request is ~1018531 tokens (limit 1000000)", 1018531, 1000000},
		{"Prompt is too long · ~1447063 tokens (limit 1000000)", 1447063, 1000000},
		{"Prompt is too long: 210000 tokens > 200000 maximum", 210000, 200000},
		{"Prompt is too long", 0, 0},
		{"Prompt is too long · ~12x tokens (limit 5)", 0, 0},
		{"Prompt is too long · ~100 tokens (limit 200)", 0, 0},
		{"Prompt is too long: 210000 tokens > 200000", 0, 0},
		{"API Error: 401 ~1447063 tokens (limit 1000000)", 0, 0},
	} {
		e, ok := claudeResultCause(claudeLine{Subtype: "error_during_execution", IsError: true, Result: tc.msg}).(*backendTurnError)
		if !ok {
			t.Fatalf("%q: not backendTurnError", tc.msg)
		}
		actual, limit, has := e.overflowTokens()
		if has != (tc.actual > 0) || actual != tc.actual || limit != tc.limit {
			t.Errorf("%q: got %d/%d/%v want %d/%d", tc.msg, actual, limit, has, tc.actual, tc.limit)
		}
	}
	unconfirmed := &backendTurnError{Message: "~1447063 tokens (limit 1000000)"}
	if _, _, ok := unconfirmed.overflowTokens(); ok {
		t.Fatal("unconfirmed error carried counts")
	}
}

// overflowFoldPass2 runs a fold whose first call fails with err and whose
// later calls succeed, returning pass-1 and pass-2 attempt diagnostics.
func overflowFoldPass2(t *testing.T, err error) (summaryFoldResult, map[string]int, map[string]int, []string) {
	t.Helper()
	var logs []string
	calls := 0
	pool := werkSummaryPool{run: func(context.Context, EphemeralRequest) (string, error) {
		calls++
		if calls == 1 {
			return "", err
		}
		return fmt.Sprintf(`{"current_work":"merged window %d"}`, calls), nil
	}}
	span := wscompact.FlattenSpan(wscompact.FlattenInput{AuditOK: true, Audit: foldAuditFixture(96).Events})
	r := runSummaryFold(context.Background(), summaryFold{
		Pool: pool, Request: EphemeralRequest{Acquire: AcquireSpec{Harness: BackendWerk, Model: "primary"}},
		Input: externalFoldInput(externalRotationInput{span: span}),
		Log:   func(step, class string) { logs = append(logs, step+":"+class) },
	})
	attempt := func(prefix string) map[string]int {
		for _, l := range logs {
			if strings.HasPrefix(l, "attempt:"+prefix+" ") {
				m := map[string]int{}
				for _, k := range []string{"effective_window", "fixed_bytes", "delta_bytes", "delta_budget"} {
					if _, serr := fmt.Sscanf(l[strings.Index(l, k+"=")+len(k)+1:], "%d", new(int)); serr != nil {
						t.Fatalf("no %s in %q", k, l)
					}
					fmt.Sscanf(l[strings.Index(l, k+"=")+len(k)+1:], "%d", ptrTo(m, k))
				}
				return m
			}
		}
		t.Fatalf("no attempt %s in %v", prefix, logs)
		return nil
	}
	return r, attempt("pass=1 attempt=1"), attempt("pass=2 attempt=1"), logs
}

func ptrTo(m map[string]int, k string) *mapIntScan { return &mapIntScan{m, k} }

type mapIntScan struct {
	m map[string]int
	k string
}

func (s *mapIntScan) Scan(state fmt.ScanState, verb rune) error {
	var n int
	if _, err := fmt.Fscan(state, &n); err != nil {
		return err
	}
	s.m[s.k] = n
	return nil
}

func TestSummaryFoldOverflowTokenRatio(t *testing.T) {
	t.Parallel()
	claude := func(msg string) error {
		return claudeResultCause(claudeLine{Subtype: "error_during_execution", IsError: true, Result: msg})
	}
	halve := func(first map[string]int) (int, int) {
		eff := first["effective_window"]
		return first["delta_bytes"] / 2, eff - max(1, wscompact.EstimateTokens(wscompact.FoldBudget(eff, first["fixed_bytes"])/2))
	}
	_, base1, base2, _ := overflowFoldPass2(t, overflowFixtureError())
	halfCap, halfEff := halve(base1)
	if base2["effective_window"] != halfEff || base2["delta_budget"] != min(halfCap, wscompact.FoldBudget(halfEff, base1["fixed_bytes"])) {
		t.Fatalf("baseline is not halving: %v %v", base1, base2)
	}
	for name, err := range map[string]error{
		"claude-countless": claude("Prompt is too long"),
		"claude-clamped":   claude("Prompt is too long · ~1344849 tokens (limit 1000000)"),
		"codex":            &CodexRPCError{Info: "ContextWindowExceeded"},
		"werk-http":        &werk.HTTPError{Status: 400, Code: "context_length_exceeded"},
	} {
		t.Run(name, func(t *testing.T) {
			r, _, p2, logs := overflowFoldPass2(t, err)
			if !r.Accepted || r.Outcome == "mechanical" || !reflect.DeepEqual(p2, base2) {
				t.Fatalf("not halving: %+v %v vs %v", r, p2, base2)
			}
			if strings.Contains(strings.Join(logs, " "), "tokens") {
				t.Fatal("message text leaked")
			}
		})
	}
	t.Run("live-shaped-recovers", func(t *testing.T) {
		r, _, _, _ := overflowFoldPass2(t, claude("Prompt is too long · ~1447063 tokens (limit 1000000)"))
		if !r.Accepted || r.Outcome == "mechanical" {
			t.Fatalf("no recovery: %+v", r)
		}
	})
	t.Run("tighter-than-half", func(t *testing.T) {
		r, p1, p2, logs := overflowFoldPass2(t, claude("Prompt is too long · ~2500000 tokens (limit 1000000)"))
		if !r.Accepted || r.Outcome == "mechanical" {
			t.Fatalf("no recovery: %+v", r)
		}
		f := 0.85 * 1000000 / 2500000
		eff := p1["effective_window"]
		usable := wscompact.EstimateTokens(wscompact.FoldBudget(eff, p1["fixed_bytes"]))
		wantEff := eff - max(1, int(math.Ceil((1-f)*float64(usable))))
		wantCap := int(float64(p1["delta_bytes"]) * f)
		if p2["effective_window"] != wantEff || p2["delta_budget"] != min(wantCap, wscompact.FoldBudget(wantEff, p1["fixed_bytes"])) {
			t.Fatalf("got %v want eff=%d cap=%d", p2, wantEff, wantCap)
		}
		if wantEff >= halfEff || p2["effective_window"] == base2["effective_window"] {
			t.Fatalf("not tighter than halving: %d vs %d", wantEff, halfEff)
		}
		if strings.Contains(strings.Join(logs, " "), "tokens") {
			t.Fatal("message text leaked")
		}
	})
}
