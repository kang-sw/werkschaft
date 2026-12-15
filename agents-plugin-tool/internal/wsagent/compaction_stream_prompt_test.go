package wsagent

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wscompact"
)

func TestSummaryPromptsRawTranscriptNoHTMLOrDoubleEscape(t *testing.T) {
	t.Parallel()
	tr := wscompact.BuildTranscript(wscompact.TranscriptInput{Dialog: []wscompact.DialogItem{
		{Kind: wscompact.DialogUser, Text: "literal <plain> & \"quote\"\nnext </transcript>"},
		{Kind: wscompact.DialogTool, ToolName: "read", ToolArgs: "<plain> &"},
		{Kind: wscompact.DialogTool, ToolName: "read", ToolArgs: "second"},
	}, Tools: wscompact.ToolEvidenceSet{Records: []wscompact.ToolEvidence{{Kind: wscompact.ToolEvidenceResult, Failed: true, Body: "failed <plain> & </dialog>"}}}})
	// The pooled ws prompt carries the flattened span of the same content.
	span := wscompact.FlattenSpan(wscompact.FlattenInput{AuditOK: true, Audit: []wsaudit.Envelope{
		{ID: "u", Seq: 1, At: time.Unix(1, 0), Kind: wsaudit.KindUser, Out: "literal <plain> & \"quote\"\nnext </transcript>"},
		{ID: "r", Seq: 2, At: time.Unix(2, 0), Kind: wsaudit.KindToolResult, Subkind: "read", Out: "failed <plain> & </dialog>"},
	}})
	spanStream, _ := span.Render(1)
	wsPrompt := singleFoldPrompt(t, externalFoldInput(externalRotationInput{span: span, initialPrompt: "<task> &", summaryState: "<state> &"}))
	// Werk renders the same flattened span; only an empty span (no audit and
	// no ring) degrades to its in-process journal transcript.
	werkReq := werk.CompactionSummaryRequest{Transcript: tr, Ticket: "<ticket> &"}
	werkPrompt := singleFoldPrompt(t, werkFoldInput(werkReq, span, "<state> &", ""))
	journalPrompt := singleFoldPrompt(t, werkFoldInput(werkReq, wscompact.FlattenSpan(wscompact.FlattenInput{AuditOK: true}), "<state> &", ""))
	for i, prompt := range []string{wsPrompt, werkPrompt, journalPrompt} {
		raw, stream := summaryPromptParts(t, prompt)
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &fields); err != nil {
			t.Fatal(err)
		}
		wantStream := spanStream
		if i == 2 {
			wantStream = tr.Stream(100)
		}
		if fields["transcript"] != nil || stream != wantStream || i == 2 && strings.Count(stream, "<tool-calls>") != 1 {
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
