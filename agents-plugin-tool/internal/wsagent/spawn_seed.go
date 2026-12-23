package wsagent

import (
	"sort"

	"github.com/kang-sw/devenv/internal/wslive"
)

// spawnNode is metadata-first selection state for one descendant: open rows
// carry only their *conv pointer plus a cheap locked snapshot, closed rows
// only lightweight metadata. Full State materialization happens later, only
// for kept rows.
type spawnNode struct {
	id         string
	parentID   string // childrenIndex edge that discovered this node
	parentKind string
	parent     *ParentRef // node's own parent edge, when known

	status      string
	createdAt   string
	wakeBlocked bool
	held        int
	holding     bool
	process     bool
	liveExec    bool
	bgTasks     int

	conv   *conv // non-nil when resident at collection time
	closed bool  // non-resident row described by closed metadata
	wsKey  string
}

// effectiveParent reports the parent edge ancestry walks use: the node's own
// edge when known, else the index edge that discovered it.
func (n *spawnNode) effectiveParent() (kind, id string, ok bool) {
	if n.parent != nil {
		return n.parent.Kind, n.parent.ReplyID, n.parent.ReplyID != ""
	}
	return n.parentKind, n.parentID, n.parentID != ""
}

func cloneParentRef(p *ParentRef) *ParentRef {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// collectSpawnNodes walks root's descendants under one r.mu hold over
// childrenIndex (cycle-safe), then takes cheap per-conversation selection
// snapshots after releasing r.mu, so c.mu is never taken under r.mu.
func (r *Runner) collectSpawnNodes(root ParentRef) []spawnNode {
	var nodes []spawnNode
	r.mu.Lock()
	seen := map[string]bool{root.ReplyID: true}
	queue := []ParentRef{root}
	for head := 0; head < len(queue); head++ {
		ref := queue[head]
		for id := range r.childrenIndex[ref] {
			if seen[id] {
				continue
			}
			seen[id] = true
			n := spawnNode{id: id, parentID: ref.ReplyID, parentKind: ref.Kind}
			if c := r.convs[id]; c != nil {
				n.conv = c
			} else if !r.closedNodeLocked(&n) {
				continue
			}
			nodes = append(nodes, n)
			queue = append(queue, ParentRef{Kind: ParentConversation, ReplyID: id})
		}
	}
	r.mu.Unlock()
	for i := range nodes {
		if nodes[i].conv != nil {
			s := nodes[i].conv.spawnSelectionSnapshot()
			nodes[i].status = s.status
			nodes[i].wakeBlocked = s.wakeBlocked
			nodes[i].held = s.held
			nodes[i].holding = s.holding
			nodes[i].process = s.process
			nodes[i].liveExec = s.liveExec
			nodes[i].bgTasks = s.bgTasks
			nodes[i].createdAt = s.createdAt
			nodes[i].parent = s.parent
			nodes[i].wsKey = s.wsKey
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
		n.parent = cloneParentRef(st.Parent)
		n.wakeBlocked, n.held = st.WakeBlocked, st.Held
		n.holding, n.process, n.bgTasks = st.Holding, st.Process, st.BackgroundTasks
	} else if s, ok := r.closedIndex[id]; ok {
		st := s.state
		n.status, n.createdAt = st.Status, st.CreatedAt
		n.parent = cloneParentRef(st.Parent)
		n.wakeBlocked, n.held = st.WakeBlocked, st.Held
		n.holding, n.process, n.bgTasks = st.Holding, st.Process, st.BackgroundTasks
		n.wsKey = s.wsKey
	} else if rec, ok := r.closed[id]; ok {
		n.status, n.createdAt = closedRecordStatus(rec), rec.CreatedAt
		n.parent = cloneParentRef(rec.Parent)
		n.wsKey = rec.WSKey
	} else {
		return false
	}
	if n.wsKey == "" {
		if s, ok := r.closedIndex[id]; ok {
			n.wsKey = s.wsKey
		} else if rec, ok := r.closed[id]; ok {
			n.wsKey = rec.WSKey
		}
	}
	n.closed = true
	// Parked closed rows keep a surviving exec job visible until BindExecJobs.
	n.liveExec = r.parked[id] && r.observedExecLive(id) > 0
	return true
}

// closedRecordStatus mirrors closedState's status derivation for a record
// with no cached row or summary.
func closedRecordStatus(rec Record) string {
	st := StatusClosed
	if rec.Backend != BackendPi && rec.ClosedAt == "" && rec.handedOff() {
		st = StatusHandedOff
	}
	if rec.historicalAssociation {
		st = StatusIdle
	}
	return st
}

type spawnSelSnap struct {
	status      string
	wakeBlocked bool
	held        int
	holding     bool
	process     bool
	liveExec    bool
	bgTasks     int
	createdAt   string
	parent      *ParentRef
	wsKey       string
}

// spawnSelectionSnapshot mirrors memoryState's selection-relevant fields
// under c.mu, without cloning the full State.
func (c *conv) spawnSelectionSnapshot() spawnSelSnap {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := spawnSelSnap{createdAt: c.rec.CreatedAt, wsKey: c.rec.WSKey, bgTasks: c.bgTasks}
	switch {
	case c.closed:
		s.status = StatusClosed
		if c.rec.ClosedAt == "" && c.rec.handedOff() {
			s.status = StatusHandedOff
		}
	case c.turn:
		s.status = StatusRunning
	default:
		s.status = StatusIdle
	}
	if !c.closed && c.r != nil {
		s.wakeBlocked = c.releasedLocked() != "" || c.r.deadBindingRefusal(c.rec, "") != nil
	}
	s.held = c.held + len(c.rec.Mail) + len(c.rec.Queued) + len(c.rec.Reports)
	s.holding = c.holding && !c.closed
	s.process = c.proc != nil
	if !c.closed && c.r != nil {
		s.liveExec = c.r.observedExecLive(c.rec.ReplyID) > 0
	}
	s.parent = cloneParentRef(c.rec.Parent)
	return s
}

// protected reports the selection-time protection predicate for a node.
func (n *spawnNode) protected() bool {
	showLiveness := n.status != StatusClosed && (!n.wakeBlocked || n.status == StatusRunning)
	return n.status == StatusRunning ||
		(!n.wakeBlocked && n.held > 0) ||
		(showLiveness && (n.holding || n.process || n.liveExec || n.bgTasks > 0))
}

func snapProtected(s spawnSelSnap) bool {
	n := spawnNode{status: s.status, wakeBlocked: s.wakeBlocked, held: s.held,
		holding: s.holding, process: s.process, liveExec: s.liveExec, bgTasks: s.bgTasks}
	return n.protected()
}

// selectSpawnNodes applies the bounded selection: known closed rows, every
// protected row plus its Conversation ancestors, and the newest
// FinishedAgentCap remaining open rows (CreatedAt desc, ID desc).
func selectSpawnNodes(nodes []spawnNode, known map[string]bool) (keep, protectedKeep []bool, keptCount int) {
	byID := make(map[string]int, len(nodes))
	for i := range nodes {
		byID[nodes[i].id] = i
	}
	keep = make([]bool, len(nodes))
	protectedKeep = make([]bool, len(nodes))
	markKeep := func(i int) {
		if !keep[i] {
			keep[i] = true
			keptCount++
		}
	}
	for i := range nodes {
		if nodes[i].status == StatusClosed && known[spawnAgentID(nodes[i].id)] {
			markKeep(i)
		}
		if !nodes[i].protected() {
			continue
		}
		cur := i
		for {
			markKeep(cur)
			protectedKeep[cur] = true
			kind, pid, ok := nodes[cur].effectiveParent()
			if !ok || kind != ParentConversation {
				break
			}
			pIdx, ok := byID[pid]
			if !ok || protectedKeep[pIdx] {
				break
			}
			cur = pIdx
		}
	}
	// Newest idle window via a bounded insertion list (cap is tiny), so the
	// full descendant set is never sorted.
	var window []int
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
		markKeep(i)
	}
	return keep, protectedKeep, keptCount
}

func spawnIdleNewer(a, b spawnNode) bool {
	if a.createdAt != b.createdAt {
		return a.createdAt > b.createdAt
	}
	return a.id > b.id
}

// spawnMaterializationOrder returns node indices in SpawnTree DFS order
// (siblings by CreatedAt asc, ID asc), independent of BFS discovery order.
// Kept nodes unreachable through effective parents append in that same order.
func spawnMaterializationOrder(nodes []spawnNode, rootID string) []int {
	children := make(map[string][]int, len(nodes))
	for i := range nodes {
		_, pid, ok := nodes[i].effectiveParent()
		if !ok {
			pid = nodes[i].parentID
		}
		children[pid] = append(children[pid], i)
	}
	for _, list := range children {
		sort.Slice(list, func(x, y int) bool {
			a, b := nodes[list[x]], nodes[list[y]]
			if a.createdAt != b.createdAt {
				return a.createdAt < b.createdAt
			}
			return a.id < b.id
		})
	}
	order := make([]int, 0, len(nodes))
	seen := make(map[string]bool, len(nodes))
	var walk func(parentID string)
	walk = func(parentID string) {
		for _, i := range children[parentID] {
			if seen[nodes[i].id] {
				continue
			}
			seen[nodes[i].id] = true
			order = append(order, i)
			walk(nodes[i].id)
		}
	}
	walk(rootID)
	if len(order) < len(nodes) {
		var rest []int
		for i := range nodes {
			if !seen[nodes[i].id] {
				rest = append(rest, i)
			}
		}
		sort.Slice(rest, func(x, y int) bool {
			a, b := nodes[rest[x]], nodes[rest[y]]
			if a.createdAt != b.createdAt {
				return a.createdAt < b.createdAt
			}
			return a.id < b.id
		})
		order = append(order, rest...)
	}
	return order
}
