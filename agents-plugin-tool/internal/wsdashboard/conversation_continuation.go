package wsdashboard

import "github.com/kang-sw/devenv/internal/wslive"

// linkWhiteboardContinuations projects only the visible adjacent boundary.
// Page edges start a new run. Dates are viewer-local and are reconciled before
// reveal in the browser; no server timezone participates in this hint.
func linkWhiteboardContinuations(entries []ConvEntry) {
	previous, last := -1, ""
	for i := range entries {
		e := &entries[i]
		e.WhiteboardContinuation, e.WhiteboardContinues = false, false
		if e.MailWakeSuppressed || (e.Kind == wslive.RingTools && (e.Tools == nil || e.Tools.Calls == 0)) {
			continue
		}
		first, end := "", ""
		if e.Kind == wslive.RingWhiteboardEffects {
			// Match WhiteboardCard's first-seen topic order without rendering
			// markdown/previews a second time merely to obtain topic keys.
			seen := map[string]bool{}
			names := []string{}
			namelessRows := false
			for _, effect := range e.WhiteboardChanges() {
				if effect.Topic == "" && (effect.Label != "" || effect.Kind == "log" || effect.Kind == "panel" || effect.Kind == "item" || (effect.Kind == "topic" && effect.Field == "label" && effect.After != "")) {
					namelessRows = true
				}
				if seen[effect.Topic] {
					continue
				}
				seen[effect.Topic] = true
				names = append(names, effect.Topic)
			}
			kept := names[:0]
			for _, name := range names {
				if name != "" || namelessRows {
					kept = append(kept, name)
				}
			}
			if len(kept) > 0 {
				first, end = kept[0], kept[len(kept)-1]
			}
		}
		if first != "" && last == first && previous >= 0 {
			e.WhiteboardContinuation = true
			entries[previous].WhiteboardContinues = true
		}
		previous, last = i, end
	}
}
