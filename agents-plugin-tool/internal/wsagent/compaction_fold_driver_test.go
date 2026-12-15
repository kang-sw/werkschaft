package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wscompact"
)

// Use the real window cache with a known observation and synchronous replies.
// Each test owns its cache, including any ceilings learned from overflow.
type foldDriverPool struct {
	werkSummaryPool
	cache wscompact.WindowCache
}

func (p *foldDriverPool) summaryWindowCache() *wscompact.WindowCache { return &p.cache }

func (p *foldDriverPool) probeSummaryWindow(context.Context, AcquireSpec) (int64, error) {
	return 0, fmt.Errorf("unexpected probe of observed model")
}

func foldDriverRequest(harness string) EphemeralRequest {
	return EphemeralRequest{
		Acquire:        AcquireSpec{Harness: harness, Provider: "fixture", Model: "small", Mode: PureOneShot, SystemPrompt: "Summarize all decisions."},
		ResponseSchema: json.RawMessage(`{"type":"object","properties":{"current_work":{"type":"string"}}}`),
	}
}

func newFoldDriver(req EphemeralRequest, input summaryFoldInput, tokens int, run func(context.Context, EphemeralRequest) (string, error)) summaryFold {
	p := &foldDriverPool{werkSummaryPool: werkSummaryPool{run: run}}
	p.cache.Observe(summaryWindowKey(req.Acquire), int64(tokens))
	return summaryFold{Pool: p, Request: req, Input: input}
}

// Measure the actual wire bytes, reserving room for a repair even on success.
func foldDriverAllowance(req EphemeralRequest, tokens int, prompt, delta string) int {
	fixed := len(req.Acquire.SystemPrompt) + len(req.ResponseSchema) + len(strings.TrimSuffix(prompt, summaryRepairSuffix)) - len(delta) + len(summaryRepairSuffix)
	return wscompact.FoldBudget(tokens, fixed)
}

func TestSummaryFoldDriverHintSplitKeepsIntermediateWhole(t *testing.T) {
	t.Parallel()
	const tokens = 22_000
	req := foldDriverRequest(BackendCodex)
	span := foldDriverSpan(t, 2147, 2147, 2147)
	input := externalFoldInput(externalRotationInput{span: span, hint: strings.Repeat("h", 2200)})

	// Every event fits intact in an intermediate window. Only the final
	// hint makes the suffix split, even with the smaller final previews.
	plain := foldWindowOpen(1, 2, false) + wscompact.SummaryInput(input.Snapshot, "", "") + foldWindowClose
	hinted := foldWindowOpen(1, 1, true) + wscompact.SummaryInput(input.Snapshot, input.Hint, "") + foldWindowClose
	before := foldDriverAllowance(req, tokens, plain, "")
	after := foldDriverAllowance(req, tokens, hinted, "")
	full, _ := span.Render(1)
	reduced, ok := input.Delta.Next(0, after)
	if len(full) > before || len(full) <= after || !ok || reduced.Windows != 2 {
		t.Fatalf("fixture needs a hint-only split: full=%d intermediate=%d final=%d windows=%d", len(full), before, after, reduced.Windows)
	}
	for _, event := range span.Events() {
		if n := len(event.Text); n >= before*2/5 || n <= after*2/5 {
			t.Fatalf("event size %d must fall between final and intermediate thresholds %d and %d", n, after*2/5, before*2/5)
		}
	}

	var prompts []string
	f := newFoldDriver(req, input, tokens, func(_ context.Context, r EphemeralRequest) (string, error) {
		prompts = append(prompts, r.Prompt)
		return `{"current_work":"merged"}`, nil
	})
	result := runSummaryFold(context.Background(), f)
	if !result.Accepted || result.Pass != 2 || len(prompts) != 2 {
		t.Fatalf("hint split result=%+v calls=%d", result, len(prompts))
	}
	if !strings.HasPrefix(prompts[0], foldWindowOpen(1, 2, false)) || strings.Contains(prompts[0], "<hint>") ||
		!strings.HasPrefix(prompts[1], foldWindowOpen(2, 2, true)) || !strings.Contains(prompts[1], input.Hint) {
		t.Fatal("expected a plain intermediate and a hinted final")
	}
	_, first := summaryPromptParts(t, prompts[0])
	if strings.Contains(first, "omitted_bytes") || !strings.HasPrefix(full, first) || !strings.Contains(first, span.Events()[0].Text) {
		t.Fatalf("intermediate delta clipped despite fitting whole: first event=%d bytes, intermediate limit=%d, final limit=%d, delta=%.80q", len(span.Events()[0].Text), before*2/5, after*2/5, first)
	}
}

func TestSummaryFoldDriverMarkovChain(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{BackendCodex, BackendWerk} {
		for _, withPrior := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/prior=%t", harness, withPrior), func(t *testing.T) {
				checkFoldDriverChain(t, harness, withPrior)
			})
		}
	}
}

func checkFoldDriverChain(t *testing.T, harness string, withPrior bool) {
	t.Helper()
	const tokens = 27_000
	const key = "driver-private-key-0123456789"
	state := "preserve this agenda " + key
	hint := hintFixture(key)
	window := foldAuditFixture(32)
	window.Compaction.Out += " " + key
	for i := range window.Events {
		window.Events[i].Out += " " + key
	}
	raw := wscompact.FlattenInput{PriorCut: window.Compaction, AuditOK: true, Secrets: []string{key}}
	var initial *wscompact.SummarySnapshot
	if withPrior {
		initial = &wscompact.SummarySnapshot{CurrentWork: "initial-prior " + key}
	}
	var input summaryFoldInput
	var full string
	if harness == BackendWerk {
		// The cut exists, but the entire post-cut delta must come from
		// the structured journal, even when it needs several windows.
		journal := foldTranscript()
		full = journal.Stream(100)
		input = werkFoldInput(werk.CompactionSummaryRequest{
			Transcript: journal, Ticket: "fixture", Phase: "step", Playbook: "task " + key,
			PriorSummary: initial.Summary(), Hint: hint,
		}, wscompact.FlattenSpan(raw), state, key)
	} else {
		raw.Audit = window.Events
		span := wscompact.FlattenSpan(raw)
		full, _ = span.Render(1)
		input = externalFoldInput(externalRotationInput{
			rec: Record{WSKey: key}, initialPrompt: "task " + key, latestInstruction: "latest",
			summaryState: state, heldMail: "held " + key, span: span, priorSummary: initial.Summary(), hint: hint,
		})
	}

	wantPrior := []*wscompact.SummarySnapshot{
		wscompact.SnapshotFromSummary(initial.Summary(), key),
		{CurrentWork: wscompact.Scrub("first-response "+key, key), NextStep: "carry-one"},
		{CurrentWork: "second-response", NextStep: "carry-one"},
		{CurrentWork: "third-response"},
	}
	replies := []string{
		`{"current_work":"first-response ` + key + `","next_step":"carry-one"}`,
		"", // Force one schema repair on the second window.
		`{"current_work":"second-response"}`,
		`{"current_work":"third-response","next_step":""}`,
		`{"current_work":"last-response"}`,
	}
	var calls []string
	req := foldDriverRequest(harness)
	f := newFoldDriver(req, input, tokens, func(_ context.Context, r EphemeralRequest) (string, error) {
		calls = append(calls, r.Prompt)
		i := len(calls) - 1
		if i >= len(replies) {
			t.Fatal("unexpected extra attempt")
		}
		if replies[i] == "" {
			return "", ErrSchemaViolation
		}
		return replies[i], nil
	})
	result := runSummaryFold(context.Background(), f)
	if !result.Accepted || result.Pass != 4 || result.Attempts != 5 || len(calls) != 5 || result.Summary == nil ||
		result.Summary.Prose[3] != "last-response" || result.Summary.Prose[4] != "" {
		t.Fatalf("chain result=%+v calls=%d", result, len(calls))
	}
	if calls[2] != calls[1]+summaryRepairSuffix {
		t.Fatal("repair changed the second window")
	}

	var accepted strings.Builder
	for i, prompt := range []string{calls[0], calls[2], calls[3], calls[4]} {
		snapshot, stream, _ := splitSummaryPrompt(t, prompt)
		var fields summarySnapshotFields
		if err := json.Unmarshal([]byte(snapshot), &fields); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(fields.State, "preserve this agenda") || !strings.Contains(snapshot, "task ") ||
			strings.Contains(prompt, key) || strings.Contains(prompt, "<omitted-range") || strings.Contains(stream, "omitted_bytes") {
			t.Fatalf("window %d lost state, leaked key or omitted data", i+1)
		}
		seed := ""
		if !withPrior && i == 0 {
			seed = "<prior-compaction-output id=\"cut-prev\">\n" + wscompact.Scrub(window.Compaction.Out, key) + "\n</prior-compaction-output>\n"
		}
		delta := strings.TrimPrefix(stream, seed)
		if strings.Contains(delta, "PRIOR-CUT-OUTPUT") || strings.Count(delta, "body-record-") != 8 {
			t.Fatalf("window %d has repeated seed or unbalanced journal: %d records", i+1, strings.Count(delta, "body-record-"))
		}
		want := input.Snapshot
		want.PriorSummary = wantPrior[i]
		mode, section := "intermediate", ""
		if i == 3 {
			mode, section = "final", wscompact.HintSection(hint, key)
		}
		open := fmt.Sprintf("<fold-window index=\"%d\" total=\"4\" mode=\"%s\">\n", i+1, mode)
		if strings.TrimSuffix(prompt, summaryRepairSuffix) != open+wscompact.SummaryInput(want, section, seed+delta)+"</fold-window>" {
			t.Fatalf("window %d has wrong prior, fixed state, mode, seed or hint: %.400s", i+1, snapshot)
		}
		if allowance := foldDriverAllowance(req, tokens, prompt, delta); len(delta) > allowance {
			t.Fatalf("window %d uses %d delta bytes with allowance %d", i+1, len(delta), allowance)
		}
		accepted.WriteString(delta)
	}
	if accepted.String() != full {
		t.Fatal("concatenated accepted deltas differ from the original chronological stream")
	}
}

// Size a record using its encoded form so the test can distinguish a
// one-byte difference at the preview threshold, including JSON framing.
func foldDriverSpan(t *testing.T, sizes ...int) *wscompact.FlatSpan {
	t.Helper()
	window := foldAuditFixture(len(sizes))
	raw := wscompact.FlattenInput{AuditOK: true, Audit: window.Events}
	for i := range raw.Audit {
		// Keep body_bytes four digits before and after padding.
		raw.Audit[i].Out = fmt.Sprintf("body-record-%03d", i) + strings.Repeat("x", 1000)
	}
	for i, event := range wscompact.FlattenSpan(raw).Events() {
		if sizes[i] < len(event.Text) {
			t.Fatalf("record %d needs at least %d bytes", i, len(event.Text))
		}
		raw.Audit[i].Out += strings.Repeat("x", sizes[i]-len(event.Text))
	}
	span := wscompact.FlattenSpan(raw)
	for i, event := range span.Events() {
		if len(event.Text) != sizes[i] {
			t.Fatalf("fixture event %d has %d bytes, want %d", i, len(event.Text), sizes[i])
		}
	}
	return span
}

func TestSummaryFoldDriverExactPreviewBudget(t *testing.T) {
	t.Parallel()
	const tokens = 25_000
	req := foldDriverRequest(BackendCodex)
	in := externalRotationInput{
		initialPrompt: strings.Repeat("author", 300),
		summaryState:  strings.Repeat("서울\n\"task\"\\", 180),
		heldMail:      strings.Repeat("letter", 150),
		priorSummary:  &wscompact.LeadSummary{Prose: []string{strings.Repeat("constraint", 160)}},
		hint:          "preserve identifiers",
	}
	// Use the real encoded header, state, prior, schema and repair suffix.
	// Only the event one byte over the limit should be previewed.
	fields := externalFoldInput(in).Snapshot
	empty := "<fold-window index=\"1\" total=\"1\" mode=\"final\">\n" + wscompact.SummaryInput(fields, wscompact.HintSection(in.hint), "") + "</fold-window>"
	allowance := foldDriverAllowance(req, tokens, empty, "")
	limit := allowance * 2 / 5
	in.span = foldDriverSpan(t, limit, limit+1)
	events := in.span.Events()
	var prompts []string
	f := newFoldDriver(req, externalFoldInput(in), tokens, func(_ context.Context, r EphemeralRequest) (string, error) {
		prompts = append(prompts, r.Prompt)
		if len(prompts) == 1 {
			return "", ErrInvalidJSONResponse
		}
		return `{"current_work":"repaired"}`, nil
	})
	result := runSummaryFold(context.Background(), f)
	if !result.Accepted || result.Pass != 1 || len(prompts) != 2 || prompts[1] != prompts[0]+summaryRepairSuffix {
		t.Fatalf("expected one repaired final window, result=%+v", result)
	}
	snapshot, delta := summaryPromptParts(t, prompts[1])
	var got summarySnapshotFields
	if err := json.Unmarshal([]byte(snapshot), &got); err != nil {
		t.Fatal(err)
	}
	if got.Task != "<worker-task>\n"+in.initialPrompt+"\n\n</worker-task>" ||
		got.State != "<session-state>\n"+in.summaryState+"\n</session-state>" ||
		got.HeldMail == nil || *got.HeldMail != in.heldMail || got.PriorSummary == nil || got.PriorSummary.UserPreferences != in.priorSummary.Prose[0] {
		t.Fatal("preview budget clipped authored content")
	}
	whole, preview, ok := strings.Cut(strings.TrimSuffix(delta, "\n"), "\n")
	if !ok || whole != events[0].Text || len(preview) > limit || len(delta) > allowance {
		t.Fatalf("wrong projection: whole=%d preview=%d limit=%d allowance=%d", len(whole), len(preview), limit, allowance)
	}
	var p struct {
		Type, Head, Tail string
		Omitted          int `json:"omitted_bytes"`
	}
	if err := json.Unmarshal([]byte(preview), &p); err != nil {
		t.Fatal(err)
	}
	if p.Type != "preview" || p.Head == "" || p.Tail == "" || p.Omitted <= 0 ||
		len(p.Head)+len(p.Tail)+p.Omitted != limit+1 || !strings.HasPrefix(events[1].Text, p.Head) ||
		!strings.HasSuffix(events[1].Text, p.Tail) || in.span.Events()[1].Text != events[1].Text {
		t.Fatal("oversized event lost its head, tail, omitted byte count or original evidence")
	}
}

func TestSummaryFoldDriverReplansAfterMerge(t *testing.T) {
	t.Parallel()
	const tokens = 25_000
	span := foldDriverSpan(t, slices.Repeat([]int{1800}, 18)...)
	input := externalFoldInput(externalRotationInput{span: span, hint: "final instructions"})
	// Six events fit before the first reply. A long accepted prior leaves
	// room for three. Clearing that field lets the final nine rebalance.
	growth := strings.Repeat("g", 5800)
	var prompts []string
	req := foldDriverRequest(BackendCodex)
	f := newFoldDriver(req, input, tokens, func(_ context.Context, r EphemeralRequest) (string, error) {
		prompts = append(prompts, r.Prompt)
		switch len(prompts) {
		case 1:
			return `{"current_work":"` + growth + `"}`, nil
		case 2:
			return `{"current_work":"","next_step":"short"}`, nil
		default:
			return `{"next_step":"finish"}`, nil
		}
	})
	f.MaxPasses = 4
	result := runSummaryFold(context.Background(), f)
	if !result.Accepted || result.Pass != 4 || len(prompts) != 4 {
		t.Fatalf("growth result=%+v calls=%d", result, len(prompts))
	}
	var accepted strings.Builder
	for i, want := range []struct{ count, total int }{{6, 3}, {3, 5}, {4, 4}, {5, 4}} {
		_, delta := summaryPromptParts(t, prompts[i])
		if !strings.HasPrefix(prompts[i], foldWindowOpen(i+1, want.total, i == 3)) ||
			strings.Contains(prompts[i], growth) != (i == 1) || strings.Count(delta, "body-record-") != want.count ||
			len(delta) > foldDriverAllowance(req, tokens, prompts[i], delta) {
			t.Fatalf("window %d failed to replan for the new prior: %.80s, bytes=%d", i+1, prompts[i], len(delta))
		}
		accepted.WriteString(delta)
	}
	if full, _ := span.Render(1); accepted.String() != full {
		t.Fatal("growth changed the accepted delta")
	}
}

func checkFoldDriverFallback(t *testing.T, r summaryFoldResult, class string, calls int) {
	t.Helper()
	if r.Class != class || r.Attempts != calls || r.Pass != 0 || r.Accepted || r.Summary != nil || r.Outcome != "mechanical" {
		t.Fatalf("expected %s after %d calls with no published progress, got %+v", class, calls, r)
	}
}

func TestSummaryFoldDriverImpossibleBudget(t *testing.T) {
	t.Parallel()
	const tokens = 25_000
	huge := strings.Repeat("z", wscompact.FoldBudget(tokens, 0))
	window := foldAuditFixture(12)
	span := wscompact.FlattenSpan(wscompact.FlattenInput{AuditOK: true, Audit: window.Events})
	for _, tc := range []struct {
		name  string
		in    externalRotationInput
		calls int
	}{
		{"state", externalRotationInput{span: span, summaryState: huge}, 0},
		{"prior", externalRotationInput{span: span, priorSummary: &wscompact.LeadSummary{Prose: []string{huge}}}, 0},
		{"seed", externalRotationInput{span: hintDeltaSpan(huge)}, 0},
		{"final-hint", externalRotationInput{span: hintDeltaSpan(""), hint: huge}, 0},
		{"growth", externalRotationInput{span: span}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			f := newFoldDriver(foldDriverRequest(BackendCodex), externalFoldInput(tc.in), tokens, func(_ context.Context, r EphemeralRequest) (string, error) {
				calls++
				return `{"current_work":"` + huge + `"}`, nil
			})
			result := runSummaryFold(context.Background(), f)
			checkFoldDriverFallback(t, result, "insufficient_budget", tc.calls)
			if calls != tc.calls {
				t.Fatalf("attempts=%d want %d", calls, tc.calls)
			}
		})
	}
}

func TestSummaryFoldDriverPassLimitDiscardsAcceptedWindows(t *testing.T) {
	t.Parallel()
	span := foldDriverSpan(t, slices.Repeat([]int{1800}, 60)...)
	for _, tc := range []struct {
		name            string
		maxPasses, want int
	}{
		{"hard", 99, 7},
		{"retired", retiredSummaryRestartMaxPasses, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			var accepted strings.Builder
			input := externalFoldInput(externalRotationInput{span: span, hint: "unreached"})
			f := newFoldDriver(foldDriverRequest(BackendCodex), input, 25_000, func(_ context.Context, r EphemeralRequest) (string, error) {
				calls++
				_, delta := summaryPromptParts(t, r.Prompt)
				if !strings.HasPrefix(r.Prompt, foldWindowOpen(calls, 10, false)) || strings.Contains(r.Prompt, "unreached") || strings.Count(delta, "body-record-") != 6 {
					t.Fatalf("unexpected capped window %d: %.80s", calls, r.Prompt)
				}
				accepted.WriteString(delta)
				return `{"current_work":"accepted but incomplete"}`, nil
			})
			f.MaxPasses = tc.maxPasses
			result := runSummaryFold(context.Background(), f)
			checkFoldDriverFallback(t, result, "pass_limit", tc.want)
			full, _ := span.Render(1)
			if calls != tc.want || !strings.HasPrefix(full, accepted.String()) || accepted.String() == full {
				t.Fatalf("expected a proper prefix after %d passes, got %d", tc.want, calls)
			}
		})
	}
}

func TestSummaryFoldDriverOverflowAtCursor(t *testing.T) {
	t.Parallel()
	const tokens = 32_000
	span := foldDriverSpan(t, slices.Repeat([]int{1800}, 24)...)
	full, _ := span.Render(1)
	req := foldDriverRequest(BackendWerk)
	input := werkFoldInput(werk.CompactionSummaryRequest{Hint: "close the chain"}, span, "fixed", "")
	// The initial two windows have twelve events apiece. Overflow the
	// second twice, leaving four groups of three after the first merge.
	var prompts []string
	var observed []int
	var accepted strings.Builder
	var cache *wscompact.WindowCache
	key := summaryWindowKey(req.Acquire)
	f := newFoldDriver(req, input, tokens, func(ctx context.Context, r EphemeralRequest) (string, error) {
		prompts = append(prompts, r.Prompt)
		before := cache.Resolve(ctx, key, nil)
		cache.Observe(key, tokens) // Later live reports cannot undo overflow learning.
		if after := cache.Resolve(ctx, key, nil); after != before {
			t.Fatalf("window grew from %d to %d", before, after)
		}
		observed = append(observed, before)
		_, delta := summaryPromptParts(t, r.Prompt)
		if !strings.HasPrefix(full[accepted.Len():], delta) || delta == "" {
			t.Fatalf("attempt %d did not start at the unprocessed suffix", len(prompts))
		}
		switch len(prompts) {
		case 2, 3:
			return "", overflowFixtureError()
		default:
			accepted.WriteString(delta)
			return fmt.Sprintf(`{"current_work":"merged-%d"}`, len(prompts)), nil
		}
	})
	cache = f.Pool.(*foldDriverPool).summaryWindowCache()
	result := runSummaryFold(context.Background(), f)
	if !result.Accepted || result.Pass != 5 || result.Attempts != 7 || len(prompts) != 7 ||
		result.Summary == nil || result.Summary.Prose[3] != "merged-7" || accepted.String() != full {
		t.Fatalf("overflow result=%+v calls=%d accepted=%d want %d", result, len(prompts), accepted.Len(), len(full))
	}
	if observed[0] != tokens || observed[1] != tokens || observed[2] >= observed[1] || observed[3] >= observed[2] || observed[3] <= 0 {
		t.Fatalf("missing overflow tightening: %v", observed)
	}
	for i, want := range []struct{ index, total, records, prior int }{
		{1, 2, 12, 0}, {2, 2, 12, 1}, {2, 3, 6, 1}, {2, 5, 3, 1},
		{3, 5, 3, 4}, {4, 5, 3, 5}, {5, 5, 3, 6},
	} {
		final := want.index == want.total
		snapshot, delta := summaryPromptParts(t, prompts[i])
		var fields summarySnapshotFields
		if err := json.Unmarshal([]byte(snapshot), &fields); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(prompts[i], foldWindowOpen(want.index, want.total, final)) ||
			strings.Contains(prompts[i], input.Hint) != final || strings.Count(delta, "body-record-") != want.records ||
			len(delta) > foldDriverAllowance(req, observed[i], prompts[i], delta) {
			t.Fatalf("attempt %d: %.80s, delta bytes=%d", i+1, prompts[i], len(delta))
		}
		if want.prior == 0 && fields.PriorSummary != nil || want.prior != 0 &&
			(fields.PriorSummary == nil || fields.PriorSummary.CurrentWork != fmt.Sprintf("merged-%d", want.prior)) {
			t.Fatalf("attempt %d advanced or reset prior: %s", i+1, snapshot)
		}
		if i >= 4 && observed[i] != observed[3] {
			t.Fatalf("cache changed after recovery: %v", observed)
		}
	}
}
