package wsdashboard

import (
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

// This fixture pins the pre-per-call renderer, including same-summary ws/do
// nesting. Its golden must never be regenerated for the per-call projection.
func TestHistoricalToolsRenderingGolden(t *testing.T) {
	usage := &wslive.TokenUsage{Input: 1200, Output: 300, CacheRead: 50, CacheWrite: 20}
	summaries := []*wslive.ToolSummary{
		{Calls: 8, Failed: 2, DurationMs: 1234, BatchesOmitted: 2, InBytes: 600, OutBytes: 1200, Usage: usage, Batches: []wslive.ToolBatch{
			{Calls: 4, Failed: 1, Names: []string{"Read", "Write"}, DurationMs: 900, Usage: usage, InBytes: 400, OutBytes: 800, CallArgs: []wslive.ToolCallArgs{
				{ID: "historical-read", Name: "Read", ArgsPreview: "path <old> & file", InBytes: 40, OutBytes: 80},
				{Name: "Write", ArgsPreview: "without ID", Failed: true, InBytes: 20, OutBytes: 40},
			}},
			{Calls: 2, Names: []string{"Bash"}, DurationMs: 334, InBytes: 100, OutBytes: 200},
		}},
		{Calls: 3, DurationMs: 500, Batches: []wslive.ToolBatch{
			{Calls: 2, Names: []string{"ws/fs.read", "ws/git.status"}, CallArgs: []wslive.ToolCallArgs{
				{ID: "do-7-1", ParentID: "historical-outer", Name: "ws/fs.read", ArgsPreview: "source.go", InBytes: 80},
				{ID: "do-7-2", ParentID: "historical-outer", Name: "ws/git.status", OutBytes: 200},
			}},
			{Calls: 1, Names: []string{"ws/do"}, DurationMs: 500, Usage: usage, CallArgs: []wslive.ToolCallArgs{{ID: "historical-outer", Name: "ws/do", ArgsPreview: "return await ws.git.status()"}}},
		}},
		{Calls: 5, Batches: []wslive.ToolBatch{{Calls: 5, Names: []string{"Read", "Bash"}, Failed: 1, DurationMs: 2000}}},
	}
	var ring []wslive.RingRecord
	for i, summary := range summaries {
		ring = append(ring, ringRecord(i+1, wslive.RingEntry{Kind: wslive.RingTools, Tools: summary}))
	}
	cv := historyView(ring, "", PageContent{}, sessionLookup{}).Conversation
	cv.Lang = "en"
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if err := renderEntries(assets, nil, "historical-golden", &cv); err != nil {
		t.Fatal(err)
	}
	var rendered strings.Builder
	for _, entry := range cv.Entries {
		rendered.WriteString(string(entry.Rendered))
		rendered.WriteByte('\n')
	}
	const path = "testdata/historical-tools.golden.html"
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if rendered.String() != string(want) {
		t.Fatalf("historical tool rendering changed; restore the renderer, never regenerate %s", path)
	}
}
