package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wscompact"
)

// Use the real window cache with a known observation and synchronous replies.
// Each test owns its cache, including any ceilings learned from overflow.
type foldDriverPool struct {
	werkSummaryPool
	cache  wscompact.WindowCache
	probes atomic.Int32
}

func (p *foldDriverPool) summaryWindowCache() *wscompact.WindowCache { return &p.cache }

func (p *foldDriverPool) probeSummaryWindow(context.Context, AcquireSpec) (int64, error) {
	p.probes.Add(1)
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
// The reserve is the bounded maximum diagnostic-bearing suffix, charged on
// first attempts too; a plain or short-diagnostic retry dispatches under it.
func foldDriverFixedBytes(req EphemeralRequest, prompt, delta string) int {
	return len(req.Acquire.SystemPrompt) + len(req.ResponseSchema) + len(stripFoldRetrySuffix(prompt)) - len(delta) + foldRepairReserveBytes
}

func foldDriverAllowance(req EphemeralRequest, tokens int, prompt, delta string) int {
	return wscompact.FoldBudget(tokens, foldDriverFixedBytes(req, prompt, delta))
}

// foldDriverTokenBudget mirrors next's token axis for an empty-delta frame:
// the overhead, frame and modeled repair reserve measured as joined text.
// A plain ASCII record fits its 40% token preview cap up to this many bytes.
func foldDriverTokenBudget(req EphemeralRequest, tokens int, frame string) int {
	fixed := wscompact.EstimateJoinedTextTokens(req.Acquire.SystemPrompt, string(req.ResponseSchema), frame, foldRepairReserveText)
	return wscompact.FoldTokenBudget(tokens, fixed)
}

func TestSummaryFoldDriverHintSplitKeepsIntermediateWhole(t *testing.T) {
	t.Parallel()
	const tokens = 22_100
	req := foldDriverRequest(BackendCodex)
	span := foldDriverSpan(t, 2147, 2147, 2147)
	input := externalFoldInput(externalRotationInput{span: span, hint: strings.Repeat("h", 2200)})

	// Every event fits intact in an intermediate window. Only the final
	// hint makes the suffix split, even with the smaller final previews.
	plain := foldWindowOpen(1, 2, false) + wscompact.SummaryInput(input.intermediateSnapshot(), "", "") + foldWindowClose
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
		return fmt.Sprintf(`{"current_work":"merged window %d"}`, len(prompts)), nil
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

func TestSummaryFoldDriverStateSplitWithoutHint(t *testing.T) {
	t.Parallel()
	const tokens = 25_000
	req := foldDriverRequest(BackendCodex)
	span := foldDriverSpan(t, slices.Repeat([]int{1800}, 6)...)
	full, _ := span.Render(1)
	in := externalRotationInput{span: span, initialPrompt: "initial task", latestInstruction: "latest instruction", heldMail: "held letter"}
	overhead := len(req.Acquire.SystemPrompt) + len(req.ResponseSchema)
	if w, ok := externalFoldInput(in).next(0, 0, tokens, overhead, wscompact.MaxFoldInputBytes); !ok || !w.Final || w.DeltaBytes != len(full) {
		t.Fatal("all events must fit whole before adding state")
	}
	in.summaryState = strings.Repeat("agenda\n", 700)
	input := externalFoldInput(in)
	var prompts []string
	f := newFoldDriver(req, input, tokens, func(_ context.Context, r EphemeralRequest) (string, error) {
		prompts = append(prompts, r.Prompt)
		return fmt.Sprintf(`{"current_work":"merged window %d"}`, len(prompts)), nil
	})
	if r := runSummaryFold(context.Background(), f); !r.Accepted || r.Pass != 2 || len(prompts) != 2 {
		t.Fatalf("state alone should split the final window: %+v calls=%d", r, len(prompts))
	}
	var stream strings.Builder
	for i, prompt := range prompts {
		final := i == 1
		snapshot, delta := summaryPromptParts(t, prompt)
		var got summarySnapshotFields
		if err := json.Unmarshal([]byte(snapshot), &got); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(prompt, foldWindowOpen(i+1, 2, final)) || strings.Contains(prompt, "<hint>") ||
			got.HeldMail == nil || *got.HeldMail != in.heldMail || len(delta) > foldDriverAllowance(req, tokens, prompt, delta) {
			t.Fatalf("window %d broke framing, mail or budget", i+1)
		}
		if final {
			if got.State != "<session-state>\n"+in.summaryState+"\n</session-state>" || got.Task != input.Snapshot.Task {
				t.Fatal("final window lost or truncated state or latest instruction")
			}
		} else if got.State != "" || got.Task != input.InitialTask {
			t.Fatal("intermediate window received fresh state or latest instruction")
		}
		stream.WriteString(delta)
	}
	if stream.String() != full {
		t.Fatal("splitting for state changed the transcript")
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
		var fields struct {
			State    json.RawMessage `json:"state"`
			HeldMail *string         `json:"held_mail"`
			Task     json.RawMessage `json:"task"`
		}
		if err := json.Unmarshal([]byte(snapshot), &fields); err != nil {
			t.Fatal(err)
		}
		final := i == 3
		if (fields.State != nil) != final || strings.Contains(string(fields.State), "preserve this agenda") != final ||
			!strings.Contains(snapshot, "task ") || strings.Contains(prompt, key) || strings.Contains(prompt, "<omitted-range") || strings.Contains(stream, "omitted_bytes") {
			t.Fatalf("window %d has wrong projection, leaked key or omitted data: %.400s", i+1, snapshot)
		}
		if harness != BackendWerk {
			if strings.Contains(string(fields.Task), "latest") != final || fields.HeldMail == nil || *fields.HeldMail != wscompact.Scrub("held "+key, key) {
				t.Fatalf("window %d lost held mail or misplaced latest instruction: %s", i+1, snapshot)
			}
		}
		seed := ""
		if !withPrior && i == 0 {
			seed = "<prior-compaction-output id=\"cut-prev\">\n" + wscompact.Scrub(window.Compaction.Out, key) + "\n</prior-compaction-output>\n"
		}
		delta := strings.TrimPrefix(stream, seed)
		if strings.Contains(delta, "PRIOR-CUT-OUTPUT") || strings.Count(delta, "body-record-") != 8 {
			t.Fatalf("window %d has repeated seed or unbalanced journal: %d records", i+1, strings.Count(delta, "body-record-"))
		}
		want := input.intermediateSnapshot()
		mode, section := "intermediate", ""
		if final {
			want = input.Snapshot
			mode, section = "final", wscompact.HintSection(hint, key)
		}
		want.PriorSummary = wantPrior[i]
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

func TestSummaryFoldDriverNativeWindow(t *testing.T) {
	span := foldDriverSpan(t, slices.Repeat([]int{7500}, 90)...)
	full, _ := span.Render(1)
	if n := wscompact.EstimateTokens(len(full)); n < 250_000 || n > 300_000 {
		t.Fatalf("fixture estimates %d tokens", n)
	}
	for _, tc := range []struct {
		name           string
		tokens, passes int
		overflow       bool
	}{
		{"native", 1_048_576, 1, false},
		{"fallback", 0, 3, false},
		{"overflow", 1_000_000, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := externalFoldInput(externalRotationInput{span: span})
			var accepted strings.Builder
			calls := 0
			f := newFoldDriver(foldDriverRequest(BackendAgy), input, tc.tokens, func(_ context.Context, r EphemeralRequest) (string, error) {
				calls++
				_, delta := summaryPromptParts(t, r.Prompt)
				if tc.overflow {
					if calls == 1 {
						if delta != full {
							t.Fatal("native window did not attempt the entire stream")
						}
						return "", overflowFixtureError()
					}
					if len(delta) != len(full)/2 {
						t.Fatalf("retry delta=%d want half of %d", len(delta), len(full))
					}
				}
				accepted.WriteString(delta)
				return fmt.Sprintf(`{"current_work":"merged-%d"}`, calls), nil
			})
			result := runSummaryFold(context.Background(), f)
			attempts := tc.passes
			if tc.overflow {
				attempts++
			}
			if !result.Accepted || result.Pass != tc.passes || result.Attempts != attempts ||
				calls != attempts || accepted.String() != full {
				t.Fatalf("result=%+v calls=%d want %d, accepted=%d want %d chronological bytes", result, calls, attempts, accepted.Len(), len(full))
			}
		})
	}
}

// Measure the empty final frame with the real encoder, independently of
// fixedBytes. With neither state nor hint the final header saves seven bytes.
func foldDriverRoom(req EphemeralRequest, input summaryFoldInput) int {
	body := wscompact.SummaryInput(input.Snapshot, "", "")
	fixed := len(req.Acquire.SystemPrompt) + len(req.ResponseSchema) + len(foldWindowOpen(1, 1, true)) +
		len(body) + len(foldWindowClose) + foldRepairReserveBytes
	return wscompact.MaxFoldInputBytes - fixed
}

func TestSummaryFoldDriverInputLimit(t *testing.T) {
	const state = "한<&>\"\\\n\u0001\u2028\u2029\xff"
	if n := len(foldWindowOpen(1, 2, false)) - len(foldWindowOpen(1, 1, true)); n != 7 {
		t.Fatalf("expected seven bytes of final header savings, got %d", n)
	}
	for _, tc := range []struct {
		name                   string
		records, extra, passes int
		state                  string
	}{
		{"exact", 256, 0, 1, state},
		{"one byte over", 256, 1, 2, state},
		{"fixed only", 0, 0, 1, state},
		{"shorter final header", 256, 0, 1, ""},
		{"shorter final header one byte over", 256, 1, 2, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := foldDriverRequest(BackendAgy)
			var input summaryFoldInput
			input.Snapshot.State = tc.state
			room := foldDriverRoom(req, input)
			var full string
			if tc.records == 0 {
				req.Acquire.SystemPrompt += strings.Repeat("s", room)
			} else {
				// Each encoded record also contributes one trailing newline.
				sizes := slices.Repeat([]int{room/tc.records - 1}, tc.records)
				sizes[len(sizes)-1] += room%tc.records + tc.extra
				span := foldDriverSpan(t, sizes...)
				input.Delta = span.FoldInput()
				full, _ = span.Render(1)
				if len(full) != room+tc.extra {
					t.Fatalf("delta bytes=%d want %d", len(full), room+tc.extra)
				}
			}

			var first string
			var accepted strings.Builder
			calls := 0
			f := newFoldDriver(req, input, math.MaxInt32, func(_ context.Context, r EphemeralRequest) (string, error) {
				calls++
				wire := len(r.Acquire.SystemPrompt) + len(r.ResponseSchema) + len(r.Prompt)
				size := wire
				if calls == 2 {
					// The first reply is an untyped invalid-JSON error, so the
					// retry carries the plain suffix on the exact same base.
					// At the exact ceiling the reserved accounting (base plus
					// the maximum suffix reserve) fills the input limit.
					reserved := len(r.Acquire.SystemPrompt) + len(r.ResponseSchema) + len(first) + foldRepairReserveBytes
					if r.Prompt != first+summaryRepairSuffix || tc.extra == 0 && reserved != wscompact.MaxFoldInputBytes {
						t.Fatalf("repair changed the first window or missed the exact fit, wire=%d reserved=%d", wire, reserved)
					}
				} else {
					size += foldRepairReserveBytes
				}
				if size > wscompact.MaxFoldInputBytes || wire > wscompact.MaxFoldInputBytes {
					t.Fatalf("attempt %d exceeded the input limit with repair, bytes=%d wire=%d", calls, size, wire)
				}
				if calls == 1 {
					first = r.Prompt
					return "", ErrInvalidJSONResponse
				}
				_, delta := summaryPromptParts(t, r.Prompt)
				if tc.records > 0 && delta == "" {
					t.Fatal("empty window in a nonempty stream")
				}
				accepted.WriteString(delta)
				return fmt.Sprintf(`{"current_work":"merged-%d"}`, calls), nil
			})
			result := runSummaryFold(context.Background(), f)
			if !result.Accepted || result.Pass != tc.passes || calls != tc.passes+1 ||
				result.Attempts != calls || accepted.String() != full {
				t.Fatalf("result=%+v calls=%d accepted=%d want %d bytes in %d windows", result, calls, accepted.Len(), len(full), tc.passes)
			}
		})
	}
}

func TestSummaryFoldDriverExactPreviewBudget(t *testing.T) {
	t.Parallel()
	const tokens = 27_000
	req := foldDriverRequest(BackendCodex)
	in := externalRotationInput{
		initialPrompt: strings.Repeat("author", 300),
		summaryState:  strings.Repeat("서울\n\"task\"\\", 180),
		heldMail:      strings.Repeat("letter", 150),
		priorSummary:  &wscompact.LeadSummary{Prose: []string{strings.Repeat("constraint", 160)}},
		hint:          "preserve identifiers",
	}
	// Use the real encoded header, state, prior, schema and repair suffix.
	// Only the event one byte over the limit should be previewed. The Korean
	// state costs more tokens than bytes/2.5, so the token preview cap binds
	// first: 40% of a budget of T tokens admits T bytes of plain ASCII.
	fields := externalFoldInput(in).Snapshot
	empty := "<fold-window index=\"1\" total=\"1\" mode=\"final\">\n" + wscompact.SummaryInput(fields, wscompact.HintSection(in.hint), "") + "</fold-window>"
	allowance := foldDriverAllowance(req, tokens, empty, "")
	tokenBudget := foldDriverTokenBudget(req, tokens, empty)
	limit := min(allowance*2/5, tokenBudget)
	if limit == allowance*2/5 {
		t.Fatalf("fixture needs a token-bound preview: bytes %d tokens %d", allowance*2/5, tokenBudget)
	}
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
			return fmt.Sprintf(`{"next_step":"finish step %d"}`, len(prompts)), nil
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

func TestSummaryFoldDriverFixedOverflow(t *testing.T) {
	for _, name := range []string{"raw", "escaped", "escaped with prior and delta"} {
		t.Run(name, func(t *testing.T) {
			req := foldDriverRequest(BackendAgy)
			var input summaryFoldInput
			if name == "raw" {
				req.Acquire.SystemPrompt += strings.Repeat("s", foldDriverRoom(req, input)+1)
			} else {
				// Raw text fits easily. JSON would expand each byte to six.
				input.Snapshot.State = strings.Repeat("\x00", wscompact.MaxFoldInputBytes/6+1)
				if name == "escaped with prior and delta" {
					input.Delta = hintDeltaSpan("").FoldInput()
					input.Snapshot.PriorSummary = &wscompact.SummarySnapshot{NextStep: "keep this"}
				}
				if _, n := input.fixedBytes(0); n != wscompact.MaxFoldInputBytes+1 {
					t.Fatalf("escaped snapshot size did not saturate: %d", n)
				}
			}
			calls := 0
			f := newFoldDriver(req, input, 0, func(context.Context, EphemeralRequest) (string, error) {
				calls++
				return "", nil
			})
			checkFoldDriverFallback(t, runSummaryFold(context.Background(), f), "insufficient_budget", 0)
			if probes := f.Pool.(*foldDriverPool).probes.Load(); probes != 0 || calls != 0 {
				t.Fatalf("oversized fixed input triggered %d probes and %d calls", probes, calls)
			}
		})
	}
}

func TestSummaryFoldDriverAttemptLimit(t *testing.T) {
	req := foldDriverRequest(BackendAgy)
	overhead := len(req.Acquire.SystemPrompt) + len(req.ResponseSchema)
	exact := strings.Repeat("x", wscompact.MaxFoldInputBytes-overhead-foldRepairReserveBytes)
	// The largest suffix is a maximum diagnostic plus the canonical key clause,
	// which a key rejection earns and maxFoldDiagnosticBytes never cuts.
	maxSuffix := foldRepairSuffix(strings.Repeat("d", maxFoldDiagnosticBytes), foldRejection("reason=unknown_key"))
	shortSuffix := foldRepairSuffixForDiagnostic("reason=empty_update")
	if len(maxSuffix) != foldRepairReserveBytes || len(shortSuffix) >= foldRepairReserveBytes ||
		!strings.HasSuffix(maxSuffix, foldCanonicalKeyClause) {
		t.Fatalf("suffix lengths max=%d short=%d reserve=%d", len(maxSuffix), len(shortSuffix), foldRepairReserveBytes)
	}
	var dispatched []string
	f := newFoldDriver(req, summaryFoldInput{}, math.MaxInt32, func(_ context.Context, r EphemeralRequest) (string, error) {
		dispatched = append(dispatched, r.Prompt)
		return `{"current_work":"ok"}`, nil
	})
	// Both attempts dispatch at the exact ceiling: the first with no suffix,
	// the retry with plain, short-diagnostic and maximum-length suffixes.
	for _, suffix := range []string{"", summaryRepairSuffix, shortSuffix, maxSuffix} {
		if _, err := f.attempt(context.Background(), exact, suffix); err != nil {
			t.Fatalf("exact-fit suffix %q: %v", suffix, err)
		}
		if want := exact + suffix; len(dispatched) == 0 || dispatched[len(dispatched)-1] != want {
			t.Fatalf("exact-fit dispatch appended the wrong prompt (%d bytes)", len(dispatched))
		}
	}
	// One byte over the ceiling stops both attempts for every suffix shape,
	// and an over-reserve suffix never dispatches even on a short base.
	dispatched = nil
	over := exact + "x"
	for _, suffix := range []string{"", summaryRepairSuffix, shortSuffix, maxSuffix} {
		if _, err := f.attempt(context.Background(), over, suffix); err != errSummaryFoldBudget {
			t.Fatalf("one-over suffix %q: got %v, want budget error", suffix, err)
		}
	}
	if _, err := f.attempt(context.Background(), "x", strings.Repeat("x", foldRepairReserveBytes+1)); err != errSummaryFoldBudget {
		t.Fatalf("over-reserve suffix: got %v, want budget error", err)
	}
	if len(dispatched) != 0 {
		t.Fatalf("oversized prompts dispatched %d times", len(dispatched))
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
				return fmt.Sprintf(`{"current_work":"accepted through window %d"}`, calls), nil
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

// A Korean-heavy delta under the byte ceiling would overflow a 1M window on
// bytes/2.5 planning. Token planning splits it so every pass-1 prompt fits
// FoldTokenBudget, while the same bytes of ASCII keep their single window.
func TestSummaryFoldDriverDenseDeltaSplitsByTokens(t *testing.T) {
	t.Parallel()
	const tokens = 1_000_000
	req := foldDriverRequest(BackendAgy)
	for _, tc := range []struct {
		name, unit string
		minPasses  int
		maxPasses  int
	}{
		{"korean", "한국어 문장, ", 2, 3},
		{"ascii", "plain words, ", 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			raw := wscompact.FlattenInput{AuditOK: true, Audit: foldAuditFixture(30).Events}
			for i := range raw.Audit {
				raw.Audit[i].Out = strings.Repeat(tc.unit, 50_000/len(tc.unit))
			}
			span := wscompact.FlattenSpan(raw)
			full, _ := span.Render(1)
			if len(full) < 1_400_000 || len(full) > wscompact.FoldBudget(tokens, 0) {
				t.Fatalf("fixture delta has %d bytes", len(full))
			}
			input := externalFoldInput(externalRotationInput{span: span})
			var accepted strings.Builder
			calls := 0
			f := newFoldDriver(req, input, tokens, func(_ context.Context, r EphemeralRequest) (string, error) {
				calls++
				_, delta := summaryPromptParts(t, r.Prompt)
				before, after, ok := strings.Cut(r.Prompt, delta)
				if !ok {
					t.Fatal("delta missing from prompt")
				}
				fixed := wscompact.EstimateJoinedTextTokens(r.Acquire.SystemPrompt, string(r.ResponseSchema), before, after, foldRepairReserveText)
				if got, budget := wscompact.EstimateTextTokens(delta), wscompact.FoldTokenBudget(tokens, fixed); got > budget {
					t.Fatalf("window %d delta costs %d tokens over budget %d", calls, got, budget)
				}
				whole := wscompact.EstimateJoinedTextTokens(r.Acquire.SystemPrompt, string(r.ResponseSchema), r.Prompt, foldRepairReserveText)
				if whole > tokens*7/10-12_000 {
					t.Fatalf("window %d prompt costs %d tokens", calls, whole)
				}
				accepted.WriteString(delta)
				return fmt.Sprintf(`{"current_work":"merged-%d"}`, calls), nil
			})
			result := runSummaryFold(context.Background(), f)
			if !result.Accepted || result.Pass < tc.minPasses || result.Pass > tc.maxPasses ||
				result.Attempts != result.Pass || calls != result.Pass || accepted.String() != full {
				t.Fatalf("result=%+v calls=%d, accepted %d of %d chronological bytes", result, calls, accepted.Len(), len(full))
			}
		})
	}
}
