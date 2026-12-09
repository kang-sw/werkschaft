package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcpframe"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wscompact"
)

func TestDoInnerAuditParentMatchesOuterProviderIdentity(t *testing.T) {
	for _, correlated := range []bool{false, true} {
		t.Run(map[bool]string{false: "unavailable", true: "provider-id"}[correlated], func(t *testing.T) {
			s, key := doTestServer(t)
			var events []wsaudit.Envelope
			s.auditSink = wsaudit.SinkFunc(func(_ context.Context, ev wsaudit.Envelope) error { events = append(events, ev); return nil })
			// Werk sends this provider call id through CallCorrelated and emits the
			// same c.CallID in LineToolStart/End; werkAudit preserves it as CallID.
			outer, _ := wsaudit.NewEnvelope("session", "werk", time.Now(), wsaudit.KindToolCall)
			outer.Subkind, outer.CallID = "ws_do", "provider-outer-call"
			meta := map[string]any{}
			if correlated {
				meta[mcpframe.ToolCallIDMeta] = outer.CallID
			}
			resp := s.callTool(context.Background(), doRequest(json.RawMessage("1"), "do", map[string]any{"session_key": key, "code": `return ws.doc({tool:"doc",format:"json"});`}, meta))
			if responseIsError(resp) {
				t.Fatal(doResponseText(resp))
			}
			if len(events) != 2 {
				t.Fatal(events)
			}
			var evidence []wscompact.ToolEvidence
			evidence = append(evidence, wscompact.ToolEvidence{Kind: wscompact.ToolEvidenceCall, ID: outer.ID, CallID: outer.CallID, Tool: outer.Subkind})
			for _, ev := range events {
				want := ""
				if correlated {
					want = outer.CallID
				}
				if ev.ParentID != want || ev.CallID == outer.CallID {
					t.Fatalf("invalid parent/inner identity: %+v", ev)
				}
				body := ev.In
				if ev.Kind == wsaudit.KindToolResult {
					body = ev.Out
				}
				evidence = append(evidence, wscompact.ToolEvidence{Kind: wscompact.ToolEvidenceKind(ev.Kind), ID: ev.ID, CallID: ev.CallID, ParentID: ev.ParentID, Tool: ev.Subkind, Body: body, Failed: ev.Kind == wsaudit.KindToolResult})
			}
			evidence = append(evidence, wscompact.ToolEvidence{Kind: wscompact.ToolEvidenceResult, ID: "outer-result", CallID: outer.CallID, Failed: true, Body: doResponseText(resp)})
			// The same window can now suppress exactly the correlated inner body.
			stream := wscompact.BuildTranscript(wscompact.TranscriptInput{Tools: wscompact.ToolEvidenceSet{Records: evidence}}).Stream(100)
			var inner struct{ Omitted, Body string }
			for _, line := range strings.Split(strings.TrimSpace(stream), "\n") {
				var row struct {
					Type, CallID  string
					Omitted, Body string
				}
				var fields map[string]json.RawMessage
				if err := json.Unmarshal([]byte(line), &fields); err != nil {
					t.Fatal(err)
				}
				if string(fields["type"]) == `"tool_result"` && string(fields["call_id"]) != `"provider-outer-call"` {
					if err := json.Unmarshal([]byte(line), &row); err != nil {
						t.Fatal(err)
					}
					inner.Omitted, inner.Body = row.Omitted, row.Body
				}
			}
			if correlated && (inner.Omitted != "parent" || inner.Body != "") || !correlated && inner.Body == "" {
				t.Fatal(stream)
			}
		})
	}
}
