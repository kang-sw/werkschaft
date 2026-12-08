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
	direct, bg := remoteProjectedTaskCounts("lead", func(id string) *wslive.Snapshot { return snaps[id] }, []string{"lead", "child", "tree-only", "child"}, map[string]int{"lead": 1, "child": 3, "deep": 2, "tree-only": 1})
	if direct != 2 || bg != 17 {
		t.Fatalf("direct=%d background=%d", direct, bg)
	}
	d := &Daemon{}
	if a, b := d.remoteTaskCounts("missing"); a != 0 || b != 0 {
		t.Fatalf("nil cache: %d %d", a, b)
	}
}

// These are the shapes published by syncHost and SpawnAgentEvent: an idle
// worker remains StatusDone/Alive with BackgroundTasks on its parent row;
// its own Host is nil or carries only model/exec metadata. Closing the worker
// clears the parent's count even though the row remains retained.
func TestRemoteWorkerBackgroundProjection(t *testing.T) {
	two, one := 2, 1
	for _, tc := range []struct {
		name     string
		rowCount int
		alive    bool
		host     *wslive.Host
		want     int
	}{
		{"idle worker nil host", 1, true, nil, 1},
		{"idle worker model host", 1, true, &wslive.Host{ReportedModel: "model"}, 1},
		{"idle worker exec host", 1, true, &wslive.Host{BgExecCount: 2}, 1},
		{"sublead same tasks", 3, true, &wslive.Host{BackgroundTasks: 3}, 3},
		{"sublead split tasks", 3, true, &wslive.Host{BackgroundTasks: 3, Background: &two, Monitors: &one}, 3},
		{"ended worker retained row", 0, false, &wslive.Host{ReportedModel: "model"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := wslive.Agent{ID: "pi:worker", ReplyID: "worker", AgentKind: wslive.AgentKindPi, Status: wslive.StatusDone, Alive: tc.alive, BackgroundTasks: tc.rowCount}
			snaps := map[string]*wslive.Snapshot{
				"lead":   {Agents: []wslive.Agent{row}},
				"worker": {Host: tc.host},
			}
			// Repeated tree IDs and the duplicated linked row must not add a second
			// copy, even if the subtree snapshot is visited before its parent.
			nodes := []string{"worker", "worker"}
			direct, bg := remoteProjectedTaskCounts("lead", func(id string) *wslive.Snapshot { return snaps[id] }, nodes, nil)
			if direct != 0 || bg != tc.want {
				t.Fatalf("direct=%d background=%d want=%d", direct, bg, tc.want)
			}
		})
	}
}

func TestRemoteWorkerBackgroundClears(t *testing.T) {
	lead := &wslive.Snapshot{Agents: []wslive.Agent{{ID: "pi:worker", ReplyID: "worker", AgentKind: wslive.AgentKindPi, Status: wslive.StatusDone, Alive: true, BackgroundTasks: 1}}}
	lookup := func(id string) *wslive.Snapshot {
		if id == "lead" {
			return lead
		}
		return nil
	}
	if _, bg := remoteProjectedTaskCounts("lead", lookup, nil, nil); bg != 1 {
		t.Fatalf("idle background=%d", bg)
	}
	lead.Agents[0].Alive, lead.Agents[0].BackgroundTasks = false, 0
	if _, bg := remoteProjectedTaskCounts("lead", lookup, nil, nil); bg != 0 {
		t.Fatalf("ended background=%d", bg)
	}
}

func TestRemoteExecJobsChangedWakesDirectory(t *testing.T) {
	var count atomic.Int32
	var elapsed atomic.Int64
	start := time.Now()
	timers := make(chan func(), 16)
	f := remoteFixture(t, nil, func(opts *wsremote.BridgeOptions) {
		// Advance the injected debounce clock when the actor arms its timer.
		// This checks delivery ordering without waiting through real windows.
		opts.Now = func() time.Time { return start.Add(time.Duration(elapsed.Load())) }
		opts.AfterFunc = func(delay time.Duration, fn func()) func() {
			var cancelled atomic.Bool
			timers <- func() {
				if !cancelled.Load() {
					elapsed.Add(int64(delay))
					fn()
				}
			}
			return func() { cancelled.Store(true) }
		}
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
			case fire := <-timers:
				fire()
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
