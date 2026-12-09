package wsauditstore

import "github.com/kang-sw/devenv/internal/wsaudit"

// invalidateView runs under view on every index mutation, rotation and retire.
// A reader finishing after invalidation may return its snapshot but cannot
// republish it into the cache.
func (r *ring) invalidateView() {
	r.revision++
	if r.invalidatePages != nil {
		r.invalidatePages()
	}
	if r.cached != nil && r.cacheSlots != nil {
		r.cacheSlots.Add(-1)
	}
	r.cached = nil
}

// cloneView copies mutable decoded fields without parsing or duplicating body
// strings. Meta is JSON-decoded, so its containers are maps and []any only.
func cloneView(v View) View {
	out := View{Cut: v.Cut, HistoryUnknown: v.HistoryUnknown, ArchivedOmitted: v.ArchivedOmitted, InventoryRevision: v.InventoryRevision}
	out.Origins = append([]EventOrigin(nil), v.Origins...)
	if v.Events == nil {
		return out
	}
	out.Events = append([]wsaudit.Envelope{}, v.Events...)
	for i := range out.Events {
		e := &out.Events[i]
		if e.Meta != nil {
			e.Meta = cloneJSON(e.Meta).(map[string]any)
		}
		if e.Redactions != nil {
			e.Redactions = append([]wsaudit.Redaction{}, e.Redactions...)
		}
		if e.Seen != nil {
			s := *e.Seen
			if s.In != nil {
				n := *s.In
				s.In = &n
			}
			if s.Out != nil {
				n := *s.Out
				s.Out = &n
			}
			e.Seen = &s
		}
		if e.StoredTrunc != nil {
			s := *e.StoredTrunc
			if s.In != nil {
				n := *s.In
				s.In = &n
			}
			if s.Out != nil {
				n := *s.Out
				s.Out = &n
			}
			if s.Raw != nil {
				n := *s.Raw
				s.Raw = &n
			}
			e.StoredTrunc = &s
		}
	}
	return out
}

func cloneJSON(v any) any {
	switch x := v.(type) {
	case map[string]any:
		y := make(map[string]any, len(x))
		for k, value := range x {
			y[k] = cloneJSON(value)
		}
		return y
	case []any:
		y := make([]any, len(x))
		for i, value := range x {
			y[i] = cloneJSON(value)
		}
		return y
	default:
		return v
	}
}

// reserveViewSlot bounds resident decoded snapshots even with unlimited pins.
// Mutation and retirement return the slot; no writer ever waits on decoding.
func (r *ring) reserveViewSlot() bool {
	if r.cacheSlots == nil {
		return false
	}
	for {
		n := r.cacheSlots.Load()
		if n >= coldViews {
			return false
		}
		if r.cacheSlots.CompareAndSwap(n, n+1) {
			return true
		}
	}
}
