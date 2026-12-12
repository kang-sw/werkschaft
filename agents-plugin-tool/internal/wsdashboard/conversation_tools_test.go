package wsdashboard

import "github.com/kang-sw/devenv/internal/wslive"

func toolsSummary() *wslive.ToolSummary {
	return &wslive.ToolSummary{
		Calls: 11, Failed: 1, DurationMs: 75_000,
		Tools:      []wslive.ToolTally{{Name: "Bash", Calls: 5}, {Name: "mcp__plugin_ws_ws__whiteboard.update", Calls: 2}},
		OtherCalls: 4,
		Batches: []wslive.ToolBatch{
			{Names: []string{"Bash"}, Calls: 5},
			{Names: []string{"Read", "mcp__plugin_ws_ws__whiteboard.update"}, Calls: 6, Failed: 1},
		},
		BatchesOmitted: 3,
	}
}
