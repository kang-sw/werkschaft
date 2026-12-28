package wsdashboard

import (
	"encoding/json"
	"runtime"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wstasks"
)

// taskHolderHost is what the task manager needs of a HolderHost. Snapshot reads
// memory only, while List may retry durable exit writes. Without the shared
// processes a holder's pid could belong to other sessions too, so a host that
// lacks either method is not used.
type taskHolderHost interface {
	Snapshot() wsholder.Listing
	SharedProcessPIDs() []int
}

// taskJobSource is an optional ComposerExecService capability: a copy of every
// running job's row. The rows hold command lines and must stay in the daemon.
type taskJobSource interface {
	RunningRows() []execjob.HostedJobRow
}

// taskAttribution collects the live identities of hosted work for one process
// pass. It reads memory, and on Windows also the job objects of local locks. It
// never lists processes or asks a remote host. A missing source is reported as
// degraded.
func (d *Daemon) taskAttribution() wstasks.Attribution {
	var tags wstasks.Attribution
	var listing wsholder.Listing
	if host, ok := d.holders.(taskHolderHost); ok {
		listing = host.Snapshot()
		tags.Shared = host.SharedProcessPIDs()
		tags.Agents, tags.Degraded = taskAgents(listing, tags.Shared)
	} else {
		tags.Degraded = true
	}

	var jobs taskJobSource
	if svc := d.composer.svc.Load(); svc != nil {
		jobs, _ = (*svc).(taskJobSource)
	}
	if jobs == nil {
		tags.Degraded = true
		return tags
	}
	rows := jobs.RunningRows()
	var domains []wslock.TaskDomain
	for i := range rows {
		if localLockDomain(&rows[i]) == "" {
			continue
		}
		if svc := d.LockService(); svc != nil {
			if p := svc.LockProjection(); p != nil {
				domains = p.TaskDomains()
			}
		}
		break
	}
	var degraded bool
	tags.Jobs, degraded = taskJobs(runtime.GOOS, rows, listing, tags.Shared, domains)
	tags.Degraded = tags.Degraded || degraded
	return tags
}

// taskAgents returns the private processes of the holders that run agents. A
// child's pid counts only while the child runs: the holder manager keeps the
// pid after an exit, when it may already be reused.
//
// Retained name check: an older daemon wrote the "pi-worker" holder kind into
// the descriptor of a holder that may still be running.
func taskAgents(listing wsholder.Listing, shared []int) (pids []int, degraded bool) {
	degraded = listing.Incomplete
	private := privatePIDs(shared)
	for _, h := range listing.Holders {
		var session struct {
			Kind string `json:"kind"`
		}
		if json.Unmarshal(h.Session, &session) != nil {
			continue
		}
		switch session.Kind {
		case "lead", "agent-worker", "pi-worker": // the kinds that wsagent records
		default:
			continue
		}
		if pid := private(h.PID); pid != 0 {
			pids = append(pids, pid)
		}
		if h.Child == nil {
			degraded = true // detached, so its child is unknown
		} else if pid := private(h.Child.PID); h.Child.State == "running" && pid != 0 && pid != h.PID {
			pids = append(pids, pid)
		}
	}
	return pids, degraded
}

// taskJobs joins the running jobs with their holders and, by exact id, with the
// domains of local locks. A job without a domain is left for the collector to
// report, since only it knows whether the membership can be proven.
func taskJobs(goos string, rows []execjob.HostedJobRow, listing wsholder.Listing, shared []int, domains []wslock.TaskDomain) (jobs []wstasks.Job, degraded bool) {
	children := make(map[string]*wsholder.ChildStatus, len(listing.Holders))
	for i := range listing.Holders {
		children[listing.Holders[i].ID] = listing.Holders[i].Child
	}
	attempts := make(map[string]*wslock.TaskDomain, len(domains))
	for i := range domains {
		attempts[domains[i].Attempt] = &domains[i]
	}
	private := privatePIDs(shared)
	for i := range rows {
		row := &rows[i]
		pid, payload := row.PID, row.PayloadPID
		if child := children[row.HolderID]; child != nil {
			if child.State != "running" {
				pid, payload = 0, 0 // ended before the row did, so the pids may be reused
			} else {
				if child.PID > 0 {
					pid = child.PID
				}
				if child.PayloadPID > 0 {
					payload = child.PayloadPID
				}
			}
		}
		if row.LockProfile != "" || row.ProbeProfile != "" {
			payload = 0 // it runs on another machine
		}
		job := wstasks.Job{ID: row.ID, PID: private(pid), PayloadPID: private(payload)}
		if id := localLockDomain(row); id != "" && attempts[id] != nil {
			domain := attempts[id]
			degraded = degraded || domain.Degraded
			if goos == "windows" {
				job.Members = domain.Members
			} else {
				job.SessionID, job.LeaderStart = domain.Identity.PID, domain.Identity.Start
			}
		}
		jobs = append(jobs, job)
	}
	return jobs, degraded
}

// localLockDomain is the lock attempt of row on this machine, or empty.
func localLockDomain(row *execjob.HostedJobRow) string {
	if row.LockProfile != "" {
		return ""
	}
	return row.LockDomain
}

// privatePIDs returns a filter that turns an unknown or shared pid into zero. A
// shared process also serves other sessions, so it is no job's or agent's root.
func privatePIDs(shared []int) func(pid int) int {
	set := make(map[int]bool, len(shared))
	for _, pid := range shared {
		set[pid] = true
	}
	return func(pid int) int {
		if pid <= 0 || set[pid] {
			return 0
		}
		return pid
	}
}
