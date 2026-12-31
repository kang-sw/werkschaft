package wsdashboard

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinsights"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

func insightsTotals(d *Daemon) wsinsights.Counters {
	var c wsinsights.Counters
	for _, b := range d.Insights().Buckets(wsinsights.Filter{}) {
		c.Add(b.Counters)
	}
	return c
}

func TestInsightsOwnObserverBackfillFlushRestartAndDeletion(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	const child = "insightschild001"
	workspace := filepath.Join(dir, "project")
	writeTestReg(t, dir, Registration{ReplyID: child, Project: workspace, Harness: "claude", Agent: true})
	ring := wslive.RingDir(SessionDir(dir, child))
	appendRing := func(entries ...wslive.RingEntry) {
		t.Helper()
		if err := wslive.AppendRing(ring, entries); err != nil {
			t.Fatal(err)
		}
	}
	appendRing(wslive.RingEntry{Kind: wslive.RingUser, Text: "preexisting history"})
	var commits atomic.Int64
	open := func() *wsmeta.Store {
		t.Helper()
		s, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1, Observe: func(stage string) {
			if stage == "before-commit" {
				commits.Add(1)
			}
		}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	meta := open()
	host := &fakeConvAgentHost{records: map[string]AgentRecordSnapshot{child: {Backend: "codex", Root: "/fallback", Parent: &AgentRecordParent{ReplyID: "parent"}}}}
	// Keep startup behind index hydration while a live delta arrives. There
	// is deliberately NO conversation index: insights owns its own observer.
	d := &Daemon{dir: dir, meta: meta, agents: host, index: NewIndex(IndexOptions{Dir: dir, Source: fakeConvSessionSource{}})}
	d.openInsights()
	t.Cleanup(func() {
		if d.insights != nil {
			d.closeInsights()
			d.insights = nil
		}
	})
	d.insights.resolveWorkspace = func(root string) string {
		if root == workspace {
			return "/collapsed"
		}
		return root
	}
	appendRing(wslive.RingEntry{Kind: wslive.RingWake, Cause: "background_exit", Text: "[ws exec] exec_a exited with code 3 after 1s."}, wslive.RingEntry{Kind: wslive.RingReply, Text: "non-clean: 1 critical/important: review.md"})
	before := commits.Load()
	if err := d.FlushInsights(); err != nil {
		t.Fatal(err)
	}
	if commits.Load()-before != 1 {
		t.Fatalf("backfill flush commits=%d", commits.Load()-before)
	}
	assertInsightsKnown(t, d.insights, child)
	if c := insightsTotals(d); c.Inputs != 1 || c.Sessions != 1 || c.ExecFailures != 1 || c.ReviewNeedsFix != 0 {
		t.Fatalf("pre-boundary=%+v", c)
	}
	b := d.Insights().Buckets(wsinsights.Filter{})
	if len(b) != 1 || b[0].Workspace != "/collapsed" || b[0].Harness != "codex" || b[0].Role != "worker" {
		t.Fatalf("attribution=%+v", b)
	}
	if d.convIdx != nil {
		t.Fatal("fixture unexpectedly opened conversation index")
	}

	// The loop is at a known checkpoint. Count every wrapper file operation
	// this host can make, separately from the store's before-commit seam.
	var files atomic.Int64
	hook := func(string) { files.Add(1) }
	insightsFileHook.Store(&hook)
	defer insightsFileHook.Store(nil)
	appendRing(wslive.RingEntry{Kind: wslive.RingTurn, DurationMs: 1000}, wslive.RingEntry{Kind: wslive.RingMail, Text: "non-clean: 9 critical/important: relay.md"}, wslive.RingEntry{Kind: wslive.RingWake, Cause: "mail", Text: "clean: relay.md"})
	before = commits.Load()
	if err := d.FlushInsights(); err != nil {
		t.Fatal(err)
	}
	if commits.Load()-before != 1 || files.Load() != 0 {
		t.Fatalf("steady ingest wrapper ops=%d WAL commits=%d", files.Load(), commits.Load()-before)
	}
	assertInsightsKnown(t, d.insights, child)
	if c := insightsTotals(d); c.ReviewNeedsFix != 1 || c.ExecFailures != 1 {
		t.Fatalf("crossed verdict/exec=%+v", c)
	}
	for i := 0; i < 10; i++ {
		_ = d.Insights().Buckets(wsinsights.Filter{})
		_ = d.Insights().Tools(wsinsights.Filter{})
		_ = d.InsightsSync()
	}
	if err := d.FlushInsights(); err != nil {
		t.Fatal(err)
	}
	if commits.Load()-before != 1 || files.Load() != 0 {
		t.Fatalf("unchanged/read ops=%d commits=%d", files.Load(), commits.Load()-before-1)
	}
	t.Logf("steady ingest: wrapper file ops=0, WAL commits=1; unchanged flush and 30 RAM reads: wrapper file ops=0, WAL commits=0")
	insightsFileHook.Store(nil)
	state, err := meta.LoadInsights(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Cursors) != 1 || state.Cursors[0].Entries != 6 {
		t.Fatalf("coverage state=%+v", state.Cursors)
	}
	d.closeInsights()
	d.insights = nil
	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}
	meta = open()
	d.meta = meta
	d.openInsights()
	if err := d.FlushInsights(); err != nil {
		t.Fatal(err)
	}
	if c := insightsTotals(d); c.Sessions != 1 || c.Inputs != 1 || c.ReviewNeedsFix != 1 || c.ExecFailures != 1 {
		t.Fatalf("restart double counted=%+v", c)
	}
	if err := os.RemoveAll(SessionDir(dir, child)); err != nil {
		t.Fatal(err)
	}
	if err := d.FlushInsights(); err != nil {
		t.Fatal(err)
	}
	if c := insightsTotals(d); c.Sessions != 1 || c.ReviewNeedsFix != 1 {
		t.Fatalf("deletion removed history=%+v", c)
	}
	if s := d.InsightsSync(); s.SessionsCovered != 1 || s.SessionsKnown != 1 || s.Entries != 6 || s.LastSyncMs == 0 {
		t.Fatalf("sync=%+v", s)
	}
}

func TestInsightsEffectiveRetentionPrunesOnlyAggregateRows(t *testing.T) {
	for _, days := range []int{30, 365} {
		t.Run(time.Duration(days).String(), func(t *testing.T) {
			dir := t.TempDir()
			ctx := context.Background()
			meta, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
			if err != nil {
				t.Fatal(err)
			}
			defer meta.Close()
			now := time.Now()
			batch := wsinsights.Batch{}
			for _, age := range []int{5, 200, 400} {
				at := wsinsights.FloorHour(now.Add(-time.Duration(age) * 24 * time.Hour).UnixMilli())
				batch.Buckets = append(batch.Buckets, wsinsights.Bucket{Key: wsinsights.Key{BucketStart: at, Workspace: "/retained", Harness: "codex", Role: "lead"}, Counters: wsinsights.Counters{Sessions: 1}})
				batch.Tools = append(batch.Tools, wsinsights.ToolBucket{ToolKey: wsinsights.ToolKey{DayStart: wsinsights.FloorDay(at), Workspace: "/retained", Harness: "codex", Name: "read"}, Calls: 1})
			}
			batch.Cursors = []wsinsights.Cursor{{SessionID: "agedout", Name: "cursor.json", Entries: 3}}
			if err := meta.ApplyInsights(ctx, batch); err != nil {
				t.Fatal(err)
			}
			d := &Daemon{dir: dir, meta: meta, registryRetention: time.Duration(days) * 24 * time.Hour}
			d.openInsights()
			defer d.closeInsights()
			if err := d.FlushInsights(); err != nil {
				t.Fatal(err)
			}
			want := 1
			if days == 365 {
				want = 2
			}
			state, err := meta.LoadInsights(ctx)
			if err != nil || len(state.Buckets) != want || len(state.Tools) != want || len(state.Cursors) != 1 {
				t.Fatalf("%dd rows=%+v err=%v", days, state, err)
			}
			assertInsightsKnown(t, d.insights, "agedout")
		})
	}
}

func TestInsightsRegistrationAndAgentAttribution(t *testing.T) {
	h := &insightsHost{resolveWorkspace: func(s string) string { return s }, registrations: map[string]Registration{
		"terminal": {Project: "/terminal", Harness: "claude"}, "worker": {Project: "/worker", Harness: "pi-rpc", Agent: true}, "lead": {Harness: "claude", Agent: true}, "child": {Agent: true},
	}}
	d := &Daemon{agents: &fakeConvAgentHost{records: map[string]AgentRecordSnapshot{
		"lead": {Lead: true, Backend: "werk", Root: "/fallback"}, "child": {Backend: "codex", Root: "/child", Parent: &AgentRecordParent{ReplyID: "lead"}},
	}}}
	for _, tc := range []struct {
		id, workspace, harness, role string
		child                        bool
	}{
		{"terminal", "/terminal", "claude", "lead", false}, {"worker", "/worker", "pi-rpc", "worker", false}, {"lead", "/fallback", "werk", "lead", false}, {"child", "/child", "codex", "worker", true},
	} {
		s := d.insightsSession(h, tc.id)
		// Workspaces are native-cleaned: "/terminal" is `\terminal` on Windows.
		if s.Workspace != filepath.Clean(tc.workspace) || s.Harness != tc.harness || s.Role != tc.role || s.IsChild != tc.child {
			t.Fatalf("%s attribution=%+v", tc.id, s)
		}
	}
}

// A registration spelled with forward slashes or unclean elements still
// aliases its worktree once its workspace is native-cleaned.
func TestInsightsWorkspaceNativeCleanAlias(t *testing.T) {
	h := &insightsHost{resolveWorkspace: func(s string) string { return s }, projects: newInsightsProjects(), registrations: map[string]Registration{
		"wt": {Project: "/repo/./wt/", GitCommonDir: "/repo/.git", Harness: "claude"},
	}}
	s := (&Daemon{}).insightsSession(h, "wt")
	workspace, root := filepath.Clean("/repo/wt"), filepath.Clean("/repo")
	if s.Workspace != workspace {
		t.Fatalf("workspace = %q, want %q", s.Workspace, workspace)
	}
	if got := h.projects.aliases[workspace]; got != root {
		t.Fatalf("alias[%q] = %q, want %q (aliases %v)", workspace, got, root, h.projects.aliases)
	}
}
