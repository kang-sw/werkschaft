package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconvidx"
	"github.com/kang-sw/devenv/internal/wsinsights"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func insightsTestGit(t *testing.T, root string, at time.Time, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid", "GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid", "GIT_AUTHOR_DATE="+at.Format(time.RFC3339), "GIT_COMMITTER_DATE="+at.Format(time.RFC3339))
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}
func insightsTestWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
}
func insightsTestRepo(t *testing.T, root string, now time.Time) {
	t.Helper()
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	insightsTestGit(t, root, now, "init", "-b", "develop")
	insightsTestGit(t, root, now, "config", "core.logAllRefUpdates", "true")
	insightsTestWrite(t, filepath.Join(root, "AGENTS.md"), "### Review Policy\nreview-track: develop\n")
	insightsTestGit(t, root, now, "add", ".")
	insightsTestGit(t, root, now, "commit", "-m", "initial")
}
func insightsTestLinkedRoot(t *testing.T, root, name string) string {
	t.Helper()
	linked := filepath.Join(t.TempDir(), name)
	gitdir := filepath.Join(root, ".git", "worktrees", name)
	insightsTestWrite(t, filepath.Join(linked, ".git"), "gitdir: "+gitdir+"\n")
	insightsTestWrite(t, filepath.Join(gitdir, "commondir"), "../..\n")
	return linked
}
func insightsTestDaemon(t *testing.T, rows []wsinsights.Bucket, registrations ...Registration) *Daemon {
	t.Helper()
	p := newInsightsProjects()
	for _, row := range rows {
		p.resolve(row.Workspace)
	}
	index := NewIndex(IndexOptions{Dir: t.TempDir(), Source: fakeConvSessionSource{}})
	for _, reg := range registrations {
		index.sessions[reg.ReplyID] = &indexEntry{session: Session{Registration: reg}}
		index.publishRowsForTest()
		p.resolve(reg.Project)
	}
	return &Daemon{index: index, insights: &insightsHost{aggregate: wsinsights.New(wsinsights.State{Buckets: rows}), projects: p}}
}

type insightsFakeDaily struct{ snapshot InsightsDailyUsageSnapshot }

func (f insightsFakeDaily) InsightsDailyUsage() InsightsDailyUsageSnapshot {
	out := InsightsDailyUsageSnapshot{Rows: append([]InsightsDailyUsageRow(nil), f.snapshot.Rows...), ProjectWorkspaces: map[string]string{}}
	for k, v := range f.snapshot.ProjectWorkspaces {
		out.ProjectWorkspaces[k] = v
	}
	return out
}

func TestInsightsMultiWorkspaceContractAndUsageJoin(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 30, 0, 0, time.UTC)
	base := t.TempDir()
	a := filepath.Join(base, "left", "same")
	b := filepath.Join(base, "right", "same")
	plain := filepath.Join(base, "plain")
	insightsTestRepo(t, a, now.AddDate(0, 0, -3))
	insightsTestRepo(t, b, now.AddDate(0, 0, -3))
	if err := os.MkdirAll(plain, 0755); err != nil {
		t.Fatal(err)
	}
	wt1 := insightsTestLinkedRoot(t, a, "one")
	wt2 := insightsTestLinkedRoot(t, a, "two")
	at := wsinsights.FloorHour(now.Add(-time.Hour).UnixMilli())
	rows := []wsinsights.Bucket{
		{Key: wsinsights.Key{BucketStart: at, Workspace: wt1, Harness: "claude", Role: "lead"}, Counters: wsinsights.Counters{Sessions: 1, Inputs: 3, DirectInputs: 3, ToolCalls: 5, ToolFailures: 1}},
		{Key: wsinsights.Key{BucketStart: at, Workspace: wt2, Harness: "codex", Role: "worker"}, Counters: wsinsights.Counters{Sessions: 1, Inputs: 2, ToolCalls: 4}},
		{Key: wsinsights.Key{BucketStart: at, Workspace: b, Harness: "claude", Role: "lead"}, Counters: wsinsights.Counters{Sessions: 2, Inputs: 1, ToolCalls: 3}},
		{Key: wsinsights.Key{BucketStart: at, Workspace: plain, Harness: "werk", Role: "worker"}, Counters: wsinsights.Counters{Sessions: 1, Inputs: 1, ToolCalls: 1}},
	}
	// No registration for b: its aged-out workspace must survive in rows.
	d := insightsTestDaemon(t, rows, Registration{ReplyID: "one", Project: wt1}, Registration{ReplyID: "two", Project: wt2})
	d.refreshInsightsProjects(context.Background(), now)
	o := d.insightsOverview("7d", "all", "", now)
	if len(o.Workspaces) != 3 || o.Metrics.Sessions != 5 || o.Metrics.ToolCalls != 13 {
		t.Fatalf("machine=%+v rows=%+v", o.Metrics, o.Workspaces)
	}
	var sessions, calls int64
	for _, row := range o.Workspaces {
		sessions += row.Metrics.Sessions
		calls += row.Metrics.ToolCalls
		if row.Key == a && row.Label != "left"+string(filepath.Separator)+"same" {
			t.Errorf("collision label=%q", row.Label)
		}
		if row.Key == b && row.Label != "right"+string(filepath.Separator)+"same" {
			t.Errorf("collision label=%q", row.Label)
		}
		if row.Key == plain && (row.Project.Git != nil || row.Project.Tickets != nil) {
			t.Errorf("plain metrics invented: %+v", row.Project)
		}
	}
	if sessions != o.Metrics.Sessions || calls != o.Metrics.ToolCalls {
		t.Fatal("workspace sum mismatch")
	}
	filtered := d.insightsOverview("7d", "worker", a, now)
	if filtered.Metrics.Sessions != 1 || filtered.Metrics.ToolCalls != 4 {
		t.Fatalf("filter=%+v", filtered.Metrics)
	}
	if filtered.Metrics.OutputTPS != nil || filtered.Metrics.InterruptRatio != nil || filtered.Metrics.P50Ms != nil || filtered.Usage.Tokens != nil {
		t.Fatal("missing sources must be null")
	}
	bucket := func(input int64) wsmeta.HarnessTokenUsageBucket {
		return wsmeta.HarnessTokenUsageBucket{BucketStart: at, Harness: "claude", Model: "claude-sonnet-4-6", InputTokens: input, OutputTokens: 2, CacheReadTokens: 4}
	}
	usageBucket := bucket(10)
	d.planUsage = &planUsageStore{tokenBuckets: map[wsmeta.HarnessTokenUsageKey]wsmeta.HarnessTokenUsageBucket{usageBucket.Key(): usageBucket}}
	global := d.insightsOverview("7d", "all", "", now)
	scoped := d.insightsOverview("7d", "worker", a, now)
	if scoped.Usage.Scope != "account-wide" || *scoped.Usage.Tokens != *global.Usage.Tokens || *scoped.Usage.EstimatedUSD != *global.Usage.EstimatedUSD {
		t.Fatal("hourly usage must stay account-wide and role-agnostic")
	}
	daily := InsightsDailyUsageSnapshot{ProjectWorkspaces: map[string]string{"/agent/root": wt2}}
	for _, row := range []struct {
		root string
		n    int64
	}{{wt1, 10}, {"/agent/root", 20}, {b, 30}, {"", 40}} {
		v := bucket(row.n)
		v.BucketStart = wsinsights.FloorDay(at)
		daily.Rows = append(daily.Rows, InsightsDailyUsageRow{ProjectRoot: row.root, Bucket: v})
	}
	d.SetInsightsDailyUsageSource(insightsFakeDaily{daily})
	global = d.insightsOverview("7d", "all", "", now)
	scoped = d.insightsOverview("7d", "lead", a, now)
	if scoped.Usage.Scope != "workspace" || *scoped.Usage.Input != 30 || *global.Usage.Input != 100 {
		t.Fatalf("daily join: scoped=%+v global=%+v", scoped.Usage, global.Usage)
	}
	if len(global.Usage.ByWorkspace) != 3 || global.Usage.ByWorkspace[0].Key != "" || *global.Usage.ByWorkspace[0].Usage.Input != 40 {
		t.Fatalf("unattributed=%+v", global.Usage.ByWorkspace)
	}
	if len(scoped.Usage.ByWorkspace) != 0 {
		t.Fatal("unattributed leaked into workspace view")
	}
	wire, err := json.Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wire), "\"output_tps\":null") || !strings.Contains(string(wire), "\"interrupt_ratio\":null") {
		t.Fatalf("nullable JSON %s", wire)
	}
}

func TestInsightsCostParityWithTelemetryRollingWindow(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 30, 0, 0, time.UTC)
	d := insightsTestDaemon(t, nil)
	s := &planUsageStore{tokenBuckets: map[wsmeta.HarnessTokenUsageKey]wsmeta.HarnessTokenUsageBucket{}}
	d.planUsage = s
	for i, model := range []string{"claude-sonnet-4-6", "gpt-5.4", "unknown-model"} {
		for _, hours := range []int{0, 23, 167, 168, 200} {
			b := wsmeta.HarnessTokenUsageBucket{BucketStart: wsinsights.FloorHour(now.UnixMilli()) - int64(hours)*wsinsights.HourMs, Harness: []string{"claude", "codex", "werk"}[i], Model: model, InputTokens: 100, OutputTokens: 20, CacheReadTokens: 300, CacheWriteTokens: 30, Turns: 1}
			s.tokenBuckets[b.Key()] = b
		}
	}
	matrix := s.tokenMatrixView(nil, now.UnixMilli())
	o := d.insightsOverview("7d", "all", "", now)
	var priced float64
	var tokens, unpriced int64
	for _, h := range matrix.Harnesses {
		v := h.Rolling["7d"].Totals
		priced += v.PricedUSD
		tokens += v.Input + v.Output + v.CacheRead + v.CacheWrite
		unpriced += v.UnpricedTokens
	}
	if o.Usage.Tokens == nil || *o.Usage.Tokens != tokens || math.Abs(*o.Usage.EstimatedUSD-priced) > 1e-12 || o.Usage.UnpricedTokens != unpriced {
		t.Fatalf("overview=%+v matrix price=%v tokens=%d unpriced=%d", o.Usage, priced, tokens, unpriced)
	}
	for _, h := range o.Harnesses {
		v := matrix.Harnesses[h.Harness].Rolling["7d"].Totals
		if h.Usage.PricedTokens != v.PricedTokens || h.Usage.UnpricedTokens != v.UnpricedTokens {
			t.Fatalf("harness parity %s", h.Harness)
		}
	}
}

func TestInsightsProjectRefreshTrackLedgerThroughputAndStale(t *testing.T) {
	now := time.Now().UTC().Add(time.Hour) // Keep fixture reflog operations inside the query window.
	root := filepath.Join(t.TempDir(), "repo")
	at := now.Add(-24 * time.Hour)
	insightsTestRepo(t, root, at)
	base := insightsTestGit(t, root, at, "rev-parse", "HEAD")
	insightsTestWrite(t, filepath.Join(root, "ai-docs", "tickets", "ready", "one.md"), "ticket")
	insightsTestGit(t, root, at.Add(time.Minute), "add", ".")
	insightsTestGit(t, root, at.Add(time.Minute), "commit", "-m", "ready ticket")
	if err := os.MkdirAll(filepath.Join(root, "ai-docs", "tickets", ".done"), 0755); err != nil {
		t.Fatal(err)
	}
	insightsTestGit(t, root, at.Add(2*time.Minute), "mv", "ai-docs/tickets/ready/one.md", "ai-docs/tickets/.done/one.md")
	insightsTestGit(t, root, at.Add(2*time.Minute), "commit", "-m", "hotfix: finish ticket")
	head := insightsTestGit(t, root, at, "rev-parse", "HEAD")
	// claimed lines are skipped; a pass closed by a fix witness counts as pass.
	insightsTestWrite(t, filepath.Join(root, "ai-docs", ".review-ledger.md"), fmt.Sprintf("%s..%s: pass\n%s..%s: concern\n%s..%s: block -> fixture\n%s..%s: routed -> fixture\n%s..%s: bootstrap\n%s..%s: claimed\n%s..%s: pass -> fix:%s\n", base, head, base, head, base, head, base, head, base, head, base, head, base, head, head))
	insightsTestGit(t, root, at.Add(3*time.Minute), "add", ".")
	insightsTestGit(t, root, at.Add(3*time.Minute), "commit", "-m", "revert: fixture correction")
	good := insightsTestGit(t, root, at, "rev-parse", "HEAD")
	insightsTestWrite(t, filepath.Join(root, "discard"), "discarded")
	insightsTestGit(t, root, at.Add(4*time.Minute), "add", ".")
	insightsTestGit(t, root, at.Add(4*time.Minute), "commit", "-m", "discard this commit")
	// soft reset preserves files; reset back-out is read from the branch reflog.
	insightsTestGit(t, root, at.Add(5*time.Minute), "reset", "--soft", good)
	// HEAD is a different branch with an uncommitted contradictory ledger.
	insightsTestGit(t, root, at, "checkout", "-b", "feature")
	insightsTestWrite(t, filepath.Join(root, "ai-docs", ".review-ledger.md"), fmt.Sprintf("%s..%s: block -> wrong-working-copy\n", base, head))
	d := insightsTestDaemon(t, []wsinsights.Bucket{{Key: wsinsights.Key{BucketStart: wsinsights.FloorHour(at.UnixMilli()), Workspace: root, Role: "lead", Harness: "claude"}, Counters: wsinsights.Counters{Sessions: 1, ReviewPass: 2, ReviewNeedsFix: 3, ExecFailures: 9}}})
	var spawns atomic.Int64
	hook := func(op string) {
		if op == "git-spawn" {
			spawns.Add(1)
		}
	}
	insightsFileHook.Store(&hook)
	defer insightsFileHook.Store(nil)
	d.refreshInsightsProjects(context.Background(), now)
	if spawns.Load() != 1 {
		t.Fatalf("git process count=%d", spawns.Load())
	}
	o := d.insightsOverview("7d", "all", root, now)
	p := o.Projects
	if p.Stale || p.Git == nil || p.Tickets == nil || p.Ledger == nil {
		t.Fatalf("refresh=%+v", p)
	}
	if p.Git.Commits != 4 || p.Git.Reverts != 1 || p.Git.Hotfixes != 1 || p.Git.ResetBackouts == nil || *p.Git.ResetBackouts != 1 || p.Tickets.Done != 1 || p.Tickets.RecentDone != 1 {
		t.Fatalf("project git=%+v ticket=%+v", p.Git, p.Tickets)
	}
	if p.Ledger.Pass != 2 || p.Ledger.NeedsFix != 1 || p.Ledger.Block != 1 {
		t.Fatalf("wrong ref ledger=%+v", p.Ledger)
	}
	if o.Verdicts.Total.Pass != 4 || o.Verdicts.Total.NeedsFix != 4 || o.Verdicts.Total.Block != 1 || o.Metrics.ExecFailures != 9 {
		t.Fatalf("verdict/exec cross=%+v", o)
	}
	oldAsOf := *p.AsOfMs
	renamed := root + "-offline"
	if err := os.Rename(root, renamed); err != nil {
		t.Fatal(err)
	}
	d.refreshInsightsProjects(context.Background(), now.Add(time.Minute))
	stale := d.insightsOverview("7d", "all", root, now.Add(time.Minute)).Projects
	if !stale.Stale || stale.Git.Commits != 4 || *stale.AsOfMs != oldAsOf {
		t.Fatalf("stale lost values=%+v", stale)
	}
	t.Logf("project refresh: git spawns=1/workspace; stale refresh retains previous snapshot")
}

func TestInsightsOverviewZeroFileOperationsAndRefreshTTL(t *testing.T) {
	now := time.Now()
	d := insightsTestDaemon(t, []wsinsights.Bucket{{Key: wsinsights.Key{BucketStart: wsinsights.FloorHour(now.UnixMilli()), Workspace: "/cached/missing", Harness: "claude", Role: "lead"}, Counters: wsinsights.Counters{Sessions: 1}}})
	// The refresh loop is deliberately not started: enqueueing work must not
	// itself perform I/O or wait for completion. The production loop is tested
	// separately with a fixture gate below.
	var operations atomic.Int64
	hook := func(string) { operations.Add(1) }
	insightsFileHook.Store(&hook)
	defer insightsFileHook.Store(nil)
	d.planUsage = &planUsageStore{readFile: func(string) ([]byte, error) { t.Error("usage read from disk"); return nil, os.ErrNotExist }, writeFile: func(string, string, []byte) error { t.Error("usage wrote disk"); return nil }}
	for _, rangeKey := range []string{"7d", "30d", "all"} {
		for _, role := range []string{"all", "lead", "worker"} {
			r := httptest.NewRequest("GET", "/api/insights/overview?range="+rangeKey+"&role="+role, nil)
			w := httptest.NewRecorder()
			d.handleInsightsOverview(w, r)
			if w.Code != http.StatusOK {
				t.Fatalf("HTTP %d: %s", w.Code, w.Body)
			}
			var o InsightsOverview
			if err := json.Unmarshal(w.Body.Bytes(), &o); err != nil {
				t.Fatal(err)
			}
		}
	}
	if operations.Load() != 0 {
		t.Fatalf("overview file/process operations=%d", operations.Load())
	}
	p := d.insights.projects
	if len(p.wake) != 1 {
		t.Fatalf("refresh enqueued=%d", len(p.wake))
	}
	p.mu.Lock()
	p.running = false
	p.requested = now
	p.mu.Unlock()
	<-p.wake
	if d.requestInsightsRefresh(now.Add(4 * time.Minute)) {
		t.Fatal("refresh before TTL")
	}
	if !d.requestInsightsRefresh(now.Add(5 * time.Minute)) {
		t.Fatal("refresh did not trigger at TTL")
	}
	for _, query := range []string{"range=bad", "role=bad"} {
		w := httptest.NewRecorder()
		d.handleInsightsOverview(w, httptest.NewRequest("GET", "/api/insights/overview?"+query, nil))
		if w.Code != 400 {
			t.Fatalf("invalid query=%d", w.Code)
		}
	}
	w := httptest.NewRecorder()
	d.handleInsightsOverview(w, httptest.NewRequest("POST", "/api/insights/overview", nil))
	if w.Code != 405 {
		t.Fatal("method guard")
	}
	t.Log("9 overview requests: reads=0, stats=0, writes=0, process spawns=0, network waits=0; asynchronous refresh enqueued once")
}

func TestInsightsRefreshAtMostTwoWorkspaces(t *testing.T) {
	now := time.Now()
	rows := []wsinsights.Bucket{}
	for i := 0; i < 4; i++ {
		root := t.TempDir()
		rows = append(rows, wsinsights.Bucket{Key: wsinsights.Key{Workspace: root, BucketStart: now.UnixMilli()}})
	}
	d := insightsTestDaemon(t, rows)
	entered := make(chan struct{}, 4)
	release := make(chan struct{})
	done := make(chan struct{})
	var active, peak atomic.Int64
	hook := func(op string) {
		if op != "project-stat" {
			return
		}
		n := active.Add(1)
		for old := peak.Load(); n > old; old = peak.Load() {
			if peak.CompareAndSwap(old, n) {
				break
			}
		}
		entered <- struct{}{}
		<-release
		active.Add(-1)
	}
	insightsFileHook.Store(&hook)
	var releaseOnce sync.Once
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "refresh cleanup joined", done)
		insightsFileHook.Store(nil)
	})
	go func() { d.refreshInsightsProjects(context.Background(), now); close(done) }()
	wstestutil.WaitSignal(t, "first project entered", entered)
	wstestutil.WaitSignal(t, "second project entered", entered)
	// Both worker goroutines reached the gate. The other roots cannot enter
	// until one of these known active workers is released.
	if active.Load() != 2 || peak.Load() != 2 {
		t.Errorf("active=%d peak=%d", active.Load(), peak.Load())
	}
	releaseOnce.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "refresh joined", done)
	if peak.Load() != 2 {
		t.Fatalf("peak workspace concurrency=%d", peak.Load())
	}
}

func TestInsightsFrictionRefreshUsesFTSAndScope(t *testing.T) {
	now := time.Now()
	root := t.TempDir()
	d := insightsTestDaemon(t, nil, Registration{ReplyID: "lead", Project: root}, Registration{ReplyID: "worker", Project: root, Agent: true})
	store, err := wsconvidx.Open(t.TempDir(), wsconvidx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	d.convIdx = store
	for _, id := range []string{"lead", "worker"} {
		records := []wslive.RingRecord{}
		for i := 0; i < 60; i++ {
			records = append(records, wslive.RingRecord{Name: fmt.Sprintf("input-%03d", i), At: now.Add(-time.Hour), RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: "failure regression"}})
		}
		if err = store.ApplyDelta(context.Background(), id, root, records, nil); err != nil {
			t.Fatal(err)
		}
	}
	// Model metadata-only cold rows while the drain is active. Keyword scans
	// must neither hydrate nor enqueue priority work for any hit.
	d.index.loaded.Store(true)
	d.index.hydrationActive = true
	for _, entry := range d.index.sessions {
		entry.pendingHydration = true
	}
	d.refreshInsightsProjects(context.Background(), now)
	if len(d.index.hydrationPriority) != 0 {
		t.Fatalf("friction promoted cold rows: %v", d.index.hydrationPriority)
	}
	for id, entry := range d.index.sessions {
		if !entry.pendingHydration {
			t.Fatalf("hydrated %s", id)
		}
	}
	o := d.insightsOverview("7d", "worker", root, now)
	found := false
	for _, chip := range o.Friction {
		if chip.Keyword == "failure" {
			found = true
			if chip.Count == nil || *chip.Count != 60 || chip.Capped {
				t.Fatalf("keyword chip=%+v", chip)
			}
		}
	}
	if !found {
		t.Fatal("FTS chip missing")
	}
	if len(insightsFrictionWords) != 11 {
		t.Fatalf("locale lists=%d", len(insightsFrictionWords))
	}
}
