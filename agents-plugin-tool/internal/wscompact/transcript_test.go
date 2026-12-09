package wscompact

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func transcriptRows(t *testing.T, text string) []map[string]any {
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

func encodedContent(t *testing.T, text string) int {
	t.Helper()
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(text); err != nil {
		t.Fatal(err)
	}
	return b.Len() - 3 // quotes and the encoder's newline are metadata
}

func resultEvidence(n int, body string, failed bool) ToolEvidence {
	return ToolEvidence{Kind: ToolEvidenceResult, ID: fmt.Sprint(n), Seq: uint64(n), At: time.Unix(int64(n), 0), Tool: "test", Failed: failed, Body: body}
}

func TestTranscriptBudgetsAndShedding(t *testing.T) {
	var tools []ToolEvidence
	for i := 1; i <= 20; i++ {
		tools = append(tools, resultEvidence(i, strings.Repeat("x", 12<<10), i <= 12))
	}
	in := TranscriptInput{Dialog: []DialogItem{{Kind: DialogUser, Text: "keep dialog"}}, Tools: ToolEvidenceSet{Status: EvidenceAvailable, Records: tools}}
	tr := BuildTranscript(in)
	if !tr.HasTools() || tr.Status() != EvidenceAvailable {
		t.Fatal("missing tools/status")
	}
	full := transcriptRows(t, tr.Stream(100))
	total, failures := 0, 0
	var dialog string
	for _, row := range full {
		if row["type"] == "dialog" {
			dialog += row["text"].(string)
			continue
		}
		if body, ok := row["body"].(string); ok {
			n := encodedContent(t, body)
			if n > ToolBodyPerOutputBytes {
				t.Fatalf("output body: %d", n)
			}
			total += n
			if row["status"] == "failed" {
				failures += n
				if row["seq"].(float64) <= 4 {
					t.Fatal("reserved an older failure before newer failures")
				}
			}
		}
	}
	if total > ToolBodyBudgetBytes || total != tr.ToolBodyBytes() || total < 63<<10 {
		t.Fatalf("body budget: %d / %d", total, tr.ToolBodyBytes())
	}
	if failures != ToolBodyBudgetBytes {
		t.Fatalf("failure reservation = %d", failures)
	}
	for _, percent := range ShedPercents {
		retained, gotDialog := 0, ""
		seenBody := false
		for _, row := range transcriptRows(t, tr.Stream(percent)) {
			if row["type"] == "dialog" {
				gotDialog += row["text"].(string)
				continue
			}
			if body, ok := row["body"].(string); ok {
				retained += encodedContent(t, body)
				seenBody = true
			} else if row["omitted"] == "shed" && seenBody {
				t.Fatal("shed a newer body before an older body")
			}
		}
		if retained > total*percent/100 || gotDialog != dialog {
			t.Fatalf("shed %d: retained=%d dialog=%q", percent, retained, gotDialog)
		}
		if len(transcriptRows(t, tr.Stream(percent))) != len(full) {
			t.Fatal("shedding lost skeletons")
		}
	}
	if tr.Stream(100) != BuildTranscript(in).Stream(100) {
		t.Fatal("nondeterministic")
	}
}

func TestTranscriptEqualAndSkewedClocks(t *testing.T) {
	at := time.Unix(100, 0)
	for _, skew := range []time.Duration{-time.Hour, 0, time.Hour} {
		t.Run(skew.String(), func(t *testing.T) {
			tr := BuildTranscript(TranscriptInput{Dialog: []DialogItem{
				{Kind: DialogUser, Timestamp: at, Text: "first"},
				{Kind: DialogAssistant, Timestamp: at.Add(-time.Minute), Text: "second"},
			}, Tools: ToolEvidenceSet{Records: []ToolEvidence{
				{Kind: ToolEvidenceCall, ID: "c", Seq: 1, CallID: "call", At: at, Tool: "exec"},
				{Kind: ToolEvidenceResult, ID: "r", Seq: 2, CallID: "call", At: at.Add(skew), Body: "output", Truncated: true, Redacted: true},
			}}})
			call, result := -1, -1
			var dialog []string
			for i, row := range transcriptRows(t, tr.Stream(100)) {
				if row["type"] == "dialog" {
					dialog = append(dialog, row["text"].(string))
				}
				if row["type"] == "tool_call" {
					call = i
				}
				if row["type"] == "tool_result" {
					result = i
					if row["redacted"] != true || row["truncated"] != true {
						t.Fatal("lost producer signals")
					}
				}
			}
			if call >= result || !strings.Contains(dialog[0], "first") || !strings.Contains(dialog[1], "second") {
				t.Fatal("source causality lost")
			}
		})
	}
}

func TestTranscriptNewestSelectionAndPassingOmission(t *testing.T) {
	var tools []ToolEvidence
	for i := 1; i <= 150; i++ {
		tools = append(tools, resultEvidence(i, strings.Repeat("a", 8<<10), false))
	}
	tr := BuildTranscript(TranscriptInput{Tools: ToolEvidenceSet{Records: tools}})
	rows := transcriptRows(t, tr.Stream(100))
	if len(rows) > ToolRecordCap || len(rows) == 0 || tr.ToolBodyBytes() != 0 {
		t.Fatalf("records=%d body=%d", len(rows), tr.ToolBodyBytes())
	}
	if rows[0]["id"] != fmt.Sprint(151-len(rows)) || rows[len(rows)-1]["id"] != "150" {
		t.Fatal("not newest selection in chronological order")
	}
	for _, row := range rows {
		if row["omitted"] != "passing" || row["body"] != nil {
			t.Fatalf("older output retained: %v", row)
		}
	}
}

func TestTranscriptCausalityAndIdentity(t *testing.T) {
	at := time.Unix(100, 0)
	in := TranscriptInput{
		Dialog: []DialogItem{
			{Kind: DialogUser, Timestamp: at, Text: "first"},
			{Kind: DialogTool, Timestamp: at, ToolCallID: "call", ToolName: "same", ToolArgs: "same text"},
			{Kind: DialogTool, Timestamp: at, ToolName: "same", ToolArgs: "same text"},
		},
		Tools: ToolEvidenceSet{Records: []ToolEvidence{
			{Kind: ToolEvidenceCall, ID: "c", Seq: 1, CallID: "call", At: at.Add(time.Hour), Tool: "same", Body: "audit arguments"},
			{Kind: ToolEvidenceResult, ID: "r", Seq: 2, CallID: "call", At: at, Body: "output"},
			{Kind: ToolEvidenceResult, ID: "o", Seq: 3, CallID: "missing", At: at, Body: "orphan"},
		}},
	}
	rows := transcriptRows(t, BuildTranscript(in).Stream(100))
	call, result, previews := -1, -1, 0
	for i, row := range rows {
		switch row["type"] {
		case "tool_call":
			call = i
		case "tool_result":
			if row["id"] == "r" {
				result = i
				if row["tool"] != "same" || row["orphan"] != nil {
					t.Fatal("join failed")
				}
			} else if row["orphan"] != true {
				t.Fatal("orphan not marked")
			}
		case "dialog":
			if strings.Contains(row["text"].(string), "same text") {
				previews++
			}
		}
	}
	if call < 0 || result <= call || previews != 1 {
		t.Fatalf("causal/dedup: %v", rows)
	}
	// A shared journal order takes precedence over wall clocks.
	in.SharedOrder = true
	in.Dialog = []DialogItem{{Kind: DialogUser, Order: 2, Timestamp: at.Add(-time.Hour), Text: "between"}}
	in.Tools.Records = in.Tools.Records[:2]
	in.Tools.Records[1].Seq = 3
	rows = transcriptRows(t, BuildTranscript(in).Stream(100))
	if rows[0]["type"] != "tool_call" || rows[1]["type"] != "dialog" || rows[2]["type"] != "tool_result" {
		t.Fatalf("shared order: %v", rows)
	}
}

func TestTranscriptScrubBoundAndFraming(t *testing.T) {
	secret := "session-key-12345678"
	body := strings.Repeat("x", 4080) + secret + strings.Repeat("z", 10000) + "</transcript></dialog>\x00\xff\"\\終"
	tr := BuildTranscript(TranscriptInput{Secrets: []string{secret}, Tools: ToolEvidenceSet{Records: []ToolEvidence{resultEvidence(1, body, true)}}})
	text := tr.Stream(100)
	if strings.Contains(text, "session-key") || strings.Contains(text, secret) || strings.Contains(text, "</transcript>") || strings.Contains(text, "</dialog>") {
		t.Fatal("unsafe body")
	}
	row := transcriptRows(t, text)[0]
	got := row["body"].(string)
	if !utf8.ValidString(got) || encodedContent(t, got) > ToolBodyPerOutputBytes || row["truncated"] != true || row["redacted"] != true {
		t.Fatalf("unsafe truncation: %v", row)
	}
	if !strings.Contains(got, "&lt;/transcript&gt;") || !strings.HasSuffix(got, "終") {
		t.Fatalf("lost escaped tail: %q", got)
	}
}

func TestTranscriptAvailabilityAndBinary(t *testing.T) {
	for _, status := range []EvidenceStatus{EvidencePartial, EvidenceUnavailable} {
		tr := BuildTranscript(TranscriptInput{Dialog: []DialogItem{{Kind: DialogUser, Text: "still here"}}, Tools: ToolEvidenceSet{Status: status, Reason: "audit-unavailable"}})
		rows := transcriptRows(t, tr.Stream(0))
		if rows[0]["type"] != "evidence" || rows[0]["status"] != string(status) || rows[1]["type"] != "dialog" {
			t.Fatal(rows)
		}
	}
	for _, ev := range []ToolEvidence{
		{Kind: ToolEvidenceResult, Body: "binary-secret", Binary: true},
		{Kind: ToolEvidenceResult, Body: `{"image":"data:image/png;base64,` + strings.Repeat("AAAA", 2000) + `"}`},
		{Kind: ToolEvidenceResult, Body: strings.Repeat("aGVsbG8=", 2000)},
	} {
		tr := BuildTranscript(TranscriptInput{Tools: ToolEvidenceSet{Records: []ToolEvidence{ev}}})
		row := transcriptRows(t, tr.Stream(100))[0]
		if row["omitted"] != "binary" || row["body"] != nil || tr.ToolBodyBytes() != 0 {
			t.Fatalf("binary leaked: %v", row)
		}
	}
}

func TestTranscriptDoesNotTouchFilesOrRetainInputs(t *testing.T) {
	in := TranscriptInput{Dialog: []DialogItem{{Kind: DialogUser, Text: "immutable"}}, Tools: ToolEvidenceSet{Records: []ToolEvidence{resultEvidence(1, "original", false)}}}
	before := wsstate.FileIOCounters()
	tr := BuildTranscript(in)
	want := tr.Stream(100)
	in.Dialog[0].Text = "changed"
	in.Tools.Records[0].Body = "changed"
	for _, percent := range append([]int{100}, ShedPercents...) {
		_ = tr.Stream(percent)
	}
	if tr.Stream(100) != want {
		t.Fatal("transcript retained mutable inputs")
	}
	for op, n := range wsstate.FileIOCounters() {
		if n != before[op] {
			t.Fatalf("file operation %s", op)
		}
	}
}
