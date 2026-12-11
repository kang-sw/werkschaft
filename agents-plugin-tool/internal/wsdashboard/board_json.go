package wsdashboard

import (
	"encoding/json"
	"html/template"
	"maps"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// JSON wire revisions are <canonical bj1:hash>[.light|.dark]. Fragment hashes
// stay canonical, but pinned frame bytes differ, so resume and base_rev include
// the connection theme. Never seed this baseline from a legacy board hash.
func boardJSONWireRev(rev, theme string) string {
	if theme == "light" || theme == "dark" {
		return rev + "." + theme
	}
	return rev
}

func themeBoardDictionary(dict map[string]wswhiteboard.RenderedFragment, theme string) map[string]wswhiteboard.RenderedFragment {
	out := maps.Clone(dict)
	for key, f := range out {
		out[key] = wswhiteboard.ThemeFragment(f, theme)
	}
	return out
}

type boardJSONState struct {
	previous  *wswhiteboard.BoardProjection
	resumeRev string
	initial   bool
	disabled  bool
}

// send advances only after both the event write and flush succeed. The source
// and canonical baseline remain unthemed, shared immutable projections.
func (s *boardJSONState) send(sink streamSink, next *wswhiteboard.BoardProjection, theme string, resumed *[]string) (sent, ok bool) {
	rev := boardJSONWireRev(next.Rev, theme)
	if s.initial && s.resumeRev == rev {
		s.previous, s.initial = next, false
		*resumed = append(*resumed, wswhiteboard.BoardJSONRegion)
		return false, true
	}
	event := wswhiteboard.BoardJSONSnapshotEvent
	var data any
	if s.previous == nil {
		snapshot := next.Snapshot()
		snapshot.Rev = rev
		snapshot.ContentDict = themeBoardDictionary(snapshot.ContentDict, theme)
		data = snapshot
	} else {
		delta, changed := next.DeltaFrom(s.previous)
		if !changed {
			return false, true
		}
		event = wswhiteboard.BoardJSONDeltaEvent
		delta.Rev, delta.BaseRev = rev, boardJSONWireRev(s.previous.Rev, theme)
		delta.ContentDict = themeBoardDictionary(delta.ContentDict, theme)
		data = delta
	}
	payload, err := json.Marshal(data)
	if err != nil || sink.event(event, payload) != nil || sink.flush() != nil {
		return false, false
	}
	s.previous, s.initial = next, false
	return true, true
}

func boardJSONLegacyRegion(board *wswhiteboard.BoardProjection, theme string) renderedRegion {
	return newRegion(string(wswhiteboard.ThemeFrames(template.HTML(board.AssembleBoardHTML()), theme)))
}

// The daemon's adapter also serves agent-only registrations. Negotiate against
// its underlying source so an unsupported source keeps legacy query semantics.
func supportsBoardJSON(source SessionSource) bool {
	if adapter, ok := source.(agentSessions); ok {
		return supportsBoardJSON(adapter.inner)
	}
	_, ok := source.(BoardJSONPageSource)
	return ok
}

func (s agentSessions) ReadPageBoardJSON(reg Registration, lang string, timing *ServerTiming) (PageContent, bool, error) {
	if reg.Agent {
		return PageContent{}, true, nil
	}
	if source, ok := s.inner.(BoardJSONPageSource); ok {
		return source.ReadPageBoardJSON(reg, lang, timing)
	}
	return s.ReadPageLangTiming(reg, lang, timing)
}
