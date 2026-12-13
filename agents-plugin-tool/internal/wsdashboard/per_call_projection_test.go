package wsdashboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestInFlightLiveToolsRunningRows(t *testing.T) {
	for _, carried := range []bool{false, true} {
		t.Run(fmt.Sprint("carried=", carried), func(t *testing.T) {
			running := &wslive.RunningView{ToolName: "Read", ArgsPreview: "current.go", StartedAt: testNow.Add(-time.Second).UnixMilli(), OthersRunning: 2}
			batch := wslive.BatchView{Running: running}
			summary := &wslive.ToolSummary{Calls: 3, Batches: []wslive.ToolBatch{{Calls: 3, CallArgs: []wslive.ToolCallArgs{{Name: "Read", ArgsPreview: "current.go"}}}}}
			if carried {
				batch.Calls = []wslive.BatchCall{{ID: "a", Name: "Read"}, {ID: "b", Name: "Write"}, {ID: "c", Name: "Bash"}}
				summary.Batches[0].CallArgs = []wslive.ToolCallArgs{{ID: "a", Name: "Read", ArgsPreview: "current.go"}, {ID: "b", Name: "Write"}, {ID: "c", Name: "Bash"}}
			}
			lead := wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseTool, Batches: []wslive.BatchView{batch}}, TurnStartedAt: running.StartedAt, ToolGap: summary}
			// Persisted snapshots omit BatchView.Calls. Rendering must rely on the
			// ToolGap shape rather than mistakenly treating carried calls as fallback.
			rawLead, err := json.Marshal(lead)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(rawLead, &lead); err != nil {
				t.Fatal(err)
			}
			v := buildSessionView(pageInputs{Session: liveSession("self", "/proj", testNow), Snapshot: liveSnap(testNow, lead), Now: testNow})
			raw := string(mustRegions(t, v)[regionConvLive].HTML)
			wantRows := 1
			if carried {
				wantRows = 3
			}
			if n := strings.Count(raw, `class="conv-row au-row au-run`); n != wantRows {
				t.Fatalf("running rows=%d want=%d: %s", n, wantRows, raw)
			}
			if strings.Contains(raw, "au-done") || strings.Contains(raw, `class="brow live"`) {
				t.Fatalf("duplicate/done live rows: %s", raw)
			}
			activity := raw[strings.Index(raw, `class="activity"`):]
			if strings.Contains(activity, "Read") {
				t.Fatalf("phase activity duplicates running tool: %s", activity)
			}
			timer := fmt.Sprintf(`data-ms="%d" data-f="since"`, running.StartedAt)
			if strings.Count(raw[:strings.Index(raw, `class="activity"`)], timer) != 1 {
				t.Fatalf("first live row lost/duplicated elapsed timer: %s", raw)
			}
			if strings.Contains(raw, `class="au-args">+2</span>`) == carried {
				t.Fatalf("fallback +N must appear only for uncarried calls: %s", raw)
			}
			if carried {
				for _, id := range []string{"a", "b", "c"} {
					for _, attr := range []string{`data-key="call-` + id + `"`, `data-call="` + id + `"`} {
						if !strings.Contains(raw, attr) {
							t.Errorf("missing %s", attr)
						}
					}
				}
			}
			lead.ToolGap = nil
			v = buildSessionView(pageInputs{Session: liveSession("self", "/proj", testNow), Snapshot: liveSnap(testNow, lead), Now: testNow})
			fallback := string(mustRegions(t, v)[regionConvLive].HTML)
			if strings.Contains(fallback, `data-key="tools-live"`) || !strings.Contains(fallback, `class="activity"`) {
				t.Fatalf("missing fallback activity: %s", fallback)
			}
			assets, err := loadDashboardAssets()
			if err != nil {
				t.Fatal(err)
			}
			var tree bytes.Buffer
			if err := assets.templateFor("en").ExecuteTemplate(&tree, "liverows", v.Conversation); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(tree.String(), `class="brow live"`) || !strings.Contains(tree.String(), "+2 · ") {
				t.Fatalf("tree liverows changed: %s", tree.String())
			}
		})
	}
}

func TestUsageOnlyToolsHiddenEntry(t *testing.T) {
	usage := &wslive.TokenUsage{Input: 100, Output: 20}
	ring := []wslive.RingRecord{
		ringRecord(1, wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{Batches: []wslive.ToolBatch{{Usage: usage}}, Usage: usage}}),
		ringRecord(2, wslive.RingEntry{Kind: wslive.RingTools, Tools: flatSummary(wslive.ToolCallArgs{ID: "visible", Name: "Read"})}),
		ringRecord(3, wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{Usage: usage}}),
	}
	html := string(renderIdleHistory(t, ring, "en")[regionEntries].HTML)
	rows := splitEntryRows(html)
	if rows == nil || len(rows.order) != 3 {
		t.Fatalf("entry splitting failed: %s", html)
	}
	for _, i := range []int{0, 2} {
		raw := rows.rows[ring[i].Name].HTML
		if !strings.HasPrefix(raw, `<span hidden data-entry="`+ring[i].Name+`"`) || !strings.HasSuffix(raw, "</span>") || strings.Contains(raw, "<ol") || !strings.Contains(raw, `data-at="`+ring[i].At.UTC().Format(time.RFC3339Nano)+`"`) {
			t.Errorf("usage-only entry not balanced and hidden: %s", raw)
		}
	}
	if !strings.Contains(rows.rows[ring[1].Name].HTML, `data-call="visible"`) {
		t.Fatal("normal call disappeared")
	}
	if ring[0].Tools.Usage.Input != 100 || summaryRequests(ring[0].Tools) != 1 {
		t.Fatal("hidden entry lost usage/request")
	}
}

func TestSummaryRequestsPerCallUsage(t *testing.T) {
	u := &wslive.TokenUsage{Input: 10}
	for _, tc := range []struct {
		name string
		s    wslive.ToolSummary
		want int
	}{
		{"one call usage", wslive.ToolSummary{Calls: 1, Batches: []wslive.ToolBatch{{Calls: 1, Usage: u}}}, 1},
		{"one call no usage", wslive.ToolSummary{Calls: 1, Batches: []wslive.ToolBatch{{Calls: 1}}}, 1},
		{"mixed usage deltas", wslive.ToolSummary{Calls: 4, Batches: []wslive.ToolBatch{{Calls: 1, Usage: u}, {Calls: 1}, {Calls: 1, Usage: u}, {Calls: 1}, {Usage: u}}, BatchesOmitted: 2}, 5},
		{"historical no usage", wslive.ToolSummary{Calls: 12, Batches: []wslive.ToolBatch{{Calls: 5}, {Calls: 7}}, BatchesOmitted: 3}, 5},
		{"empty", wslive.ToolSummary{}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := summaryRequests(&tc.s); got != tc.want {
				t.Fatalf("requests=%d want=%d", got, tc.want)
			}
		})
	}
}

func TestTurnStartProjectionAndCache(t *testing.T) {
	at := time.Date(2026, 12, 13, 10, 11, 12, 123456789, time.FixedZone("offset", 9*3600))
	for _, wrapped := range []bool{false, true} {
		for _, duration := range []int64{-1, 0, 1234} {
			for _, zeroAt := range []bool{false, true} {
				t.Run(fmt.Sprintf("summary=%v/duration=%d/zeroAt=%v", wrapped, duration, zeroAt), func(t *testing.T) {
					turn := wslive.RingEntry{Kind: wslive.RingTurn, DurationMs: duration}
					if wrapped {
						turn.SummaryHistory = &wslive.SummaryHistory{V: 1, Commit: strings.Repeat("b", 64), Requests: []wslive.SummaryAttempt{{Request: 1, Attempt: 1, Provider: "openai", API: "openai-responses", Model: "gpt-5", Status: wslive.SummaryComplete, Parts: []wslive.SummaryPart{{Text: "Reasoned.", Status: wslive.SummaryComplete, ObservedBytes: 9, RetainedBytes: 9}}}}}
					}
					stamp := at
					if zeroAt {
						stamp = time.Time{}
					}
					rec := wslive.RingRecord{Name: "turn", At: stamp, RingEntry: turn}
					cv := historyView([]wslive.RingRecord{rec}, "", PageContent{}, sessionLookup{}).Conversation
					e := cv.Entries[0]
					assets, err := loadDashboardAssets()
					if err != nil {
						t.Fatal(err)
					}
					var buf bytes.Buffer
					if err := assets.templateFor("en").ExecuteTemplate(&buf, "entry", e); err != nil {
						t.Fatal(err)
					}
					tag, _, _ := strings.Cut(buf.String(), ">")
					want := ""
					if duration > 0 && !zeroAt {
						want = at.Add(-time.Duration(duration) * time.Millisecond).UTC().Format(time.RFC3339Nano)
					}
					if e.TurnStartRFC != want {
						t.Fatalf("start=%q want=%q", e.TurnStartRFC, want)
					}
					if want != "" {
						if !strings.Contains(tag, `data-turn-start="`+want+`"`) {
							t.Fatalf("missing start on outer element: %s", tag)
						}
					} else if strings.Contains(buf.String(), "data-turn-start=") {
						t.Fatalf("unknown start rendered: %s", tag)
					}
					if duration > 0 && !zeroAt {
						key := entryCacheKey(e)
						rec.At = rec.At.Add(time.Nanosecond)
						next := historyView([]wslive.RingRecord{rec}, "", PageContent{}, sessionLookup{}).Conversation.Entries[0]
						if entryCacheKey(next) == key {
							t.Fatal("At change retained stale start")
						}
						rec.At = at
						rec.DurationMs++
						next = historyView([]wslive.RingRecord{rec}, "", PageContent{}, sessionLookup{}).Conversation.Entries[0]
						if entryCacheKey(next) == key {
							t.Fatal("DurationMs change retained stale start")
						}
					}
				})
			}
		}
	}
}

func TestInFlightLiveToolsMultipleBatchesAndDoHead(t *testing.T) {
	started := testNow.Add(-time.Second).UnixMilli()
	summary := &wslive.ToolSummary{Calls: 8, Batches: []wslive.ToolBatch{
		{Calls: 3, CallArgs: []wslive.ToolCallArgs{{Name: "Read", ArgsPreview: "fallback-a"}}},
		{Calls: 1, CallArgs: []wslive.ToolCallArgs{{ID: "known", Name: "Bash"}}},
		{Calls: 2, CallArgs: []wslive.ToolCallArgs{{Name: "Write", ArgsPreview: "fallback-b"}}},
		{Calls: 2, CallArgs: []wslive.ToolCallArgs{{ID: "do-3-1", ParentID: "outer", Name: "ws/fs.read"}, {ID: "do-3-2", ParentID: "outer", Name: "ws/git.status"}}},
	}}
	lead := wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseTool, Batches: []wslive.BatchView{{Running: &wslive.RunningView{ToolName: "ws/do", StartedAt: started}}}}, TurnStartedAt: started, ToolGap: summary}
	view := buildSessionView(pageInputs{Session: liveSession("self", "/proj", testNow), Snapshot: liveSnap(testNow, lead), Now: testNow})
	raw := string(mustRegions(t, view)[regionConvLive].HTML)
	for _, want := range []string{`class="au-args">+2</span>`, `class="au-args">+1</span>`, `data-key="call-known"`, `data-key="call-do-3-1"`, `data-key="call-do-3-2"`, `au-do-head au-static au-run`, `data-do-parent="outer"`} {
		if !strings.Contains(raw, want) {
			t.Errorf("missing %s: %s", want, raw)
		}
	}
	if strings.Contains(raw, "au-done") {
		t.Fatalf("in-flight group rendered done: %s", raw)
	}
	if len(summary.Batches[0].CallArgs) != 1 || summary.Batches[0].Calls != 3 || summary.Batches[2].Calls != 2 {
		t.Fatal("render mutated snapshot summary")
	}
}
