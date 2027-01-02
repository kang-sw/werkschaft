package wsagent

import (
	"slices"

	"github.com/kang-sw/devenv/internal/wslive"
)

// spawnNode is metadata-first selection state for one descendant: open rows
// carry only their *conv pointer plus a cheap locked snapshot, closed rows
// only lightweight metadata. Full State materialization happens later, only
// for kept rows.
type spawnNode struct {
	id string
	// parentIdx indexes the effective parent in the nodes slice: the
	// node's own ParentRef edge when it resolves inside this tree, else
	// the BFS discovery parent. -1 marks a direct child of the root and
	// -2 an effective parent outside the collected tree.
	parentIdx int
	// parent is the node's own parent edge, held by value and resolved
	// into parentIdx by collectSpawnNodes.
	parent    ParentRef
	hasParent bool

	status      string
	createdAt   string
	wakeBlocked bool
	held        int
	holding     bool
	process     bool
	liveExec    bool
	bgTasks     int

	conv *conv // non-nil when resident at collection time
}

func (n *spawnNode) setParent(p *ParentRef) {
	if p != nil {
		n.parent, n.hasParent = *p, true
	}
}

// collectSpawnNodes walks root's descendants under one r.mu hold over
// childrenIndex (cycle-safe), then takes cheap per-conversation selection
// snapshots after releasing r.mu, so c.mu is never taken under r.mu. Each
// node records its parent's slice index, so selection ancestry and
// materialization order need no ID maps.
func (r *Runner) collectSpawnNodes(root ParentRef) []spawnNode {
	return r.collectSpawnNodesInto(root, &spawnSeedScratch{nodes: []spawnNode{}})
}

func (r *Runner) collectSpawnNodesInto(root ParentRef, scratch *spawnSeedScratch) []spawnNode {
	r.mu.Lock()
	// The root's direct fanout sizes the first allocation round.
	hint := len(r.childrenIndex[root])
	nodes := slices.Grow(scratch.nodes[:0], hint)
	if scratch.seen == nil {
		scratch.seen = make(map[string]int, hint+1)
	}
	seen := scratch.seen
	seen[root.ReplyID] = -1
	queue := append(slices.Grow(scratch.queue[:0], hint+1), -1)
	for head := 0; head < len(queue); head++ {
		pIdx := queue[head]
		ref := root
		if pIdx >= 0 {
			ref = ParentRef{Kind: ParentConversation, ReplyID: nodes[pIdx].id}
		}
		for id := range r.childrenIndex[ref] {
			if _, dup := seen[id]; dup {
				continue
			}
			n := spawnNode{id: id, parentIdx: pIdx}
			if c := r.convs[id]; c != nil {
				n.conv = c
			} else if !r.closedNodeLocked(&n) {
				seen[id] = -2
				continue
			}
			seen[id] = len(nodes)
			nodes = append(nodes, n)
			queue = append(queue, len(nodes)-1)
		}
	}
	r.mu.Unlock()
	scratch.nodes, scratch.queue = nodes, queue
	for i := range nodes {
		if nodes[i].conv != nil {
			nodes[i].conv.fillSpawnNode(&nodes[i])
		}
	}
	// Resolve each node's own edge to an index: inside the tree it wins
	// over the discovery parent; outside it the node is unreachable from
	// the root through its effective parent.
	for i := range nodes {
		n := &nodes[i]
		switch {
		case !n.hasParent:
		case n.parent.Kind == ParentConversation:
			if pIdx, ok := seen[n.parent.ReplyID]; ok && pIdx != i {
				n.parentIdx = pIdx
			} else {
				n.parentIdx = -2
			}
		case n.parent.Kind == ParentLead && n.parent.ReplyID == root.ReplyID:
			n.parentIdx = -1
		default:
			n.parentIdx = -2
		}
	}
	return nodes
}

// closedNodeLocked fills n from closed-row metadata without synthesizing a
// Record for cold summaries. Caller holds r.mu. Priority mirrors Children:
// closedRows, then closedIndex state, then a retained closed record.
func (r *Runner) closedNodeLocked(n *spawnNode) bool {
	id := n.id
	if st, ok := r.closedRows[id]; ok {
		n.status, n.createdAt = st.Status, st.CreatedAt
		n.setParent(st.Parent)
		n.wakeBlocked, n.held = st.WakeBlocked, st.Held
		n.holding, n.process, n.bgTasks = st.Holding, st.Process, st.BackgroundTasks
	} else if s, ok := r.closedIndex[id]; ok {
		st := s.state
		n.status, n.createdAt = st.Status, st.CreatedAt
		n.setParent(st.Parent)
		n.wakeBlocked, n.held = st.WakeBlocked, st.Held
		n.holding, n.process, n.bgTasks = st.Holding, st.Process, st.BackgroundTasks
	} else if rec, ok := r.closed[id]; ok {
		n.status, n.createdAt = closedRecordStatus(rec), rec.CreatedAt
		n.setParent(rec.Parent)
	} else {
		return false
	}
	// Parked closed rows keep a surviving exec job visible until BindExecJobs.
	n.liveExec = r.parked[id] && r.observedExecLive(id) > 0
	return true
}

// closedRecordStatus mirrors closedState's status derivation for a record
// with no cached row or summary.
func closedRecordStatus(rec Record) string {
	st := StatusClosed
	if closedRecordHandedOff(rec) {
		st = StatusHandedOff
	}
	if rec.historicalAssociation {
		st = StatusIdle
	}
	return st
}

// fillSpawnNode snapshots c's selection-relevant fields under c.mu into n,
// mirroring memoryState's selection view without cloning the full State.
// Caller sets n.conv.
func (c *conv) fillSpawnNode(n *spawnNode) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n.createdAt = c.rec.CreatedAt
	n.bgTasks = c.bgTasks
	n.parent, n.hasParent = ParentRef{}, false
	n.setParent(c.rec.Parent)
	switch {
	case c.closed:
		n.status = StatusClosed
		if c.rec.ClosedAt == "" && c.rec.handedOff() {
			n.status = StatusHandedOff
		}
	case c.turn:
		n.status = StatusRunning
	default:
		n.status = StatusIdle
	}
	n.wakeBlocked = false
	if !c.closed && c.r != nil {
		n.wakeBlocked = c.releasedLocked() != "" || c.r.deadBindingRefusal(c.rec, "") != nil
	}
	n.held = c.held + len(c.rec.Mail) + len(c.rec.Queued) + len(c.rec.Reports)
	n.holding = c.holding && !c.closed
	n.process = c.proc != nil
	n.liveExec = false
	if !c.closed && c.r != nil {
		n.liveExec = c.r.observedExecLive(c.rec.ReplyID) > 0
	}
}

// protected reports the selection-time protection predicate for a node.
func (n *spawnNode) protected() bool {
	showLiveness := n.status != StatusClosed && (!n.wakeBlocked || n.status == StatusRunning)
	return n.status == StatusRunning ||
		(!n.wakeBlocked && n.held > 0) ||
		(showLiveness && (n.holding || n.process || n.liveExec || n.bgTasks > 0))
}

// markSpawnAncestry marks i and its parentIdx ancestors kept+protected and
// returns how many rows newly entered keep. It stops at the root, outside
// the tree, or an already-protected ancestor (whose ancestry is marked).
func markSpawnAncestry(nodes []spawnNode, i int, keep, protectedKeep []bool) (added int) {
	for cur := i; cur >= 0 && !protectedKeep[cur]; cur = nodes[cur].parentIdx {
		protectedKeep[cur] = true
		if !keep[cur] {
			keep[cur] = true
			added++
		}
	}
	return added
}

// selectSpawnNodes applies the bounded selection: known closed rows, every
// protected row plus its ancestors, and the newest FinishedAgentCap
// remaining open rows (CreatedAt desc, ID desc). known is keyed by raw
// reply ID.
func selectSpawnNodes(nodes []spawnNode, known map[string]bool) (keep, protectedKeep []bool, keptCount int) {
	return selectSpawnNodesInto(nodes, known, &spawnSeedScratch{keep: []bool{}, protectedKeep: []bool{}})
}

func selectSpawnNodesInto(nodes []spawnNode, known map[string]bool, scratch *spawnSeedScratch) (keep, protectedKeep []bool, keptCount int) {
	scratch.keep = slices.Grow(scratch.keep[:0], len(nodes))[:len(nodes)]
	scratch.protectedKeep = slices.Grow(scratch.protectedKeep[:0], len(nodes))[:len(nodes)]
	keep, protectedKeep = scratch.keep, scratch.protectedKeep
	for i := range nodes {
		if nodes[i].status == StatusClosed && known[nodes[i].id] {
			if !keep[i] {
				keep[i] = true
				keptCount++
			}
		}
		if nodes[i].protected() {
			keptCount += markSpawnAncestry(nodes, i, keep, protectedKeep)
		}
	}
	// Newest idle window via a bounded insertion list (cap is tiny), so the
	// full descendant set is never sorted.
	var windowStorage [wslive.FinishedAgentCap + 1]int
	window := windowStorage[:0]
	for i := range nodes {
		if protectedKeep[i] || nodes[i].status == StatusClosed {
			continue
		}
		pos := len(window)
		for pos > 0 && spawnIdleNewer(nodes[i], nodes[window[pos-1]]) {
			pos--
		}
		if pos < wslive.FinishedAgentCap {
			window = append(window, 0)
			copy(window[pos+1:], window[pos:])
			window[pos] = i
			if len(window) > wslive.FinishedAgentCap {
				window = window[:wslive.FinishedAgentCap]
			}
		}
	}
	for _, i := range window {
		if !keep[i] {
			keep[i] = true
			keptCount++
		}
	}
	return keep, protectedKeep, keptCount
}

func spawnIdleNewer(a, b spawnNode) bool {
	if a.createdAt != b.createdAt {
		return a.createdAt > b.createdAt
	}
	return a.id > b.id
}

// spawnMaterializationOrder returns the kept node indices in SpawnTree DFS
// order (parent before child; siblings by CreatedAt asc, ID asc). Only kept
// nodes and their ancestors participate — ancestors solely as ordering
// paths — so sibling groups are built and sorted only where a kept row can
// appear, never across the full descendant set. Kept nodes whose effective
// parent lies outside the tree append last in the same sibling order.
func spawnMaterializationOrder(nodes []spawnNode, keep []bool) []int {
	return spawnMaterializationOrderInto(nodes, keep, &spawnSeedScratch{order: []int{}})
}

func spawnMaterializationOrderInto(nodes []spawnNode, keep []bool, scratch *spawnSeedScratch) []int {
	scratch.relevant = slices.Grow(scratch.relevant[:0], len(nodes))[:len(nodes)]
	relevant := scratch.relevant
	keptCount := 0
	for i := range nodes {
		if !keep[i] {
			continue
		}
		keptCount++
		for cur := i; cur >= 0 && !relevant[cur]; cur = nodes[cur].parentIdx {
			relevant[cur] = true
		}
	}
	if keptCount == 0 {
		scratch.order = scratch.order[:0]
		return scratch.order
	}
	if scratch.childCounts == nil {
		scratch.childCounts = make(map[int]int)
	}
	childCounts := scratch.childCounts
	totalRelevant := 0
	for i := range nodes {
		if relevant[i] {
			childCounts[nodes[i].parentIdx]++
			totalRelevant++
		}
	}
	if scratch.children == nil {
		scratch.children = make(map[int][]int, len(childCounts))
	}
	children := scratch.children
	childBuf := slices.Grow(scratch.childBuf[:0], totalRelevant)[:totalRelevant]
	scratch.childBuf = childBuf
	off := 0
	for p, cnt := range childCounts {
		children[p] = childBuf[off : off : off+cnt]
		off += cnt
	}
	for i := range nodes {
		if relevant[i] {
			p := nodes[i].parentIdx
			children[p] = append(children[p], i)
		}
	}
	sortSiblings := func(list []int) {
		slices.SortFunc(list, func(x, y int) int {
			a, b := nodes[x], nodes[y]
			if a.createdAt != b.createdAt {
				if a.createdAt < b.createdAt {
					return -1
				}
				return 1
			}
			if a.id < b.id {
				return -1
			}
			if a.id > b.id {
				return 1
			}
			return 0
		})
	}
	for _, list := range children {
		if len(list) > 1 {
			sortSiblings(list)
		}
	}
	order := slices.Grow(scratch.order[:0], keptCount)
	var walk func(parentIdx int)
	walk = func(parentIdx int) {
		for _, i := range children[parentIdx] {
			if keep[i] {
				order = append(order, i)
			}
			walk(i)
		}
	}
	walk(-1)
	if len(order) < keptCount {
		if scratch.emitted == nil {
			scratch.emitted = make(map[int]bool, len(order))
		}
		emitted := scratch.emitted
		for _, i := range order {
			emitted[i] = true
		}
		rest := slices.Grow(scratch.rest[:0], keptCount-len(order))
		for i := range nodes {
			if keep[i] && !emitted[i] {
				rest = append(rest, i)
			}
		}
		sortSiblings(rest)
		order = append(order, rest...)
		scratch.rest = rest
	}
	scratch.order = order
	return order
}
