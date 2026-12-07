package wsdashboard

import (
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// remoteTaskCounts reads only RAM projections. A nil cache must not use the
// standalone snapshot reader, which can fall back to disk.
func (d *Daemon) remoteTaskCounts(self string) (int, int) {
	snapshot := func(id string) *wslive.Snapshot {
		if d.snapshots == nil {
			return nil
		}
		return d.snapshots.lastKnown(d.dir, id)
	}
	var nodes []ExecTreeNode
	if svc := d.execHUD.Load(); svc != nil {
		if tree, ok := (*svc).(interface{ Subtree(string) []ExecTreeNode }); ok {
			nodes = tree.Subtree(self)
		}
	}
	var owned map[string]int
	if d.hostedExecJobs != nil {
		owned = d.hostedExecJobs()
	}
	return remoteProjectedTaskCounts(self, snapshot, nodes, owned)
}

func remoteProjectedTaskCounts(self string, snapshot func(string) *wslive.Snapshot, nodes []ExecTreeNode, owned map[string]int) (direct, background int) {
	if snap := snapshot(self); snap != nil {
		direct = subagentCounts(self, snap.Agents, sessionLookup{}, time.Time{}).Direct
	}
	seen := map[string]bool{"": true}
	pending := []string{self}
	for _, node := range nodes {
		pending = append(pending, node.ID)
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
			background += bg + mon
			for _, agent := range snap.Agents {
				pending = append(pending, agent.ReplyID)
			}
		}
	}
	return
}
