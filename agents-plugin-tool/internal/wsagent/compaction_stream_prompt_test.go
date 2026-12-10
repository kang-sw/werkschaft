package wsagent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wscompact"
)

func TestSummaryPromptsRawTranscriptNoHTMLOrDoubleEscape(t *testing.T) {
	t.Parallel()
	tr := wscompact.BuildTranscript(wscompact.TranscriptInput{Dialog: []wscompact.DialogItem{
		{Kind: wscompact.DialogUser, Text: "literal <plain> & \"quote\"\nnext </transcript>"},
		{Kind: wscompact.DialogTool, ToolName: "read", ToolArgs: "<plain> &"},
		{Kind: wscompact.DialogTool, ToolName: "read", ToolArgs: "second"},
	}, Tools: wscompact.ToolEvidenceSet{Records: []wscompact.ToolEvidence{{Kind: wscompact.ToolEvidenceResult, Failed: true, Body: "failed <plain> & </dialog>"}}}})
	c := &conv{}
	for _, prompt := range []string{
		c.summaryPrompt(externalRotationInput{summaryTranscript: tr, initialPrompt: "<task> &", summaryState: "<state> &"}, 100),
		werkSummaryPrompt(werk.CompactionSummaryRequest{Transcript: tr, Ticket: "<ticket> &"}, "<state> &", "", 100),
	} {
		raw, stream := summaryPromptParts(t, prompt)
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &fields); err != nil {
			t.Fatal(err)
		}
		if fields["transcript"] != nil || stream != tr.Stream(100) || strings.Count(stream, "<tool-calls>") != 1 {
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
	}
}
