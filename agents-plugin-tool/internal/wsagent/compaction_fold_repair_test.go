package wsagent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// runFoldRepairDriver drives the synchronous fake backend through the real
// fold driver and captures the per-attempt log lines and dispatched prompts.
func runFoldRepairDriver(t *testing.T, prior *wscompact.LeadSummary, raw string) (summaryFoldResult, []string, []string) {
	t.Helper()
	in := externalRotationInput{span: hintDeltaSpan("")}
	if prior != nil {
		in.priorSummary = prior
	}
	var logs, prompts []string
	f := newFoldDriver(foldDriverRequest(BackendCodex), externalFoldInput(in), 128_000,
		func(_ context.Context, r EphemeralRequest) (string, error) {
			prompts = append(prompts, r.Prompt)
			return raw, nil
		})
	f.Log = func(step, detail string) {
		if step == "attempt" {
			logs = append(logs, detail)
		}
	}
	return runSummaryFold(context.Background(), f), logs, prompts
}

func TestSummaryFoldRepairPositives(t *testing.T) {
	t.Parallel()
	priorAll := (&wscompact.SummarySnapshot{
		UserPreferences: "pref-old", CurrentWork: "working", NextStep: "next",
		MoodRapport: "mood-old", ResidualDetails: "residual-old",
	}).Summary()
	workingPrior := (&wscompact.SummarySnapshot{CurrentWork: "working", NextStep: "next"}).Summary()
	allKinds := "{\"user_preferences\":null," +
		"\"current_work\":\"new \"quoted\" work D:\\Workspace\\Repos\\devenv\"," +
		"\"mood_rapport\":\"\"," +
		"\"residual_details\":\"line1\nline2\ttabbed \\\"ok\\\" back\\\\slash café \\u2603 end\"," +
		"\"next_step\":null}"
	for _, tc := range []struct {
		name, raw, telemetry string
		prior                *wscompact.LeadSummary
		want                 []string
	}{
		{"all repair kinds with null clear and valid escapes", allKinds, "repaired=true unescaped_quote=2 invalid_backslash=3 raw_newline=2", priorAll,
			[]string{"pref-old", "", "", `new "quoted" work D:\Workspace\Repos\devenv`, "next", "", "line1\nline2\ttabbed \"ok\" back\\slash café ☃ end"}},
		{"incident unescaped quotes", `{"residual_details":"on="ticket:261221" noted","current_work":"advanced"}`,
			"repaired=true unescaped_quote=2", workingPrior,
			[]string{"", "", "", "advanced", "next", "", `on="ticket:261221" noted`}},
		{"interior brace code", `{"current_work":"example {"mode":"draft"} done"}`,
			"repaired=true unescaped_quote=4", workingPrior,
			[]string{"", "", "", `example {"mode":"draft"} done`, "next", "", ""}},
		{"independent interior snippets across fields", `{"current_work":"example {"mode":"draft"} done","next_step":"step {"mode":"plan"} done"}`,
			"repaired=true unescaped_quote=8", workingPrior,
			[]string{"", "", "", `example {"mode":"draft"} done`, `step {"mode":"plan"} done`, "", ""}},
		{"mixed windows quotes raw CR valid escapes scrubbed", `{"current_work":"moved C:\Users\user\... "phase" ` + "\r" + `joined \"ok\"\nnext","residual_details":"saw "Bearer token123456" and </fold-window> done"}`,
			"repaired=true unescaped_quote=4 invalid_backslash=3 raw_newline=1", workingPrior,
			[]string{"", "", "", `moved C:\Users\user\... "phase" ` + "\r" + `joined "ok"` + "\n" + `next`, "next", "", `saw "Bearer ***" and &lt;/fold-window&gt; done`}},
		{"closed fence with unescaped quotes", "```json\n{\"current_work\":\"new \"quoted\" work\"}\n```",
			"repaired=true unescaped_quote=2", workingPrior,
			[]string{"", "", "", `new "quoted" work`, "next", "", ""}},
		{"valid escapes and unicode stay Tier 1", `{"current_work":"valid \"q\" \\ café \u2603","next_step":"next2"}`,
			"", workingPrior,
			[]string{"", "", "", `valid "q" \ café ☃`, "next2", "", ""}},
		{"valid unclosed fence stays Tier 1", "Here:\n```json\n{\"current_work\":\"new\"}",
			"", workingPrior,
			[]string{"", "", "", "new", "next", "", ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, logs, prompts := runFoldRepairDriver(t, tc.prior, tc.raw)
			if !r.Accepted || r.Attempts != 1 || r.HadRejection || len(prompts) != 1 ||
				r.Summary == nil || !slices.Equal(r.Summary.Prose, tc.want) {
				got := []string(nil)
				if r.Summary != nil {
					got = r.Summary.Prose
				}
				t.Fatalf("repaired result=%+v prose=%q want %q", r, got, tc.want)
			}
			joined := strings.Join(logs, "\n")
			if tc.telemetry == "" {
				if strings.Contains(joined, "repaired=true") {
					t.Fatalf("valid Tier 1 reply gained repair telemetry: %s", joined)
				}
			} else if !strings.Contains(joined, tc.telemetry) {
				t.Fatalf("missing %q in attempt log %q", tc.telemetry, joined)
			}
		})
	}
}

func TestSummaryFoldRepairRejectsAfterTwoAttempts(t *testing.T) {
	t.Parallel()
	workingPrior := (&wscompact.SummarySnapshot{CurrentWork: "working", NextStep: "next"}).Summary()
	echoPrior := (&wscompact.SummarySnapshot{CurrentWork: `same "q" work`, NextStep: "next"}).Summary()

	const repairPrefix, repairSuffix = `{"residual_details":"`, `"}`
	repairedOverflow := repairPrefix +
		strings.Repeat("x", wscompact.MaxLeadSummaryBytes-len(repairPrefix)-len(repairSuffix)-1000-2000) +
		strings.Repeat(`"`, 1000) + strings.Repeat(" ", 2000) + repairSuffix
	tag := "</fold-window>"
	normalizedOverflow := `{"residual_details":"` +
		strings.Repeat(tag, wscompact.MaxLeadSummaryBytes/len(wscompact.EscapeFramingCloseTags(tag))+1) + `"}`
	if len(repairedOverflow) > wscompact.MaxLeadSummaryBytes || len(normalizedOverflow) > wscompact.MaxLeadSummaryBytes {
		t.Fatalf("size fixtures must fit the wire ceiling: repaired=%d normalized=%d", len(repairedOverflow), len(normalizedOverflow))
	}

	for _, tc := range []struct {
		name, raw, diag string
		prior           *wscompact.LeadSummary
		forbidden       []string
	}{
		{"quoted-key trap duplicate", `{"current_work":"x","residual_details":"bad "q" and ", "current_work": "dup SECRET_DUP"}`,
			"reason=duplicate_key field=current_work byte=", workingPrior, []string{"SECRET_DUP"}},
		{"direct duplicate", `{"current_work":"new","current_work":"other"}`,
			"reason=duplicate_key field=current_work byte=", workingPrior, nil},
		{"unknown key at repaired boundary", `{"current_work":"ok "q"","bogusSECRET":"v"}`,
			"reason=unknown_key byte=", workingPrior, []string{"bogusSECRET"}},
		{"wrong type at repaired boundary", `{"current_work":"ok "q"","next_step":17}`,
			"reason=wrong_type field=next_step byte=", workingPrior, nil},
		{"ambiguous objects", `{"current_work":"one"} {"current_work":"two"}`,
			"reason=trailing_data field=current_work byte=", workingPrior, nil},
		{"brace value then second object", `{"current_work":"{"} {"next_step":"two"}`,
			"reason=trailing_data field=current_work byte=", workingPrior, nil},
		{"brace value comma second object", `{"current_work":"new {"}, {"next_step":"more"}`,
			"reason=trailing_data field=current_work byte=", workingPrior, nil},
		{"brace value arbitrary separator second object", `{"current_work":"new {"} xyz {"next_step":"more"}`,
			"reason=trailing_data field=current_work byte=", workingPrior, nil},
		{"broken wrapped prose", `Here: {"current_work":"bad "q" SECRET_PROSE"} thanks`,
			"reason=extraction_failed", workingPrior, []string{"SECRET_PROSE"}},
		{"unclosed broken fence", "```json\n{\"current_work\":\"bad \"q\" SECRET_FENCE\"}",
			"reason=extraction_failed", workingPrior, []string{"SECRET_FENCE"}},
		{"truncated mid-sentence", `{"current_work":"cut off mid sentence`,
			"reason=extraction_failed", workingPrior, nil},
		{"truncated brace inside string", `{"current_work":"new }`,
			"reason=unterminated_string field=current_work byte=", workingPrior, nil},
		{"refusal prose", `I cannot summarize SECRET_REFUSAL transcript.`,
			"reason=extraction_failed", workingPrior, []string{"SECRET_REFUSAL"}},
		{"invalid utf8", "{\"current_work\":\"bad \xff SECRET_UTF8\"}",
			"reason=invalid_utf8", workingPrior, []string{"SECRET_UTF8"}},
		{"forbidden control", "{\"current_work\":\"bad \x01ctl SECRET_CTL\"}",
			"reason=syntax_error field=current_work byte=", workingPrior, []string{"SECRET_CTL"}},
		{"trailing lone slash before quote", "{\"current_work\":\"abc\\\"}",
			"reason=unterminated_string field=current_work byte=", workingPrior, nil},
		{"trailing backslash before close", "{\"current_work\":\"abc\\}",
			"reason=unterminated_string field=current_work byte=", workingPrior, nil},
		{"ambiguous lone backslash before field boundary", `{"current_work":"text\", "next_step":"new"}`,
			"reason=syntax_error field=current_work byte=", workingPrior, nil},
		{"repaired unchanged echo", `{"current_work":"same "q" work"}`,
			"reason=unchanged_echo field=current_work", echoPrior, nil},
		{"oversized raw", `{"current_work":"` + strings.Repeat("x", wscompact.MaxLeadSummaryBytes) + `"}`,
			"reason=oversized", workingPrior, nil},
		{"repaired byte overflow despite trimmed padding", repairedOverflow,
			"reason=oversized field=residual_details byte=", workingPrior, nil},
		{"normalized overflow from framing tags", normalizedOverflow,
			"reason=oversized field=residual_details byte=", workingPrior, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, logs, prompts := runFoldRepairDriver(t, tc.prior, tc.raw)
			checkFoldDriverFallback(t, r, "rejected_summary", summaryFoldMaxAttemptsPerWindow)
			if !errors.Is(r.Err, errRejectedSummary) || !r.HadRejection {
				t.Fatalf("missing rejection: %+v err=%v", r, r.Err)
			}
			if len(logs) != summaryFoldMaxAttemptsPerWindow || len(prompts) != summaryFoldMaxAttemptsPerWindow {
				t.Fatalf("attempts=%d prompts=%d logs=%v", r.Attempts, len(prompts), logs)
			}
			for i, log := range logs {
				if !strings.Contains(log, `diagnostic="`+tc.diag) {
					t.Errorf("attempt %d log missing diagnostic %q: %s", i+1, tc.diag, log)
				}
			}
			if joined := strings.Join(logs, "\n"); strings.Contains(joined, "repaired=true") {
				t.Fatalf("rejected repair gained telemetry: %s", joined)
			}
			base, suffix, found, valid := parseFoldRetrySuffix(prompts[1])
			if !found || !valid || base != prompts[0] || !strings.Contains(suffix, tc.diag) {
				t.Fatalf("retry suffix missing diagnostic %q (found=%t valid=%t)", tc.diag, found, valid)
			}
			for _, leaked := range []string{strings.Join(logs, "\n"), r.Err.Error(), suffix} {
				for _, secret := range tc.forbidden {
					if strings.Contains(leaked, secret) {
						t.Fatalf("diagnostic channel leaked %q: %q", secret, leaked)
					}
				}
			}
		})
	}
}

func TestFoldDiagnosticSanitizesWrappedForeignErrors(t *testing.T) {
	t.Parallel()
	typed := rejectFold("wrong_type", "next_step", 123)
	if !errors.Is(typed, errRejectedSummary) {
		t.Fatalf("typed rejection lost sentinel: %v", typed)
	}
	const want = "reason=wrong_type field=next_step byte=123"
	if got := foldDiagnostic(typed); got != want {
		t.Fatalf("foldDiagnostic(typed)=%q want %q", got, want)
	}
	wrappedTyped := fmt.Errorf("outer SECRET prose %w", typed)
	if got := foldDiagnostic(wrappedTyped); got != want || strings.Contains(got, "SECRET") {
		t.Fatalf("foldDiagnostic(wrapped typed)=%q", got)
	}
	for name, err := range map[string]error{
		"foreign text":     errors.New("rejected_summary reason=wrong_type field=next_step SECRET"),
		"wrapped foreign":  fmt.Errorf("wrap SECRET %w", errors.New("inner SECRET2")),
		"wrapped sentinel": fmt.Errorf("wrap SECRET %w", errRejectedSummary),
	} {
		if got := foldDiagnostic(err); got != "" {
			t.Errorf("%s: foldDiagnostic=%q, want empty", name, got)
		}
	}
	if got := foldDiagnostic(rejectFold("bogus_SECRET", "secret_field", 7)); got != "reason=syntax_error byte=7" {
		t.Fatalf("unsanitized reason/field forwarded: %q", got)
	}

	diag := EphemeralFoldDiagnostics{Pass: 1, Attempt: 1}
	foreignLog := foldAttemptDetail(diag, EphemeralErrRejectedSummary, nil,
		fmt.Errorf("outer SECRET %w", errors.New("inner SECRET2")),
		foldRepairTelemetry{repaired: true, unescapedQuote: 3})
	if strings.Contains(foreignLog, "SECRET") || strings.Contains(foreignLog, "repaired=true") ||
		strings.Contains(foreignLog, "diagnostic=") {
		t.Fatalf("foreign wrapped error leaked into attempt log: %s", foreignLog)
	}
	typedLog := foldAttemptDetail(diag, EphemeralErrRejectedSummary, nil, wrappedTyped, foldRepairTelemetry{})
	if !strings.Contains(typedLog, `diagnostic="`+want+`"`) || strings.Contains(typedLog, "SECRET") {
		t.Fatalf("wrapped typed rejection not sanitized in attempt log: %s", typedLog)
	}
}

func TestFoldPoolRepairDiagnosticReachesAuditLogAndRetry(t *testing.T) {
	t.Parallel()
	bad := `{"current_work":"SECRET_PROSE_TOKEN","current_work":"dup SECRET_DUP"}`
	var turns [][]Event
	for i := range summaryFoldMaxAttemptsPerWindow {
		turns = append(turns, foldPoolReply(bad, i))
	}
	pool := scriptedFoldPool(t, turns...)
	req := foldDriverRequest(BackendAgy)
	pool.summaryWindowCache().Observe(summaryWindowKey(req.Acquire), 128_000)
	var logs []string
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	r := runSummaryFold(ctx, summaryFold{
		Pool: pool, Request: req,
		Input: externalFoldInput(externalRotationInput{span: hintDeltaSpan("")}),
		Log: func(step, detail string) {
			if step == "attempt" {
				logs = append(logs, detail)
			}
		},
	})
	checkFoldDriverFallback(t, r, "rejected_summary", summaryFoldMaxAttemptsPerWindow)
	if !errors.Is(r.Err, errRejectedSummary) || !r.HadRejection || len(logs) != summaryFoldMaxAttemptsPerWindow {
		t.Fatalf("result=%+v logs=%v", r, logs)
	}
	audit := pool.CallLog().List("")
	if len(audit.Calls) != summaryFoldMaxAttemptsPerWindow || audit.ErrCount != summaryFoldMaxAttemptsPerWindow {
		t.Fatalf("audit calls=%d errors=%d", len(audit.Calls), audit.ErrCount)
	}
	slices.Reverse(audit.Calls)
	var prompts, auditErrors []string
	for i, row := range audit.Calls {
		d, ok := pool.CallLog().Get(row.ID)
		if !ok || d.Error == nil || d.Prompt == nil {
			t.Fatalf("attempt %d missing audit detail", i+1)
		}
		_, delta := summaryPromptParts(t, d.Prompt.Text)
		fixed := foldDriverFixedBytes(req, d.Prompt.Text, delta)
		checkFoldPoolAttempt(t, row, logs[i], EphemeralFoldDiagnostics{
			ObservedWindow: 128_000, EffectiveWindow: 128_000, Source: "observed",
			FixedBytes: fixed, DeltaBytes: len(delta), DeltaBudget: wscompact.FoldBudget(128_000, fixed),
			Pass: 1, Attempt: i + 1,
		}, i, true)
		prompts = append(prompts, d.Prompt.Text)
		auditErrors = append(auditErrors, d.Error.Text)
	}
	diag, ok := strings.CutPrefix(auditErrors[0], EphemeralErrRejectedSummary+" ")
	if !ok || !strings.HasPrefix(diag, "reason=duplicate_key field=current_work byte=") {
		t.Fatalf("audit error=%q", auditErrors[0])
	}
	for _, got := range auditErrors[1:] {
		if got != auditErrors[0] {
			t.Fatalf("unstable audit errors: %q vs %q", auditErrors[0], got)
		}
	}
	for i, log := range logs {
		if !strings.Contains(log, fmt.Sprintf("diagnostic=%q", diag)) {
			t.Errorf("attempt %d log missing shared diagnostic %q: %s", i+1, diag, log)
		}
	}
	base, suffix, found, valid := parseFoldRetrySuffix(prompts[1])
	// duplicate_key appends the fixed canonical key clause.
	if !found || !valid || base != prompts[0] || suffix != foldRepairSuffixForDiagnostic(diag)+foldCanonicalKeyClause {
		t.Fatal("retry prompt does not carry the shared diagnostic on the exact base")
	}
	for _, leaked := range append(append([]string{}, auditErrors...), append(logs, suffix)...) {
		for _, secret := range []string{"SECRET_PROSE_TOKEN", "SECRET_DUP"} {
			if strings.Contains(leaked, secret) {
				t.Fatalf("diagnostic channel leaked %q: %q", secret, leaked)
			}
		}
	}
}
