package wstasks

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// maxTracked bounds the entries kept between passes. Past it, tagged processes
// are kept first, and the rest never leave the warming state.
const maxTracked = 16384

// processStateCache holds what the next pass needs from the previous one. The
// zero value is ready. Calls are serialized by the caller.
type processStateCache struct {
	at    time.Time
	prior map[procID]sample
	roots map[string]jobRoots // by id, active jobs only
}

type sample struct {
	cpu         time.Duration
	read, write uint64
	cpuOK, ioOK bool
	job         string // the active job this process belonged to
}

// node is the working state of the row with the same index.
type node struct {
	parent           int32 // row index, or -1
	job              int32 // index into Attribution.Jobs when role is roleExec
	role             role
	shown            bool
	cpu, read, write float64
	cpuStatus        string
	ioStatus         string
	rank             uint64
}

// build turns one process pass into the rows of a snapshot. The result shares
// no memory with the cache or with rows, and nothing changes it afterwards.
func (c *processStateCache) build(now time.Time, cores int, daemonPID int, rows []processReading, tags Attribution) *Tree {
	rows, index := indexRows(rows)
	nodes := make([]node, len(rows))
	warm := c.measure(now, cores, rows, nodes)
	order := link(rows, nodes, index)
	degraded := c.attribute(rows, nodes, index, order, daemonPID, tags)
	c.remember(now, rows, nodes, tags.Jobs)

	tagged := 0
	for i := range nodes {
		n := &nodes[i]
		n.rank = rank(&rows[i], n, warm)
		if n.role != roleNone {
			tagged++
		}
	}
	var picked []int32
	var folded []summary
	if tagged > maxRows {
		picked, folded = foldTagged(rows, nodes, order)
	} else {
		picked = make([]int32, 0, min(len(rows), maxRows))
		for i := range nodes {
			if nodes[i].role != roleNone {
				picked = append(picked, int32(i))
			}
		}
	}
	slices.SortFunc(picked, func(a, b int32) int { return cmp.Compare(rows[a].pid, rows[b].pid) })
	if tagged <= maxRows {
		picked = append(picked, topUntagged(rows, nodes, maxRows-tagged)...)
	}

	tree := &Tree{
		Processes:   make([]Process, 0, len(picked)+len(folded)),
		Total:       len(rows),
		Truncated:   len(picked) < len(rows),
		Attribution: "complete",
		Status:      measured,
		TS:          now.UnixMilli(),
	}
	if degraded {
		tree.Attribution = "degraded"
	}
	for _, i := range picked {
		nodes[i].shown = true
	}
	// Rows point into this block instead of allocating every metric.
	usages := make([]usage, len(picked)+len(folded))
	for k, i := range picked {
		r, n := &rows[i], &nodes[i]
		usages[k].add(r, n)
		tree.Processes = append(tree.Processes, usages[k].process(Process{
			PID: r.pid, PPID: r.ppid, Root: n.parent < 0 || !nodes[n.parent].shown,
			Name: clip(r.name, maxNameBytes), State: clip(r.state, maxStateBytes), Role: roleNames[n.role],
		}))
	}
	for k := range folded {
		s, u := &folded[k], &usages[len(picked)+k]
		*u = s.usage
		tree.Processes = append(tree.Processes, u.process(Process{
			// The parent pid and role are unique per summary and stable
			// between passes. Real pids are never negative.
			PID: -(s.owner*int(roleCount) + int(s.role)), PPID: s.ppid, Root: s.owner == 0,
			Name: roleNames[s.role], Role: roleNames[s.role], Summary: true, ChildCount: s.count,
		}))
	}
	return tree
}

// indexRows maps pids to rows. It drops repeated and negative pids, which only
// a listing that raced with process churn could contain.
func indexRows(rows []processReading) ([]processReading, map[int]int32) {
	index := make(map[int]int32, len(rows))
	clean := true
	for i := range rows {
		if _, dup := index[rows[i].pid]; dup || rows[i].pid < 0 {
			clean = false
			continue
		}
		index[rows[i].pid] = int32(i)
	}
	if !clean {
		kept := make([]processReading, 0, len(index))
		for i := range rows {
			if at, ok := index[rows[i].pid]; ok && at == int32(i) {
				index[rows[i].pid] = int32(len(kept))
				kept = append(kept, rows[i])
			}
		}
		rows = kept
	}
	// Pid 0 is the kernel or the idle process. It is nobody's real parent, and
	// callers use zero for "no pid".
	delete(index, 0)
	return rows, index
}

// measure fills the rates since the previous pass and reports whether any
// process has a CPU rate.
func (c *processStateCache) measure(now time.Time, cores int, rows []processReading, nodes []node) (warm bool) {
	elapsed := now.Sub(c.at)
	for i := range rows {
		r, n := &rows[i], &nodes[i]
		n.cpuStatus, n.ioStatus = failed, failed
		if r.start == 0 {
			continue // without an identity no earlier counter can be trusted
		}
		old, ok := c.prior[procID{r.pid, r.start}]
		ok = ok && elapsed > 0
		if r.cpuOK && cores > 0 {
			n.cpuStatus = warming
			if ok && old.cpuOK && r.cpu >= old.cpu {
				n.cpu = min(100, float64(r.cpu-old.cpu)/float64(elapsed)/float64(cores)*100)
				n.cpuStatus, warm = measured, true
			}
		}
		if r.ioOK {
			n.ioStatus = warming
			if ok && old.ioOK && r.read >= old.read && r.write >= old.write {
				n.read = float64(r.read-old.read) / elapsed.Seconds()
				n.write = float64(r.write-old.write) / elapsed.Seconds()
				n.ioStatus = measured
			}
		}
	}
	return warm
}

// remember replaces the cache with this pass.
func (c *processStateCache) remember(now time.Time, rows []processReading, nodes []node, jobs []Job) {
	next := make(map[procID]sample, min(len(rows), maxTracked))
	for _, tagged := range [...]bool{true, false} {
		for i := range rows {
			r, n := &rows[i], &nodes[i]
			if r.start == 0 || (n.role != roleNone) != tagged {
				continue
			}
			if len(next) == maxTracked {
				break
			}
			s := sample{cpu: r.cpu, read: r.read, write: r.write, cpuOK: r.cpuOK, ioOK: r.ioOK}
			if n.role == roleExec {
				s.job = jobs[n.job].ID
			}
			next[procID{r.pid, r.start}] = s
		}
	}
	c.at, c.prior = now, next
}

// link resolves parents and returns the rows with every parent before its
// children. A parent that started after its child reused the pid of the real
// one. No edge of a pid cycle can be trusted, so all of them are cut.
func link(rows []processReading, nodes []node, index map[int]int32) []int32 {
	for i := range rows {
		nodes[i].parent = -1
		if p, ok := index[rows[i].ppid]; ok && int(p) != i {
			if rows[p].start == 0 || rows[i].start == 0 || rows[p].start <= rows[i].start {
				nodes[i].parent = p
			}
		}
	}
	order := make([]int32, 0, len(rows))
	walk := make([]int32, len(rows)) // the climb that reached a row, 0 for none
	var path []int32
	for i := range rows {
		id := int32(i) + 1
		at := int32(i)
		for path = path[:0]; at >= 0 && walk[at] == 0; at = nodes[at].parent {
			walk[at] = id
			path = append(path, at)
		}
		for at >= 0 && walk[at] == id {
			at, nodes[at].parent = nodes[at].parent, -1
		}
		for k := len(path) - 1; k >= 0; k-- {
			order = append(order, path[k])
		}
	}
	return order
}

// rank orders rows by CPU, or by memory on a cold pass where no CPU rate exists
// yet. Zero means unavailable, which sorts below a measured zero. The bits of
// non-negative floats sort like their values.
func rank(r *processReading, n *node, warm bool) uint64 {
	switch {
	case warm && n.cpuStatus == measured:
		return math.Float64bits(n.cpu) + 1
	case !warm && r.rssOK:
		return max(r.rss, r.rss+1)
	}
	return 0
}

// topUntagged returns the best untagged rows in rank order. It keeps a heap of
// the limit with the worst row on top instead of sorting every process.
func topUntagged(rows []processReading, nodes []node, limit int) []int32 {
	if limit <= 0 {
		return nil
	}
	better := func(a, b int32) bool {
		if nodes[a].rank != nodes[b].rank {
			return nodes[a].rank > nodes[b].rank
		}
		return rows[a].pid < rows[b].pid
	}
	top := rowHeap{first: func(a, b int32) bool { return better(b, a) }}
	for i := range nodes {
		switch {
		case nodes[i].role != roleNone:
		case len(top.rows) < limit:
			top.push(int32(i))
		case better(int32(i), top.rows[0]):
			top.rows[0] = int32(i)
			top.down()
		}
	}
	slices.SortFunc(top.rows, func(a, b int32) int {
		if better(a, b) {
			return -1
		}
		return 1
	})
	return top.rows
}

// summary stands for folded processes of one role below one shown row.
type summary struct {
	role        role
	owner, ppid int // owner is the pid of the shown row, 0 for none
	count       int
	usage       usage
}

// branch is the folding state of a tagged row.
type branch struct {
	child, next int32            // tagged children, -1 ends the list
	hidden      [roleCount]int32 // folded processes below, plus the row until it is kept
	peak        uint64           // best rank in the subtree
	anchor      bool             // the subtree contains the first row of a tagged group
	keep        bool
	owner       int32             // nearest kept row, or -1
	groups      [roleCount]uint16 // summary number by role, 0 for none
}

// foldTagged fits more than maxRows tagged rows into maxRows. A row is kept only
// after its tagged parent, so each remaining process folds into the summary of
// its nearest kept ancestor and is counted once. The first rows of each group
// come first, then the busiest processes with their ancestors.
func foldTagged(rows []processReading, nodes []node, order []int32) (kept []int32, folded []summary) {
	b := make([]branch, len(rows))
	for i := range b {
		b[i].child, b[i].next, b[i].owner = -1, -1, -1
	}
	parentOf := func(i int32) int32 {
		if p := nodes[i].parent; p >= 0 && nodes[p].role != roleNone {
			return p
		}
		return -1
	}
	top := branch{owner: -1} // stands above the rows without a tagged parent
	above := func(i int32) *branch {
		if p := parentOf(i); p >= 0 {
			return &b[p]
		}
		return &top
	}
	open := rowHeap{first: func(x, y int32) bool {
		switch {
		case b[x].anchor != b[y].anchor:
			return b[x].anchor
		case b[x].peak != b[y].peak:
			return b[x].peak > b[y].peak
		}
		return rows[x].pid < rows[y].pid
	}}
	for _, i := range slices.Backward(order) {
		if nodes[i].role == roleNone {
			continue
		}
		n, p := &b[i], parentOf(i)
		n.hidden[nodes[i].role]++
		n.peak = max(n.peak, nodes[i].rank)
		n.anchor = n.anchor || p < 0 || nodes[p].role != nodes[i].role
		up := above(i)
		for r, count := range n.hidden {
			up.hidden[r] += count
		}
		if p < 0 {
			open.push(i)
			continue
		}
		up.peak, up.anchor = max(up.peak, n.peak), up.anchor || n.anchor
		n.next, up.child = up.child, i
	}

	used := 0 // kept rows plus the summaries that the hidden ones need
	for _, count := range top.hidden {
		if count > 0 {
			used++
		}
	}
	// The try limit keeps a list of rows that do not fit from being drained.
	for tries := 0; tries < 4*maxRows && used < maxRows && len(open.rows) > 0; tries++ {
		i := open.pop()
		up, below := above(i), b[i].hidden
		below[nodes[i].role]--
		need := used + 1
		for r, count := range b[i].hidden {
			if below[r] > 0 {
				need++
			}
			if count > 0 && count == up.hidden[r] {
				need--
			}
		}
		if need > maxRows {
			continue
		}
		used = need
		for r, count := range b[i].hidden {
			up.hidden[r] -= count
		}
		b[i].hidden, b[i].keep = below, true
		for k := b[i].child; k >= 0; k = b[k].next {
			open.push(k)
		}
	}

	kept = make([]int32, 0, maxRows)
	for _, i := range order {
		r := nodes[i].role
		if r == roleNone {
			continue
		}
		p, up := parentOf(i), above(i)
		direct := p < 0 || up.keep
		// A summary of one process takes the same slot as the process.
		if b[i].keep || direct && up.hidden[r] == 1 && b[i].child < 0 {
			b[i].keep, b[i].owner = true, i
			kept = append(kept, i)
			continue
		}
		b[i].owner = up.owner
		holder, owner := &top, 0
		if o := up.owner; o >= 0 {
			holder, owner = &b[o], rows[o].pid
		}
		if holder.groups[r] == 0 {
			ppid := owner
			if owner == 0 {
				ppid = rows[i].ppid
			}
			folded = append(folded, summary{role: r, owner: owner, ppid: ppid})
			holder.groups[r] = uint16(len(folded))
		}
		s := &folded[holder.groups[r]-1]
		if outer := p < 0 || nodes[p].role != r; owner == 0 && outer && s.ppid != rows[i].ppid {
			s.ppid = 0 // the folded subtrees have no common parent
		}
		s.count++
		s.usage.add(&rows[i], &nodes[i])
	}
	return kept, folded
}

// gauge adds up one metric. Its status is the worst one added, so a sum with a
// missing part never reads as fully measured.
type gauge[T int | uint64 | float64] struct {
	sum    T
	known  bool
	status string
}

func (g *gauge[T]) add(v T, status string) {
	if status == measured {
		g.sum += v
		g.known = true
	}
	if g.status == "" || g.status == measured || status == failed {
		g.status = status
	}
}

func (g *gauge[T]) value() *T {
	if !g.known {
		return nil
	}
	return &g.sum
}

// usage holds the metrics of one returned row.
type usage struct {
	cpu, read, write gauge[float64]
	rss              gauge[uint64]
	handles          gauge[int]
}

func (u *usage) add(r *processReading, n *node) {
	u.cpu.add(n.cpu, n.cpuStatus)
	u.read.add(n.read, n.ioStatus)
	u.write.add(n.write, n.ioStatus)
	u.rss.add(r.rss, readStatus(r.rssOK))
	u.handles.add(r.handles, readStatus(r.handlesOK))
}

// process adds the metrics to p, which then points into u.
func (u *usage) process(p Process) Process {
	p.CPU, p.RSS, p.Read, p.Write, p.Handles = u.cpu.value(), u.rss.value(), u.read.value(), u.write.value(), u.handles.value()
	p.Status = ProcessStatus{CPU: u.cpu.status, RSS: u.rss.status, IO: u.read.status, Handles: u.handles.status}
	return p
}

func readStatus(ok bool) string {
	if ok {
		return measured
	}
	return failed
}

// clip returns valid UTF-8 of at most limit bytes without splitting a rune.
func clip(s string, limit int) string {
	if len(s) <= limit && utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	for _, r := range s { // an invalid byte reads as U+FFFD
		if b.Len()+utf8.RuneLen(r) > limit {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

// rowHeap is a binary heap of row indexes. container/heap would allocate for
// every pushed row.
type rowHeap struct {
	rows  []int32
	first func(a, b int32) bool
}

func (h *rowHeap) push(i int32) {
	h.rows = append(h.rows, i)
	for k := len(h.rows) - 1; k > 0; {
		up := (k - 1) / 2
		if !h.first(h.rows[k], h.rows[up]) {
			return
		}
		h.rows[k], h.rows[up] = h.rows[up], h.rows[k]
		k = up
	}
}

func (h *rowHeap) pop() int32 {
	i, last := h.rows[0], len(h.rows)-1
	h.rows[0] = h.rows[last]
	h.rows = h.rows[:last]
	h.down()
	return i
}

// down moves a replaced top row to its place.
func (h *rowHeap) down() {
	for k := 0; ; {
		best := k
		for child := 2*k + 1; child <= 2*k+2 && child < len(h.rows); child++ {
			if h.first(h.rows[child], h.rows[best]) {
				best = child
			}
		}
		if best == k {
			return
		}
		h.rows[k], h.rows[best] = h.rows[best], h.rows[k]
		k = best
	}
}
