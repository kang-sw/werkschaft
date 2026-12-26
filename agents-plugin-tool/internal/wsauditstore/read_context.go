package wsauditstore

import (
	"context"
	"encoding/json"
	"math"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

type requestProjection struct {
	ID   string          `json:"id"`
	Prev string          `json:"prev_id"`
	Ctx  json.RawMessage `json:"ctx"`
}

func requestContext(e wsaudit.Envelope) (string, string, *int64) {
	m, _ := e.Meta[wsaudit.MetaRequest].(map[string]any)
	id, _ := m["id"].(string)
	prev, _ := m["prev_id"].(string)
	var value int64
	switch n := m["ctx"].(type) {
	case int:
		value = int64(n)
	case int64:
		value = n
	case float64:
		if n != math.Trunc(n) || n < math.MinInt64 || n >= math.MaxInt64 {
			return id, prev, nil
		}
		value = int64(n)
	default:
		return id, prev, nil
	}
	return id, prev, &value
}
func (e eventIndex) projection() wsaudit.Envelope {
	ev := wsaudit.Envelope{ID: e.ID, Seq: e.Seq, Kind: e.Kind, Subkind: e.Subkind, At: e.At, CallID: e.CallID, ParentID: e.ParentID}
	if e.RequestID != "" || e.RequestPrev != "" {
		m := map[string]any{"id": e.RequestID, "prev_id": e.RequestPrev}
		if e.RequestCtx != nil {
			m["ctx"] = *e.RequestCtx
		}
		ev.Meta = map[string]any{wsaudit.MetaRequest: m}
	}
	return ev
}

// IsCallEvent reports whether an event with these fields is a tool call that
// others attach to by callID: a tool_call, or a native subagent's own tool use.
func IsCallEvent(callID string, kind wsaudit.Kind, subkind string) bool {
	if callID == "" {
		return false
	}
	switch kind {
	case wsaudit.KindToolCall:
		return true
	case wsaudit.KindSubagent:
		return subkind == "tool_use" || subkind == "server_tool_use" || subkind == "mcp_tool_use"
	}
	return false
}

// Page context contains only the call/request projections needed by selected
// summaries. It does not retain arbitrary Meta trees or unselected bodies.
func (s *Store) pageContext(ctx context.Context, info *sessionInfo, sources []retainedSegment, selected []wsaudit.Envelope, refs []recordRef, reuse *pageSegmentReuse, stats *ReadStats, attemptGen ...uint64) ([]wsaudit.Envelope, []EventOrigin, error) {
	calls, requests := map[string]bool{}, map[string]bool{}
	for i, ev := range selected {
		scope := originScope(refs[i].origin)
		if IsCallEvent(ev.CallID, ev.Kind, ev.Subkind) {
			calls[scope+"/"+ev.CallID] = true
		}
		if id, _, _ := requestContext(ev); id != "" {
			requests[scope+"/"+id] = true
		}
	}
	if len(calls)+len(requests) == 0 {
		return nil, nil, nil
	}
	var out []wsaudit.Envelope
	var origins []EventOrigin
	collect := func(e eventIndex, origin EventOrigin) {
		scope := originScope(origin) + "/"
		// A request's own events count too: its ctx may arrive on a later
		// event of the same request (Codex usage after its tool calls).
		if calls[scope+e.CallID] || calls[scope+e.ParentID] || requests[scope+e.RequestID] || requests[scope+e.RequestPrev] {
			out = append(out, e.projection())
			origins = append(origins, origin)
		}
	}
	r := info.view.Load()
	if r != nil {
		r.view.RLock()
		if r.unloaded {
			r.view.RUnlock()
			return nil, nil, errRingUnloaded
		}
		origin := EventOrigin{}
		if r.history != nil {
			origin.Generation = r.history.Generation
		}
		for _, e := range r.events {
			collect(e, origin)
		}
		r.view.RUnlock()
	}
	// Sources are newest first for ordinary pages. Context must resolve first
	// results and following requests in chronological order as summarize does.
	for i := len(sources) - 1; i >= 0; i-- {
		seg := sources[i]
		if seg.raw && r != nil {
			continue
		}
		key := segmentPageKey(info, seg, attemptGen...)
		if c := s.pageSegment(key, reuse); c != nil {
			if !contextSourceMatches(seg, c, calls, requests) {
				continue
			}
		} else if s.contextRuledOut(key, seg, calls, requests, reuse) {
			continue
		}
		generation := ""
		visit := func(m readMetadata, ref recordRef) (bool, error) {
			if m.State != nil && m.State.History != nil {
				generation = m.State.History.Generation
			}
			if seg.raw {
				ref.origin.Generation = generation
			}
			ref.origin.Position = recordPosition(seg, ref.entry.offset)
			if m.T == lineEvent && (m.Event != nil || ref.indexed) {
				collect(ref.entry, ref.origin)
			}
			return true, nil
		}
		err := s.inspectPageSegmentReuse(ctx, info, seg, visit, reuse, stats, attemptGen...)
		if err != nil {
			return nil, nil, err
		}
	}
	return out, origins, nil
}
