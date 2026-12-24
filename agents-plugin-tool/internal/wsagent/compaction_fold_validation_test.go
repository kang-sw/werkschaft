package wsagent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Exercise the raw-return SupervisorPool path too. Substantive windows must
// never fall through to zero-delta salvage just because a prior exists.
func TestSummaryFoldRejectsIneffectiveUpdates(t *testing.T) {
	t.Parallel()
	span := hintDeltaSpan("")
	prior := &wscompact.SummarySnapshot{CurrentWork: "working", NextStep: "next"}
	for _, tc := range []struct {
		name, raw string
	}{
		{"no reply", ""},
		{"blank", " \t\n"},
		{"empty object", "{}"},
		{"null", "null"},
		{"null only", `{"current_work":null}`},
		{"clear only", `{"current_work":""}`},
		{"blank field", `{"current_work":" \t "}`},
		{"wrong type", `{"current_work":17}`},
		{"unknown", `{"other":"unlisted"}`},
		{"unknown with change", `{"other":null,"next_step":"new"}`},
		{"wrong type with change", `{"current_work":false,"next_step":"new"}`},
		{"duplicate", `{"current_work":null,"current_work":"new"}`},
		{"malformed", `{"current_work":"new"`},
		{"trailing", `{"current_work":"new"} {}`},
		{"array", `[{"current_work":"new"}]`},
		{"reread only", `{"reread":["README.md"]}`},
	} {
		for _, withPrior := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/prior=%t", tc.name, withPrior), func(t *testing.T) {
				in := externalRotationInput{span: span}
				if withPrior {
					in.priorSummary = prior.Summary()
				}
				f := newFoldDriver(foldDriverRequest(BackendCodex), externalFoldInput(in), 128_000,
					func(context.Context, EphemeralRequest) (string, error) { return tc.raw, nil })
				r := runSummaryFold(context.Background(), f)
				checkFoldDriverFallback(t, r, "rejected_summary", summaryFoldMaxAttemptsPerWindow)
				if !errors.Is(r.Err, errRejectedSummary) || !r.HadRejection {
					t.Fatalf("missing rejection: %+v", r)
				}
			})
		}
	}
}

func TestSummaryFoldAcceptsExtractedJSONReplies(t *testing.T) {
	t.Parallel()
	span := hintDeltaSpan("")
	prior := &wscompact.SummarySnapshot{CurrentWork: "working", NextStep: "next"}
	for _, tc := range []struct {
		name, raw, want string
	}{
		{"json fence", "Here:\n```json\n{\"current_work\":\"new\"}\n```\nDone", "new"},
		{"plain fence", "Here:\n```\n{\"current_work\":\"new\"}\n```\nDone", "new"},
		{"prose wrapped", `Preamble prose. {"current_work":"new"} Epilogue prose.`, "new"},
		{"escaped fences in string", "{\"current_work\":\"keep ```go\\nfmt.Println()\\n``` fence\"}", "keep ```go\nfmt.Println()\n``` fence"},
		{"unclosed fence", "Here:\n```json\n{\"current_work\":\"new\"}", "new"},
		{"stray brace after json", `{"current_work":"new"} }`, "new"},
	} {
		for _, withPrior := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/prior=%t", tc.name, withPrior), func(t *testing.T) {
				in := externalRotationInput{span: span}
				if withPrior {
					in.priorSummary = prior.Summary()
				}
				f := newFoldDriver(foldDriverRequest(BackendCodex), externalFoldInput(in), 128_000,
					func(context.Context, EphemeralRequest) (string, error) { return tc.raw, nil })
				r := runSummaryFold(context.Background(), f)
				if !r.Accepted || r.HadRejection || r.Attempts != 1 || r.Pass != 1 || r.Summary == nil ||
					r.Summary.Prose[3] != tc.want {
					t.Fatalf("accepted extraction result=%+v want=%q", r, tc.want)
				}
			})
		}
	}
}

func TestSummaryFoldRejectsExtractionCandidates(t *testing.T) {
	t.Parallel()
	span := hintDeltaSpan("")
	prior := &wscompact.SummarySnapshot{CurrentWork: "working", NextStep: "next"}
	for _, tc := range []struct {
		name, raw string
	}{
		{"oversized wrapped", strings.Repeat("x", wscompact.MaxLeadSummaryBytes) + ` {"current_work":"new"}`},
		{"ambiguous objects", `{"current_work":"one"} {"current_work":"two"}`},
		{"truncated with brace in string", `{"current_work":"new }`},
		{"malformed fenced body", "```json\n{\"current_work\": }\n```"},
		{"empty object in prose and object", `Result {} and {"current_work":"new"}`},
		{"wrapper object", `{"summary":{"current_work":"new"}}`},
	} {
		for _, withPrior := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/prior=%t", tc.name, withPrior), func(t *testing.T) {
				in := externalRotationInput{span: span}
				if withPrior {
					in.priorSummary = prior.Summary()
				}
				f := newFoldDriver(foldDriverRequest(BackendCodex), externalFoldInput(in), 128_000,
					func(context.Context, EphemeralRequest) (string, error) { return tc.raw, nil })
				r := runSummaryFold(context.Background(), f)
				checkFoldDriverFallback(t, r, "rejected_summary", summaryFoldMaxAttemptsPerWindow)
				if !errors.Is(r.Err, errRejectedSummary) || !r.HadRejection {
					t.Fatalf("missing rejection: %+v", r)
				}
			})
		}
	}
}

func TestSummaryFoldEffectiveWorkerUpdate(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("recorded detail ", 5000) + "end"
	prior := &wscompact.SummarySnapshot{UserPreferences: "keep", CurrentWork: "working", NextStep: "next", MoodRapport: "clear me", ResidualDetails: long}
	explicit := wscompact.NewLeadDraft()
	explicit.Has[3], explicit.Prose[3] = true, "caller task"
	explicit.Has[4] = true // Authoritative clear.
	resolved := &wscompact.LeadSummary{Paths: []string{"README.md"}}
	v := foldValidator{prior: prior.Summary(), substantive: true, explicit: explicit, resolved: resolved}
	for name, raw := range map[string]string{
		"masked change":   `{"current_work":"different"}`,
		"masked by clear": `{"next_step":"different"}`,
		"echo and clear":  `{"user_preferences":" keep ","residual_details":""}`,
		"long echo":       `{"residual_details":"` + long + `"}`,
		"full echo":       `{"user_preferences":"keep","current_work":"working","next_step":"next","mood_rapport":"clear me","residual_details":"` + long + `"}`,
		"over limit":      `{"residual_details":"` + strings.Repeat("x", wscompact.MaxLeadSummaryBytes) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			if got, class, _, _ := v.validate(context.Background(), raw); got != nil || class != "rejected_summary" {
				t.Fatalf("ineffective reply produced class=%q summary=%v", class, got != nil)
			}
		})
	}
	for _, change := range []string{"x", long + " updated"} {
		raw := `{"user_preferences":null,"current_work":"masked","next_step":"masked","residual_details":"` + change + `","mood_rapport":""}`
		got, class, _, _ := v.validate(context.Background(), raw)
		if class != "succeeded" || got == nil || !slices.Equal(got.Paths, resolved.Paths) ||
			!slices.Equal(got.Prose, []string{"keep", "", "", "caller task", "", "", change}) {
			t.Fatalf("mixed update with %d changed bytes lost prose or caller fields: class=%s", len(change), class)
		}
	}
}

func TestSummaryFoldZeroDelta(t *testing.T) {
	t.Parallel()
	prior := &wscompact.SummarySnapshot{CurrentWork: "working", NextStep: "next"}
	for _, tc := range []struct {
		raw, want string
	}{
		{"{}", "working"},
		{`{"current_work":""}`, ""},
		{`{"current_work":null}`, "working"},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			in := externalFoldInput(externalRotationInput{priorSummary: prior.Summary()})
			f := newFoldDriver(foldDriverRequest(BackendCodex), in, 128_000,
				func(context.Context, EphemeralRequest) (string, error) { return tc.raw, nil })
			r := runSummaryFold(context.Background(), f)
			if !r.Accepted || r.HadRejection || r.Attempts != 1 || r.Pass != 1 || r.Summary == nil ||
				r.Summary.Prose[3] != tc.want || r.Summary.Prose[4] != "next" {
				t.Fatalf("zero delta result=%+v", r)
			}
		})
	}
}

// The fake backend supplies only transport events. Discovery, validation,
// usage capture and audit publication all run in the real EphemeralPool.
func scriptedFoldPool(t *testing.T, turns ...[]Event) *EphemeralPool {
	t.Helper()
	var seq atomic.Int32
	backend := &fakeEphemeralBackend{newProc: func(_ StartSpec, id int) *fakeEphemeralProcess {
		p := newFakeEphemeralProcess(id, true)
		p.onSend = func(p *fakeEphemeralProcess, _ string) {
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.closed {
				return
			}
			i := int(seq.Add(1)) - 1
			if i >= len(turns) {
				p.events <- Event{TurnEnd: true, TurnError: "unexpected extra attempt"}
				return
			}
			for _, ev := range turns[i] {
				p.events <- ev
			}
		}
		return p
	}}
	return newFoldPool(t, EphemeralPoolOptions{
		Backends:           map[string]Backend{BackendAgy: backend},
		ResolveAccountSlot: func(string, string) (string, error) { return "", nil },
	})
}

func foldPoolReply(raw string, thought int) []Event {
	events := []Event{{Live: &wslive.Event{Kind: wslive.KindReply, Text: raw, Final: true}}}
	return append(events, ephemeralACPResult("end_turn", map[string]int{"inputTokens": 81, "outputTokens": 23, "thoughtTokens": thought})...)
}

func checkFoldPoolAttempt(t *testing.T, row EphemeralCallSummary, log string, want EphemeralFoldDiagnostics, thought int, rejected bool) {
	t.Helper()
	class := "succeeded"
	want.Validation = "accepted"
	if rejected {
		want.Validation, class = "rejected", "rejected_summary"
		if row.Status != EphemeralStatusFailed || !row.Flags.Rejected || row.ErrorCode == nil || *row.ErrorCode != class {
			t.Fatalf("rejected attempt recorded as %+v", row)
		}
	} else if row.Status != EphemeralStatusSucceeded || row.Flags.Rejected || row.ErrorCode != nil {
		t.Fatalf("accepted attempt recorded as %+v", row)
	}
	if row.Fold == nil || *row.Fold != want {
		t.Fatalf("diagnostics=%+v want %+v", row.Fold, want)
	}
	checkEphemeralOutput(t, row.Usage, int64(thought), int64(23-thought))
	if row.Usage.Input != 81 || row.Usage.Output != 23 {
		t.Fatalf("unexpected usage=%+v", row.Usage)
	}
	for _, field := range []string{
		fmt.Sprintf("pass=%d attempt=%d", want.Pass, want.Attempt),
		fmt.Sprintf("observed_window=%d effective_window=%d source=%s", want.ObservedWindow, want.EffectiveWindow, want.Source),
		fmt.Sprintf("fixed_bytes=%d delta_bytes=%d delta_budget=%d", want.FixedBytes, want.DeltaBytes, want.DeltaBudget),
		fmt.Sprintf("validation=%s rejected=%t class=%q", want.Validation, rejected, class),
		fmt.Sprintf("thought_tokens=%d visible_output_tokens=%d", thought, 23-thought),
	} {
		if !strings.Contains(log, field) {
			t.Errorf("missing %q in %q", field, log)
		}
	}
}

func TestFoldPoolMiddleWindowRejection(t *testing.T) {
	t.Parallel()
	const tokens = 25_000
	span := foldDriverSpan(t, slices.Repeat([]int{1800}, 18)...)
	for _, exhaust := range []bool{false, true} {
		t.Run(fmt.Sprintf("exhaust=%t", exhaust), func(t *testing.T) {
			replies := []string{`{"current_work":"first"}`, "{}", `{"current_work":"repaired middle"}`, `{"next_step":"last"}`}
			wantErrors := 1
			passes, attempts := []int{1, 2, 2, 3}, []int{1, 1, 2, 1}
			if exhaust {
				wantErrors = summaryFoldMaxAttemptsPerWindow
				replies, passes, attempts = replies[:1], []int{1}, []int{1}
				for i := range summaryFoldMaxAttemptsPerWindow {
					replies, passes, attempts = append(replies, "{}"), append(passes, 2), append(attempts, i+1)
				}
			}
			var turns [][]Event
			for i, raw := range replies {
				turns = append(turns, foldPoolReply(raw, 10+i))
			}
			pool := scriptedFoldPool(t, turns...)
			req := foldDriverRequest(BackendAgy)
			pool.summaryWindowCache().Observe(summaryWindowKey(req.Acquire), tokens)
			input := externalFoldInput(externalRotationInput{span: span, summaryState: "fresh agenda", hint: "final hint"})
			var logs []string
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			r := runSummaryFold(ctx, summaryFold{
				Pool: pool, Request: req, Input: input,
				Log: func(step, detail string) {
					if step == "attempt" {
						logs = append(logs, detail)
					}
				},
			})
			audit := pool.CallLog().List("")
			if !r.HadRejection || r.Attempts != len(replies) || len(logs) != len(replies) ||
				len(audit.Calls) != len(replies) || audit.ErrCount != wantErrors {
				t.Fatalf("result=%+v calls=%d errors=%d logs=%v", r, len(audit.Calls), audit.ErrCount, logs)
			}
			slices.Reverse(audit.Calls)
			var prompts []string
			var accepted strings.Builder
			for i, row := range audit.Calls {
				d, ok := pool.CallLog().Get(row.ID)
				if !ok || d.Prompt == nil || d.Output == nil || d.Output.Text != replies[i] || row.Role != summaryRolePrimary {
					t.Fatalf("attempt %d: missing prompt or incorrect output: %+v", i, d.Output)
				}
				prompt := d.Prompt.Text
				prompts = append(prompts, prompt)
				snapshot, delta := summaryPromptParts(t, prompt)
				pass, attempt := passes[i], attempts[i]
				if !strings.HasPrefix(prompt, foldWindowOpen(pass, 3, pass == 3)) ||
					strings.Count(delta, "body-record-") != 6 || !strings.Contains(delta, fmt.Sprintf("body-record-%03d", (pass-1)*6)) ||
					strings.Contains(snapshot, "fresh agenda") != (pass == 3) || strings.Contains(prompt, "final hint") != (pass == 3) {
					t.Fatalf("attempt %d: wrong window %.100s", i, prompt)
				}
				if pass == 2 && !strings.Contains(snapshot, `"current_work":"first"`) || pass == 3 && !strings.Contains(snapshot, `"current_work":"repaired middle"`) {
					t.Fatalf("pass %d lost prior: %s", pass, snapshot)
				}
				rejected := replies[i] == "{}"
				if !rejected {
					accepted.WriteString(delta)
				}
				fixed := foldDriverFixedBytes(req, prompt, delta)
				checkFoldPoolAttempt(t, row, logs[i], EphemeralFoldDiagnostics{
					ObservedWindow: tokens, EffectiveWindow: tokens, Source: "observed",
					FixedBytes: fixed, DeltaBytes: len(delta), DeltaBudget: wscompact.FoldBudget(tokens, fixed),
					Pass: pass, Attempt: attempt,
				}, 10+i, rejected)
			}
			for i := 2; i < len(prompts) && passes[i] == 2; i++ {
				if prompts[i] != prompts[1]+foldRepairSuffixForDiagnostic("reason=empty_update") {
					t.Fatal("repair changed the middle window or lost its diagnostic")
				}
			}
			if exhaust {
				checkFoldDriverFallback(t, r, "rejected_summary", 1+summaryFoldMaxAttemptsPerWindow)
				return
			}
			full, _ := span.Render(1)
			if !r.Accepted || r.Pass != 3 || r.Summary == nil || r.Summary.Prose[3] != "repaired middle" ||
				r.Summary.Prose[4] != "last" || accepted.String() != full {
				t.Fatalf("repaired fold failed to carry the full chain: %+v", r)
			}
		})
	}
}

func TestFoldPoolFallbackOverflowDiagnostics(t *testing.T) {
	t.Parallel()
	pool := scriptedFoldPool(t,
		foldPoolReply("OK", 0), // No live capacity on the cold probe.
		[]Event{{TurnEnd: true, TurnErrorVal: overflowFixtureError()}},
		foldPoolReply(`{"current_work":"first"}`, 2),
		foldPoolReply(`{"current_work":"second"}`, 3),
	)
	span := foldDriverSpan(t, slices.Repeat([]int{1800}, 6)...)
	req := foldDriverRequest(BackendAgy)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	r := runSummaryFold(ctx, summaryFold{Pool: pool, Request: req, Input: externalFoldInput(externalRotationInput{span: span})})
	rows := pool.CallLog().List("").Calls
	if !r.Accepted || r.Pass != 2 || r.Attempts != 3 || r.HadRejection || len(rows) != 4 {
		t.Fatalf("overflow result=%+v calls=%d", r, len(rows))
	}
	slices.Reverse(rows)
	first := rows[1].Fold
	if rows[0].Fold != nil || rows[0].Role != "compaction-window-probe" || first == nil ||
		first.Source != "fallback" || first.ObservedWindow != 0 || first.EffectiveWindow != 200_000 ||
		first.Pass != 1 || first.Validation != "failed" || rows[1].Flags.Rejected || rows[1].Status != EphemeralStatusFailed {
		t.Fatalf("probe or failed fallback diagnostics incorrect: %+v", first)
	}
	learned := pool.summaryWindowCache().ResolveWindow(ctx, summaryWindowKey(req.Acquire), nil)
	for i, row := range rows[2:] {
		d := row.Fold
		if d == nil || d.Source != "overflow" || d.ObservedWindow != 0 || d.EffectiveWindow >= first.EffectiveWindow ||
			d.EffectiveWindow != learned.Effective || d.DeltaBudget != first.DeltaBytes/2 || d.DeltaBytes != d.DeltaBudget ||
			d.Pass != i+2 || d.Attempt != 1 || d.Validation != "accepted" {
			t.Fatalf("after overflow: %+v learned=%+v", d, learned)
		}
	}
}

func TestFoldPoolAbortAndThoughtOnly(t *testing.T) {
	t.Parallel()
	for _, aborted := range []bool{true, false} {
		t.Run(fmt.Sprintf("aborted=%t", aborted), func(t *testing.T) {
			events := ephemeralACPResult("end_turn", map[string]int{"outputTokens": 8, "thoughtTokens": 8})
			// A rejection and a backend-cancelled turn both retry up to the
			// per-window allowance; the cancelled turn is transient, not ours.
			class, validation, calls := "rejected_summary", "rejected", summaryFoldMaxAttemptsPerWindow
			if aborted {
				events = []Event{{Live: &wslive.Event{Kind: wslive.KindReply, Text: `{"current_work":"partial"}`}}}
				events = append(events, ephemeralACPResult("cancelled", map[string]int{"outputTokens": 8, "thoughtTokens": 5})...)
				class, validation = "turn_failed", "failed"
			}
			pool := ephemeralFoldPool(t, events, nil)
			req := foldDriverRequest(BackendAgy)
			pool.summaryWindowCache().Observe(summaryWindowKey(req.Acquire), 128_000)
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			r := runSummaryFold(ctx, summaryFold{Pool: pool, Request: req, Input: externalFoldInput(externalRotationInput{span: hintDeltaSpan("")})})
			checkFoldDriverFallback(t, r, class, calls)
			audit := pool.CallLog().List("")
			if audit.ErrCount != calls || len(audit.Calls) != calls || r.HadRejection == aborted {
				t.Fatalf("unexpected result=%+v audit=%+v", r, audit)
			}
			for _, row := range audit.Calls {
				if row.ErrorCode == nil || *row.ErrorCode != class || row.Flags.Rejected == aborted || row.Fold == nil || row.Fold.Validation != validation {
					t.Fatalf("wrong terminal diagnostics: %+v", row)
				}
				if !aborted {
					checkEphemeralOutput(t, row.Usage, 8, 0)
				}
			}
		})
	}
}
