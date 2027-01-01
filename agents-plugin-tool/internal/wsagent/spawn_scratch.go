package wsagent

import "github.com/kang-sw/devenv/internal/wslive"

// Descendant storage includes BFS sentinel/growth headroom for the 2,000-child
// steady workload. Rows/events have a separate, smaller retained ceiling; active
// or evidence-heavy bursts may exceed either ceiling for one pass only.
const (
	spawnScratchDescendantLimit = 4096
	spawnScratchRowLimit        = 256
)

// spawnSeedScratch belongs exclusively to one conversation loop. No container
// may escape into the reducer or immutable seed evidence; only outer events are
// reused, never their fresh Batches/RawMessage/Observed payloads.
type spawnSeedScratch struct {
	nodes         []spawnNode
	seen          map[string]int
	queue         []int
	keep          []bool
	protectedKeep []bool
	relevant      []bool

	known   map[string]bool
	rows    map[string]wslive.AgentRow
	order   []int
	omitted []string
	events  []wslive.Event
}

// release runs after comparison or after apply/store have consumed the pass.
// These maps only gain entries within a pass, so len is their entry high-water
// mark (including seen's root/missing sentinels), not an estimate of bucket cap.
func (s *spawnSeedScratch) release() {
	s.nodes = clearSpawnSlice(s.nodes, spawnScratchDescendantLimit)
	s.seen = clearSpawnMap(s.seen, spawnScratchDescendantLimit)
	s.queue = clearSpawnSlice(s.queue, spawnScratchDescendantLimit)
	s.keep = clearSpawnSlice(s.keep, spawnScratchDescendantLimit)
	s.protectedKeep = clearSpawnSlice(s.protectedKeep, spawnScratchDescendantLimit)
	s.relevant = clearSpawnSlice(s.relevant, spawnScratchDescendantLimit)

	s.known = clearSpawnMap(s.known, spawnScratchRowLimit)
	s.rows = clearSpawnMap(s.rows, spawnScratchRowLimit)
	s.order = clearSpawnSlice(s.order, spawnScratchRowLimit)
	s.omitted = clearSpawnSlice(s.omitted, spawnScratchRowLimit)
	s.events = clearSpawnSlice(s.events, spawnScratchRowLimit)
}

func clearSpawnSlice[T any](v []T, limit int) []T {
	clear(v[:cap(v)])
	if cap(v) > limit {
		return nil
	}
	return v[:0]
}

func clearSpawnMap[K comparable, V any](v map[K]V, limit int) map[K]V {
	oversized := len(v) > limit
	clear(v)
	if oversized {
		return nil
	}
	return v
}
