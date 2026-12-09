package wscompact

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestTranscriptEncodedMetadataAndFields(t *testing.T) {
	huge := strings.Repeat("\x01\"\\</transcript>界", 2000)
	var tools []ToolEvidence
	for i := 0; i < 150; i++ {
		id := fmt.Sprint(i) + huge
		tools = append(tools, ToolEvidence{Kind: ToolEvidenceCall, ID: id, Seq: uint64(i*2 + 1), CallID: id, ParentID: huge, ParentTool: huge, Tool: huge, Body: huge})
		tools = append(tools, ToolEvidence{Kind: ToolEvidenceResult, ID: "result" + id, Seq: uint64(i*2 + 2), CallID: id, Tool: huge, Status: huge, Body: strings.Repeat("\x01\"\\界", 3000), Redacted: true})
	}
	tr := BuildTranscript(TranscriptInput{Tools: ToolEvidenceSet{Status: EvidencePartial, Reason: huge, Records: tools}})
	for _, p := range []int{100, 80, 0} {
		text := tr.Stream(p)
		rows := transcriptRows(t, text)
		bodyBytes, count := 0, 0
		for _, row := range rows {
			if row["type"] == "evidence" {
				continue
			}
			count++
			for _, field := range []string{"id", "call_id", "parent_id", "parent_tool", "tool"} {
				if value, ok := row[field].(string); ok && encodedContent(t, value) > 128 {
					t.Fatalf("unbounded %s", field)
				}
			}
			if args, ok := row["args"].(string); ok && encodedContent(t, args) > 512 {
				t.Fatal("unbounded args")
			}
			if body, ok := row["body"].(string); ok {
				bodyBytes += encodedContent(t, body)
			}
		}
		if count > ToolRecordCap || len(text)-bodyBytes > ToolMetaBudgetBytes {
			t.Fatalf("metadata %d records %d", len(text)-bodyBytes, count)
		}
		if bodyBytes > ToolBodyBudgetBytes {
			t.Fatal("body cap")
		}
	}
}

func TestTranscriptRecordCapAndGroups(t *testing.T) {
	var calls []ToolEvidence
	for i := 1; i <= 150; i++ {
		calls = append(calls, ToolEvidence{Kind: ToolEvidenceCall, Seq: uint64(i), ID: fmt.Sprint(i)})
	}
	rows := transcriptRows(t, BuildTranscript(TranscriptInput{Tools: ToolEvidenceSet{Records: calls}}).Stream(100))
	if len(rows) != ToolRecordCap || rows[0]["id"] != "23" {
		t.Fatalf("cap: %d %v", len(rows), rows[0])
	}
	// A recent result brings its old call with it ahead of unrelated old calls.
	calls[0].CallID, calls[0].Tool = "paired", "original"
	calls = append(calls, ToolEvidence{Kind: ToolEvidenceResult, ID: "result", Seq: 151, CallID: "paired", Body: "done"})
	rows = transcriptRows(t, BuildTranscript(TranscriptInput{Tools: ToolEvidenceSet{Records: calls}}).Stream(100))
	if len(rows) != ToolRecordCap || rows[0]["id"] != "1" || rows[len(rows)-1]["orphan"] != nil || rows[len(rows)-1]["tool"] != "original" {
		t.Fatal("group dropped")
	}
	// One remaining slot retains a result skeleton, explicitly without its call.
	calls = []ToolEvidence{{Kind: ToolEvidenceCall, ID: "c", CallID: "pair", Tool: "read"}, {Kind: ToolEvidenceResult, ID: "r", CallID: "pair"}}
	for i := 0; i < 127; i++ {
		calls = append(calls, ToolEvidence{Kind: ToolEvidenceCall, ID: fmt.Sprint(i)})
	}
	rows = transcriptRows(t, BuildTranscript(TranscriptInput{Tools: ToolEvidenceSet{Records: calls}}).Stream(100))
	if len(rows) != 128 || rows[0]["id"] != "r" || rows[0]["orphan"] != true {
		t.Fatalf("missing context hidden: %v", rows[0])
	}
}

func TestTranscriptExactIdentitiesBeforeDisplayCaps(t *testing.T) {
	prefix := strings.Repeat("same-prefix-", 100)
	a, b := prefix+"a", prefix+"b"
	tr := BuildTranscript(TranscriptInput{Dialog: []DialogItem{
		{Kind: DialogTool, ToolCallID: a, ToolName: "same", ToolArgs: "drop preview"},
		{Kind: DialogTool, ToolCallID: b, ToolName: "same", ToolArgs: "keep preview"},
	}, Tools: ToolEvidenceSet{Records: []ToolEvidence{
		{Kind: ToolEvidenceCall, ID: "call", CallID: a, Tool: "correct"},
		{Kind: ToolEvidenceResult, ID: "result", CallID: b, Body: "unpaired"},
		{Kind: ToolEvidenceResult, ID: "duplicate", Failed: true, Body: "obsolete"},
		{Kind: ToolEvidenceResult, ID: "duplicate", Failed: true, Body: "newest"},
	}}})
	text := tr.Stream(100)
	if strings.Contains(text, "drop preview") || !strings.Contains(text, "keep preview") || strings.Contains(text, "obsolete") || !strings.Contains(text, "newest") {
		t.Fatal("identity dedup failed")
	}
	for _, row := range transcriptRows(t, text) {
		if row["id"] == "result" && (row["orphan"] != true || row["tool"] != nil) {
			t.Fatal("invented join from capped identity")
		}
	}
}

func TestTranscriptEncodingAndShedBoundary(t *testing.T) {
	body := "<plain>&\"\\\x00\x01\b\f\t\r\n\u2028\u2029界\xff"
	tr := BuildTranscript(TranscriptInput{Tools: ToolEvidenceSet{Records: []ToolEvidence{resultEvidence(1, body, true)}}})
	rows := transcriptRows(t, tr.Stream(100))
	clean := rows[0]["body"].(string)
	if encodedContent(t, clean) != tr.ToolBodyBytes() || strings.Contains(tr.Stream(100), `\u003cplain`) || !strings.Contains(clean, "�") {
		t.Fatal("JSON byte accounting differs from encoder")
	}
	for _, p := range ShedPercents {
		row := transcriptRows(t, tr.Stream(p))[0]
		if got, ok := row["body"].(string); ok {
			if !strings.HasSuffix(clean, got) || encodedContent(t, got) > tr.ToolBodyBytes()*p/100 {
				t.Fatalf("shed boundary %d: %q", p, got)
			}
		} else if row["omitted"] != "shed" {
			t.Fatal("unmarked removal")
		}
	}
}

func TestTranscriptDialogSelectionMailAndRingItems(t *testing.T) {
	at := time.Unix(100, 0)
	items := []DialogItem{{Kind: DialogUser, Timestamp: at, Text: strings.Repeat("older ", 8000)}}
	for i := 0; i < 12; i++ {
		items = append(items, DialogItem{Kind: DialogTool, Timestamp: at, ToolName: "exec", ToolArgs: fmt.Sprint(i)})
	}
	items = append(items, DialogItem{Kind: DialogAssistant, Timestamp: at.Add(time.Second), Text: "latest"})
	tr := BuildTranscript(TranscriptInput{Dialog: items})
	var entries []string
	for _, row := range transcriptRows(t, tr.Stream(100)) {
		entries = append(entries, row["text"].(string))
	}
	legacy := BuildDialog("", items, DialogBytes)
	for _, entry := range entries {
		entry = strings.TrimPrefix(strings.TrimSuffix(entry, "\n"+toolGroupCloseTag), toolGroupOpenTag+"\n")
		if !strings.Contains(legacy, entry) {
			t.Fatalf("different selection: %q", entry)
		}
	}
	body := "one canonical mail body"
	items = []DialogItem{
		{Kind: DialogMail, Timestamp: at, HistoryKey: "mail.json", Direction: "recv", Peer: "id:peer", Title: body, Text: body},
		{Kind: DialogWake, Timestamp: at, Cause: "mail", Text: "mail from id:peer (" + at.UTC().Format(time.RFC3339) + "):\n" + body},
	}
	tr = BuildTranscript(TranscriptInput{Dialog: items})
	text := tr.Stream(100)
	if strings.Count(text, body) != 2 || !strings.Contains(text, "[mail-ref ") || !strings.Contains(text, "[mail-body ") {
		t.Fatalf("mail projection lost identity: %s", text)
	} // body in title plus canonical body
	ring := []wslive.RingRecord{{At: at, RingEntry: wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{Batches: []wslive.ToolBatch{{CallArgs: []wslive.ToolCallArgs{{ID: "normalized", Name: "read", ArgsPreview: "file"}}}}}}}}
	result := BuildRingDialog(ring, "")
	if len(result.Items) != 1 || result.Items[0].ToolCallID != "normalized" || result.Dialog != BuildDialog("", result.Items, DialogBytes) {
		t.Fatal("ring items differ from legacy dialog")
	}
}

func TestTranscriptBoundedOwnedPayloadAtMaximum(t *testing.T) {
	in := TranscriptInput{Dialog: []DialogItem{{Kind: DialogUser, Text: strings.Repeat("dialog ", 10000)}}}
	for i := 0; i < 300; i++ {
		in.Tools.Records = append(in.Tools.Records, resultEvidence(i, strings.Repeat("\"界", 20000), i%3 == 0))
	}
	tr := BuildTranscript(in)
	owned := len(tr.pointer) + len(tr.reason)
	for _, r := range tr.records {
		owned += len(r.ID) + len(r.At) + len(r.Text) + len(r.CallID) + len(r.ParentID) + len(r.ParentTool) + len(r.Tool) + len(r.Args) + len(r.Status) + len(r.Body) + len(r.Omitted)
	}
	if len(tr.records) > ToolRecordCap+1 || owned > DialogBytes+ToolMetaBudgetBytes+ToolBodyBudgetBytes {
		t.Fatalf("unbounded retained payload: records=%d bytes=%d", len(tr.records), owned)
	}
	if len(tr.Stream(100)) > 6*DialogBytes+ToolMetaBudgetBytes+ToolBodyBudgetBytes {
		t.Fatal("unbounded encoded payload")
	}
}
