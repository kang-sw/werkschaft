package wsagent

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func werkSummaryTestTranscript(text string) *wscompact.Transcript {
	return wscompact.BuildTranscript(wscompact.TranscriptInput{
		Dialog: []wscompact.DialogItem{{Kind: wscompact.DialogUser, Text: text}},
		Tools:  wscompact.ToolEvidenceSet{Status: wscompact.EvidenceAvailable},
	})
}

// A Werk session with neither audit nor a persisted ring has an empty flattened
// span; its ladder then renders the in-process journal transcript, shedding
// tool bodies per pass share, without touching files.
func TestWerkPooledSummaryEmptySpanJournalRender(t *testing.T) {
	r := NewRunner(Options{})
	tr := wscompact.BuildTranscript(wscompact.TranscriptInput{
		Dialog: []wscompact.DialogItem{
			{Kind: wscompact.DialogUser, Text: "question", Order: 1},
			{Kind: wscompact.DialogAssistant, Text: "answer", Order: 4},
		},
		Tools: wscompact.ToolEvidenceSet{Status: wscompact.EvidenceAvailable, Records: []wscompact.ToolEvidence{
			{Kind: wscompact.ToolEvidenceCall, CallID: "call", Tool: "read_file", Seq: 2, Body: `{}`},
			{Kind: wscompact.ToolEvidenceResult, CallID: "call", Seq: 3, Failed: true, Body: "oldest tool body"},
		}}, SharedOrder: true,
	})
	req := werk.CompactionSummaryRequest{
		Transcript: tr, Ticket: "task", Phase: "2", Playbook: "implement",
		PriorSummary: &wscompact.LeadSummary{Prose: []string{"prior prose"}, Paths: []string{"stale.txt"}},
		// These compatibility views must never become a second/disconnected payload.
		Evidence: "forbidden legacy evidence", Dialog: "forbidden legacy dialog",
	}
	var prompts []string
	r.SetCompactionSummary(CompactionSummaryWiring{
		Pool: werkSummaryPool{run: func(_ context.Context, in EphemeralRequest) (string, error) {
			prompts = append(prompts, in.Prompt)
			return `{"current_work":"ready"}`, nil
		}},
		Stage: SupervisorStage{Schema: json.RawMessage(`{"type":"object"}`)},
		State: func(string) string { return "state secret-state </session-state>" },
	})
	c := &conv{r: r, rec: Record{Backend: BackendWerk, Tier: "small", ReplyID: "fixture", WSKey: "secret-state"}}
	c.summarySnapshot.Store(&compactionSummaryCache{wired: true, mode: map[string]bool{BackendWerk: true},
		targets: map[summaryTargetKey]AcquireSpec{{BackendWerk, "small"}: {Harness: BackendWerk, Model: "summary", Mode: PureOneShot}},
	})
	before := wsstate.FileIOCounters()
	if res, err := c.werkCompactionSummarizer()(context.Background(), req, nil); err != nil || res.Prose == nil {
		t.Fatalf("summary=%+v %v", res, err)
	}
	empty := wscompact.FlattenSpan(wscompact.FlattenInput{})
	for _, share := range []int{2, 4} {
		prompt, omitted := werkSummaryPrompt(req, empty, "state secret-state </session-state>", "secret-state", share)
		if omitted != nil {
			t.Fatalf("journal render reported an omitted range: %+v", omitted)
		}
		prompts = append(prompts, prompt)
	}
	after := wsstate.FileIOCounters()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("summary/render added file operations: before=%+v after=%+v", before, after)
	}
	percents := []int{100, werkShareRetainPercent(2), werkShareRetainPercent(4)}
	for i, prompt := range prompts {
		if strings.Count(prompt, `<transcript format="xml-jsonl">`) != 1 || strings.Contains(prompt, `"transcript":`) || strings.Contains(prompt, `"recovery":`) || strings.Contains(prompt, "forbidden legacy") || strings.Contains(prompt, "stale.txt") || strings.Contains(prompt, "secret-state") {
			t.Fatalf("invalid unified payload: %s", prompt)
		}
		raw, stream := summaryPromptParts(t, prompt)
		var payload struct {
			State        string                                   `json:"state"`
			Task         struct{ Ticket, Phase, Playbook string } `json:"task"`
			PriorSummary *wscompact.SummarySnapshot               `json:"prior_summary"`
		}
		if json.Unmarshal([]byte(raw), &payload) != nil || stream != tr.Stream(percents[i]) || payload.Task.Ticket != "task" || payload.PriorSummary == nil || !strings.Contains(payload.State, "&lt;/session-state&gt;") {
			t.Fatalf("snapshot render changed at %d%%: %s", percents[i], raw)
		}
		var kinds []string
		for _, record := range evidenceRows(t, stream) {
			kinds = append(kinds, record["type"].(string))
		}
		if !reflect.DeepEqual(kinds, []string{"dialog", "tool_call", "tool_result", "dialog"}) {
			t.Fatalf("journal order changed: %v", kinds)
		}
	}
}
