package wsagent

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestCodexSleepVisibility(t *testing.T) {
	t.Parallel()
	for _, payload := range []string{`{"type":"sleep","id":"s","seconds":30}`, `{"type":"sleep","id":"s","duration":30,"durationMs":30000,"arguments":{"seconds":30}}`, `{"type":"sleep","id":"s"}`} {
		t.Run(payload, func(t *testing.T) {
			var item codexItem
			if err := json.Unmarshal([]byte(payload), &item); err != nil {
				t.Fatal(err)
			}
			m := newCodexMapper("thread")
			m.turnID = "turn"
			started := m.item("turn", item, false, 1000)
			if len(started) == 0 {
				t.Fatal("sleep start dropped")
			}
			if got := m.item("turn", item, false, 1000); len(got) != 0 {
				t.Fatal("duplicate start")
			}
			item.Status = "completed"
			events := append(started, m.item("turn", item, true, 31000)...)
			st := wslive.NewState("owner")
			var records []wslive.RingRecord
			at := time.Unix(100, 0)
			for _, ev := range append(events, Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "done", Final: true}}) {
				if ev.Live == nil {
					continue
				}
				res, err := st.Apply(*ev.Live, 31000)
				if err != nil {
					t.Fatal(err)
				}
				for _, entry := range res.Ring {
					records = append(records, wslive.RingRecord{RingEntry: entry, At: at})
				}
			}
			var tools *wslive.ToolSummary
			for _, record := range records {
				if record.Kind == wslive.RingTools {
					tools = record.Tools
				}
			}
			if tools == nil || tools.Calls != 1 || tools.DurationMs != 30000 {
				t.Fatalf("sleep summary: %+v", tools)
			}
			call := tools.Batches[0].CallArgs[0]
			want := codexToolInput(item.auditItem())
			if call.Name != "sleep" || call.ArgsPreview != want {
				t.Fatalf("call: %+v want %s", call, want)
			}
			var timeline strings.Builder
			writeSupervisorTimeline(&timeline, records, at)
			if !strings.Contains(timeline.String(), "sleep "+want+" [ok, batch 30s]") {
				t.Fatal(timeline.String())
			}
			a := newCodexAudit("thread")
			calls := a.item(item.auditItem(), "", false, at)
			results := a.item(item.auditItem(), "", true, at.Add(30*time.Second))
			if len(calls) != 1 || calls[0].ev.Kind != wsaudit.KindToolCall || calls[0].ev.In != want || calls[0].ev.Subkind != "sleep" {
				t.Fatalf("calls: %+v", calls)
			}
			if len(results) != 1 || results[0].ev.Kind != wsaudit.KindToolResult || results[0].ev.Subkind != "sleep" || results[0].ev.CallID != "s" {
				t.Fatalf("results: %+v", results)
			}
		})
	}
}
