package wsagent

import (
	"encoding/json"
	"reflect"
	"slices"
	"sort"

	"github.com/kang-sw/devenv/internal/wslive"
)

// Writer-local previous seedSpawnRows projection, used to skip a redundant
// applyQuietBatch when the projected events, the writer revision, and the
// current AgentRows all still match. Stored only for the last applied batch
// (bounded by the kept selection); Evict/Restore/hydration/compaction
// side effects in seedSpawnRows always run before this check.

// cloneSeedEvents deep-copies the pointer/slice evidence of projected events
// so later mutation cannot rewrite the stored comparison. Nil vs empty
// Batches is preserved: nil keeps the held list, empty clears it.
func cloneSeedEvents(events []wslive.Event) []wslive.Event {
	out := make([]wslive.Event, len(events))
	copy(out, events)
	for i := range out {
		ev := &out[i]
		if ev.Batches != nil {
			b := make([]json.RawMessage, len(ev.Batches))
			copy(b, ev.Batches)
			ev.Batches = b
		}
		if ev.Commands != nil {
			ev.Commands = slices.Clone(ev.Commands)
		}
		if ev.Caption != nil {
			v := *ev.Caption
			ev.Caption = &v
		}
		if ev.PermissionDenial != nil {
			v := *ev.PermissionDenial
			ev.PermissionDenial = &v
		}
		if ev.Observed != nil {
			v := *ev.Observed
			ev.Observed = &v
		}
		if ev.OutputRate != nil {
			v := *ev.OutputRate
			ev.OutputRate = &v
		}
		if ev.ContextTokens != nil {
			v := *ev.ContextTokens
			ev.ContextTokens = &v
		}
		if ev.OutputTps != nil {
			v := *ev.OutputTps
			ev.OutputTps = &v
		}
		if ev.ContextWindow != nil {
			v := *ev.ContextWindow
			ev.ContextWindow = &v
		}
		if ev.ContextCompaction != nil {
			ev.ContextCompaction = cloneUsageCompaction(ev.ContextCompaction)
		}
		if ev.ReasoningSummary != nil {
			v := *ev.ReasoningSummary
			ev.ReasoningSummary = &v
		}
	}
	return out
}

// sortedAgentRows returns rows in stable ID order; AgentRows is unordered.
func sortedAgentRows(rows []wslive.AgentRow) []wslive.AgentRow {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].ID != rows[j].ID {
			return rows[i].ID < rows[j].ID
		}
		return rows[i].ReplyID < rows[j].ReplyID
	})
	return rows
}

func agentRowsEqual(a, b []wslive.AgentRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (w *liveWriter) invalidateSeedProjection() {
	if w == nil {
		return
	}
	w.seedPrevEvents, w.seedPrevRows, w.seedPrevRev, w.seedPrevValid = nil, nil, 0, false
}

// seedProjectionUnchanged reports whether applying events would reproduce
// the state the previous seed pass left. Any successful eviction this pass,
// revision drift, event difference, or AgentRow divergence (external
// eviction/status/compaction) forces a real apply.
func (w *liveWriter) seedProjectionUnchanged(events []wslive.Event, evicted bool) bool {
	if w == nil || !w.seedPrevValid || evicted {
		return false
	}
	if w.stateRev != w.seedPrevRev {
		return false
	}
	if !reflect.DeepEqual(w.seedPrevEvents, events) {
		return false
	}
	return agentRowsEqual(sortedAgentRows(w.st.AgentRows()), w.seedPrevRows)
}

// storeSeedProjection records the just-applied batch and the rows/revision
// it left, for the next identical-batch comparison.
func (w *liveWriter) storeSeedProjection(events []wslive.Event) {
	if w == nil || len(events) == 0 {
		w.invalidateSeedProjection()
		return
	}
	w.seedPrevEvents = cloneSeedEvents(events)
	w.seedPrevRows = sortedAgentRows(w.st.AgentRows())
	w.seedPrevRev = w.stateRev
	w.seedPrevValid = true
}
