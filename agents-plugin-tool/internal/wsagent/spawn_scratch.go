package wsagent

import "github.com/kang-sw/devenv/internal/wslive"

// Descendant storage includes BFS sentinel/growth headroom for the 2,000-child
// steady workload. Kept rows have a smaller ceiling, while emitted events have
// a separate bounded ceiling (2,048) so realistic multi-child warm soaks with
// multiple observations per child reuse scratch.events without unbounded growth.
const (
	spawnScratchDescendantLimit = 4096
	spawnScratchRowLimit        = 256
	spawnScratchEventLimit      = 2048
)

// spawnRowCandidate holds one kept child's lightweight projection state and
// resolved identifiers for pre-materialization comparison and event emission.
type spawnRowCandidate struct {
	st      State
	wsKey   string
	agentID string
}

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
	children      map[int][]int
	childCounts   map[int]int
	childBuf      []int

	known      map[string]bool
	rows       map[string]wslive.AgentRow
	agentIDs   map[string]string
	order      []int
	omitted    []string
	emitted    map[int]bool
	rest       []int
	candidates []spawnRowCandidate
	restoreIDs []string

	events []wslive.Event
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
	s.children = clearSpawnMap(s.children, spawnScratchDescendantLimit)
	s.childCounts = clearSpawnMap(s.childCounts, spawnScratchDescendantLimit)
	s.childBuf = clearSpawnSlice(s.childBuf, spawnScratchDescendantLimit)

	s.known = clearSpawnMap(s.known, spawnScratchRowLimit)
	s.rows = clearSpawnMap(s.rows, spawnScratchRowLimit)
	s.agentIDs = clearSpawnMap(s.agentIDs, spawnScratchRowLimit)
	s.order = clearSpawnSlice(s.order, spawnScratchRowLimit)
	s.omitted = clearSpawnSlice(s.omitted, spawnScratchRowLimit)
	s.emitted = clearSpawnMap(s.emitted, spawnScratchRowLimit)
	s.rest = clearSpawnSlice(s.rest, spawnScratchRowLimit)
	s.candidates = clearSpawnSlice(s.candidates, spawnScratchRowLimit)
	s.restoreIDs = clearSpawnSlice(s.restoreIDs, spawnScratchRowLimit)

	s.events = clearSpawnSlice(s.events, spawnScratchEventLimit)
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
