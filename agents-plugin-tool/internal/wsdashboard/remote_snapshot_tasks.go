package wsdashboard

import "github.com/kang-sw/devenv/internal/wslive"

// remoteSnapshotTasksChanged compares only inputs used by the remote task
// rollup. Heartbeats, output and model/progress metadata need no directory scan.
func remoteSnapshotTasksChanged(before, after *wslive.Snapshot) bool {
	if before == nil {
		before = &wslive.Snapshot{}
	}
	if after == nil {
		after = &wslive.Snapshot{}
	}
	bgBefore, monBefore := taskBadgeCounts(before)
	bgAfter, monAfter := taskBadgeCounts(after)
	if bgBefore != bgAfter || monBefore != monAfter || len(before.Agents) != len(after.Agents) {
		return true
	}
	for i, a := range before.Agents {
		b := after.Agents[i]
		if a.ID != b.ID || a.ParentID != b.ParentID || a.ReplyID != b.ReplyID ||
			a.BackgroundTasks != b.BackgroundTasks || activeChild(a) != activeChild(b) {
			return true
		}
	}
	return false
}
