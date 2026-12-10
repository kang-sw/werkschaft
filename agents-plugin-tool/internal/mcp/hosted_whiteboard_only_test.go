package mcp

import (
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func TestHostedWhiteboardOnlyManualFromLaunch(t *testing.T) {
	for _, mode := range []string{"whiteboard-only", "hosted-chat", "standalone"} {
		t.Run(mode, func(t *testing.T) {
			setupWorkflowManualNoteEnv(t)
			root := t.TempDir()
			initGit(t, root)
			s := newTestBoardOwner(t, root, "test")
			s.sessionHarness = "codex"
			t.Cleanup(s.Close)
			key, _ := parseLoginResponse(t, callLogin(t, s, 1, root, nil))
			render := HostedRender{Harness: "codex"}
			if mode != "standalone" {
				render.Records = newTestRecordReader(wsagent.Record{
					ReplyID: wsmailbox.ReplyID(key), Lead: true, WhiteboardOnly: mode == "whiteboard-only",
				})
			}
			check := func(want bool) {
				t.Helper()
				t.Cleanup(func() { drainMCPBackground(t) })
				parts, err := RenderLeadManualParts(os.Environ(), root, render, key)
				if err != nil {
					t.Fatal(err)
				}
				if got := strings.Contains(parts.Static, "### Whiteboard\n"); got != want {
					t.Fatalf("launch whiteboard = %v, want %v", got, want)
				}
				t.Cleanup(func() { drainMCPBackground(t) })
				bundle, err := RenderHostedRestoreBundle(os.Environ(), root, render, key, "compaction", nil)
				if err != nil {
					t.Fatal(err)
				}
				if got := strings.Contains(bundle, "### Whiteboard XML Quick-Card"); got != want {
					t.Fatalf("restore whiteboard = %v, want %v", got, want)
				}
				s.recordReader = render.Records
				manual, err := s.renderWorkflowManualParts(map[string]any{"session_key": key}, false)
				if err != nil {
					t.Fatal(err)
				}
				if got := strings.Contains(manual.static, "### Whiteboard\n"); got != want {
					t.Fatalf("mid-session whiteboard = %v, want %v", got, want)
				}
				ticket, err := s.readPlaybook("lead-ticket", key, nil)
				if err != nil {
					t.Fatal(err)
				}
				if got := strings.Contains(ticket, s.namespaced(lineTicketQueueBoard)); got != want {
					t.Fatalf("ticket queue whiteboard = %v, want %v", got, want)
				}
			}
			check(mode == "whiteboard-only")
			resp := callToolOnce(t, s, 2, "whiteboard.update", map[string]any{
				"session_key": key,
				"commands":    "<wb:topic name=\"work\" label=\"Work\"><wb:log>hello</wb:log></wb:topic>",
			})
			if isToolError(resp) {
				t.Fatal(toolText(t, resp))
			}
			check(true)
		})
	}
}
