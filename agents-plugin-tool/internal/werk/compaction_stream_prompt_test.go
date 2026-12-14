package werk

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscompact"
)

func TestWerkTranscriptStreamAndPriorProseNoHTMLOrDoubleEscape(t *testing.T) {
	tr := wscompact.BuildTranscript(wscompact.TranscriptInput{Dialog: []wscompact.DialogItem{
		{Kind: wscompact.DialogUser, Text: "literal <plain> & \"quote\""},
		{Kind: wscompact.DialogTool, ToolName: "read", ToolArgs: "first"},
		{Kind: wscompact.DialogTool, ToolName: "read", ToolArgs: "second"},
	}, Tools: wscompact.ToolEvidenceSet{Records: []wscompact.ToolEvidence{{Kind: wscompact.ToolEvidenceResult, Failed: true, Body: "failure <plain> &"}}}})
	stream := tr.Stream(100)
	if strings.Count(stream, "<tool-calls>") != 1 || !strings.Contains(stream, "literal <plain> & \"quote\"") {
		t.Fatal(stream)
	}
	for _, forbidden := range []string{`\u003c`, `\u003e`, `\u0026`, `\\\"`} {
		if strings.Contains(stream, forbidden) {
			t.Fatalf("escaped %q: %s", forbidden, stream)
		}
	}
	if prior := formatPriorProseJSON(&wscompact.LeadSummary{Prose: []string{"prior <plain> &"}}, nil); strings.Contains(prior, `\u003`) || !strings.Contains(prior, "<plain> &") {
		t.Fatal(prior)
	}
}
