package wsauditstore

import (
	"encoding/json"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

// Bound scratch as well as retained RAM. Stop before encoding oversized bodies
// or metadata, and encode one event at a time rather than copying an unbounded
// caller-owned page merely to learn that it cannot fit the cache.
func pageFootprint(p EventPage, query string) (int, bool) {
	n := 512 + len(query)
	for _, origins := range [][]EventOrigin{p.Origins, p.ContextOrigins} {
		for _, origin := range origins {
			n += 64 + len(origin.Position) + len(origin.Generation)
		}
	}
	if n > pageCacheBytes {
		return n, false
	}
	for _, events := range [][]wsaudit.Envelope{p.Events, p.Context} {
		for _, ev := range events {
			cost := 512 + jsonContainerBytes(ev.Meta) + len(ev.Redactions)*128
			if n+cost+len(ev.In)+len(ev.Out)+len(ev.Raw) > pageCacheBytes {
				return n, false
			}
			encoded, err := json.Marshal(ev)
			if err != nil {
				return n, false
			}
			n += cost + len(encoded)
			if n > pageCacheBytes {
				return n, false
			}
		}
	}
	return n, true
}
