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

func summaryPromptParts(t *testing.T, prompt string) (snapshot, stream string) {
	t.Helper()
	_, rest, ok := strings.Cut(prompt, "\n")
	if !ok {
		t.Fatal("missing summary preamble")
	}
	snapshot, stream, ok = strings.Cut(rest, "\n<transcript format=\"xml-jsonl\">\n")
	if !ok || !strings.HasSuffix(stream, "</transcript>\n") {
		t.Fatal("missing raw transcript framing", prompt)
	}
	return snapshot, strings.TrimSuffix(stream, "</transcript>\n")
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

func TestCompactionEvidencePromptImmutableAndNoIO(t *testing.T) {
	at := time.Unix(100, 0)
	secret := "secret-session-key-123456"
	in := externalRotationInput{rec: Record{WSKey: secret}, initialPrompt: "task", summary: emptyWorkerSummary(), dialog: wscompact.RingDialogResult{Items: []wscompact.DialogItem{
		{Kind: wscompact.DialogUser, Timestamp: at, Text: "first"},
		{Kind: wscompact.DialogAssistant, Timestamp: at.Add(3 * time.Second), Text: "after tools"},
	}}}
	tools := wscompact.ToolEvidenceSet{Status: wscompact.EvidenceAvailable, Records: []wscompact.ToolEvidence{
		{Kind: wscompact.ToolEvidenceCall, CallID: "c1", At: at.Add(time.Second), Tool: "exec", Body: "build"},
		{Kind: wscompact.ToolEvidenceResult, CallID: "c1", At: at.Add(2 * time.Second), Body: strings.Repeat("x", 4090) + secret + strings.Repeat("y", 10000), Failed: true},
	}}
	captureRotationTranscripts(&in, tools)
	c := &conv{r: NewRunner(Options{})}
	calls := 0
	c.r.SetCompactionSummary(CompactionSummaryWiring{State: func(string) string { calls++; return "snapshot-state" }})
	c.captureSummaryState(&in)
	before := wsstate.FileIOCounters()
	var originalDialog []string
	for _, percent := range []int{100, 80, 60, 40, 20, 0} {
		prompt := c.summaryPrompt(in, percent)
		raw, text := summaryPromptParts(t, prompt)
		var payload map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			t.Fatal(err)
		}
		if payload["transcript"] != nil || text == "" || payload["recovery"] != nil || strings.Contains(prompt, secret) {
			t.Fatal(prompt)
		}
		rows := evidenceRows(t, text)
		var dialog []string
		for _, row := range rows {
			if row["type"] == "dialog" {
				dialog = append(dialog, row["text"].(string))
			}
		}
		if percent == 100 {
			originalDialog = dialog
			if len(rows) != 4 || rows[0]["type"] != "dialog" || rows[1]["type"] != "tool_call" || rows[2]["type"] != "tool_result" || rows[3]["type"] != "dialog" {
				t.Fatal(rows)
			}
		} else if !reflect.DeepEqual(originalDialog, dialog) {
			t.Fatal("dialog shed")
		}
	}
	if calls != 1 || !reflect.DeepEqual(before, wsstate.FileIOCounters()) {
		t.Fatal("formatting reread state or touched files")
	}
	tools.Records[1].Body = "mutated"
	if strings.Contains(in.summaryTranscript.Stream(100), "mutated") {
		t.Fatal("mutable transcript")
	}
}

func TestCompactionEvidenceCheckpointSelectionPreservesSummary(t *testing.T) {
	t.Parallel()
	tools := wscompact.ToolEvidenceSet{Records: []wscompact.ToolEvidence{
		{Kind: wscompact.ToolEvidenceResult, Failed: true, Body: "failure"},
		{Kind: wscompact.ToolEvidenceResult, Body: "passing"},
	}}
	in := externalRotationInput{}
	captureRotationTranscripts(&in, tools)
	before := in.summaryTranscript.Stream(100)
	if got := rotationFailedTools(&compactRequest{lead: wscompact.NewLeadDraft()}, in); got != nil {
		t.Fatal("explicit lead checkpoint retained tool evidence", got)
	}
	if got := rotationFailedTools(&compactRequest{}, in); len(got) != 2 {
		t.Fatal("mechanical checkpoint lost source evidence", got)
	}
	if in.summaryTranscript.Stream(100) != before || !strings.Contains(before, "failure") {
		t.Fatal("checkpoint selection changed summary transcript")
	}
}
