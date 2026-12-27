package wstasks

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

const second = time.Second

var epoch = time.UnixMilli(1_800_000_000_000)

// proc is a fully measured process whose start time equals its pid.
func proc(pid, ppid int) processReading {
	return processReading{
		pid: pid, ppid: ppid, start: uint64(pid), name: "p", state: "running",
		cpuOK: true, rssOK: true, ioOK: true, handlesOK: true,
	}
}

func rowOf(t *testing.T, tree *Tree, pid int) Process {
	t.Helper()
	for _, p := range tree.Processes {
		if p.PID == pid {
			return p
		}
	}
	t.Fatalf("no row for pid %d", pid)
	return Process{}
}

func pids(tree *Tree) (out []int) {
	for _, p := range tree.Processes {
		out = append(out, p.PID)
	}
	return out
}

func summaries(tree *Tree) (out []Process) {
	for _, p := range tree.Processes {
		if p.Summary {
			out = append(out, p)
		}
	}
	return out
}

// checkTree verifies what must hold for every tree over rows.
func checkTree(t *testing.T, tree *Tree, rows []processReading) {
	t.Helper()
	real := map[int]processReading{}
	for _, r := range rows {
		real[r.pid] = r
	}
	if len(tree.Processes) > maxRows || tree.Total != len(real) {
		t.Errorf("%d rows, total %d, want at most %d and %d", len(tree.Processes), tree.Total, maxRows, len(real))
	}
	listed := map[int]Process{}
	individual := 0
	for _, p := range tree.Processes {
		if _, dup := listed[p.PID]; dup {
			t.Errorf("pid %d is listed twice", p.PID)
		}
		listed[p.PID] = p
		if p.Summary {
			if p.PID >= 0 || p.ChildCount <= 0 || p.Role == "" {
				t.Errorf("bad summary %+v", p)
			}
			continue
		}
		individual++
		if r, ok := real[p.PID]; !ok || p.PPID != r.ppid || p.ChildCount != 0 {
			t.Errorf("bad row %+v", p)
		}
	}
	if tree.Truncated != (individual < len(real)) {
		t.Errorf("truncated = %v with %d of %d rows", tree.Truncated, individual, len(real))
	}
	for _, p := range tree.Processes {
		if _, ok := listed[p.PPID]; !ok && !p.Root {
			t.Errorf("row %d has no listed parent %d and is no root", p.PID, p.PPID)
		}
	}
}

// load gives a process metrics that grow with its pid. Over one second on one
// core, every rate converts back to an exact integer.
func load(p processReading) processReading {
	p.cpu = time.Duration(p.pid) * 10 * time.Microsecond
	p.rss, p.read, p.write, p.handles = uint64(p.pid)*4096, uint64(p.pid)*3, uint64(p.pid)*5, p.pid%7
	return p
}

// warmTree builds rows after a pass one second earlier with zero counters.
func warmTree(rows []processReading, daemonPID int, tags Attribution) *Tree {
	var c processStateCache
	before := slices.Clone(rows)
	for i := range before {
		before[i].cpu, before[i].read, before[i].write = 0, 0, 0
	}
	c.build(epoch, 1, daemonPID, before, tags)
	return c.build(epoch.Add(second), 1, daemonPID, rows, tags)
}

// checkTaggedSums compares the totals of all tagged rows with tagged.
func checkTaggedSums(t *testing.T, tree *Tree, tagged []processReading) {
	t.Helper()
	type totals struct {
		count, handles   int
		rss, read, write uint64
		cpu              time.Duration
	}
	var got, want totals
	for _, r := range tagged {
		want = totals{want.count + 1, want.handles + r.handles, want.rss + r.rss, want.read + r.read, want.write + r.write, want.cpu + r.cpu}
	}
	for _, p := range tree.Processes {
		if p.Role == "" {
			continue
		}
		if p.Status != (ProcessStatus{measured, measured, measured, measured}) {
			t.Fatalf("row %d status %+v", p.PID, p.Status)
		}
		got.count += max(1, p.ChildCount)
		got.handles += *p.Handles
		got.rss += *p.RSS
		got.read += uint64(*p.Read + 0.5)
		got.write += uint64(*p.Write + 0.5)
		got.cpu += time.Duration(*p.CPU*float64(second)/100/1000+0.5) * 1000
	}
	if got != want {
		t.Errorf("tagged totals %+v, want %+v", got, want)
	}
}

func TestTaskTreeRates(t *testing.T) {
	var c processStateCache
	cold := proc(5, 0)
	cold.cpu, cold.read, cold.write = second, 1000, 2000
	p := rowOf(t, c.build(epoch, 4, 0, []processReading{cold}, Attribution{}), 5)
	if p.CPU != nil || p.Read != nil || p.Write != nil || p.RSS == nil || *p.RSS != 0 ||
		p.Status != (ProcessStatus{CPU: warming, RSS: measured, IO: warming, Handles: measured}) {
		t.Errorf("cold row %+v", p)
	}

	next := cold
	next.cpu, next.read = 3*second, 5000
	tree := c.build(epoch.Add(2*second), 4, 0, []processReading{next}, Attribution{})
	p = rowOf(t, tree, 5)
	if p.CPU == nil || *p.CPU != 25 || p.Read == nil || *p.Read != 2000 || p.Write == nil || *p.Write != 0 {
		t.Errorf("warm row %+v", p)
	}

	// No time has passed, so there is no rate.
	p = rowOf(t, c.build(epoch.Add(2*second), 4, 0, []processReading{next}, Attribution{}), 5)
	if p.CPU != nil || p.Status.CPU != warming || p.Status.IO != warming {
		t.Errorf("row without an interval %+v", p)
	}

	// The CPU counter went back. I/O is unaffected, and the next pass recovers.
	back := next
	back.cpu = second
	p = rowOf(t, c.build(epoch.Add(3*second), 4, 0, []processReading{back}, Attribution{}), 5)
	if p.CPU != nil || p.Status.CPU != warming || p.Read == nil || *p.Read != 0 {
		t.Errorf("row after a rollback %+v", p)
	}
	p = rowOf(t, c.build(epoch.Add(4*second), 4, 0, []processReading{back}, Attribution{}), 5)
	if p.CPU == nil || *p.CPU != 0 {
		t.Errorf("row after recovery %+v", p)
	}

	if got := rowOf(t, tree, 5); *got.CPU != 25 || *got.Read != 2000 {
		t.Errorf("a later pass changed an earlier tree: %+v", got)
	}
}

func TestTaskTreePIDReuse(t *testing.T) {
	var c processStateCache
	old, reused, unknown := proc(5, 0), proc(5, 0), proc(5, 0)
	reused.start, reused.cpu, reused.read = 6, second, 1000
	unknown.start = 0
	c.build(epoch, 1, 0, []processReading{old}, Attribution{})
	p := rowOf(t, c.build(epoch.Add(second), 1, 0, []processReading{reused}, Attribution{}), 5)
	if p.CPU != nil || p.Read != nil || p.Status.CPU != warming || p.Status.IO != warming {
		t.Errorf("reused pid %+v", p)
	}
	for i := range 2 {
		p = rowOf(t, c.build(epoch.Add(time.Duration(i+2)*second), 1, 0, []processReading{unknown}, Attribution{}), 5)
		if p.CPU != nil || p.Status.CPU != failed || p.Status.IO != failed || p.Status.RSS != measured {
			t.Errorf("pass %d without a start time: %+v", i, p)
		}
	}
	// The first pass's identity is long gone and must not seed a rate.
	p = rowOf(t, c.build(epoch.Add(5*second), 1, 0, []processReading{old}, Attribution{}), 5)
	if p.CPU != nil || p.Status.CPU != warming {
		t.Errorf("identity from an older pass %+v", p)
	}
}

func TestTaskTreePartialMetrics(t *testing.T) {
	hidden := processReading{pid: 5, ppid: 1, start: 5, name: "root"}
	half := proc(6, 1)
	half.ioOK, half.handlesOK = false, false
	rows := []processReading{proc(1, 0), hidden, half}
	tree := warmTree(rows, 0, Attribution{})
	checkTree(t, tree, rows)
	p := rowOf(t, tree, 5)
	if p.CPU != nil || p.RSS != nil || p.Read != nil || p.Write != nil || p.Handles != nil ||
		p.Status != (ProcessStatus{failed, failed, failed, failed}) {
		t.Errorf("hidden row %+v", p)
	}
	p = rowOf(t, tree, 6)
	if p.CPU == nil || p.RSS == nil || p.Read != nil || p.Write != nil || p.Handles != nil ||
		p.Status != (ProcessStatus{CPU: measured, RSS: measured, IO: failed, Handles: failed}) {
		t.Errorf("partial row %+v", p)
	}
	if got, want := pids(tree), []int{1, 6, 5}; !slices.Equal(got, want) {
		t.Errorf("order %v, want measured zeros before the null: %v", got, want)
	}
	b, err := json.Marshal(rowOf(t, tree, 5))
	if err != nil || !strings.Contains(string(b), `"cpu_pct":null`) || !strings.Contains(string(b), `"handles":null`) {
		t.Errorf("json %s, %v", b, err)
	}
}

func TestTaskTreeOrder(t *testing.T) {
	set := func(pid int, cpu time.Duration, rss uint64) processReading {
		p := proc(pid, 0)
		p.cpu, p.rss = cpu, rss
		return p
	}
	rows := []processReading{set(9, 0, 50), set(4, 0, 50), set(3, 200*time.Millisecond, 0), set(2, 100*time.Millisecond, 900), set(8, 0, 70), set(1, 0, 0)}
	rows[4].cpuOK = false
	rows[5].rssOK = false
	cold := new(processStateCache).build(epoch, 1, 0, rows, Attribution{})
	if got, want := pids(cold), []int{2, 8, 4, 9, 3, 1}; !slices.Equal(got, want) {
		t.Errorf("cold order %v, want memory then pid, null last: %v", got, want)
	}
	if got, want := pids(warmTree(rows, 0, Attribution{})), []int{3, 2, 1, 4, 9, 8}; !slices.Equal(got, want) {
		t.Errorf("warm order %v, want CPU then pid, null last: %v", got, want)
	}
}

func TestTaskTreeParents(t *testing.T) {
	// 20 and 21 name each other, 22 hangs below them, 30 names itself, 40 has
	// lost its parent, and 50 is older than the process that now has pid 60.
	rows := []processReading{proc(0, 0), proc(1, 0), proc(20, 21), proc(21, 20), proc(22, 21), proc(30, 30), proc(40, 999), proc(50, 60), proc(60, 1)}
	rows[2].start, rows[3].start = 0, 0
	rows[0].start = 0
	tree := new(processStateCache).build(epoch, 1, 0, rows, Attribution{})
	checkTree(t, tree, rows)
	for pid, root := range map[int]bool{0: true, 1: true, 20: true, 21: true, 22: false, 30: true, 40: true, 50: true, 60: false} {
		if p := rowOf(t, tree, pid); p.Root != root {
			t.Errorf("pid %d: root = %v, want %v", pid, p.Root, root)
		}
	}
}

func TestTaskTreeText(t *testing.T) {
	p := proc(5, 0)
	p.name, p.state = strings.Repeat("가", 100), "bad\xff"+strings.Repeat("x", 100)
	got := rowOf(t, new(processStateCache).build(epoch, 1, 0, []processReading{p}, Attribution{}), 5)
	if got.Name != strings.Repeat("가", maxNameBytes/3) {
		t.Errorf("name %q", got.Name)
	}
	if len(got.State) != maxStateBytes || !utf8.ValidString(got.State) || !strings.HasPrefix(got.State, "bad\uFFFDx") {
		t.Errorf("state %q", got.State)
	}
}

func TestTaskTreeListing(t *testing.T) {
	first, again := proc(5, 0), proc(5, 0)
	again.name = "again"
	rows := []processReading{proc(-3, 0), first, again, proc(6, 5)}
	tree := new(processStateCache).build(epoch, 1, 0, rows, Attribution{})
	if tree.Total != 2 || tree.Truncated || !slices.Equal(pids(tree), []int{5, 6}) || rowOf(t, tree, 5).Name != "p" || rowOf(t, tree, 6).Root {
		t.Errorf("tree %+v", tree)
	}
	tree = new(processStateCache).build(epoch, 1, 0, nil, Attribution{})
	if b, err := json.Marshal(tree); err != nil || !strings.Contains(string(b), `"processes":[]`) || tree.TS != epoch.UnixMilli() {
		t.Errorf("empty tree %s, %v", b, err)
	}
}

func TestTaskTreeCap(t *testing.T) {
	for _, tc := range []struct {
		children, others        int
		rows, untagged, folded_ int
	}{
		{children: 198, others: 1, rows: 200, untagged: 1},
		{children: 198, others: 50, rows: 200, untagged: 1},
		{children: 199, others: 0, rows: 200},
		{children: 199, others: 50, rows: 200},
		{children: 200, others: 50, rows: 200, folded_: 2},
		{children: 900, others: 50, rows: 200, folded_: 702},
	} {
		tagged := []processReading{load(proc(1000, 1))}
		for i := range tc.children {
			tagged = append(tagged, load(proc(1001+i, 1000)))
		}
		rows := slices.Clone(tagged)
		for i := range tc.others {
			rows = append(rows, load(proc(5000+i, 1)))
		}
		tree := warmTree(rows, 1000, Attribution{})
		checkTree(t, tree, rows)
		checkTaggedSums(t, tree, tagged)
		untagged, folded := 0, 0
		for _, p := range tree.Processes {
			if p.Role == "" {
				untagged++
			}
			folded += p.ChildCount
		}
		if len(tree.Processes) != tc.rows || untagged != tc.untagged || folded != tc.folded_ {
			t.Errorf("%d children: %d rows, %d untagged, %d folded, want %+v", tc.children, len(tree.Processes), untagged, folded, tc)
		}
		for _, s := range summaries(tree) {
			if s.PPID != 1000 || s.Root || s.Role != "ws-mcp" {
				t.Errorf("%d children: summary %+v", tc.children, s)
			}
		}
	}
}

// deepFixture has 5,000 processes. A daemon, a shared holder, agents and jobs
// own deep subtrees with 2,000 processes in total.
func deepFixture() (rows, tagged []processReading, tags Attribution) {
	add := func(p processReading) { tagged = append(tagged, load(p)) }
	add(proc(100, 1))
	add(proc(200, 1))
	tags.Shared = []int{200}
	for k := range 9 {
		root := 1000 * (k + 1)
		add(proc(root, 200))
		if k%3 == 0 {
			tags.Agents = append(tags.Agents, root)
		} else {
			tags.Jobs = append(tags.Jobs, Job{ID: string(rune('a' + k)), PID: root, Members: map[int]uint64{}})
		}
		for i := 1; i < 222; i++ {
			add(proc(root+i, root+(i-1)/3))
		}
	}
	rows = append(slices.Clone(tagged), proc(1, 0))
	for i := 0; len(rows) < 5000; i++ {
		rows = append(rows, load(proc(20000+i, 1)))
	}
	return rows, tagged, tags
}

func TestTaskTreeFoldsSubtrees(t *testing.T) {
	rows, tagged, tags := deepFixture()
	if len(tagged) != 2000 || len(rows) != 5000 {
		t.Fatalf("fixture has %d of %d tagged", len(tagged), len(rows))
	}
	tree := warmTree(rows, 100, tags)
	checkTree(t, tree, rows)
	checkTaggedSums(t, tree, tagged)
	if len(tree.Processes) < maxRows-3 || !tree.Truncated || tree.Total != 5000 || tree.Attribution != "complete" {
		t.Errorf("%d rows, total %d, truncated %v, %s", len(tree.Processes), tree.Total, tree.Truncated, tree.Attribution)
	}
	counts := map[string]int{}
	for _, p := range tree.Processes {
		counts[p.Role] += max(1, p.ChildCount)
		if p.Root != (p.PID == 100 || p.PID == 200) {
			t.Errorf("row %d: root = %v", p.PID, p.Root)
		}
		// Every subtree here has one role below its first row.
		if p.Summary && rowOf(t, tree, p.PPID).Role != p.Role {
			t.Errorf("summary %+v is below another role", p)
		}
	}
	if counts[""] != 0 || counts["ws-mcp"] != 2 || counts["agent"] != 3*222 || counts["exec"] != 6*222 {
		t.Errorf("processes by role %v", counts)
	}
	for k := range 9 {
		rowOf(t, tree, 1000*(k+1))
	}
	rowOf(t, tree, 9221) // the busiest tagged process, four levels deep

	slices.Reverse(rows)
	if again := warmTree(rows, 100, tags); !reflect.DeepEqual(byPID(again), byPID(tree)) {
		t.Error("the selection depends on the listing order")
	}
}

// byPID leaves out the CPU sums, whose last bits depend on the adding order.
func byPID(tree *Tree) map[int]Process {
	out := map[int]Process{}
	for _, p := range tree.Processes {
		if p.Summary {
			p.CPU = nil
		}
		out[p.PID] = p
	}
	return out
}

func TestTaskTreeFoldsManyRoots(t *testing.T) {
	var rows []processReading
	var tags Attribution
	for i := range 300 {
		agent, child := load(proc(1000+2*i, 1)), load(proc(1001+2*i, 1000+2*i))
		rows = append(rows, agent, child)
		tags.Agents = append(tags.Agents, agent.pid)
	}
	tree := warmTree(rows, 0, tags)
	checkTree(t, tree, rows)
	checkTaggedSums(t, tree, rows)
	folded := 0
	for _, s := range summaries(tree) {
		if s.Root {
			folded += s.ChildCount
			if s.PPID != 1 {
				t.Errorf("summary %+v lost the common parent", s)
			}
		}
	}
	if folded == 0 {
		t.Error("no summary for the folded roots")
	}
}

func TestTaskTreeSummaryStatus(t *testing.T) {
	rows := []processReading{load(proc(1000, 1))}
	for i := range 300 {
		p := load(proc(1001+i, 1000))
		p.ioOK = false
		p.rssOK = i != 0 // the least busy child, so it is folded
		rows = append(rows, p)
	}
	got := summaries(warmTree(rows, 1000, Attribution{}))
	if len(got) != 1 {
		t.Fatalf("summaries %+v", got)
	}
	s := got[0]
	if s.Status != (ProcessStatus{CPU: measured, RSS: failed, IO: failed, Handles: measured}) {
		t.Errorf("status %+v", s.Status)
	}
	var known uint64
	for pid := 1002; pid < 1001+s.ChildCount; pid++ {
		known += uint64(pid) * 4096
	}
	if s.Read != nil || s.Write != nil || s.RSS == nil || *s.RSS != known {
		t.Errorf("summary %+v, want no I/O and %d known bytes", s, known)
	}
}

func TestTaskTreeTopUntagged(t *testing.T) {
	var rows []processReading
	for i := range 5000 {
		rows = append(rows, load(proc(1+(i*7919)%5000, 0)))
	}
	tree := warmTree(rows, 0, Attribution{})
	checkTree(t, tree, rows)
	want := make([]int, maxRows)
	for i := range want {
		want[i] = 5000 - i
	}
	if got := pids(tree); !slices.Equal(got, want) {
		t.Errorf("selected %v", got)
	}
}

func TestTaskTreeCacheBound(t *testing.T) {
	var c processStateCache
	rows := make([]processReading, 0, maxTracked+100)
	for pid := 1; pid <= maxTracked+100; pid++ {
		rows = append(rows, proc(pid, 0))
	}
	last := maxTracked + 100
	c.build(epoch, 1, last, rows, Attribution{})
	if _, ok := c.prior[procID{last, uint64(last)}]; len(c.prior) != maxTracked || !ok {
		t.Errorf("%d entries, tagged process kept: %v", len(c.prior), ok)
	}
	c.build(epoch.Add(second), 1, 0, rows[:5000], Attribution{})
	if len(c.prior) != 5000 {
		t.Errorf("%d entries after churn, want only the last pass", len(c.prior))
	}
	for _, p := range c.build(epoch.Add(2*second), 1, 0, rows[:5000], Attribution{}).Processes {
		if p.Status.CPU != measured {
			t.Fatalf("row %d is %s", p.PID, p.Status.CPU)
		}
	}
}
