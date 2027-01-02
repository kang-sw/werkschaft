package wsdashboard

import (
	"container/list"
	"encoding/json"
	"html/template"
	"maps"
	"sync"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

const (
	boardJSONPayloadCacheMaxEntries = 32
	boardJSONPayloadCacheMaxBytes   = 4 << 20
)

type boardJSONPayloadKey struct {
	delta   bool
	baseRev string
	rev     string
	theme   string
}

type boardJSONPayloadEntry struct {
	key     boardJSONPayloadKey
	payload []byte
}

// boardJSONPayloadCache memoizes immutable pre-marshaled board JSON snapshot
// and delta payloads across SSE subscribers sharing a Daemon.
type boardJSONPayloadCache struct {
	mu      sync.Mutex
	entries map[boardJSONPayloadKey]*list.Element
	lru     list.List
	bytes   int
}

func (c *boardJSONPayloadCache) get(key boardJSONPayloadKey) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.entries[key]; e != nil {
		c.lru.MoveToFront(e)
		return e.Value.(boardJSONPayloadEntry).payload, true
	}
	return nil, false
}

func (c *boardJSONPayloadCache) removeLocked(e *list.Element) {
	v := e.Value.(boardJSONPayloadEntry)
	delete(c.entries, v.key)
	c.bytes -= len(v.payload)
	c.lru.Remove(e)
}

func (c *boardJSONPayloadCache) put(key boardJSONPayloadKey, payload []byte) {
	if len(payload) > boardJSONPayloadCacheMaxBytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.entries[key]; e != nil {
		c.removeLocked(e)
	}
	if c.entries == nil {
		c.entries = map[boardJSONPayloadKey]*list.Element{}
	}
	v := boardJSONPayloadEntry{key: key, payload: payload}
	c.entries[key] = c.lru.PushFront(v)
	c.bytes += len(payload)
	for len(c.entries) > boardJSONPayloadCacheMaxEntries || c.bytes > boardJSONPayloadCacheMaxBytes {
		c.removeLocked(c.lru.Back())
	}
}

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
	cache     *boardJSONPayloadCache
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
	var key boardJSONPayloadKey
	var payload []byte
	var cached bool
	if s.previous == nil {
		key = boardJSONPayloadKey{delta: false, rev: next.Rev, theme: theme}
		if s.cache != nil {
			payload, cached = s.cache.get(key)
		}
		if !cached {
			snapshot := next.Snapshot()
			snapshot.Rev = rev
			snapshot.ContentDict = themeBoardDictionary(snapshot.ContentDict, theme)
			var err error
			payload, err = json.Marshal(snapshot)
			if err != nil {
				return false, false
			}
			if s.cache != nil {
				s.cache.put(key, payload)
			}
		}
	} else {
		if s.previous.Rev == next.Rev {
			return false, true
		}
		event = wswhiteboard.BoardJSONDeltaEvent
		key = boardJSONPayloadKey{delta: true, baseRev: s.previous.Rev, rev: next.Rev, theme: theme}
		if s.cache != nil {
			payload, cached = s.cache.get(key)
		}
		if !cached {
			delta, changed := next.DeltaFrom(s.previous)
			if !changed {
				return false, true
			}
			delta.Rev, delta.BaseRev = rev, boardJSONWireRev(s.previous.Rev, theme)
			delta.ContentDict = themeBoardDictionary(delta.ContentDict, theme)
			var err error
			payload, err = json.Marshal(delta)
			if err != nil {
				return false, false
			}
			if s.cache != nil {
				s.cache.put(key, payload)
			}
		}
	}
	if sink.event(event, payload) != nil || sink.flush() != nil {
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
