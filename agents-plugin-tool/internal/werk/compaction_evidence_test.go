package werk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscompact"
)

type compactEvidenceRecord struct {
	Type      string `json:"type"`
	Seq       uint64 `json:"seq"`
	CallID    string `json:"call_id"`
	Tool      string `json:"tool"`
	Text      string `json:"text"`
	Body      string `json:"body"`
	BodyBytes int    `json:"body_bytes"`
	Status    string `json:"status"`
	Omitted   string `json:"omitted"`
	Orphan    bool   `json:"orphan"`
	Truncated bool   `json:"truncated"`
	Redacted  bool   `json:"redacted"`
}

func compactStreamRows(t *testing.T, text string) []map[string]any {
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

func compactEvidenceRecords(t *testing.T, text string) []compactEvidenceRecord {
	t.Helper()
	var out []compactEvidenceRecord
	for _, row := range compactStreamRows(t, text) {
		raw, err := json.Marshal(row)
		must(t, err)
		var r compactEvidenceRecord
		must(t, json.Unmarshal(raw, &r))
		out = append(out, r)
	}
	return out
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

func TestWerkJournalTranscriptOrderAndCorrelation(t *testing.T) {
	var archive compactArchive
	for _, raw := range []json.RawMessage{
		userItem("first question"),
		json.RawMessage(callOf("call-a", "read_file", `{"path":"a"}`)),
		json.RawMessage(callOf("call-b", "read_file", `{"path":"b"}`)),
		functionOutputItem("call-b", "second call completed first"),
		userItem("steered between results"),
		functionOutputItem("call-a", "Error: ordinary historical text"),
		json.RawMessage(msgItem("settled answer")),
	} {
		archive.observe(raw)
	}
	tr := archive.transcript("journal")
	records := compactEvidenceRecords(t, tr.Stream(100))
	wantKinds := []string{"dialog", "tool_call", "tool_call", "tool_result", "dialog", "tool_result", "dialog"}
	if len(records) != len(wantKinds) {
		t.Fatalf("records=%+v", records)
	}
	for i, r := range records {
		if r.Type != wantKinds[i] || r.Type != "dialog" && r.Seq != uint64(i+1) {
			t.Fatalf("record %d out of journal order: %+v", i, r)
		}
	}
	for _, i := range []int{3, 5} {
		if records[i].Tool != "read_file" || records[i].Orphan || records[i].Status != "ok" {
			t.Fatalf("call correlation or unstructured failure handling changed: %+v", records[i])
		}
	}
	if records[3].CallID != "call-b" || records[5].CallID != "call-a" {
		t.Fatal("same-name calls were correlated by name rather than call_id")
	}
}

func TestWerkJournalTranscriptNewestCheckpointCut(t *testing.T) {
	dir, session := t.TempDir(), NewSessionID()
	store, _, err := OpenStore(dir, session, nil)
	must(t, err)
	defer store.Close()
	for cut := 1; cut <= 2; cut++ {
		must(t, store.Append(userItem(fmt.Sprintf("old-dialog-%d", cut))))
		must(t, store.Append(json.RawMessage(callOf("pre-cut", "read_file", `{}`))))
		must(t, store.Append(functionOutputItem("pre-cut", "old-output")))
		must(t, store.appendBarrier(checkpointLine{K: "checkpoint", ID: NewSessionID(), Sequence: uint64(cut), Summary: "prior prose"}))
	}
	// A result whose only call was before the cut must stay an explicit orphan.
	must(t, store.Append(functionOutputItem("pre-cut", "new orphan output")))
	must(t, store.appendBarrier(turnStartRecord{K: "turn_start", TurnID: "fresh-turn", User: userItem("current question")}))
	must(t, store.AppendResponse(&Response{Output: []json.RawMessage{json.RawMessage(callOf("fresh", "read_file", `{}`))}}))
	must(t, store.Append(functionOutputItem("fresh", "current output")))
	must(t, store.appendBarrier(turnSteerRecord{K: "turn_steer", TurnID: "fresh-turn", ID: "steer", User: userItem("current steer")}))
	must(t, store.appendBarrier(turnEndRecord{K: "turn_end", TurnID: "fresh-turn", End: durableEnd{Reason: ReasonDone}}))
	var archive compactArchive
	prior, pointer, err := store.replayCompaction(&archive)
	must(t, err)
	if prior == nil || prior.Sequence != 2 || !archive.hasPostCutDelta() {
		t.Fatalf("cut/delta changed: %+v", prior)
	}
	text := archive.transcript(pointer).Stream(100)
	for _, forbidden := range []string{"old-dialog", "old-output", "prior prose"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("pre-cut leakage: %s", text)
		}
	}
	records := compactEvidenceRecords(t, text)
	if len(records) != 5 || !records[0].Orphan || (records[0].Body != "" || records[0].Omitted != "passing") || records[2].CallID != "fresh" || records[3].Orphan || !strings.Contains(records[4].Text, "current steer") {
		t.Fatalf("replay ordering/correlation changed: %+v", records)
	}
}

func TestWerkJournalTranscriptScrubBeforeTruncationAndCaps(t *testing.T) {
	// Longer than a retained head: truncating first would leave a secret prefix.
	secret := strings.Repeat("private-material-", 900)
	archive := compactArchive{secrets: []string{secret, "fixture-session-key", "fixture-mcp-token"}}
	body := "Bearer recognized-credential-secret fixture-session-key " + secret + " fixture-mcp-token " + strings.Repeat("한글\"\n", 5000) + " tail"
	for i := range 24 {
		id := fmt.Sprint(i)
		archive.observe(json.RawMessage(callOf(id, "read_file", `{}`)))
		archive.observe(functionOutputItem(id, body))
		archive.tools.Add(wscompact.ToolEvidence{Kind: wscompact.ToolEvidenceResult, ID: "diagnostic-" + id, Seq: archive.order + 1, CallID: id, Body: body, Failed: true})
	}
	tr := archive.transcript("journal")
	if tr.ToolBodyBytes() > wscompact.ToolBodyBudgetBytes || tr.ToolBodyBytes() == 0 {
		t.Fatalf("body budget=%d", tr.ToolBodyBytes())
	}
	total, kept, omitted := 0, 0, 0
	for _, r := range compactEvidenceRecords(t, tr.Stream(100)) {
		if r.Type != "tool_result" {
			continue
		}
		for _, forbidden := range []string{"recognized-credential-secret", "private-material-", "fixture-session-key", "fixture-mcp-token"} {
			if strings.Contains(r.Body, forbidden) {
				t.Fatal("secret survived truncation")
			}
		}
		// These bodies contain no HTML: json.Marshal measures encoded content.
		encoded, err := json.Marshal(r.Body)
		must(t, err)
		n := len(encoded) - 2
		if n > wscompact.ToolBodyPerOutputBytes {
			t.Fatalf("per-output cap=%d", n)
		}
		total += n
		if r.Body != "" {
			kept++
			if !r.Truncated || !r.Redacted || !strings.Contains(r.Body, "tail") {
				t.Fatalf("head/tail redaction/truncation signals lost: %+v", r)
			}
		} else if r.Omitted == "budget" {
			omitted++
		}
	}
	if total != tr.ToolBodyBytes() || kept < 2 || omitted == 0 {
		t.Fatalf("selection total=%d reported=%d kept=%d omitted=%d", total, tr.ToolBodyBytes(), kept, omitted)
	}
}

func TestWerkJournalTranscriptMediaAndSelfExclusion(t *testing.T) {
	media := `[{"type":"image","data":"private-image-bytes"}]`
	var archive compactArchive
	archive.observe(json.RawMessage(callOf("self", "ws_compact", `{}`)))
	archive.observe(functionOutputItem("self", "self output"))
	if archive.hasPostCutDelta() {
		t.Fatal("self-compaction generated a summary delta")
	}
	for _, raw := range []json.RawMessage{
		functionOutputItem("string-media", media),
		json.RawMessage(`{"type":"function_call_output","call_id":"parts-media","output":` + media + `}`),
		functionOutputItem("base64", "data:image/png;base64,"+strings.Repeat("aB1/", 500)),
	} {
		archive.observe(raw)
	}
	if !archive.hasPostCutDelta() {
		t.Fatal("orphan output alone must count as a delta")
	}
	records := compactEvidenceRecords(t, archive.transcript("journal").Stream(100))
	if len(records) != 3 {
		t.Fatalf("records=%+v", records)
	}
	for _, r := range records {
		if r.Body != "" || r.Omitted != "binary" || !r.Orphan {
			t.Fatalf("media retained: %+v", r)
		}
	}
}

func TestWerkJournalTranscriptPrimaryFallbackIdentity(t *testing.T) {
	for _, handled := range []bool{false, true} {
		t.Run(fmt.Sprint(handled), func(t *testing.T) {
			model := &scripted{steps: []func(context.Context, Request, StreamHandler) (*Response, error){reply(compactProseReply("summary"))}}
			var captured CompactionSummaryRequest
			a := memoryHookAgent(t, Config{Endpoint: model, SummarySecrets: []string{"private-session"},
				PriorSummary: func(context.Context) *wscompact.LeadSummary {
					return &wscompact.LeadSummary{Prose: []string{"prior private-session"}}
				},
				SummarizeCompaction: func(_ context.Context, req CompactionSummaryRequest) ([]string, bool, error) {
					captured = req
					return nil, handled, errors.New("pool unavailable")
				},
			})
			a.append(userItem("question private-session"))
			a.append(json.RawMessage(callOf("read", "read_file", `{}`)))
			a.append(functionOutputItem("read", "useful bounded tool evidence"))
			a.append(json.RawMessage(msgItem("answer")))
			must(t, a.compact(context.Background()))
			if captured.Transcript == nil || len(model.requests()) != 1 || strings.Contains(captured.PriorSummary.Prose[0], "private-session") {
				t.Fatal("missing pooled capture or primary fallback")
			}
			var item struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			}
			must(t, json.Unmarshal(model.requests()[0].Input[0], &item))
			raw, stream := summaryPromptParts(t, item.Content[0].Text)
			var payload map[string]json.RawMessage
			must(t, json.Unmarshal([]byte(raw), &payload))
			if strings.Contains(item.Content[0].Text, "private-session") || payload["transcript"] != nil || stream != captured.Transcript.Stream(100) || strings.Contains(stream, "useful bounded tool evidence") || !strings.Contains(stream, `"omitted":"passing"`) || strings.Contains(stream, "private-session") {
				t.Fatal("primary fallback did not receive identical selected evidence")
			}
		})
	}
}
