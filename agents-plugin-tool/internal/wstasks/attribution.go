package wstasks

// role is a row's attribution. Each value above roleNone is a tag.
type role uint8

const (
	roleNone role = iota
	roleDaemon
	roleAgent
	roleExec
	roleCount
)

var roleNames = [roleCount]string{"", "ws-mcp", "agent", "exec"}

// procID names one process for its whole life. A pid alone can be reused.
type procID struct {
	pid   int
	start uint64
}

// jobRoots remembers which processes a job's pids named when first seen, so a
// reused pid cannot join a job that is still active.
type jobRoots struct {
	controller, payload procID
}

// attribute tags every row and reports whether membership evidence was missing.
// It needs links and prior samples, and order must list parents before children.
//
// Direct identities come first: shared processes, then job roots, then agents.
// Rows without one use domain membership, then membership seen in an earlier
// pass, then the nearest tagged ancestor.
func (c *processStateCache) attribute(rows []processReading, nodes []node, index map[int]int32, order []int32, daemonPID int, tags Attribution) (degraded bool) {
	degraded = tags.Degraded
	mark := func(pid int, r role) {
		if i, ok := index[pid]; ok && nodes[i].role == roleNone {
			nodes[i].role = r
		}
	}
	mark(daemonPID, roleDaemon)
	for _, pid := range tags.Shared {
		mark(pid, roleDaemon)
	}

	active := make(map[string]int32, len(tags.Jobs))
	sessions := make(map[int]int32, len(tags.Jobs))
	roots := make(map[string]jobRoots, len(tags.Jobs))
	for j := range tags.Jobs {
		job, ordinal := &tags.Jobs[j], int32(j)
		session := provenSession(job, rows, index)
		if session {
			sessions[job.SessionID] = ordinal
		}
		// Without a lock domain, a descendant that was reparented before we
		// saw it has no provable link.
		if !session && job.Members == nil {
			degraded = true
		}
		known := c.roots[job.ID]
		claim := func(pid int, first *procID, belongs func(*processReading) bool) {
			i, ok := index[pid]
			if !ok {
				return
			}
			r := &rows[i]
			if first.pid == pid && first.start != 0 && first.start != r.start {
				return // the pid was reused
			}
			if !belongs(r) {
				return
			}
			*first = procID{pid, r.start}
			// A shared process serves other sessions too, so no job owns it.
			if nodes[i].role != roleDaemon {
				nodes[i].role, nodes[i].job = roleExec, ordinal
			}
		}
		claim(job.PID, &known.controller, func(*processReading) bool { return true })
		claim(job.PayloadPID, &known.payload, func(r *processReading) bool {
			switch {
			case job.Members != nil:
				return r.start != 0 && job.Members[r.pid] == r.start
			case session:
				return inSession(r, job)
			}
			return true
		})
		if job.ID != "" {
			active[job.ID], roots[job.ID] = ordinal, known
		}
	}
	c.roots = roots
	for _, pid := range tags.Agents {
		mark(pid, roleAgent)
	}

	join := func(i, job int32) {
		if nodes[i].role == roleNone {
			nodes[i].role, nodes[i].job = roleExec, job
		}
	}
	for j := range tags.Jobs {
		for pid, start := range tags.Jobs[j].Members {
			i, ok := index[pid]
			switch {
			case !ok:
			case start == 0 || rows[i].start == 0:
				degraded = true
			case rows[i].start == start:
				join(i, int32(j))
			}
		}
	}
	for i := range nodes {
		if nodes[i].role != roleNone {
			continue
		}
		if sid := rows[i].sid; sid > 0 {
			if j, ok := sessions[sid]; ok && inSession(&rows[i], &tags.Jobs[j]) {
				join(int32(i), j)
				continue
			}
		}
		if seen := c.prior[procID{rows[i].pid, rows[i].start}].job; seen != "" {
			if j, ok := active[seen]; ok {
				join(int32(i), j)
			}
		}
	}

	for _, i := range order {
		n := &nodes[i]
		if n.role != roleNone || n.parent < 0 || nodes[n.parent].role == roleNone {
			continue
		}
		// Windows keeps the pid of an ended parent, which one of our own
		// processes may have reused. Without both start times that cannot be
		// ruled out, so the row stays out of the tagged subtree.
		if rows[i].start == 0 || rows[n.parent].start == 0 {
			n.parent, degraded = -1, true
			continue
		}
		n.role, n.job = nodes[n.parent].role, nodes[n.parent].job
	}
	return degraded
}

// provenSession reports whether job's session id still names its own session.
// The kernel does not reuse the id while a member lives, so an absent leader is
// fine. A leader with another start time means the id now names another session.
func provenSession(job *Job, rows []processReading, index map[int]int32) bool {
	if job.SessionID <= 0 || job.LeaderStart == 0 {
		return false
	}
	i, ok := index[job.SessionID]
	return !ok || rows[i].start == job.LeaderStart
}

// inSession checks a row against a proven session. No member predates its leader.
func inSession(r *processReading, job *Job) bool {
	return r.sid == job.SessionID && (r.start == 0 || r.start >= job.LeaderStart)
}
