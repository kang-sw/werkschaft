package wsdashboard

import (
	"fmt"
	"io"
	"path/filepath"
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
	d.index.publishRowsForTest()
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
	// A job finishes after the owner snapshot was captured but before that
	// read returns. The old snapshot must not acquire the new revision.
	d.execRev.Add(1)
	d.hostedExecJobs = func() map[string]int {
		old := owners
		owners = map[string]int{}
		d.execRev.Add(1)
		d.hostedExecJobs = func() map[string]int { return owners }
		return old
	}
	d.railBaseView(pages)
	if d.railInputs.exec["lead"].execRev == d.execRev.Load() {
		t.Fatal("obsolete ownership snapshot stamped with latest revision")
	}
	d.railBaseView(pages)
	if d.railInputs.exec["lead"].count != 0 {
		t.Fatal("next render did not repair the obsolete ownership snapshot")
	}
	walks := tree.walks
	d.railBaseView(pages)
	if tree.walks != walks {
		t.Fatal("repaired rollup did not remain cached")
	}
}

func TestRemoteDirectoryTracksCompletedRailReadsOnlyWhenChanged(t *testing.T) {
	responses := make(chan RepoWorktrees, 4)
	entered := make(chan struct{}, 4)
	stop := make(chan struct{})
	var provider *hotfixDirectory
	var root, linked string
	f := remoteFixture(t, nil, func(o *wsremote.BridgeOptions) {
		d := o.Directory.(remoteSessionDirectory).d
		d.broker = newBroker(&streamStats{})
		root = filepath.Join(d.dir, "repo")
		linked = filepath.Join(root, "linked")
		remotePutSession(d, remoteTestSession("session", linked))
		d.rail = newRailLister(func(string, []Registration) (RepoWorktrees, error) {
			entered <- struct{}{}
			return <-responses, nil
		}, func() { d.broker.wake(railListRepoKey) }, stop)
		d.rail.directoryChanged = d.notifyRemoteDirectory
		d.rail.probe = func(string) (string, error) { return "", nil }
		d.rail.after = func(time.Duration) <-chan time.Time { return make(chan time.Time) }
		provider = &hotfixDirectory{SessionDirectoryProvider: o.Directory}
		o.Directory = provider
	})
	l := f.d.rail
	cold := f.bridge.ListSessions()[0]
	if !cold.IsPlainFolder || cold.BranchName != "" {
		t.Fatalf("fixture not cold: %+v", cold)
	}
	list := RepoWorktrees{Worktrees: []RepoWorktree{{Path: root, Branch: "main"}, {Path: linked, Branch: "before"}}}
	responses <- list
	l.lists(map[string][]Registration{root: nil})
	release := l.watch()
	t.Cleanup(func() {
		close(responses) // release a blocked fixture read even on assertion failure
		release()
		wstestutil.Wait(t, "rail reader stopped", func() (bool, string) {
			l.mu.Lock()
			defer l.mu.Unlock()
			return !l.running, "rail read still running"
		})
		close(stop)
	})
	wstestutil.WaitSignal(t, "cold rail read entered", entered)
	wstestutil.Wait(t, "cold list updates remote workspace and branch", func() (bool, string) {
		entry := f.bridge.ListSessions()[0]
		return !entry.IsPlainFolder && entry.BranchName == "before" && entry.WorkspaceKey == remoteDirectoryKey(root), fmt.Sprint(entry)
	})
	before := provider.calls.Load()
	// The next identical read must finish before the following read enters.
	// Hold that following read at its input channel while checking cache reuse.
	responses <- list
	l.reread(root)
	wstestutil.WaitSignal(t, "unchanged rail read entered", entered)
	l.reread(root)
	wstestutil.WaitSignal(t, "following read entered after unchanged completion", entered)
	if entry := f.bridge.ListSessions()[0]; entry.BranchName != "before" || provider.calls.Load() != before {
		t.Fatalf("unchanged list rebuilt remote projection: entry=%+v calls=%d->%d", entry, before, provider.calls.Load())
	}
	// Pool and pruning metadata affect the rail, but not the directory.
	railOnly := RepoWorktrees{Worktrees: append([]RepoWorktree(nil), list.Worktrees...), Pools: []string{"new-pool"}}
	railOnly.Worktrees[1].Prunable = true
	responses <- railOnly
	l.reread(root)
	wstestutil.WaitSignal(t, "following read entered after rail-only completion", entered)
	if entry := f.bridge.ListSessions()[0]; entry.BranchName != "before" || provider.calls.Load() != before {
		t.Fatalf("rail-only metadata rebuilt remote projection: entry=%+v calls=%d->%d", entry, before, provider.calls.Load())
	}
	changed := RepoWorktrees{Worktrees: []RepoWorktree{{Path: root, Branch: "main"}, {Path: linked, Branch: "after"}}}
	responses <- changed
	wstestutil.Wait(t, "branch-only list change updates cached remote directory", func() (bool, string) {
		entry := f.bridge.ListSessions()[0]
		return entry.BranchName == "after", fmt.Sprint(entry)
	})
	if provider.calls.Load() != before+1 {
		t.Fatalf("branch change projections=%d, want 1", provider.calls.Load()-before)
	}
}

func TestRailDirectoryInvalidationOnCacheRemoval(t *testing.T) {
	for _, operation := range []string{"drop", "reread", "prune"} {
		t.Run(operation, func(t *testing.T) {
			l := newRailLister(nil, nil, nil)
			repo := filepath.Join(t.TempDir(), "repo")
			child := filepath.Join(repo, "child")
			l.repos[repo] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: repo}, {Path: child}}}
			calls := 0
			l.directoryChanged = func() {
				// Callback readers may acquire the lister mutex.
				l.mu.Lock()
				defer l.mu.Unlock()
				calls++
			}
			mutate := func() {
				switch operation {
				case "drop":
					l.dropWorktree(repo, child, "")
				case "reread":
					l.reread(repo)
				case "prune":
					l.lists(nil)
				}
			}
			mutate()
			mutate()
			if calls != 1 {
				t.Fatalf("cache removal callbacks=%d, want 1", calls)
			}
		})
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
