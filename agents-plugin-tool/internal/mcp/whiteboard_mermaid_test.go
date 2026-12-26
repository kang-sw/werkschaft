package mcp

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestWhiteboardMermaidAdvisoryAndBrowserFeedback(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	wswhiteboard.RecordMermaidError(f.replyID(), "p91", "e92", "browser syntax error\nprivate long stack")
	commands := "<wb:topic name=\"diagram\"><wb:panel title=\"diagram\"><wb:raw><ws:view><v:mermaid>sequenceDiagram\nA->>B: bad; text\n</v:mermaid></ws:view></wb:raw></wb:panel></wb:topic>"
	res := f.call(t, "whiteboard.update", map[string]any{"commands": commands})
	text := toolText(t, res)
	if isToolError(res) || strings.Count(text, "warning:") < 2 || !strings.Contains(text, "p91 (e92)") || strings.Contains(text, "private long stack") {
		t.Fatal(text)
	}
	text = toolText(t, f.call(t, "whiteboard.update", map[string]any{"commands": "<wb:topic name=\"diagram\" label=\"diagram\"/>"}))
	if strings.Contains(text, "browser syntax error") {
		t.Fatal("feedback reported twice:", text)
	}
}

func TestWhiteboardRenderFeedbackAdvisoryAndBrowserFeedback(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	session := f.replyID()
	wswhiteboard.RecordRenderError(session, "p91", "e92", "view", 1, 0, "view failure")
	wswhiteboard.RecordRenderError(session, "p91", "e92", "chart", 1, 1, "chart failure")
	wswhiteboard.RecordRenderError(session, "p91", "e92", "chart", 1, 2, "chart failure")
	wswhiteboard.RecordRenderError(session, "p91", "e92", "chart", 1, 1, "chart failure")
	commands := `<wb:topic name="feedback"><wb:panel name="diagram" title="Feedback"><wb:raw><ws:view><v:article><v:chart title="Spend">{bad json</v:chart></v:article></ws:view></wb:raw></wb:panel></wb:topic>`
	res := f.call(t, "whiteboard.update", map[string]any{"commands": commands})
	text := toolText(t, res)
	if isToolError(res) {
		t.Fatalf("inline chart lint hard-refused update: %s", text)
	}
	for _, want := range []string{
		`warning: p91 (e92), view 1 failed in the browser: view failure. Correct the <ws:view> markup in a new panel version.`,
		`warning: p91 (e92), view 1, chart 1 failed in the browser: chart failure. Correct the <v:chart> Vega-Lite specification in a new panel version.`,
		`warning: p91 (e92), view 1, chart 2 failed in the browser: chart failure. Correct the <v:chart> Vega-Lite specification in a new panel version.`,
		`warning: ws:view <v:chart> has invalid JSON`,
		`Fix the chart body and resubmit one Vega-Lite JSON object.`,
		`(chart 1 "Spend")`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("update missing %q:\n%s", want, text)
		}
	}
	if strings.Count(text, "p91 (e92), view 1, chart 1 failed") != 1 {
		t.Fatalf("duplicate chart feedback:\n%s", text)
	}
	if !strings.Contains(text, "full:") {
		t.Fatalf("advisory update did not commit:\n%s", text)
	}
	res = f.call(t, "whiteboard.update", map[string]any{"commands": `<wb:topic name="feedback" label="feedback"/>`})
	text = toolText(t, res)
	if isToolError(res) {
		t.Fatalf("follow-up update failed: %s", text)
	}
	if strings.Contains(text, "view failure") || strings.Contains(text, "chart failure") || strings.Contains(text, "invalid JSON") {
		t.Fatalf("warning repeated on next update:\n%s", text)
	}
}
