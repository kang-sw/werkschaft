package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func evidenceRows(t *testing.T, text string) []map[string]any {
	t.Helper()
	var rows []map[string]any
	lines := strings.Split(strings.TrimSpace(text), "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		switch line {
		case "", "<dialog>", "</dialog>", "<tool-calls>", "</tool-calls>":
			continue
		}
		if strings.HasPrefix(line, "{") {
			var row map[string]any
			if err := json.Unmarshal([]byte(line), &row); err != nil {
				t.Fatalf("invalid transcript JSON record: %v: %q", err, line)
			}
			rows = append(rows, row)
			continue
		}
		end := ""
		for _, tag := range []string{"message", "mail", "wake", "command"} {
			if strings.HasPrefix(line, "<"+tag+" ") || line == "<"+tag+">" {
				end = "</" + tag + ">"
				break
			}
		}
		if end == "" && !strings.HasPrefix(line, "→ ") {
			t.Fatalf("unknown transcript frame: %q", line)
		}
		entry := line
		if end != "" {
			for i++; i < len(lines); i++ {
				entry += "\n" + lines[i]
				if lines[i] == end {
					break
				}
			}
			if i == len(lines) {
				t.Fatalf("unclosed dialog entry: %s", entry)
			}
		}
		rows = append(rows, map[string]any{"type": "dialog", "text": entry})
	}
	return rows
}

func singleFoldPrompt(t *testing.T, in summaryFoldInput) string {
	t.Helper()
	const tokens = 200_000
	w, ok := in.next(0, 0, tokens, 0, wscompact.FoldBudget(tokens, 0))
	if !ok || !w.Final {
		t.Fatal("expected one final fold window")
	}
	return w.Prompt
}

// parseFoldRetrySuffix splits a dispatched fold prompt at its retry suffix.
// The base must end at the fold-window close; the suffix is either the plain
// fixed suffix or that prefix plus one bounded diagnostic clause. found
// reports a suffix marker was present, valid that its structure is exact.
func parseFoldRetrySuffix(prompt string) (base, suffix string, found, valid bool) {
	marker := foldWindowClose + summaryRepairSuffix
	idx := strings.LastIndex(prompt, marker)
	if idx < 0 {
		return prompt, "", false, true
	}
	base = prompt[:idx+len(foldWindowClose)]
	suffix = prompt[len(base):]
	if suffix == summaryRepairSuffix {
		return base, suffix, true, true
	}
	rest := prompt[idx+len(marker):]
	if !strings.HasPrefix(rest, foldDiagnosticSuffixPrefix) || !strings.HasSuffix(rest, foldDiagnosticSuffixSuffix) {
		return base, suffix, true, false
	}
	diagnostic := strings.TrimSuffix(strings.TrimPrefix(rest, foldDiagnosticSuffixPrefix), foldDiagnosticSuffixSuffix)
	if diagnostic == "" || len(diagnostic) > maxFoldDiagnosticBytes || !strings.HasPrefix(diagnostic, "reason=") ||
		strings.ContainsAny(diagnostic, "\r\n\"") || len(suffix) > foldRepairReserveBytes {
		return base, suffix, true, false
	}
	return base, suffix, true, true
}

// foldPromptBase recovers the exact pre-retry prompt, rejecting a malformed
// retry structure instead of guessing at a suffix.
func foldPromptBase(t *testing.T, prompt string) string {
	t.Helper()
	base, _, found, valid := parseFoldRetrySuffix(prompt)
	if found && !valid {
		t.Fatalf("malformed fold retry suffix in %d-byte prompt", len(prompt))
	}
	return base
}

// stripFoldRetrySuffix recovers the exact base for size accounting; a prompt
// without a valid retry suffix is its own base.
func stripFoldRetrySuffix(prompt string) string {
	base, _, found, valid := parseFoldRetrySuffix(prompt)
	if found && valid {
		return base
	}
	return prompt
}

// foldRepairPromptSuffix verifies prompt is exactly base plus one valid retry
// suffix (plain or diagnostic-bearing) and returns that suffix. Base equality
// is exact: prefix match plus a remainder that is nothing but a valid suffix.
func foldRepairPromptSuffix(base, prompt string) (string, bool) {
	if !strings.HasPrefix(prompt, base) {
		return "", false
	}
	suffix := prompt[len(base):]
	if suffix == summaryRepairSuffix {
		return suffix, true
	}
	prefix := summaryRepairSuffix + foldDiagnosticSuffixPrefix
	if !strings.HasPrefix(suffix, prefix) || !strings.HasSuffix(suffix, foldDiagnosticSuffixSuffix) || len(suffix) > foldRepairReserveBytes {
		return "", false
	}
	diagnostic := strings.TrimSuffix(strings.TrimPrefix(suffix, prefix), foldDiagnosticSuffixSuffix)
	if diagnostic == "" || len(diagnostic) > maxFoldDiagnosticBytes || !strings.HasPrefix(diagnostic, "reason=") || strings.ContainsAny(diagnostic, "\r\n\"") {
		return "", false
	}
	return suffix, true
}

func assertFoldRepairPrompt(t *testing.T, base, prompt string) string {
	t.Helper()
	suffix, ok := foldRepairPromptSuffix(base, prompt)
	if !ok {
		t.Fatalf("retry prompt is not the exact %d-byte base plus a valid suffix (%d bytes)", len(base), len(prompt))
	}
	return suffix
}

func splitSummaryPrompt(t *testing.T, prompt string) (snapshot, stream, tail string) {
	t.Helper()
	prompt = foldPromptBase(t, prompt)
	open, body, ok := strings.Cut(prompt, "\n")
	if !ok || !strings.HasPrefix(open, "<fold-window ") || !strings.HasSuffix(body, "</fold-window>") {
		t.Fatal("missing fold window framing")
	}
	prompt = strings.TrimSuffix(body, "</fold-window>")
	_, rest, ok := strings.Cut(prompt, "\n")
	if !ok {
		t.Fatal("missing summary preamble")
	}
	snapshot, afterOpen, ok := strings.Cut(rest, "\n<transcript format=\"xml-jsonl\">\n")
	if !ok {
		t.Fatal("missing raw transcript framing", prompt)
	}
	stream, tail, ok = strings.Cut(afterOpen, "</transcript>\n")
	if !ok {
		t.Fatal("missing raw transcript framing", prompt)
	}
	return snapshot, stream, tail
}

func summaryPromptParts(t *testing.T, prompt string) (snapshot, stream string) {
	t.Helper()
	snapshot, stream, _ = splitSummaryPrompt(t, prompt)
	return snapshot, stream
}

func summaryPromptTail(t *testing.T, prompt string) string {
	t.Helper()
	_, _, tail := splitSummaryPrompt(t, prompt)
	return tail
}

func appendEvidence(t *testing.T, s *wsauditstore.Store, ev wsaudit.Envelope) {
	t.Helper()
	if err := s.Append(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
}

func TestCompactionEvidenceHarnessCapture(t *testing.T) {
	t.Parallel()
	_, agy := (agyDialect{}).newAudit("s1")
	for _, tc := range []struct {
		name    string
		adapter auditAdapter
		lines   []string
	}{
		{"claude", newClaudeAudit("s1"), []string{
			`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"c1","name":"Bash","input":{"command":"build"}}]}}`,
			`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"c1","is_error":true,"content":"build failed"}]}}`,
		}},
		{"codex", newCodexAudit("s1"), []string{
			`{"method":"item/completed","params":{"threadId":"th1","turnId":"tu1","item":{"type":"commandExecution","id":"c1","command":"build","status":"failed","aggregatedOutput":"build failed","exitCode":2}}}`,
		}},
		{"agy", agy, []string{
			`{"method":"session/update","params":{"sessionId":"n1","update":{"sessionUpdate":"tool_call","toolCallId":"c1","name":"exec","status":"failed","rawInput":{"command":"build"},"rawOutput":"build failed"}}}`,
		}},
		{"werk", newWerkAudit("s1"), []string{
			`{"t":"tool_start","call":"c1","name":"exec","args":"build"}`,
			`{"t":"tool_end","call":"c1","name":"exec","output":"build failed","failed":true,"truncated":true}`,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openStoreSink(t, filepath.Join(t.TempDir(), "audit"))
			at := time.Unix(100, 0)
			n := 0
			for _, line := range tc.lines {
				recognized, carried, events := tc.adapter.mapLine([]byte(line), at)
				if !recognized {
					t.Fatalf("unrecognized fixture: %s", line)
				}
				for _, event := range append(carried, events...) {
					ev := event.ev
					n++
					ev.ID, ev.Seq = fmt.Sprint(n), uint64(n)
					appendEvidence(t, s.Store, ev)
				}
			}
			r := &Runner{opts: Options{AuditWindow: s}}
			set := r.compactionToolEvidence(context.Background(), "s1")
			if set.Status != wscompact.EvidenceAvailable || len(set.Records) != 2 || !set.Records[1].Failed {
				t.Fatalf("%+v", set)
			}
			// A ring that has wrapped away every preview still restores audit bodies.
			tr := wscompact.BuildTranscript(wscompact.TranscriptInput{Tools: set})
			rows := evidenceRows(t, tr.Stream(100))
			if rows[0]["type"] != "tool_call" || rows[1]["status"] != "failed" || rows[1]["orphan"] != nil || !strings.Contains(tr.Stream(100), "build failed") {
				t.Fatal(rows)
			}
		})
	}
}

func TestCompactionEvidenceCurrentWindowAndMetadata(t *testing.T) {
	t.Parallel()
	s := openStoreSink(t, filepath.Join(t.TempDir(), "audit"))
	at := time.Unix(200, 0)
	seq := uint64(0)
	add := func(session, id string, kind wsaudit.Kind, meta map[string]any) {
		seq++
		ev, _ := wsaudit.NewEnvelope(session, "codex", at, kind)
		ev.ID, ev.Seq, ev.CallID, ev.Subkind, ev.Meta = id, seq, id, "exec", meta
		ev.In, ev.Out = "build", "body-"+id
		appendEvidence(t, s.Store, ev)
	}
	add("s1", "old", wsaudit.KindToolResult, nil)
	add("other", "foreign", wsaudit.KindToolResult, nil)
	add("s1", "cut", wsaudit.KindCompaction, nil)
	add("s1", "outer", wsaudit.KindToolCall, nil)
	add("s1", "do-9-1", wsaudit.KindToolCall, map[string]any{"parent_tool": "do"})
	add("s1", "inner-result", wsaudit.KindToolResult, map[string]any{"parent_tool": "do", "ok": false, "truncated": true})
	r := &Runner{opts: Options{AuditSink: s}}
	set := r.compactionToolEvidence(context.Background(), "s1")
	if len(set.Records) != 3 || set.Records[1].CallID != "do-9-1" || set.Records[1].ParentTool != "do" || !set.Records[2].Failed || !set.Records[2].Truncated {
		t.Fatal(set)
	}
	tr := wscompact.BuildTranscript(wscompact.TranscriptInput{Tools: set})
	text := tr.Stream(100)
	if strings.Contains(text, "body-old") || strings.Contains(text, "foreign") || len(evidenceRows(t, text)) != 3 {
		t.Fatal(text)
	}
	if evidenceRows(t, text)[2]["orphan"] != true {
		t.Fatal("missing orphan marker")
	}
}

func TestCompactionEvidenceFailureMetadata(t *testing.T) {
	t.Parallel()
	for _, meta := range []map[string]any{
		{"is_error": true}, {"status": "failed"}, {"exit_code": float64(2)}, {"exit_code": -1}, {"exit_code": json.Number("3")}, {"error": map[string]any{"message": "oops"}}, {"failed": true}, {"ok": false},
	} {
		if !auditToolFailed(meta) {
			t.Fatal(meta)
		}
	}
	for _, meta := range []map[string]any{nil, {"status": "completed"}, {"exit_code": 0}, {"error": nil}, {"ok": true}} {
		if auditToolFailed(meta) {
			t.Fatal(meta)
		}
	}
}

func TestCompactionEvidenceUnavailableAndLimits(t *testing.T) {
	t.Parallel()
	r := &Runner{}
	set := r.compactionToolEvidence(context.Background(), "s1")
	if set.Status != wscompact.EvidenceUnavailable || set.Reason != "audit-disabled" {
		t.Fatal(set)
	}
	tr := wscompact.BuildTranscript(wscompact.TranscriptInput{Tools: set})
	summary := wscompact.BuildEvidenceFallbackSummary(nil, "", tr)
	if !strings.Contains(summary.Prose[6], "audit-disabled") {
		t.Fatal(summary)
	}
	reader := &evidenceWindowFixture{window: wsauditstore.CompactionWindow{Available: true, Truncated: true}}
	r.opts.AuditWindow = reader
	set = r.compactionToolEvidence(context.Background(), "s1")
	if set.Status != wscompact.EvidencePartial || reader.session != "s1" || reader.limits.MaxRecords != 512 || reader.limits.MaxBytes != 4<<20 || !reflect.DeepEqual(reader.limits.Kinds, []wsaudit.Kind{wsaudit.KindToolCall, wsaudit.KindToolResult}) {
		t.Fatal(set, reader)
	}
	for _, w := range []wsauditstore.CompactionWindow{{Available: true, Lost: true}, {Available: true, Archived: true}, {Available: true, HistoryUnknown: true}, {}} {
		reader.window = w
		got := r.compactionToolEvidence(context.Background(), "s1")
		if got.Status == wscompact.EvidenceAvailable {
			t.Fatal(got)
		}
	}
}

type evidenceWindowFixture struct {
	window  wsauditstore.CompactionWindow
	session string
	limits  wsauditstore.WindowReadLimits
}

func (s *evidenceWindowFixture) CurrentWindow(_ context.Context, session string, lim wsauditstore.WindowReadLimits) (wsauditstore.CompactionWindow, error) {
	s.session, s.limits = session, lim
	return s.window, nil
}
func (*evidenceWindowFixture) LatestCompaction(context.Context, string) (wsaudit.Envelope, bool, error) {
	return wsaudit.Envelope{}, false, nil
}

func rotationCaptureFixture(prior *wsaudit.Envelope, events ...wsaudit.Envelope) compactionAuditCapture {
	return compactionAuditCapture{
		tools:  wscompact.ToolEvidenceSet{Status: wscompact.EvidenceAvailable},
		window: wsauditstore.CompactionWindow{Available: true, Compaction: prior, Events: events},
		ok:     true,
	}
}

func assertRotationAuditLimits(t *testing.T, got wsauditstore.WindowReadLimits) {
	t.Helper()
	want := wsauditstore.WindowReadLimits{
		Kinds: []wsaudit.Kind{
			wsaudit.KindUser, wsaudit.KindAssistantText, wsaudit.KindSystemReminder,
			wsaudit.KindToolCall, wsaudit.KindToolResult, wsaudit.KindCompaction, wsaudit.KindSystem,
		},
		MaxBytes: 64 << 20,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rotation audit limits = %+v, want %+v", got, want)
	}
}

func TestCompactionEvidenceRotationAuditReadsWholeWindow(t *testing.T) {
	t.Parallel()
	reader := &evidenceWindowFixture{window: wsauditstore.CompactionWindow{Available: true}}
	r := &Runner{opts: Options{AuditWindow: reader}}
	got := r.compactionRotationAudit(context.Background(), "s1")
	assertRotationAuditLimits(t, reader.limits)
	if !got.ok || got.tools.Status != wscompact.EvidenceAvailable {
		t.Fatal(got, reader.limits)
	}
	reader.window.Truncated = true
	if got := r.compactionRotationAudit(context.Background(), "s1"); got.tools.Status != wscompact.EvidencePartial {
		t.Fatal("truncated window not partial", got.tools)
	}
	if got := (&Runner{}).compactionRotationAudit(context.Background(), "s1"); got.ok || got.tools.Status != wscompact.EvidenceUnavailable {
		t.Fatal(got)
	}
}

func TestCompactionEvidenceFlattenedPassPrompt(t *testing.T) {
	// Serial: asserts process-wide file-operation counters, which parallel
	// tests would perturb.
	at := time.Unix(100, 0)
	secret := "secret-session-key-123456"
	bigTool := strings.Repeat("t", 70<<10) + "TOOL-END"
	bigDialog := strings.Repeat("d", 20<<10) + "DIALOG-END"
	prior := wsaudit.Envelope{ID: "cut-prev", Kind: wsaudit.KindCompaction, At: at, Out: "prior compaction output text"}
	audit := rotationCaptureFixture(&prior,
		wsaudit.Envelope{ID: "a-user", Seq: 1, At: at.Add(1 * time.Second), Kind: wsaudit.KindUser, Out: bigDialog},
		wsaudit.Envelope{ID: "a-think", Seq: 2, At: at.Add(2 * time.Second), Kind: wsaudit.KindThinking, Out: "thinking body"},
		wsaudit.Envelope{ID: "a-call", Seq: 3, At: at.Add(3 * time.Second), Kind: wsaudit.KindToolCall, Subkind: "exec", CallID: "c1", In: "build"},
		wsaudit.Envelope{ID: "a-res", Seq: 4, At: at.Add(4 * time.Second), Kind: wsaudit.KindToolResult, Subkind: "exec", CallID: "c1", Out: bigTool + secret},
		wsaudit.Envelope{ID: "a-hook", Seq: 5, At: at.Add(5 * time.Second), Kind: wsaudit.KindHook, Out: "hook body"},
		wsaudit.Envelope{ID: "a-asst", Seq: 6, At: at.Add(6 * time.Second), Kind: wsaudit.KindAssistantText, Out: "assistant body"},
		wsaudit.Envelope{ID: "a-wire", Seq: 7, At: at.Add(7 * time.Second), Kind: wsaudit.KindSystem, Subkind: "request:session/request", Raw: "wire body"},
		wsaudit.Envelope{ID: "a-inner", Seq: 8, At: at.Add(8 * time.Second), Kind: wsaudit.KindToolCall, In: "inner args", Meta: map[string]any{"parent_tool": "do"}},
		wsaudit.Envelope{ID: "do/result", Seq: 9, At: at.Add(9 * time.Second), Kind: wsaudit.KindToolResult, Out: "inner preview"},
		wsaudit.Envelope{ID: "a-summary", Seq: 10, At: at.Add(10 * time.Second), Kind: wsaudit.KindSystem, Subkind: "compact_summary", Out: "summary body"},
	)
	ring := []wslive.RingRecord{
		{Name: "r-pre.json", At: at.Add(-time.Second), RingEntry: wslive.RingEntry{Kind: wslive.RingMail, Text: "pre-cut mail"}},
		{Name: "r-cut.json", At: at, RingEntry: wslive.RingEntry{Kind: wslive.RingCompact}},
		{Name: "r-mail.json", At: at.Add(7 * time.Second), RingEntry: wslive.RingEntry{Kind: wslive.RingMail, Direction: wslive.MailRecv, Peer: "lead", Text: "ring-only mail body"}},
		{Name: "r-wake.json", At: at.Add(8 * time.Second), RingEntry: wslive.RingEntry{Kind: wslive.RingWake, Cause: "timer", Text: "ring-only wake body"}},
	}
	in := externalRotationInput{rec: Record{WSKey: secret}, initialPrompt: "fixed task", summary: emptyWorkerSummary()}
	in.span = flattenRotationAudit(audit, ring, secret)
	if in.span.PriorCutID() != "cut-prev" {
		t.Fatalf("prior cut id=%q", in.span.PriorCutID())
	}
	c := &conv{r: NewRunner(Options{})}
	calls := 0
	c.r.SetCompactionSummary(CompactionSummaryWiring{State: func(string) string { calls++; return "snapshot-state" }})
	c.captureSummaryState(&in)
	before := wsstate.FileIOCounters()
	input := externalFoldInput(in)
	prompt := singleFoldPrompt(t, input)
	raw, stream := summaryPromptParts(t, prompt)
	if strings.Contains(prompt, secret) || strings.Contains(prompt, "pre-cut mail") || !strings.Contains(raw, "snapshot-state") || !strings.Contains(raw, "fixed task") {
		t.Fatalf("prompt fields: %s", raw)
	}
	if !strings.HasPrefix(stream, `<prior-compaction-output id="cut-prev">`+"\nprior compaction output text\n") || strings.Contains(stream, "<omitted-range>") {
		t.Fatal("incorrect prior output or omission notice")
	}
	for _, hidden := range []string{"thinking body", "hook body", "wire body", "inner args", "inner preview"} {
		if strings.Contains(prompt, hidden) {
			t.Errorf("unexpected audit content in fold prompt: %q", hidden)
		}
	}
	for _, want := range []string{bigTool, bigDialog, `"call_id":"c1"`, `"args":"build"`, "assistant body", "summary body", "ring-only mail body", "ring-only wake body"} {
		if !strings.Contains(stream, want) {
			t.Fatalf("missing whole event %.40q", want)
		}
	}
	// Replan with a smaller delta budget without changing the captured span.
	w, ok := input.next(0, 0, 200_000, 0, 60<<10)
	if !ok {
		t.Fatal("cannot replan delta")
	}
	retry, reduced := summaryPromptParts(t, w.Prompt)
	if raw != retry || !strings.Contains(reduced, "TOOL-END") || !strings.Contains(reduced, "omitted_bytes") || strings.Contains(reduced, secret) || strings.Contains(reduced, "<omitted-range>") || singleFoldPrompt(t, input) != prompt {
		t.Fatal("replan changed the snapshot or lost evidence")
	}
	if calls != 1 || !reflect.DeepEqual(before, wsstate.FileIOCounters()) {
		t.Fatal("formatting reread state or touched files")
	}
}

func TestCompactionEvidenceCutLinkMeta(t *testing.T) {
	t.Parallel()
	meta := map[string]any{}
	addCutLinkMeta(meta, "", 1, nil)
	if !reflect.DeepEqual(meta, map[string]any{"summary_pass": 1}) {
		t.Fatal(meta)
	}
	at := time.Date(2026, 12, 13, 1, 2, 3, 0, time.UTC)
	meta = map[string]any{}
	addCutLinkMeta(meta, "cut-prev", 3, &wscompact.OmittedRange{FirstID: "a", LastID: "b", FirstSource: "audit", LastSource: "ring", FirstAt: at, LastAt: at.Add(time.Second), Count: 7})
	want := map[string]any{"prev_cut_id": "cut-prev", "summary_pass": 3, "omitted_first_id": "a", "omitted_last_id": "b",
		"omitted_first_source": "audit", "omitted_last_source": "ring", "omitted_first_at": "2026-12-13T01:02:03Z", "omitted_last_at": "2026-12-13T01:02:04Z", "omitted_count": 7}
	if !reflect.DeepEqual(meta, want) {
		t.Fatal(meta)
	}
}

func TestCompactionEvidenceCheckpointSelectionPreservesSummary(t *testing.T) {
	t.Parallel()
	tools := wscompact.ToolEvidenceSet{Records: []wscompact.ToolEvidence{
		{Kind: wscompact.ToolEvidenceResult, Failed: true, Body: "failure"},
		{Kind: wscompact.ToolEvidenceResult, Body: "passing"},
	}}
	// Compaction checkpoints never carry <failed-tools>; the captured tool
	// evidence still feeds the mechanical fallback transcript.
	tr := rotationFallbackTranscript(externalRotationInput{}, tools)
	if got := tr.Stream(100); !strings.Contains(got, "failure") {
		t.Fatal("fallback transcript lost captured tool evidence", got)
	}
}
