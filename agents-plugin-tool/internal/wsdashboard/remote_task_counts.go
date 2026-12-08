package wsdashboard

import (
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// remoteTaskCounts reads only RAM projections. A nil cache must not use the
// standalone snapshot reader, which can fall back to disk.
func (d *Daemon) remoteTaskCounts(self string) (int, int) {
	return d.remoteTaskCountsWithOwners(self, d.remoteHostedOwners())
}

func (d *Daemon) remoteHostedOwners() map[string]int {
	if d.hostedExecJobs != nil {
		return d.hostedExecJobs()
	}
	return nil
}

func (d *Daemon) remoteTaskCountsWithOwners(self string, owned map[string]int) (int, int) {
	snapshot := func(id string) *wslive.Snapshot {
		if d.snapshots == nil {
			return nil
		}
		return d.snapshots.lastKnown(d.dir, id)
	}
	return remoteProjectedTaskCounts(self, snapshot, d.execDescendantIDs(self), owned)
}

func remoteProjectedTaskCounts(self string, snapshot func(string) *wslive.Snapshot, ids []string, owned map[string]int) (direct, background int) {
	if snap := snapshot(self); snap != nil {
		direct = subagentCounts(self, snap.Agents, sessionLookup{}, time.Time{}).Direct
	}
	// Worker harness counts live on the parent Agent row; subleads can also
	// publish the same tasks in their own Host. Reconcile by session identity
	// after traversal so tree ordering cannot count either representation twice.
	tasks := map[string]int{}
	nativeTasks := map[struct{ parent, id string }]int{}
	seen := map[string]bool{"": true}
	pending := []string{self}
	for _, id := range ids {
		// Closed leaves without a snapshot or a running hosted job cannot
		// contribute. Keep retained snapshots: closed ancestry can still
		// reference tasks or own a late-finishing hosted job.
		if owned[id] > 0 || snapshot(id) != nil {
			pending = append(pending, id)
		}
	}
	for len(pending) > 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if seen[id] {
			continue
		}
		seen[id] = true
		background += max(0, owned[id])
		if snap := snapshot(id); snap != nil {
			bg, mon := taskBadgeCounts(snap)
			tasks[id] = max(tasks[id], bg+mon)
			for _, agent := range snap.Agents {
				if agent.ReplyID != "" {
					if agent.ReplyID != self {
						tasks[agent.ReplyID] = max(tasks[agent.ReplyID], agent.BackgroundTasks)
					}
					pending = append(pending, agent.ReplyID)
				} else {
					key := struct{ parent, id string }{id, agent.ID}
					nativeTasks[key] = max(nativeTasks[key], agent.BackgroundTasks)
				}
			}
		}
	}
	for _, count := range tasks {
		background += count
	}
	for _, count := range nativeTasks {
		background += count
	}
	return
}
