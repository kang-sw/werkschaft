package wsdashboard

import (
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRemoteProjectedTaskCounts(t *testing.T) {
	n := 2
	snaps := map[string]*wslive.Snapshot{
		"lead": {Usage: &wslive.Usage{Background: &n, Monitors: &n}, Agents: []wslive.Agent{
			{ID: "child", ReplyID: "child", Status: wslive.StatusRunning},
			{ID: "deep", ParentID: "child", ReplyID: "deep", Status: wslive.StatusRunning},
			{ID: "done", Status: wslive.StatusDone},
			{ID: "held", Holding: true},
		}},
		"child":     {Usage: &wslive.Usage{Background: &n}, Agents: []wslive.Agent{{ReplyID: "lead"}, {ReplyID: "deep"}}},
		"deep":      {Usage: &wslive.Usage{Monitors: &n}},
		"tree-only": {Usage: &wslive.Usage{Background: &n}},
	}
	direct, bg := remoteProjectedTaskCounts("lead", func(id string) *wslive.Snapshot { return snaps[id] }, []ExecTreeNode{{ID: "lead"}, {ID: "child"}, {ID: "tree-only"}, {ID: "child"}}, map[string]int{"lead": 1, "child": 3, "deep": 2, "tree-only": 1})
	if direct != 2 || bg != 17 {
		t.Fatalf("direct=%d background=%d", direct, bg)
	}
	d := &Daemon{}
	if a, b := d.remoteTaskCounts("missing"); a != 0 || b != 0 {
		t.Fatalf("nil cache: %d %d", a, b)
	}
}

func TestRemoteExecJobsChangedWakesDirectory(t *testing.T) {
	var count atomic.Int32
	f := remoteFixture(t, nil, func(opts *wsremote.BridgeOptions) {
		d := opts.Directory.(remoteSessionDirectory).d
		s, _ := d.index.Session("session")
		s.Hosted, s.Live = true, true
		remotePutSession(d, s)
		d.snapshots = &SnapshotCache{load: func(string) (parsedSnapshot, error) { panic("remote task count read disk") }}
		d.hostedExecJobs = func() map[string]int { return map[string]int{"session": int(count.Load())} }
	})
	out, detach := f.bridge.LocalTransport().Attach("count-test")
	defer detach()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 5*time.Second)))
	defer timer.Stop()
	for _, want := range []int32{1, 0} {
		count.Store(want)
		f.d.ExecJobsChanged()
		found := false
		for !found {
			select {
			case raw := <-out:
				var delta wsremote.DirectoryDeltaEnvelope
				if json.Unmarshal(raw, &delta) != nil || delta.Type != "directory_delta" {
					continue
				}
				for _, e := range delta.Upsert {
					if e.SessionReplyID == "session" && e.BackgroundTaskCount == int(want) {
						found = true
					}
				}
			case <-timer.C:
				t.Fatal("exec count directory wake was not delivered")
			}
		}
	}
}
