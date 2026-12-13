package wsdashboard

import (
	"encoding/json"
	stdhtml "html"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestToolRowsPreferInputSummary(t *testing.T) {
	for _, key := range wslive.ToolSummaryKeys {
		t.Run(key, func(t *testing.T) {
			const summary = "Explain <safe> operation"
			input, _ := json.Marshal(map[string]any{key: summary, "query": "not-the-row-summary"})
			call := map[string]any{"id": "summary-call", "name": "mcp_ws_runtime_read", "startedAt": 100, "argsPreview": string(input)}
			batch := map[string]any{
				"epoch": "summary1", "seq": 1, "toolNames": []string{"mcp_ws_runtime_read"},
				"callCount": 1, "startedAt": 100,
				"running": map[string]any{"toolName": "mcp_ws_runtime_read", "startedAt": 100, "argsPreview": string(input)},
				"calls":   []map[string]any{call},
			}
			rawBatch, err := json.Marshal(batch)
			if err != nil {
				t.Fatal(err)
			}
			st := wslive.NewState("example-session-key")
			if _, err := st.Apply(wslive.Event{Kind: wslive.KindAgent, Batches: []json.RawMessage{rawBatch}}, 150); err != nil {
				t.Fatal(err)
			}
			lead := st.Snapshot(151).Lead
			lead.Phase = wslive.PhaseTool
			live := buildSessionView(pageInputs{Session: liveSession("self", "/proj", testNow), Snapshot: liveSnap(testNow, lead), Now: testNow})
			liveRegions, err := renderSessionRegions(live, newEntryCache())
			if err != nil {
				t.Fatal(err)
			}
			delete(batch, "running")
			batch["endedAt"], call["endedAt"] = 200, 200
			rawBatch, err = json.Marshal(batch)
			if err != nil {
				t.Fatal(err)
			}
			res, err := st.Apply(wslive.Event{Kind: wslive.KindAgent, Batches: []json.RawMessage{rawBatch}}, 300)
			if err != nil || len(res.Ring) != 1 || res.Ring[0].Kind != wslive.RingTools {
				t.Fatalf("summary did not immediately reach the ring: %+v, %v", res, err)
			}
			if st.Snapshot(301).Lead.ToolGap != nil {
				t.Fatal("completed call remained in LiveTools")
			}
			reply, err := st.Apply(wslive.Event{Kind: wslive.KindReply, Final: true, Text: "done"}, 400)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range reply.Ring {
				if entry.Kind == wslive.RingTools {
					t.Fatal("reply re-emitted completed call")
				}
			}
			history := historyView([]wslive.RingRecord{ringRecord(1, res.Ring[0])}, "", PageContent{}, sessionLookup{})
			historyRegions, err := renderSessionRegions(history, newEntryCache())
			if err != nil {
				t.Fatal(err)
			}
			for source, html := range map[string]string{"live": string(liveRegions[regionConvLive].HTML), "history": string(historyRegions[regionEntries].HTML)} {
				escaped := stdhtml.EscapeString(summary)
				if !strings.Contains(html, `class="au-args au-pv" title="`+escaped+`">`+escaped+`</span>`) || strings.Contains(html, "not-the-row-summary") || strings.Contains(html, "<safe>") {
					t.Fatalf("%s row must prefer and escape summary: %s", source, html)
				}
			}
		})
	}
}
