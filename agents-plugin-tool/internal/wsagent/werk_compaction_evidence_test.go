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

func TestWerkPooledSummaryUnifiedTranscriptAndSheddingRender(t *testing.T) {
	r := NewRunner(Options{})
	tr := wscompact.BuildTranscript(wscompact.TranscriptInput{
		Dialog: []wscompact.DialogItem{
			{Kind: wscompact.DialogUser, Text: "question", Order: 1},
			{Kind: wscompact.DialogAssistant, Text: "answer", Order: 4},
		},
		Tools: wscompact.ToolEvidenceSet{Status: wscompact.EvidenceAvailable, Records: []wscompact.ToolEvidence{
			{Kind: wscompact.ToolEvidenceCall, CallID: "call", Tool: "read_file", Seq: 2, Body: `{}`},
			{Kind: wscompact.ToolEvidenceResult, CallID: "call", Seq: 3, Body: "oldest tool body"},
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
	if _, handled, err := c.werkCompactionSummarizer()(context.Background(), req); err != nil || !handled {
		t.Fatalf("summary=%v %v", handled, err)
	}
	for _, p := range wscompact.ShedPercents {
		prompts = append(prompts, werkSummaryPrompt(req, "state secret-state </session-state>", "secret-state", p))
	}
	after := wsstate.FileIOCounters()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("summary/render added file operations: before=%+v after=%+v", before, after)
	}
	percents := append([]int{100}, wscompact.ShedPercents...)
	for i, prompt := range prompts {
		if strings.Count(prompt, `"transcript":`) != 1 || strings.Contains(prompt, `"recovery":`) || strings.Contains(prompt, "forbidden legacy") || strings.Contains(prompt, "stale.txt") || strings.Contains(prompt, "secret-state") {
			t.Fatalf("invalid unified payload: %s", prompt)
		}
		_, raw, ok := strings.Cut(prompt, "\n")
		var payload struct {
			Transcript   string                                   `json:"transcript"`
			State        string                                   `json:"state"`
			Task         struct{ Ticket, Phase, Playbook string } `json:"task"`
			PriorSummary *wscompact.SummarySnapshot               `json:"prior_summary"`
		}
		if !ok || json.Unmarshal([]byte(raw), &payload) != nil || payload.Transcript != tr.JSONL(percents[i]) || payload.Task.Ticket != "task" || payload.PriorSummary == nil || !strings.Contains(payload.State, "&lt;/session-state&gt;") {
			t.Fatalf("snapshot render changed at %d%%: %s", percents[i], raw)
		}
		var kinds []string
		for _, line := range strings.Split(strings.TrimSpace(payload.Transcript), "\n") {
			var record struct {
				Type string `json:"type"`
			}
			if err := json.Unmarshal([]byte(line), &record); err != nil {
				t.Fatal(err)
			}
			kinds = append(kinds, record.Type)
		}
		if !reflect.DeepEqual(kinds, []string{"dialog", "tool_call", "tool_result", "dialog"}) {
			t.Fatalf("journal order changed: %v", kinds)
		}
	}
}
