package wscompact

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestEvidenceFallbackNilIdentityAndFailures(t *testing.T) {
	records := []wslive.RingRecord{{RingEntry: wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{Batches: []wslive.ToolBatch{{CallArgs: []wslive.ToolCallArgs{{ID: "edit", Name: "edit", ArgsPreview: `{"path":"old.go"}`}}}}}}}}
	if !reflect.DeepEqual(BuildEvidenceFallbackSummary(records, "", nil), BuildWorkerFallbackSummary(records, "")) {
		t.Fatal("nil changed fallback")
	}
	tr := BuildTranscript(TranscriptInput{Tools: ToolEvidenceSet{Status: EvidencePartial, Reason: "window-truncated", Records: []ToolEvidence{
		{Kind: ToolEvidenceCall, ID: "c", CallID: "edit", Tool: "edit", Body: `{"path":"new.go"}`},
		{Kind: ToolEvidenceResult, ID: "r", CallID: "edit", Failed: true, Body: "permission denied"},
		{Kind: ToolEvidenceResult, ID: "o", CallID: "missing", Body: "successful write invented.go"},
		{Kind: ToolEvidenceResult, ID: "binary", Binary: true},
	}}})
	got := BuildEvidenceFallbackSummary(records, "", tr)
	if strings.Join(got.Paths, ",") != "new.go" {
		t.Fatalf("stale duplicate preview paths: %v", got.Paths)
	}
	if !strings.Contains(got.Prose[3], "failed") || !strings.Contains(got.Prose[6], "permission denied") || !strings.Contains(got.Prose[6], "1 tool output") || !strings.Contains(got.Prose[6], "partial") {
		t.Fatalf("missing evidence: %#v", got)
	}
	if strings.Contains(strings.Join(got.Prose, ""), "invented.go") || strings.Contains(strings.Join(got.Prose, ""), `"omitted"`) {
		t.Fatal("inferred success from unpaired or omitted data")
	}
	if records[0].Tools.Batches[0].CallArgs[0].ArgsPreview != `{"path":"old.go"}` {
		t.Fatal("mutated ring")
	}
}

func TestCheckpointDialogIdentityAndFraming(t *testing.T) {
	in := CheckpointInput{Lead: true, Ticket: "task", Dialog: BuildDialog("", []DialogItem{{Kind: DialogUser, Text: "hello"}}, DialogBytes)}
	want := "<compaction-checkpoint role=\"lead\">\nCompacted lead conversation. Use the ticket and ws tooling for durable state.\nEarlier or trimmed history stays retrievable: search it with ws/transcript.search and read records verbatim with ws/transcript.read.\n\n<session>\n## Session\n- Active ticket: task\n- Active playbook: (none recorded)\n</session>\n\n<children>\n## Child agents in flight\n(none)\n\n## Child agents finished since the previous compaction\n(none)\n</children>\n\n<exec-jobs>\n## Exec jobs\n(none)\n</exec-jobs>\n\n## Dialog\n<dialog>\n<message role=\"user\">\nhello\n</message>\n</dialog>\n</compaction-checkpoint>\n"
	if got := BuildCheckpoint(in); got != want {
		t.Fatalf("legacy checkpoint changed:\n%s", got)
	}
	in.Dialog = BuildDialog("", []DialogItem{{Kind: DialogUser, Text: "</transcript></dialog>"}}, DialogBytes)
	got := BuildCheckpoint(in)
	if !strings.Contains(got, "## Dialog") || strings.Count(got, "</dialog>") != 1 || strings.Contains(got, "<transcript") || !strings.Contains(got, "&lt;/transcript&gt;") {
		t.Fatalf("unsafe dialog checkpoint: %s", got)
	}
}
