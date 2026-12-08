package wsdashboard

import (
	"fmt"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type hotfixDirectory struct {
	wsremote.SessionDirectoryProvider
	calls atomic.Int32
}

func (p *hotfixDirectory) ListSessions() []wsremote.SessionDirectoryEntry {
	p.calls.Add(1)
	return p.SessionDirectoryProvider.ListSessions()
}

func TestRemoteSnapshotDirectoryInputs(t *testing.T) {
	one, two := 1, 2
	a := &wslive.Snapshot{Usage: &wslive.Usage{Background: &one},
		Agents: []wslive.Agent{{ID: "child", ReplyID: "worker", Status: wslive.StatusRunning}}}
	b := *a
	b.UpdatedAt++
	b.Lead.Phase = wslive.PhaseThinking // turn comparison belongs to Bridge
	if remoteSnapshotTasksChanged(a, &b) {
		t.Fatal("heartbeat/turn-only update changed task inputs")
	}
	b.Usage = &wslive.Usage{Background: &two}
	if !remoteSnapshotTasksChanged(a, &b) {
		t.Fatal("background-only update lost")
	}
	b = *a
	b.Agents = []wslive.Agent{{ID: "child", ReplyID: "worker", Status: wslive.StatusDone, Holding: true}}
	if remoteSnapshotTasksChanged(a, &b) {
		t.Fatal("held child must retain the same active count")
	}
	b.Agents[0].Holding = false
	if !remoteSnapshotTasksChanged(a, &b) {
		t.Fatal("active child count change lost")
	}
}

func TestRemotePublishSuppressesUnchangedDirectoryAndPropagatesTasks(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	register(t, dir, "session", project, time.Now())
	d := startIndexedDaemon(t, dir, newPageFake(), time.Hour, func(o *DaemonOptions) { o.noGitBadge = true })
	wstestutil.Wait(t, "indexed remote session", func() (bool, string) {
		_, ok := d.Index().Session("session")
		return d.Index().Loaded() && ok, "session not indexed"
	})
	var provider *hotfixDirectory
	f := remoteFixture(t, d, func(o *wsremote.BridgeOptions) {
		provider = &hotfixDirectory{SessionDirectoryProvider: o.Directory}
		o.Directory = provider
	})
	slot, ok := d.OpenHostedSlot(SessionDir(dir, "session"))
	if !ok {
		t.Fatal("slot unavailable")
	}
	t.Cleanup(slot.Close)
	snap := wslive.Snapshot{SchemaVersion: 1, Adapter: "codex", UpdatedAt: time.Now().UnixMilli()}
	slot.Publish(snap)
	f.bridge.ListSessions() // synchronous boundary: consumes the notified revision
	before := provider.calls.Load()
	for range 100 {
		snap.UpdatedAt++
		snap.Lead.Phase = wslive.PhaseIdle
		slot.Publish(snap)
		f.bridge.ListSessions()
	}
	if got := provider.calls.Load(); got != before {
		t.Fatalf("unchanged snapshots rebuilt directory %d times", got-before)
	}
	one := 1
	snap.Usage = &wslive.Usage{Background: &one}
	slot.Publish(snap) // same idle turn, different task count
	entries := f.bridge.ListSessions()
	if len(entries) != 1 || entries[0].BackgroundTaskCount != 1 {
		t.Fatalf("task-only publish lost: %+v", entries)
	}
	if got := provider.calls.Load(); got != before+1 {
		t.Fatalf("task publish projections=%d, want 1", got-before)
	}
}

func TestRemoteDirectoryReadsHostedOwnersOnce(t *testing.T) {
	d := authFixture(t)
	d.index = NewIndex(IndexOptions{})
	for i := range 20 {
		remotePutSession(d, remoteTestSession(fmt.Sprintf("session%d", i), d.dir))
	}
	calls := 0
	d.hostedExecJobs = func() map[string]int { calls++; return map[string]int{"session0": 3} }
	entries := d.RemoteSessionDirectory(nil).ListSessions()
	if len(entries) != 20 || calls != 1 {
		t.Fatalf("entries=%d owner scans=%d", len(entries), calls)
	}
}

func TestRemoteTaskCountsSkipsHistoricalLeaves(t *testing.T) {
	ids := make([]string, 1200)
	for i := range ids {
		ids[i] = fmt.Sprintf("closed%d", i)
	}
	ids = append(ids, "held", "waiting", "closed-owner")
	snaps := map[string]*wslive.Snapshot{
		"lead": {Agents: []wslive.Agent{{ID: "held", ReplyID: "held", Holding: true}, {ID: "waiting", ReplyID: "waiting", Status: wslive.StatusDone, BackgroundTasks: 2}}},
		"held": {Host: &wslive.Host{BackgroundTasks: 3}},
	}
	owned := map[string]int{"closed-owner": 4, "waiting": 1}
	lookup := func(id string) *wslive.Snapshot { return snaps[id] }
	allocs := testing.AllocsPerRun(100, func() {
		direct, bg := remoteProjectedTaskCounts("lead", lookup, ids, owned)
		if direct != 1 || bg != 10 {
			panic(fmt.Sprintf("counts=%d/%d", direct, bg))
		}
	})
	if allocs > 12 {
		t.Fatalf("historical task rollup allocs=%.1f, want <=12", allocs)
	}
	t.Logf("1200 inactive closed leaves, exact held/waiting/closed-owner counts: %.1f allocations", allocs)
}

type hotfixExecTree struct {
	*execTreeFake
	rev   uint64
	walks int
}

func (f *hotfixExecTree) DescendantIDs(id string) []string {
	f.walks++
	return f.execTreeFake.DescendantIDs(id)
}
func (f *hotfixExecTree) DescendantRevision() uint64 { return f.rev }
func (f *hotfixExecTree) Subtree(string) []ExecTreeNode {
	panic("presentation tree used for rail rollup")
}

func TestRailWarmRollupUsesExecAndTreeRevisions(t *testing.T) {
	now := time.Now()
	stats := &streamStats{}
	d := &Daemon{dir: t.TempDir(), log: io.Discard, stats: stats, broker: newBroker(stats), railMsgs: newRailMessages(), snapshots: &SnapshotCache{}}
	d.index = NewIndex(IndexOptions{Now: func() time.Time { return now }})
	d.index.sessions["lead"] = &indexEntry{session: Session{Registration: Registration{ReplyID: "lead", Project: t.TempDir(), HeartbeatAt: stampFor(now)}, Rev: 1}}
	owners := map[string]int{"child": 2}
	d.hostedExecJobs = func() map[string]int { return owners }
	tree := &hotfixExecTree{execTreeFake: &execTreeFake{execJobsFake: &execJobsFake{}, trees: map[string][]ExecTreeNode{"lead": {{ID: "child"}, {ID: "closed"}}}}}
	d.SetExecJobs(tree)
	pages := pageReader{dir: d.dir, index: d.index, snapshots: d.snapshots, now: func() time.Time { return now }}
	d.railBaseView(pages)
	for range 20 {
		d.railBaseView(pages)
	}
	if tree.walks != 1 || d.railInputs.exec["lead"].count != 2 {
		t.Fatalf("warm walks=%d rollup=%+v", tree.walks, d.railInputs.exec["lead"])
	}
	owners["closed"] = 3
	d.execRev.Add(1)
	d.railBaseView(pages)
	if tree.walks != 2 || d.railInputs.exec["lead"].count != 5 {
		t.Fatal("exec revision did not refresh")
	}
	tree.trees["lead"] = append(tree.trees["lead"], ExecTreeNode{ID: "new"})
	owners["new"] = 4
	tree.rev++
	d.railBaseView(pages)
	if tree.walks != 3 || d.railInputs.exec["lead"].count != 9 {
		t.Fatal("tree revision did not refresh")
	}
}

func TestBuildRailWarmParallelModeDoesNoStat(t *testing.T) {
	wsstate.ClearParallelWorktreeModeCache()
	_, root := worktreeRepo(t)
	opts := wsstate.Options{CacheHome: t.TempDir()}
	mgr := wsstate.NewManager(opts)
	if _, _, _, err := mgr.Ensure(root); err != nil {
		t.Fatal(err)
	}
	repos := map[string]railRepo{root: {Read: true, Entries: []railWorktreeEntry{{Path: root}}}}
	stored := []storedWorkspace{{Path: root, Repo: true}}
	render := func() RailView { return buildRailViewWith(nil, repos, stored, time.Now(), opts) }
	render()
	before := wsstate.FileIOCounters()["file_io_stat"]
	for range 20 {
		render()
	}
	if delta := wsstate.FileIOCounters()["file_io_stat"] - before; delta != 0 {
		t.Fatalf("warm rail stat calls=%d, want 0", delta)
	}
	if err := mgr.SetParallelWorktreeMode(root, true); err != nil {
		t.Fatal(err)
	}
	view := render()
	if len(view.Workspaces) != 1 || len(view.Workspaces[0].Worktrees) != 1 || !view.Workspaces[0].Worktrees[0].ParallelWorktreeMode {
		t.Fatalf("mode toggle did not invalidate warm rail: %+v", view)
	}
}
