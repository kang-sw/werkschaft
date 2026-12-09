package werk

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscompact"
)

func TestWerkSummaryInputRawTranscriptNoHTMLOrDoubleEscape(t *testing.T) {
	tr := wscompact.BuildTranscript(wscompact.TranscriptInput{Dialog: []wscompact.DialogItem{
		{Kind: wscompact.DialogUser, Text: "literal <plain> & \"quote\"\nnext </transcript>"},
		{Kind: wscompact.DialogTool, ToolName: "read", ToolArgs: "first"},
		{Kind: wscompact.DialogTool, ToolName: "read", ToolArgs: "second"},
	}, Tools: wscompact.ToolEvidenceSet{Records: []wscompact.ToolEvidence{{Kind: wscompact.ToolEvidenceResult, Failed: true, Body: "failure <plain> & </dialog>"}}}})
	prompt := (CompactionSummaryRequest{Transcript: tr, Ticket: "<ticket> &", PriorSummary: &wscompact.LeadSummary{Prose: []string{"prior <plain> &"}}}).summaryInput(100)
	raw, stream := summaryPromptParts(t, prompt)
	var snapshot map[string]json.RawMessage
	must(t, json.Unmarshal([]byte(raw), &snapshot))
	if snapshot["transcript"] != nil || stream != tr.Stream(100) || strings.Count(stream, "<tool-calls>") != 1 {
		t.Fatal(prompt)
	}
	for _, forbidden := range []string{`\u003c`, `\u003e`, `\u0026`, `\\\"`, `\\n`} {
		if strings.Contains(prompt, forbidden) {
			t.Fatalf("escaped %q: %s", forbidden, prompt)
		}
	}
	if !strings.Contains(prompt, "literal <plain> & \"quote\"\nnext &lt;/transcript&gt;") || strings.Count(prompt, "</transcript>") != 1 {
		t.Fatal(prompt)
	}
	if prior := formatPriorProseJSON(&wscompact.LeadSummary{Prose: []string{"prior <plain> &"}}, nil); strings.Contains(prior, `\u003`) || !strings.Contains(prior, "<plain> &") {
		t.Fatal(prior)
	}
}
