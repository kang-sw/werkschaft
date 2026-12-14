package wsagent

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsaudit"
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
	task, _, _, _, _ := summaryPromptFields(in, 1)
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
	prompt, _ := c.summaryPrompt(in, 1)
	raw, _ := summaryPromptParts(t, prompt)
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
	res, err := c.werkCompactionSummarizer()(context.Background(), req, nil)
	if err != nil || len(res.Prose) != len(wscompact.ProseFields()) || len(prompts) != 1 {
		t.Fatalf("res=%+v err=%v prompts=%d", res, err, len(prompts))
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

// The 5-pass overflow ladder halves only the flattened post-cut delta by byte
// mass (wscompact.FlatSpan.Render(share)); prior compaction output, prior
// summary prose, worker task, state JSON, and held mail stay whole and
// byte-identical across every share.
func TestOverflowLadderShedsOnlyFlattenedDelta(t *testing.T) {
	t.Parallel()
	at := time.Unix(100, 0)
	priorOut := losslessProse("prior-cut-output", 20<<10)
	oldTool := strings.Repeat("raw tool output ", 4<<10) + "OLD-TOOL-END"
	midUser := strings.Repeat("mid dialog ", 3<<10) + "MID-USER-END"
	newestReply := "newest-reply-anchor"
	span := wscompact.FlattenSpan(wscompact.FlattenInput{
		PriorCut: &wsaudit.Envelope{ID: "cut-prev", Seq: 1, At: at, Kind: wsaudit.KindCompaction, Out: priorOut},
		AuditOK:  true,
		Audit: []wsaudit.Envelope{
			{ID: "old-tool", Seq: 2, At: at.Add(1 * time.Second), Kind: wsaudit.KindToolResult, Subkind: "exec", CallID: "c1", Out: oldTool},
			{ID: "mid-user", Seq: 3, At: at.Add(2 * time.Second), Kind: wsaudit.KindUser, Out: midUser},
			{ID: "new-reply", Seq: 4, At: at.Add(3 * time.Second), Kind: wsaudit.KindAssistantText, Out: newestReply},
		},
	})
	prior := &wscompact.LeadSummary{Prose: make([]string, len(wscompact.ProseFields()))}
	for i, f := range wscompact.ProseFields() {
		prior.Prose[i] = losslessProse("prior-"+f.Key, 20<<10)
	}
	state := losslessStateJSON(t, 20<<10)
	original := losslessProse("original", 20<<10)
	held := losslessProse("held-mail", 20<<10)
	r := NewRunner(Options{})
	c := &conv{r: r}
	in := externalRotationInput{
		span:          span,
		summaryState:  state,
		heldMail:      held,
		priorSummary:  prior,
		initialPrompt: original,
		summary:       emptyWorkerSummary(),
	}
	req := werk.CompactionSummaryRequest{
		Ticket:       "261213-feat-compaction",
		Phase:        "Phase 1",
		Playbook:     original,
		PriorSummary: prior,
	}
	type snapshot struct {
		PriorSummary *wscompact.SummarySnapshot `json:"prior_summary"`
		Task         json.RawMessage            `json:"task"`
		State        string                     `json:"state"`
		HeldMail     string                     `json:"held_mail"`
	}
	render := map[string]func(int) (string, *wscompact.OmittedRange){
		"external": func(share int) (string, *wscompact.OmittedRange) { return c.summaryPrompt(in, share) },
		"werk": func(share int) (string, *wscompact.OmittedRange) {
			return werkSummaryPrompt(req, span, state, "", share)
		},
	}
	priorBlock := "<prior-compaction-output id=\"cut-prev\">\n" + priorOut + "\n</prior-compaction-output>\n"
	for name, fn := range render {
		fullPrompt, fullOmitted := fn(1)
		if fullOmitted != nil {
			t.Fatalf("%s: share=1 omitted %+v, want nil", name, fullOmitted)
		}
		fullRaw, fullStream := summaryPromptParts(t, fullPrompt)
		var full snapshot
		if err := json.Unmarshal([]byte(fullRaw), &full); err != nil {
			t.Fatal(err)
		}
		if full.PriorSummary == nil || full.PriorSummary.Summary().Prose[4] != prior.Prose[4] ||
			!strings.HasPrefix(fullStream, priorBlock) ||
			!strings.Contains(fullStream, oldTool) || !strings.Contains(fullStream, midUser) || !strings.Contains(fullStream, newestReply) ||
			strings.Contains(fullStream, "<omitted-range>") {
			t.Fatalf("%s: share=1 render lost prose, prior output, or delta evidence", name)
		}
		if name == "external" && full.HeldMail != held {
			t.Fatalf("%s: share=1 lost held_mail (%d vs %d bytes)", name, len(full.HeldMail), len(held))
		}
		prevLen := len(fullStream)
		for _, tc := range []struct {
			share       int
			wantCount   int
			wantLastID  string
			wantPresent []string
			wantAbsent  []string
		}{
			{
				share:       2,
				wantCount:   1,
				wantLastID:  "old-tool",
				wantPresent: []string{midUser, newestReply},
				wantAbsent:  []string{"OLD-TOOL-END"},
			},
			{
				share:       4,
				wantCount:   2,
				wantLastID:  "mid-user",
				wantPresent: []string{newestReply},
				wantAbsent:  []string{"OLD-TOOL-END", "MID-USER-END"},
			},
		} {
			prompt, omitted := fn(tc.share)
			raw, stream := summaryPromptParts(t, prompt)
			if raw != fullRaw {
				t.Fatalf("%s: share=1/%d changed authored prior/task/state/held_mail snapshot", name, tc.share)
			}
			if !strings.HasPrefix(stream, priorBlock) {
				t.Fatalf("%s: share=1/%d altered or clipped prior compaction output", name, tc.share)
			}
			if omitted == nil || omitted.FirstID != "old-tool" || omitted.LastID != tc.wantLastID || omitted.Count != tc.wantCount {
				t.Fatalf("%s: share=1/%d omitted=%+v, want FirstID=old-tool LastID=%s Count=%d", name, tc.share, omitted, tc.wantLastID, tc.wantCount)
			}
			wantNotice := "<omitted-range>\n" + wscompact.OmittedNotice(omitted) + "\n</omitted-range>"
			if !strings.Contains(stream, wantNotice) {
				t.Fatalf("%s: share=1/%d missing omitted-range notice", name, tc.share)
			}
			for _, s := range tc.wantPresent {
				if !strings.Contains(stream, s) {
					t.Fatalf("%s: share=1/%d dropped kept event %.40q", name, tc.share, s)
				}
			}
			for _, s := range tc.wantAbsent {
				if strings.Contains(stream, s) {
					t.Fatalf("%s: share=1/%d kept trimmed event marker %q", name, tc.share, s)
				}
			}
			if len(stream) >= prevLen {
				t.Fatalf("%s: share=1/%d stream did not shrink (%d >= %d)", name, tc.share, len(stream), prevLen)
			}
			prevLen = len(stream)
		}
	}
}

func TestCompactionPromptsAndSteersDetailedContinuity(t *testing.T) {
	t.Parallel()
	assertWorkerGuidance := func(label, text string, perm PermissionLevel) {
		t.Helper()
		lower := strings.ToLower(text)
		for _, banned := range []string{"2,048", "2048", "32,768", "32768", "briefly", "lead_summary", "agenda_updates"} {
			if strings.Contains(lower, banned) {
				t.Fatalf("%s contains banned brevity/cap/legacy token %q: %q", label, banned, text)
			}
		}
		if !strings.Contains(text, "ws/compact") {
			t.Fatalf("%s missing ws/compact call guidance: %q", label, text)
		}
		switch perm {
		case PermissionReadOnly:
			if !strings.Contains(text, "report") {
				t.Fatalf("%s missing read-only report guidance: %q", label, text)
			}
		case PermissionWorkdirWrite:
			for _, banned := range []string{"agenda.set", "agenda.clear"} {
				if strings.Contains(text, banned) {
					t.Fatalf("%s unexpectedly contains %q: %q", label, banned, text)
				}
			}
		}
	}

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
		assertWorkerGuidance("workerCompactCallHint/"+string(perm), c.workerCompactCallHint(), perm)
		assertWorkerGuidance("workerMilestoneSteerText/"+string(perm), c.workerMilestoneSteerText(200_000, 500_000, 1, []float64{200_000, 300_000, 400_000}), perm)
		assertWorkerGuidance("workerHardSteerText/"+string(perm), c.workerHardSteerText(500_000), perm)
		c.stageCompactionNudge(500_000)
		if perm == PermissionWorkdirWrite {
			assertWorkerGuidance("stageCompactionNudge/werk", c.compactNudge.text, perm)
		}
	}
}
