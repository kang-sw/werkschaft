package wsagent

import "encoding/json"

// A ToolBoundary is a real completed batch, not a token, tool start, replay,
// or a synthetic turn-end closure. Inspect only its newest batch.
func rigStudioWriteCompleted(ev Event) bool {
	if ev.Replay || !ev.ToolBoundary || ev.Live == nil || len(ev.Live.Batches) == 0 {
		return false
	}
	var batch struct {
		EndedAt   *int64   `json:"endedAt"`
		ToolNames []string `json:"toolNames"`
	}
	if json.Unmarshal(ev.Live.Batches[len(ev.Live.Batches)-1], &batch) != nil || batch.EndedAt == nil {
		return false
	}
	for _, name := range batch.ToolNames {
		if known, write := rigStudioTool(name); known && write {
			return true
		}
	}
	return false
}
