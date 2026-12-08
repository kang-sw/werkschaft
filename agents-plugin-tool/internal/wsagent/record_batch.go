package wsagent

import "github.com/kang-sw/devenv/internal/wslive"

// applyQuietBatch is applyQuiet over events in order, leaving the same state:
// a wslive.Batch skips each retention pass it proves a no-op, and the running
// native count, read only off the loop, is synced once after the last agent
// event rather than after each. Nothing else may apply to the writer's state
// while it runs.
func (w *liveWriter) applyQuietBatch(events []wslive.Event) {
	b := w.st.Batch()
	agents := false
	for _, ev := range events {
		res, err := b.Apply(ev, w.now().UnixMilli())
		if err != nil {
			continue
		}
		if res.Changed {
			w.stateRev++
		}
		agents = agents || ev.Kind == wslive.KindAgent
		w.writeObserved(res.Observed)
		w.holdOutputRate(res.OutputRate)
	}
	if agents {
		w.syncRunningNativeAgents()
	}
}
