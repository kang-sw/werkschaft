package wsagent

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
)

func ringUserRecords(texts ...string) []wslive.RingRecord {
	out := make([]wslive.RingRecord, 0, len(texts))
	for _, text := range texts {
		out = append(out, wslive.RingRecord{RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: text}})
	}
	return out
}

// losslessProse builds distinguishable authored prose of at least n bytes
// whose tail differs from its head, so any prefix cut is detectable.
func losslessProse(tag string, n int) string {
	var b strings.Builder
	for b.Len() < n {
		b.WriteString(tag + " decision anchor internal/pkg/file.go:42 rationale 결정 ")
	}
	b.WriteString("END-" + tag)
	return b.String()
}

// losslessStateJSON returns a compact agenda/todo state JSON larger than n
// bytes; the summarizer must receive it as valid JSON equal to the source.
func losslessStateJSON(t *testing.T, n int) string {
	t.Helper()
	instruction := losslessProse("todo", n/2)
	raw, err := json.Marshal(map[string]any{
		"agenda": map[string]any{"implement": map[string]any{"plan": losslessProse("agenda", n/2)}},
		"todos":  []map[string]any{{"key": "a", "title": "t", "status": "wip", "instruction": instruction}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) <= n {
		t.Fatalf("fixture too small: %d", len(raw))
	}
	return string(raw)
}

func assertSameJSON(t *testing.T, label, got, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("%s: summarizer state is not valid JSON (%d bytes): %v", label, len(got), err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("%s: summarizer state JSON differs from source (%d vs %d bytes)", label, len(got), len(want))
	}
}

func TestPooledSummaryNormalizationKeepsEveryFieldWhole(t *testing.T) {
	t.Parallel()
	fields := wscompact.ProseFields()
	want := make([]string, len(fields))
	object := map[string]any{}
	for i, f := range fields {
		// Earlier fields alone exceed the former 32 KiB aggregate budget, so the
		// old field-order redistribution would starve next_step/residual_details.
		size := 40 << 10
		if i < 2 {
			size = 3 << 10
		}
		want[i] = losslessProse(f.Key, size)
		object[f.Key] = want[i]
	}
	raw, _ := json.Marshal(object)
	summary, ok, class := classifyPooledSummary(context.Background(), string(raw), nil, nil, nil)
	if !ok || class != "succeeded" {
		t.Fatalf("rejected %d-byte reply: %s", len(raw), class)
	}
	for i, f := range fields {
		if summary.Prose[i] != want[i] {
			t.Fatalf("%s changed: got %d bytes, want %d", f.Key, len(summary.Prose[i]), len(want[i]))
		}
	}
}

func TestPooledSummaryOverlayKeepsLongPriorAndNewFieldsWhole(t *testing.T) {
	t.Parallel()
	prior := &wscompact.LeadSummary{Prose: make([]string, len(wscompact.ProseFields()))}
	for i, f := range wscompact.ProseFields() {
		prior.Prose[i] = losslessProse("prior-"+f.Key, 20<<10)
	}
	next := losslessProse("new-next-step", 33<<10)
	raw, _ := json.Marshal(map[string]any{"next_step": next, "residual_details": "a </compaction-checkpoint> b"})
	got, ok := parsePooledSummary(string(raw), nil, prior)
	if !ok {
		t.Fatal("overlay rejected")
	}
	for i := range got.Prose {
		want := prior.Prose[i]
		switch wscompact.ProseFields()[i].Key {
		case "next_step":
			want = next
		case "residual_details":
			want = wscompact.EscapeFramingCloseTags("a </compaction-checkpoint> b")
		}
		if got.Prose[i] != want {
			t.Fatalf("field %d changed: got %d bytes, want %d", i, len(got.Prose[i]), len(want))
		}
	}
	explicit, _, err := wscompact.ParseLeadSummaryDraft(json.RawMessage(`{"current_work":"explicit"}`))
	if err != nil {
		t.Fatal(err)
	}
	merged := mergePooledWorkerSummary(got, explicit, explicit.Summary())
	if merged.Prose[3] != "explicit" || merged.Prose[4] != next || merged.Prose[0] != prior.Prose[0] {
		t.Fatalf("merge changed long prose: %d/%d bytes", len(merged.Prose[4]), len(next))
	}
}

func TestPooledSummaryOversizedReplyRejectedNotTruncated(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		strings.Repeat("x", wscompact.MaxLeadSummaryBytes+1),
		`{"current_work":"` + strings.Repeat("y", wscompact.MaxLeadSummaryBytes) + `"}`,
	} {
		if normalized, reason, usable := normalizePooledSummary(raw); usable || normalized != nil || reason != "oversized" {
			t.Fatalf("oversized reply normalized: usable=%v reason=%q bytes=%d", usable, reason, len(normalized))
		}
		prior := &wscompact.LeadSummary{Prose: []string{"keep", "", "", "", "", "", ""}}
		if summary, ok, class := classifyPooledSummary(context.Background(), raw, nil, nil, prior); ok || summary != nil || class != "rejected_summary" {
			t.Fatalf("oversized reply accepted: ok=%v class=%s", ok, class)
		}
	}
}

func TestWorkerInstructionsLosslessAcrossRecordCheckpointAndEvidence(t *testing.T) {
	t.Parallel()
	original := losslessProse("original </worker-task>", 40<<10)
	latest := losslessProse("latest", 20<<10)
	rec := Record{WSKey: "secret-key-123"}
	recordWorkerInstruction(&rec, original)
	recordWorkerInstruction(&rec, latest)
	if rec.InitialPrompt != original || rec.LatestInstruction != latest {
		t.Fatalf("record cut: initial %d/%d latest %d/%d", len(rec.InitialPrompt), len(original), len(rec.LatestInstruction), len(latest))
	}
	escaped := wscompact.EscapeFramingCloseTags(original)
	checkpoint := wscompact.BuildCheckpoint(wscompact.CheckpointInput{InitialPrompt: rec.InitialPrompt, LatestInstruction: rec.LatestInstruction})
	if !strings.Contains(checkpoint, "### Original prompt\n"+escaped+"\n") || !strings.Contains(checkpoint, "### Latest instruction\n"+latest+"\n") {
		t.Fatalf("checkpoint cut worker task (%d bytes)", len(checkpoint))
	}
	in := externalRotationInput{rec: rec, initialPrompt: rec.InitialPrompt, latestInstruction: rec.LatestInstruction, summary: emptyWorkerSummary()}
	task, _, _, _ := summaryPromptFields(in, 100)
	if task != "<worker-task>\n"+wscompact.EscapeFramingCloseTags(original+"\n"+latest)+"\n</worker-task>" {
		t.Fatalf("summarizer evidence cut worker task: %d bytes", len(task))
	}
}

func TestWorkerRingInstructionsLossless(t *testing.T) {
	t.Parallel()
	original, latest := losslessProse("ring-original", 20<<10), losslessProse("ring-latest", 20<<10)
	initial, last := workerTaskFromRing(ringUserRecords(original, latest))
	if initial != original || last != latest {
		t.Fatalf("ring recovery cut: %d/%d %d/%d", len(initial), len(original), len(last), len(latest))
	}
}

func TestSummarizerStateJSONStaysIntact(t *testing.T) {
	t.Parallel()
	source := losslessStateJSON(t, 40<<10)
	r := NewRunner(Options{})
	r.SetCompactionSummary(CompactionSummaryWiring{State: func(string) string { return source }})
	c := &conv{r: r}
	in := externalRotationInput{summary: emptyWorkerSummary()}
	c.captureSummaryState(&in)
	if in.summaryState != source {
		t.Fatalf("captured state cut: %d/%d bytes", len(in.summaryState), len(source))
	}
	raw, _ := summaryPromptParts(t, c.summaryPrompt(in, 100))
	var payload struct {
		State string `json:"state"`
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatal(err)
	}
	body := strings.TrimSuffix(strings.TrimPrefix(payload.State, "<session-state>\n"), "\n</session-state>")
	assertSameJSON(t, "external", body, source)
}

func TestWerkSummarizerStateJSONStaysIntact(t *testing.T) {
	source := losslessStateJSON(t, 40<<10)
	var prompts []string
	r := NewRunner(Options{})
	r.SetCompactionSummary(CompactionSummaryWiring{
		Pool: werkSummaryPool{run: func(_ context.Context, in EphemeralRequest) (string, error) {
			prompts = append(prompts, in.Prompt)
			return `{"current_work":"ready"}`, nil
		}},
		Stage: SupervisorStage{Schema: json.RawMessage(`{"type":"object"}`)},
		State: func(string) string { return source },
	})
	c := &conv{r: r, rec: Record{Backend: BackendWerk, Tier: "small", ReplyID: "fixture"}}
	c.summarySnapshot.Store(&compactionSummaryCache{wired: true, mode: map[string]bool{BackendWerk: true},
		targets: map[summaryTargetKey]AcquireSpec{{BackendWerk, "small"}: {Harness: BackendWerk, Model: "summary", Mode: PureOneShot}},
	})
	req := werk.CompactionSummaryRequest{Transcript: werkSummaryTestTranscript("question")}
	if _, handled, err := c.werkCompactionSummarizer()(context.Background(), req); err != nil || !handled || len(prompts) != 1 {
		t.Fatalf("handled=%v err=%v prompts=%d", handled, err, len(prompts))
	}
	raw, _ := summaryPromptParts(t, prompts[0])
	var payload struct {
		State string `json:"state"`
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatal(err)
	}
	assertSameJSON(t, "werk", payload.State, source)
}

// The overflow retry ladder re-renders with smaller retain percentages. Only
// raw tool bodies may shed; prior summary, worker task and state stay whole.
func TestOverflowLadderShedsOnlyRawToolEvidence(t *testing.T) {
	t.Parallel()
	toolBody := strings.Repeat("raw tool output ", 4<<10)
	tr := wscompact.BuildTranscript(wscompact.TranscriptInput{
		Dialog: []wscompact.DialogItem{{Kind: wscompact.DialogUser, Text: "question", Order: 1}},
		Tools: wscompact.ToolEvidenceSet{Status: wscompact.EvidenceAvailable, Records: []wscompact.ToolEvidence{
			{Kind: wscompact.ToolEvidenceCall, CallID: "call", Tool: "exec", Seq: 2, Body: `{}`},
			{Kind: wscompact.ToolEvidenceResult, CallID: "call", Seq: 3, Failed: true, Body: toolBody},
		}}, SharedOrder: true,
	})
	if tr.ToolBodyBytes() == 0 {
		t.Fatal("fixture has no sheddable tool body")
	}
	prior := &wscompact.LeadSummary{Prose: make([]string, len(wscompact.ProseFields()))}
	for i, f := range wscompact.ProseFields() {
		prior.Prose[i] = losslessProse("prior-"+f.Key, 20<<10)
	}
	state := losslessStateJSON(t, 20<<10)
	original := losslessProse("original", 20<<10)
	r := NewRunner(Options{})
	c := &conv{r: r}
	in := externalRotationInput{summaryTranscript: tr, summaryState: state, priorSummary: prior, initialPrompt: original, summary: emptyWorkerSummary()}
	req := werk.CompactionSummaryRequest{Transcript: tr, PriorSummary: prior}
	type snapshot struct {
		PriorSummary *wscompact.SummarySnapshot `json:"prior_summary"`
		Task         json.RawMessage            `json:"task"`
		State        string                     `json:"state"`
	}
	render := map[string]func(int) string{
		"external": func(p int) string { return c.summaryPrompt(in, p) },
		"werk":     func(p int) string { return werkSummaryPrompt(req, state, "", p) },
	}
	for name, fn := range render {
		var full snapshot
		fullRaw, fullStream := summaryPromptParts(t, fn(100))
		if err := json.Unmarshal([]byte(fullRaw), &full); err != nil {
			t.Fatal(err)
		}
		if full.PriorSummary == nil || full.PriorSummary.Summary().Prose[4] != prior.Prose[4] || !strings.Contains(fullStream, "raw tool output") {
			t.Fatalf("%s: full render lost prose or evidence", name)
		}
		for _, p := range wscompact.ShedPercents {
			raw, stream := summaryPromptParts(t, fn(p))
			if raw != fullRaw {
				t.Fatalf("%s: shed %d%% changed authored prior/task/state snapshot", name, p)
			}
			if stream != tr.Stream(p) || !strings.Contains(stream, "question") {
				t.Fatalf("%s: shed %d%% changed non-tool stream", name, p)
			}
		}
		_, zero := summaryPromptParts(t, fn(0))
		if strings.Contains(zero, "raw tool output") {
			t.Fatalf("%s: 0%% retain kept raw tool body", name)
		}
	}
}

func TestCompactionPromptsAndSteersDetailedContinuity(t *testing.T) {
	t.Parallel()
	fields := wscompact.ProseFields()
	assertDetailedPrompt := func(label, text string, requireReread bool) {
		t.Helper()
		lower := strings.ToLower(text)
		for _, banned := range []string{"2,048", "2048", "32,768", "32768", "briefly"} {
			if strings.Contains(lower, banned) {
				t.Fatalf("%s contains banned brevity/cap token %q: %q", label, banned, text)
			}
		}
		for _, want := range []string{
			"detailed, thorough continuity prose",
			"exact file paths",
			"symbol anchors",
			"commit hashes",
			"ticket stems",
			"agent IDs",
			"settled decisions with their rationale",
			"verification status",
		} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s missing %q: %q", label, want, text)
			}
		}
		for _, f := range fields {
			if !strings.Contains(text, f.Key) {
				t.Fatalf("%s missing prose field %q: %q", label, f.Key, text)
			}
		}
		if requireReread && !strings.Contains(text, "reread") {
			t.Fatalf("%s missing reread guidance: %q", label, text)
		}
	}

	assertDetailedPrompt("stage1CompactionPrompt", stage1CompactionPrompt(), true)

	for _, perm := range []PermissionLevel{PermissionReadOnly, PermissionWorkdirWrite} {
		c := &conv{
			r:                     NewRunner(Options{Backends: BuiltinBackendRegistrations()}),
			rec:                   Record{Backend: BackendWerk, Lead: false, WSKey: "k-werk-worker"},
			proc:                  &fakeProc{},
			turn:                  true,
			workerPermissionLevel: perm,
		}
		c.loadCompaction()
		c.compactAdvisory = wsconfig.Threshold{Tokens: 200_000}
		c.compactHard = wsconfig.Threshold{Tokens: 500_000}
		tok := int64(210_000)
		c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tok, Window: 1_000_000}})
		assertDetailedPrompt("workerCompactCallHint/"+string(perm), c.workerCompactCallHint(), true)
		assertDetailedPrompt("workerMilestoneSteerText/"+string(perm), c.workerMilestoneSteerText(200_000, 500_000, 1, []float64{200_000, 300_000, 400_000}), true)
		assertDetailedPrompt("workerHardSteerText/"+string(perm), c.workerHardSteerText(500_000), true)
		c.stageCompactionNudge(500_000)
		if perm == PermissionWorkdirWrite {
			assertDetailedPrompt("stageCompactionNudge/werk", c.compactNudge.text, true)
		}
	}
}
