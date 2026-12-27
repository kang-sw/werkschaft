package wstasks

import (
	"maps"
	"testing"
)

// roles returns the tag of every row that has one.
func roles(tree *Tree) map[int]string {
	out := map[int]string{}
	for _, p := range tree.Processes {
		if p.Role != "" {
			out[p.PID] = p.Role
		}
	}
	return out
}

func wantRoles(t *testing.T, tree *Tree, attribution string, want map[int]string) {
	t.Helper()
	if got := roles(tree); !maps.Equal(got, want) {
		t.Errorf("roles = %v, want %v", got, want)
	}
	if tree.Attribution != attribution || tree.Status != measured {
		t.Errorf("attribution %q, status %q, want %q, %q", tree.Attribution, tree.Status, attribution, measured)
	}
}

func TestTaskAttributionInheritsNearestTag(t *testing.T) {
	rows := []processReading{
		proc(1, 0), proc(10, 1), proc(11, 10), // daemon and its helper
		proc(20, 1), proc(21, 20), proc(22, 21), // shared holder, agent and its child
		proc(23, 20), proc(24, 23), proc(25, 24), // controller, payload and its child
		proc(90, 1), proc(91, 90),
	}
	for i := range rows {
		if rows[i].pid >= 24 && rows[i].pid <= 25 {
			rows[i].sid = 24
		}
	}
	job := Job{ID: "a", PID: 23, PayloadPID: 24, SessionID: 24, LeaderStart: 24}
	tree := new(processStateCache).build(epoch, 4, 10, rows, Attribution{Shared: []int{20}, Agents: []int{21}, Jobs: []Job{job}})
	checkTree(t, tree, rows)
	wantRoles(t, tree, "complete", map[int]string{
		10: "ws-mcp", 11: "ws-mcp", 20: "ws-mcp", 21: "agent", 22: "agent", 23: "exec", 24: "exec", 25: "exec",
	})
}

func TestTaskAttributionPrecedence(t *testing.T) {
	rows := []processReading{proc(1, 0), proc(10, 1), proc(20, 1), proc(21, 20), proc(30, 20), proc(31, 30)}
	// The controller and the agent live inside the shared holder. Only the
	// payload belongs to the job, although pid 30 is listed as an agent too.
	tree := new(processStateCache).build(epoch, 4, 10, rows, Attribution{
		Shared: []int{20}, Agents: []int{20, 30},
		Jobs: []Job{{ID: "a", PID: 20, PayloadPID: 30, Members: map[int]uint64{30: 30}}, {ID: "b", PID: 10, Members: map[int]uint64{}}},
	})
	wantRoles(t, tree, "complete", map[int]string{10: "ws-mcp", 20: "ws-mcp", 21: "ws-mcp", 30: "exec", 31: "exec"})
}

func TestTaskAttributionSessions(t *testing.T) {
	member := func(pid int, start uint64, sid int) processReading {
		p := proc(pid, 1)
		p.start, p.sid = start, sid
		return p
	}
	leader, reused, hidden := member(40, 400, 40), member(40, 900, 40), member(40, 0, 40)
	job := Job{ID: "a", SessionID: 40, LeaderStart: 400}
	for name, tc := range map[string]struct {
		job         Job
		rows        []processReading
		attribution string
		want        map[int]string
	}{
		// The grandchild's shell has exited, so its parent is now pid 1.
		"reparented":    {job, []processReading{leader, member(42, 420, 40), member(43, 430, 43)}, "complete", map[int]string{40: "exec", 42: "exec"}},
		"absent leader": {job, []processReading{member(42, 420, 40)}, "complete", map[int]string{42: "exec"}},
		"older member":  {job, []processReading{member(42, 399, 40)}, "complete", map[int]string{}},
		"reused leader": {job, []processReading{reused, member(42, 910, 40)}, "degraded", map[int]string{}},
		"hidden leader": {job, []processReading{hidden, member(42, 420, 40)}, "degraded", map[int]string{}},
		"unknown start": {Job{ID: "a", SessionID: 40}, []processReading{leader, member(42, 420, 40)}, "degraded", map[int]string{}},
		"reused payload": {Job{ID: "a", PayloadPID: 43, SessionID: 40, LeaderStart: 400},
			[]processReading{leader, member(43, 430, 43)}, "complete", map[int]string{40: "exec"}},
	} {
		t.Run(name, func(t *testing.T) {
			rows := append([]processReading{proc(1, 0)}, tc.rows...)
			wantRoles(t, new(processStateCache).build(epoch, 4, 0, rows, Attribution{Jobs: []Job{tc.job}}), tc.attribution, tc.want)
		})
	}
}

func TestTaskAttributionConcurrentSessions(t *testing.T) {
	rows := []processReading{proc(1, 0)}
	var jobs []Job
	want := map[int]string{}
	for k := range 20 {
		sid := 100 + 10*k
		jobs = append(jobs, Job{ID: string(rune('a' + k)), SessionID: sid, LeaderStart: uint64(sid)})
		for pid := sid; pid < sid+3; pid++ {
			p := proc(pid, 1)
			p.sid = sid
			rows, want[pid] = append(rows, p), "exec"
		}
	}
	wantRoles(t, new(processStateCache).build(epoch, 4, 0, rows, Attribution{Jobs: jobs}), "complete", want)
}

func TestTaskAttributionWindowsMembers(t *testing.T) {
	rows := []processReading{proc(1, 0), proc(50, 999), proc(51, 999), proc(52, 50), proc(53, 999), proc(54, 999)}
	members := map[int]uint64{50: 50, 51: 5, 77: 77} // 51 was reused, 77 has ended
	job := Job{ID: "a", PayloadPID: 53, Members: members}
	wantRoles(t, new(processStateCache).build(epoch, 4, 0, rows, Attribution{Jobs: []Job{job}}), "complete", map[int]string{50: "exec", 52: "exec"})

	members[54] = 0 // a member whose identity could not be read
	wantRoles(t, new(processStateCache).build(epoch, 4, 0, rows, Attribution{Jobs: []Job{job}}), "degraded", map[int]string{50: "exec", 52: "exec"})
}

func TestTaskAttributionWithoutDomain(t *testing.T) {
	var c processStateCache
	tags := Attribution{Jobs: []Job{{ID: "a", PID: 60}}}
	first := []processReading{proc(1, 0), proc(60, 1), proc(61, 60), proc(62, 61)}
	wantRoles(t, c.build(epoch, 4, 0, first, tags), "degraded", map[int]string{60: "exec", 61: "exec", 62: "exec"})

	// The shell 61 is gone. 62 was seen before, 63 was reparented unseen, and
	// 60 now names another process.
	later := []processReading{proc(1, 0), proc(60, 1), proc(62, 1), proc(63, 1), proc(64, 62)}
	later[1].start = 600
	want := map[int]string{62: "exec", 64: "exec"}
	wantRoles(t, c.build(epoch.Add(second), 4, 0, later, tags), "degraded", want)
	wantRoles(t, c.build(epoch.Add(2*second), 4, 0, later, tags), "degraded", want)

	reused := []processReading{proc(1, 0), proc(62, 1), proc(64, 1)}
	reused[1].start = 620
	wantRoles(t, c.build(epoch.Add(3*second), 4, 0, reused, tags), "degraded", map[int]string{64: "exec"})
	wantRoles(t, c.build(epoch.Add(4*second), 4, 0, reused, Attribution{}), "complete", map[int]string{})
}

func TestTaskAttributionMissingHook(t *testing.T) {
	rows := []processReading{proc(10, 0), proc(11, 10)}
	wantRoles(t, new(processStateCache).build(epoch, 4, 10, rows, Attribution{Degraded: true}), "degraded", map[int]string{10: "ws-mcp", 11: "ws-mcp"})
}

func TestTaskAttributionUnprovenParent(t *testing.T) {
	// 11 may be the child of an ended process whose pid the daemon reused, and
	// 12 is older than the daemon, so it certainly is.
	rows := []processReading{proc(10, 0), proc(11, 10), proc(12, 10)}
	rows[1].start, rows[2].start = 0, 5
	tree := new(processStateCache).build(epoch, 4, 10, rows, Attribution{})
	wantRoles(t, tree, "degraded", map[int]string{10: "ws-mcp"})
	for _, p := range tree.Processes[1:] {
		if !p.Root || p.PPID != 10 {
			t.Errorf("row %d: root %v, ppid %d, want a root that keeps ppid 10", p.PID, p.Root, p.PPID)
		}
	}
}
