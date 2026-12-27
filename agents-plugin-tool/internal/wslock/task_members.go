package wslock

import (
	"runtime"
	"sort"
)

// TaskDomain is one cached attempt's process membership evidence.
//
// On Unix, Identity.PID is the session ID and Identity.Start its leader's start
// time, so the caller can classify members in its own process pass. On Windows,
// Members holds the Job Object's processes.
type TaskDomain struct {
	Attempt  string
	Identity Identity
	// Members maps a Windows PID to its raw creation FILETIME. An empty map is
	// proven empty. Nil means unknown, or not Windows.
	Members map[int]uint64
	// Degraded means that processes may be missing from the evidence.
	Degraded bool
}

// taskMemberReader is implemented by domains that can list their processes
// without fencing or a process table scan. The returned map is the caller's.
type taskMemberReader interface {
	taskMembers() (members map[int]uint64, degraded bool)
}

// TaskDomains reads only cached peers, without refreshing, fencing, or touching
// lock records. A concurrently removed peer may be omitted or degraded.
func TaskDomains(locks []*Lock) []TaskDomain {
	var domains []TaskDomain
	var readers []Domain
	for _, l := range locks {
		if l == nil {
			continue
		}
		l.peersMu.Lock()
		for id, p := range l.peers {
			domains = append(domains, TaskDomain{Attempt: id, Identity: p.identity})
			readers = append(readers, p.domain)
		}
		l.peersMu.Unlock()
	}
	// As in ReadUsage, never hold peersMu across OS queries: each platform
	// guards its own handle lifetime.
	for i := range domains {
		d := &domains[i]
		if r, ok := readers[i].(taskMemberReader); ok {
			d.Members, d.Degraded = r.taskMembers()
		} else {
			d.Degraded = readers[i] == nil || runtime.GOOS == "windows"
		}
		if d.Identity.PID <= 0 || d.Identity.Start == 0 {
			d.Degraded = true
		}
	}
	sort.Slice(domains, func(i, j int) bool { return domains[i].Attempt < domains[j].Attempt })
	return domains
}

// verifiedMembers keeps the listed pids that verify still finds in the domain.
// verify returns a zero start for a pid that has exited or been reused. If it
// fails for any pid the result is incomplete, and nil when nothing is known.
func verifiedMembers(pids []uint32, verify func(pid uint32) (start uint64, err error)) (members map[int]uint64, complete bool) {
	members, complete = make(map[int]uint64, len(pids)), true
	for _, pid := range pids {
		start, err := verify(pid)
		if err != nil {
			complete = false
		} else if start != 0 {
			members[int(pid)] = start
		}
	}
	if !complete && len(members) == 0 {
		return nil, false
	}
	return members, complete
}
