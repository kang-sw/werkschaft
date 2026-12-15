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
	commands := "<wb:topic name=\"diagram\"><wb:panel recap=\"diagram\"><wb:raw><ws:view><v:mermaid>sequenceDiagram\nA->>B: bad; text\n</v:mermaid></ws:view></wb:raw></wb:panel></wb:topic>"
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
