package wscompact

import (
	"fmt"
	"strings"
	"testing"
)

func TestTranscriptRejectedCallKeepsDialogPreview(t *testing.T) {
	for _, metadata := range []bool{false, true} {
		t.Run(fmt.Sprint(metadata), func(t *testing.T) {
			tools := []ToolEvidence{{Kind: ToolEvidenceCall, ID: "old", CallID: "keep"}}
			for i := 0; i < ToolRecordCap; i++ {
				ev := ToolEvidence{Kind: ToolEvidenceCall, ID: fmt.Sprint(i), Seq: uint64(i + 1)}
				if metadata {
					ev.Body = strings.Repeat("x", 512)
				}
				tools = append(tools, ev)
			}
			tr := BuildTranscript(TranscriptInput{Tools: ToolEvidenceSet{Records: tools}, Dialog: []DialogItem{{Kind: DialogTool, ToolCallID: "keep", ToolName: "read", ToolArgs: "retained preview"}}})
			text := tr.Stream(100)
			if !strings.Contains(text, "retained preview") || strings.Contains(text, `"id":"old"`) {
				t.Fatalf("rejected call erased preview: %s", text)
			}
			if metadata && len(tr.records) >= ToolRecordCap {
				t.Fatal("fixture did not exhaust metadata first")
			}
		})
	}
}

func TestTranscriptFailureAdmissionBeforeNewerSuccesses(t *testing.T) {
	for _, metadata := range []bool{false, true} {
		t.Run(fmt.Sprint(metadata), func(t *testing.T) {
			tools := []ToolEvidence{
				{Kind: ToolEvidenceCall, ID: "failed-call", CallID: "failure", Seq: 1, Tool: "old-check", Body: `{"path":"broken"}`},
				{Kind: ToolEvidenceResult, ID: "failed-result", CallID: "failure", Seq: 2, Failed: true, Body: "old failure diagnostic"},
			}
			for i := 0; i < 2*ToolRecordCap; i++ {
				ev := ToolEvidence{Kind: ToolEvidenceResult, ID: fmt.Sprint(i), Seq: uint64(i + 3), Body: "success"}
				if metadata {
					ev.Tool = strings.Repeat("m", 128)
					ev.CallID = strings.Repeat("c", 128) + fmt.Sprint(i)
				}
				tools = append(tools, ev)
			}
			// Isolate record pressure from the independent metadata cap as well.
			budget := ToolMetaBudgetBytes
			if !metadata {
				budget = 1 << 20
			}
			records, _ := selectTranscriptTools(tools, nil, budget)
			failureFound, callFound := false, false
			for _, r := range records {
				if r.ID == "failed-result" {
					failureFound = r.Status == "failed" && r.Body == "old failure diagnostic" && !r.Orphan
				}
				if r.ID == "failed-call" {
					callFound = true
				}
			}
			if !failureFound || !callFound {
				t.Fatal("failure reservation lost metadata, body or call")
			}
			if !metadata && len(records) != ToolRecordCap {
				t.Fatalf("record cap not reached: %d", len(records))
			}
			if metadata && len(records) >= ToolRecordCap {
				t.Fatal("metadata cap not reached first")
			}
			tr := BuildTranscript(TranscriptInput{Tools: ToolEvidenceSet{Records: tools}, Dialog: []DialogItem{{Kind: DialogUser, Text: "independent dialog"}}})
			summary := BuildEvidenceFallbackSummary(nil, "", tr)
			if !strings.Contains(strings.Join(summary.Prose, "\n"), "old failure diagnostic") {
				t.Fatal("fallback lost admitted failure")
			}
			text := tr.Stream(100)
			if strings.Index(text, `"id":"failed-call"`) > strings.Index(text, `"id":"failed-result"`) || !strings.Contains(text, "independent dialog") {
				t.Fatal("causal order or dialog budget changed")
			}
			for _, percent := range ShedPercents {
				if !strings.Contains(tr.Stream(percent), `"status":"failed"`) {
					t.Fatal("shedding erased failure metadata")
				}
			}
		})
	}
}
