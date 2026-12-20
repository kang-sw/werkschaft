package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsproctree"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

type overviewSource struct {
	*fakeSource
	links map[string][]wswhiteboard.TopicAgentLink
}

func (s overviewSource) BoardTopicAgents(string) map[string][]wswhiteboard.TopicAgentLink {
	return s.links
}

type overviewHost struct {
	agentLiveProbe
	records map[string]AgentRecordSnapshot
}

func (h *overviewHost) AgentRecord(id string) (AgentRecordSnapshot, bool) {
	rec, ok := h.records[id]
	return rec, ok
}

func overviewFixture(t *testing.T) (*Daemon, *overviewSource, *overviewHost) {
	t.Helper()
	src := &overviewSource{fakeSource: newFakeSource(), links: map[string][]wswhiteboard.TopicAgentLink{}}
	host := &overviewHost{records: map[string]AgentRecordSnapshot{}}
	x := NewIndex(IndexOptions{Now: func() time.Time { return testNow }})
	x.sessions["owner"] = &indexEntry{session: Session{Registration: Registration{ReplyID: "owner", Project: "/project"}}}
	x.publishRowsForTest()
	d := &Daemon{dir: t.TempDir(), source: agentSessions{inner: src}, agents: host, index: x, snapshots: &SnapshotCache{}}
	return d, src, host
}
func overviewRequestPath(t *testing.T, d *Daemon, method, path, etag string, local bool) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "http://localhost"+path, nil)
	r.RemoteAddr = "127.0.0.1:1234"
	if !local {
		r.RemoteAddr = "192.0.2.5:1234"
	}
	r.Header.Set("If-None-Match", etag)
	w := httptest.NewRecorder()
	before := wsstate.FileIOCounters()["file_io_total"]
	d.handleSessionRoutes(w, r)
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("overview file operations=%d", delta)
	}
	return w
}
func overviewRequest(t *testing.T, d *Daemon, method, id, etag string, local bool) *httptest.ResponseRecorder {
	t.Helper()
	return overviewRequestPath(t, d, method, "/s/"+id+"/board/overview-agents", etag, local)
}
func overviewAnswer(t *testing.T, w *httptest.ResponseRecorder) overviewAgentsResponse {
	t.Helper()
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var ans overviewAgentsResponse
	if err := json.Unmarshal(w.Body.Bytes(), &ans); err != nil {
		t.Fatal(err)
	}
	return ans
}

func TestOverviewAgentsValidationAndETag(t *testing.T) {
	d, src, _ := overviewFixture(t)
	for _, tc := range []struct {
		method, id string
		code       int
	}{
		{"GET", "missing", 404}, {"GET", "bad.id", 404}, {"POST", "owner", 405},
	} {
		w := overviewRequest(t, d, tc.method, tc.id, "", true)
		if w.Code != tc.code {
			t.Fatalf("%+v: %d", tc, w.Code)
		}
		if tc.code == 405 && w.Header().Get("Allow") != "GET, HEAD" {
			t.Fatal(w.Header())
		}
	}
	w := overviewRequest(t, d, "GET", "owner", "", true)
	ans := overviewAnswer(t, w)
	if ans.Owner != "owner" || !ans.CanControl || len(ans.Topics) != 0 || strings.Contains(w.Body.String(), "ws_session_key") {
		t.Fatal(w.Body.String())
	}
	etag := w.Header().Get("ETag")
	if etag == "" {
		t.Fatal("missing etag")
	}
	if got := overviewRequest(t, d, "GET", "owner", etag, true); got.Code != 304 || got.Body.Len() != 0 {
		t.Fatalf("revalidate=%d %s", got.Code, got.Body.String())
	}
	if got := overviewRequest(t, d, "HEAD", "owner", "", true); got.Code != 200 || got.Body.Len() != 0 || got.Header().Get("ETag") != etag {
		t.Fatalf("head=%d %s", got.Code, got.Body.String())
	}
	src.links["work"] = []wswhiteboard.TopicAgentLink{{ReplyID: "new"}}
	if got := overviewRequest(t, d, "GET", "owner", etag, true); got.Code != 200 || got.Header().Get("ETag") == etag {
		t.Fatal("relation did not invalidate")
	}
	d.index = nil
	if got := overviewRequest(t, d, "GET", "owner", "", true); got.Code != 404 {
		t.Fatal(got.Code)
	}
}

func TestOverviewAgentsLifecycleChildrenAndStableTelemetry(t *testing.T) {
	d, src, host := overviewFixture(t)
	ids := []string{"idle", "closed", "handed", "failed", "done", "holding", "run", "recordrun", "recordidle", "recordfailed", "heldrunning", "heldidle", "helddone", "heldclosed"}
	for _, id := range ids {
		src.links["topic"] = append(src.links["topic"], wswhiteboard.TopicAgentLink{ReplyID: id, Role: "review"})
	}
	closed := testNow.Add(-time.Minute).Format(time.RFC3339)
	host.records = map[string]AgentRecordSnapshot{
		"closed": {ClosedAt: closed}, "handed": {Lead: true, HandedOffAt: closed},
		"run":       {Label: "Builder", Backend: "codex", Model: "gpt", Effort: "high", Tier: "large", WSKey: "secret-never-serialize", Cwd: "/work/run", CreatedAt: testNow.Add(-time.Hour), LastActiveAt: testNow, ActiveMs: 4500, UnreadMail: 2},
		"recordrun": {Status: "running"}, "recordidle": {Status: "done", Alive: true}, "recordfailed": {Status: "failed"},
		"heldrunning": {Status: "running", Alive: true, HolderID: "holder", HandedOffAt: testNow.Add(-time.Hour).Format(time.RFC3339)},
		"heldidle":    {Status: "idle", Alive: true, HolderID: "holder", HandedOffAt: testNow.Add(-time.Hour).Format(time.RFC3339)},
		"helddone":    {Status: "done", HolderID: "holder", HandedOffAt: testNow.Add(-time.Hour).Format(time.RFC3339)},
		"heldclosed":  {Status: "closed", HolderID: "holder", HandedOffAt: testNow.Add(-time.Hour).Format(time.RFC3339), ClosedAt: testNow.Add(-time.Minute).Format(time.RFC3339)},
		"nested":      {Label: "Nested", Status: "running", Parent: &AgentRecordParent{ReplyID: "run"}},
	}
	d.index.sessions["nested"] = &indexEntry{session: Session{Registration: Registration{ReplyID: "nested"}}}
	d.index.publishRowsForTest()
	owner := wslive.Snapshot{Agents: []wslive.Agent{
		{ReplyID: "run", Status: "running", StartedAt: 100, TurnStartedAt: 200, Activity: wslive.Activity{Phase: "tool", Caption: "Editing", Batches: []wslive.BatchView{{Running: &wslive.RunningView{ToolName: "apply_patch"}}}}, ContextTokens: 250, ContextWindow: 1000, Compactions: 3, CompactionWarnings: 5, CompactOrigin: "auto", BackgroundTasks: 2},
		{ID: "pi:holding", ReplyID: "retained-alias", Status: "done", Holding: true, Alive: true},
		{ReplyID: "idle", Status: "done", Alive: true},
		{ReplyID: "closed", Status: "running", Alive: true},
		{ReplyID: "handed", Status: "running", Alive: true},
		{ReplyID: "failed", Status: "failed", Alive: true, EndedAt: 300},
		{ReplyID: "done", Status: "done", EndedAt: 400},
		{ReplyID: "heldrunning", Status: "running", Alive: true},
		{ReplyID: "heldidle", Status: "done", Alive: true},
		{ReplyID: "helddone", Status: "done", EndedAt: testNow.Add(-time.Minute).UnixMilli()},
		{ReplyID: "heldclosed", Status: "done", EndedAt: testNow.Add(-time.Minute).UnixMilli()},
		{ID: "pi:nested", Status: "running", ParentID: "pi:run"},
	}}
	d.snapshots.SetLive(d.dir, "owner", owner)
	tokens := int64(650)
	d.snapshots.SetLive(d.dir, "run", wslive.Snapshot{Usage: &wslive.Usage{Context: &wslive.UsageContext{Tokens: &tokens, Window: 1000}},
		Repo:   &wslive.Repo{Folder: "project", Branch: "feature", Modified: 1, Staged: 2, Untracked: 3, Ahead: 4, Behind: 5},
		Agents: []wslive.Agent{{ReplyID: "snapchild", Status: "running"}, {ReplyID: "sleepchild", Status: "done", Alive: true}, {ReplyID: "deadchild", Status: "done"}}})
	first := overviewRequest(t, d, "GET", "owner", "", true)
	ans := overviewAnswer(t, first)
	group := ans.Topics["topic"]
	activeIDs := []string{}
	for _, a := range group.Active {
		activeIDs = append(activeIDs, a.ReplyID)
	}
	if !reflect.DeepEqual(activeIDs, []string{"run", "heldrunning", "recordrun", "holding", "heldidle", "idle", "recordidle"}) {
		t.Fatalf("active=%v", activeIDs)
	}
	ended := map[string]string{}
	for _, a := range group.Ended {
		ended[a.ReplyID] = a.Status
	}
	if !reflect.DeepEqual(ended, map[string]string{"closed": "closed", "handed": "handed_off", "failed": "failed", "done": "done", "recordfailed": "failed", "helddone": "done", "heldclosed": "closed"}) {
		t.Fatalf("ended=%v", ended)
	}
	for _, id := range []string{"heldrunning", "heldidle"} {
		for _, item := range group.Active {
			if item.ReplyID == id && item.Status == "handed_off" {
				t.Fatalf("held worker %s rendered as handed off: %+v", id, item)
			}
		}
	}
	for _, item := range group.Ended {
		if item.ReplyID == "helddone" && item.EndedAtMs != testNow.Add(-time.Minute).UnixMilli() {
			t.Fatalf("held done endedAtMs=%d, want actual end", item.EndedAtMs)
		}
		if item.ReplyID == "helddone" && item.EndedAtMs == testNow.Add(-time.Hour).UnixMilli() {
			t.Fatalf("held done used startup fence as endedAtMs")
		}
	}
	run := group.Active[0]
	if run.Phase != "tool" || run.Tool != "apply_patch" || run.Role != "review" || run.Harness != "codex" || run.ContextPct == nil || *run.ContextPct != 65 || run.Compactions != 3 || run.CompactionWarnings != 5 || run.ActiveMs != 4500 || run.LastActiveAtMs != testNow.UnixMilli() || run.StartedAtMs != testNow.Add(-time.Hour).UnixMilli() || run.TurnStartedAtMs != 200 || run.UnreadMail != 2 || run.BgJobs != 2 {
		t.Fatalf("telemetry=%+v", run)
	}
	if hold := group.Active[3]; hold.Status != "holding" || hold.Phase != "holding" {
		t.Fatalf("holding=%+v", hold)
	}
	if strings.Contains(first.Body.String(), "pendingReports") || strings.Contains(first.Body.String(), "lastTurn") {
		t.Fatalf("retired report fields serialized: %s", first.Body.String())
	}
	if run.Git == nil || run.Git.Branch != "feature" || *run.Git.Dirty != 6 || *run.Git.Ahead != 4 || *run.Git.Behind != 5 || run.Git.Worktree != "run" {
		t.Fatalf("git=%+v", run.Git)
	}
	childIDs := []string{}
	for _, c := range run.Children {
		childIDs = append(childIDs, c.ReplyID)
	}
	if !reflect.DeepEqual(childIDs, []string{"nested", "snapchild", "sleepchild"}) {
		t.Fatalf("children=%+v", run.Children)
	}
	if strings.Contains(first.Body.String(), "secret-never-serialize") {
		t.Fatal("session key leaked")
	}
	// Moving the index clock and snapshot heartbeat changes no event telemetry.
	d.index.opts.Now = func() time.Time { return testNow.Add(7 * time.Hour) }
	owner.UpdatedAt = 99999
	d.snapshots.SetLive(d.dir, "owner", owner)
	for range 5 {
		next := overviewRequest(t, d, "GET", "owner", "", true)
		if next.Body.String() != first.Body.String() {
			t.Fatalf("unstable JSON:\n%s\n%s", first.Body.String(), next.Body.String())
		}
	}
	if got := overviewRequest(t, d, "GET", "owner", first.Header().Get("ETag"), true); got.Code != 304 {
		t.Fatal(got.Code)
	}
}

func TestOverviewAgentsPassiveCachesNoIO(t *testing.T) {
	d, src, host := overviewFixture(t)
	root := filepath.Join(t.TempDir(), "uncached")
	src.links["work"] = []wswhiteboard.TopicAgentLink{{ReplyID: "worker"}}
	host.records["worker"] = AgentRecordSnapshot{Root: root, HolderID: "holder", Status: "running"}
	gitReads, procReads, snapshotReads := 0, 0, 0
	d.git = newGitWatcher(func(string) GitBadge { gitReads++; return GitBadge{} }, nil, make(chan struct{}))
	d.snapshots.load = func(string) (parsedSnapshot, error) {
		snapshotReads++
		t.Fatal("snapshot disk load")
		return parsedSnapshot{}, nil
	}
	d.holders = newFakeHolders()
	at := testNow
	d.holderTrace = holderTrace{now: func() time.Time { return at }, asked: testNow.Add(-time.Second), takenAt: testNow,
		last: &holderMetrics{Holders: map[string]holderMetric{"holder": {RSS: 12345}}},
		snap: func([]int) ([]wsproctree.Proc, error) { procReads++; return nil, nil }}
	asked := d.holderTrace.asked
	get := func(local bool) overviewAgentItem {
		t.Helper()
		ans := overviewAnswer(t, overviewRequest(t, d, "GET", "owner", "", local))
		return ans.Topics["work"].Active[0]
	}
	item := get(true)
	if item.Git == nil || item.Git.Repo != "uncached" || item.Git.Branch != "" || item.Git.Dirty != nil || item.Git.Ahead != nil || item.Git.Behind != nil || item.RSSBytes != 12345 {
		t.Fatalf("cold=%+v", item)
	}
	d.git.roots[gitKey(root)] = &gitRoot{badge: &GitBadge{State: gitOK, Repo: wslive.Repo{Branch: "cached", Modified: 3, Ahead: 2, Behind: 1}}}
	item = get(true)
	if item.Git.Branch != "cached" || *item.Git.Dirty != 3 || *item.Git.Ahead != 2 || *item.Git.Behind != 1 {
		t.Fatalf("cached=%+v", item.Git)
	}
	d.git.roots[gitKey(root)].badge.Branch = ""
	if item := get(true); item.Git.Dirty == nil || *item.Git.Dirty != 3 {
		t.Fatal("gitOK counts lost without branch")
	}
	if item := get(false); item.RSSBytes != 0 {
		t.Fatal("remote RSS leaked")
	}
	at = testNow.Add(holderTraceIdle)
	if item := get(true); item.RSSBytes != 12345 {
		t.Fatal("fresh boundary omitted")
	}
	at = at.Add(time.Millisecond)
	if item := get(true); item.RSSBytes != 0 {
		t.Fatal("stale RSS")
	}
	d.holders = nil
	at = testNow
	if item := get(true); item.RSSBytes != 0 {
		t.Fatal("unavailable holders RSS")
	}
	if d.holderTrace.asked != asked {
		t.Fatal("passive read extended trace")
	}
	// Even a real disk snapshot must remain invisible without a cache.
	path := wslive.SnapshotPath(SessionDir(d.dir, "worker"))
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"repo":{"folder":"disk-leak","branch":"disk-branch"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	d.snapshots = nil
	item = get(true)
	if item.Git.Repo == "disk-leak" || item.Git.Branch == "disk-branch" {
		t.Fatal("nil cache read disk snapshot")
	}
	if gitReads != 0 || procReads != 0 || snapshotReads != 0 {
		t.Fatalf("producer calls git=%d proctree=%d snapshot=%d", gitReads, procReads, snapshotReads)
	}
	if len(src.readCounts()) != 0 {
		t.Fatal("session source read")
	}
}

func TestOverviewAgentsSortTieBreaks(t *testing.T) {
	d, src, host := overviewFixture(t)
	for _, id := range []string{"z", "b", "a", "old", "new", "last"} {
		src.links["work"] = append(src.links["work"], wswhiteboard.TopicAgentLink{ReplyID: id})
	}
	host.records = map[string]AgentRecordSnapshot{
		"z":    {Status: "running", LastActiveAt: testNow},
		"b":    {Status: "running", CreatedAt: testNow},
		"a":    {Status: "running", CreatedAt: testNow},
		"old":  {ClosedAt: testNow.Add(-time.Hour).Format(time.RFC3339)},
		"new":  {ClosedAt: testNow.Format(time.RFC3339)},
		"last": {ClosedAt: testNow.Format(time.RFC3339), LastActiveAt: testNow},
	}
	group := overviewAnswer(t, overviewRequest(t, d, "GET", "owner", "", true)).Topics["work"]
	ids := func(items []overviewAgentItem) []string {
		var out []string
		for _, a := range items {
			out = append(out, a.ReplyID)
		}
		return out
	}
	if got := ids(group.Active); !reflect.DeepEqual(got, []string{"z", "a", "b"}) {
		t.Fatal(got)
	}
	if got := ids(group.Ended); !reflect.DeepEqual(got, []string{"last", "new", "old"}) {
		t.Fatal(got)
	}
}

func TestOverviewAgentsPassiveListStaysCacheOnlyAndSelectedWarmsSingleAgent(t *testing.T) {
	s, _, clock := sessionUsageFixture(t, wsmeta.Options{})
	now := clock.Load()
	for _, tc := range []struct {
		id    string
		input int64
	}{
		{"endedtarget", 42},
		{"endedsibling", 99},
		{"outsideboard", 77},
		{"childtarget", 18},
	} {
		s.recordTokenUsage(sessionUsageDelta(tc.id, tc.id+"ev", now, tc.input))
	}
	if err := s.flushTokenUsage(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Clear in-memory usage entries to model a daemon restart / cache eviction.
	s.mu.Lock()
	s.sessionUsage = sessionUsageCache{}
	s.mu.Unlock()

	var warms atomic.Int32
	warmed := make(chan string, 4)
	s.setSessionUsageWarmHook(func(id string) {
		warms.Add(1)
		warmed <- id
	})

	d, src, host := overviewFixture(t)
	d.planUsage = s
	src.links["work"] = []wswhiteboard.TopicAgentLink{
		{ReplyID: "parentactive", Role: "impl"},
		{ReplyID: "endedtarget", Role: "review"},
		{ReplyID: "endedsibling", Role: "explore"},
	}
	for i := 0; i < sessionUsageViewedCap+10; i++ {
		id := fmt.Sprintf("endedbulk%d", i)
		src.links["bulk"] = append(src.links["bulk"], wswhiteboard.TopicAgentLink{ReplyID: id})
	}
	host.records = map[string]AgentRecordSnapshot{
		"parentactive": {Status: "running"},
		"endedtarget":  {ClosedAt: testNow.Format(time.RFC3339)},
		"endedsibling": {ClosedAt: testNow.Add(-time.Minute).Format(time.RFC3339)},
		"childtarget":  {Status: "running"},
	}
	d.snapshots.SetLive(d.dir, "parentactive", wslive.Snapshot{
		Agents: []wslive.Agent{{ReplyID: "childtarget", Status: "running"}},
	})

	// Passive listing, HEAD, invalid ID, and off-board ?selected= must perform zero warms.
	passive := overviewRequest(t, d, http.MethodGet, "owner", "", true)
	passiveETag := passive.Header().Get("ETag")
	ans := overviewAnswer(t, passive)
	for _, item := range append(append([]overviewAgentItem{}, ans.Topics["work"].Active...), ans.Topics["work"].Ended...) {
		if item.Usage != nil {
			t.Fatalf("passive list exposed cold usage: %+v", item)
		}
	}
	for _, path := range []string{
		"/s/owner/board/overview-agents",
		"/s/owner/board/overview-agents?selected=endedtarget",
	} {
		method := http.MethodGet
		if strings.Contains(path, "selected=") {
			method = http.MethodHead
		}
		if w := overviewRequestPath(t, d, method, path, "", true); w.Code != http.StatusOK {
			t.Fatalf("%s %s: %d", method, path, w.Code)
		}
	}
	for _, bad := range []string{"outsideboard", "../bad", "missing"} {
		if w := overviewRequestPath(t, d, http.MethodGet, "/s/owner/board/overview-agents?selected="+bad, passiveETag, true); w.Code != http.StatusNotModified {
			t.Fatalf("unexpected status for selected=%s: %d", bad, w.Code)
		}
	}
	s.probes.Wait()
	s.mu.Lock()
	entries, admissions := len(s.sessionUsage.entries), len(s.sessionUsage.rewarmAfter)
	s.mu.Unlock()
	if warms.Load() != 0 || entries != 0 || admissions != 0 {
		t.Fatalf("passive/invalid requests warmed: warms=%d entries=%d admissions=%d", warms.Load(), entries, admissions)
	}

	// Explicit selection of a single cold ended agent triggers one bounded warm.
	firstSel := overviewRequestPath(t, d, http.MethodGet, "/s/owner/board/overview-agents?selected=endedtarget", passiveETag, true)
	if firstSel.Code != http.StatusNotModified {
		t.Fatalf("initial cold select=%d want 304", firstSel.Code)
	}
	gotID := ""
	timer1 := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer1.Stop()
	select {
	case gotID = <-warmed:
	case <-timer1.C:
		t.Fatal("timed out waiting for selected agent warm")
	}
	s.probes.Wait()
	if gotID != "endedtarget" || warms.Load() != 1 {
		t.Fatalf("warmed=%q count=%d", gotID, warms.Load())
	}

	// Follow-up request invalidates ETag and returns totals only for endedtarget.
	warmResp := overviewRequestPath(t, d, http.MethodGet, "/s/owner/board/overview-agents?selected=endedtarget", passiveETag, true)
	warmAns := overviewAnswer(t, warmResp)
	if warmResp.Header().Get("ETag") == passiveETag {
		t.Fatal("warmed usage did not invalidate ETag")
	}
	byID := map[string]overviewAgentItem{}
	for _, item := range append(warmAns.Topics["work"].Active, warmAns.Topics["work"].Ended...) {
		byID[item.ReplyID] = item
	}
	if byID["endedtarget"].Usage == nil || byID["endedtarget"].Usage.Input != 42 {
		t.Fatalf("endedtarget usage=%+v", byID["endedtarget"].Usage)
	}
	if byID["endedsibling"].Usage != nil || byID["parentactive"].Usage != nil {
		t.Fatalf("sibling or parent warmed unexpectedly: sibling=%+v parent=%+v", byID["endedsibling"].Usage, byID["parentactive"].Usage)
	}

	// Selecting an active child only warms that child and surfaces it on overviewAgentChild.
	overviewRequestPath(t, d, http.MethodGet, "/s/owner/board/overview-agents?selected=childtarget", "", true)
	timer2 := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer2.Stop()
	select {
	case gotID = <-warmed:
	case <-timer2.C:
		t.Fatal("timed out waiting for selected child warm")
	}
	s.probes.Wait()
	if gotID != "childtarget" || warms.Load() != 2 {
		t.Fatalf("child warmed=%q count=%d", gotID, warms.Load())
	}
	childAns := overviewAnswer(t, overviewRequestPath(t, d, http.MethodGet, "/s/owner/board/overview-agents", "", true))
	children := childAns.Topics["work"].Active[0].Children
	if len(children) != 1 || children[0].Usage == nil || children[0].Usage.Input != 18 {
		t.Fatalf("child usage=%+v", children)
	}
}

func TestOverviewCompactingIdleAndHoldingStayActive(t *testing.T) {
	for _, holding := range []bool{false, true} {
		d, src, _ := overviewFixture(t)
		src.links["topic"] = []wswhiteboard.TopicAgentLink{{ReplyID: "worker"}}
		d.snapshots.SetLive(d.dir, "owner", wslive.Snapshot{Agents: []wslive.Agent{
			{ReplyID: "worker", Status: "done", Holding: holding, Compacting: true},
		}})
		group := overviewAnswer(t, overviewRequest(t, d, "GET", "owner", "", true)).Topics["topic"]
		if len(group.Active) != 1 || group.Active[0].Phase != "compacting" {
			t.Fatalf("compacting row inactive or masked: %+v", group)
		}
	}
}

// An exec-waiting child has no turn process, so its live row is neither
// running nor holding; the runner's Alive (driven by its observed live exec
// job) alone keeps it in the active group. Without Alive it ends.
func TestOverviewAgentsKeepsExecWaitingChildActive(t *testing.T) {
	d, src, host := overviewFixture(t)
	src.links["topic"] = []wswhiteboard.TopicAgentLink{{ReplyID: "execwait"}, {ReplyID: "settled"}}
	host.records = map[string]AgentRecordSnapshot{
		"execwait": {Status: "idle", Alive: true},
		"settled":  {Status: "idle"},
	}
	d.snapshots.SetLive(d.dir, "owner", wslive.Snapshot{Agents: []wslive.Agent{
		{ReplyID: "execwait", Status: "done", Alive: true},
		{ReplyID: "settled", Status: "done", EndedAt: 400},
	}})
	group := overviewAnswer(t, overviewRequest(t, d, "GET", "owner", "", true)).Topics["topic"]
	if len(group.Active) != 1 || group.Active[0].ReplyID != "execwait" {
		t.Fatalf("active=%+v", group.Active)
	}
	if len(group.Ended) != 1 || group.Ended[0].ReplyID != "settled" {
		t.Fatalf("ended=%+v", group.Ended)
	}
}

func TestOverviewAgentActivityUnionElapsedParity(t *testing.T) {
	d, src, host := overviewFixture(t)
	now := testNow.UnixMilli()
	ids := []string{"heldunion", "runnunion", "settledrec", "gracehold", "failedstale", "closedstale", "legacyrow"}
	for _, id := range ids {
		src.links["work"] = append(src.links["work"], wswhiteboard.TopicAgentLink{ReplyID: id})
	}
	host.records = map[string]AgentRecordSnapshot{
		"heldunion":   {Status: "done", Holding: true, Backend: "codex", ActiveMs: 4000, ActivityStartedAt: now - 6000},
		"settledrec":  {Status: "done", Alive: true, ActiveMs: 7000},
		"failedstale": {Status: "failed", Alive: true, Holding: true, ActiveMs: 9000, ActivityStartedAt: now - 6000},
		"closedstale": {Status: "closed", ClosedAt: testNow.Add(-time.Minute).Format(time.RFC3339), ActiveMs: 9000, ActivityStartedAt: now - 6000},
	}
	d.snapshots.SetLive(d.dir, "owner", wslive.Snapshot{Agents: []wslive.Agent{
		// Processless held-done: no Alive process, holding on its active child.
		// The stale snapshot segment must lose to the authoritative record.
		{ReplyID: "heldunion", ID: "pi:heldunion", AgentKind: wslive.AgentKindPi, Harness: "codex", Status: wslive.StatusDone, Holding: true, ActiveMs: 1111, ActivityStartedAt: now - 99999},
		{ReplyID: "runnunion", AgentKind: wslive.AgentKindPi, Harness: "codex", Status: wslive.StatusRunning, Alive: true, TurnStartedAt: now - 8000, ActivityStartedAt: now - 8000, ActiveMs: 2000},
		// Newer settled record (open segment drained) vs stale snapshot segment.
		{ReplyID: "settledrec", AgentKind: wslive.AgentKindPi, Harness: "codex", Status: wslive.StatusDone, Alive: true, ActiveMs: 1000, ActivityStartedAt: now - 5000},
		{ReplyID: "gracehold", AgentKind: wslive.AgentKindPi, Harness: "codex", Status: wslive.StatusDone, Holding: true, Alive: true, ActiveMs: 3000},
		{ReplyID: "failedstale", AgentKind: wslive.AgentKindPi, Harness: "codex", Status: wslive.StatusFailed, Holding: true, Alive: true, ActiveMs: 1000, ActivityStartedAt: now - 6000, EndedAt: now - 1000},
		{ReplyID: "closedstale", AgentKind: wslive.AgentKindPi, Harness: "codex", Status: wslive.StatusDone, Holding: true, Alive: true, ActiveMs: 1000, ActivityStartedAt: now - 6000, EndedAt: now - 60000},
		{ReplyID: "legacyrow", Status: wslive.StatusRunning, StartedAt: now - 20000, TurnStartedAt: now - 9000},
	}})
	w := overviewRequest(t, d, "GET", "owner", "", true)
	ans := overviewAnswer(t, w)
	byID := map[string]overviewAgentItem{}
	for _, item := range append(append([]overviewAgentItem{}, ans.Topics["work"].Active...), ans.Topics["work"].Ended...) {
		byID[item.ReplyID] = item
	}
	held := byID["heldunion"]
	if held.Status != "holding" || held.ActiveMs != 4000 || held.ActivityStartedAtMs != now-6000 {
		t.Fatalf("heldunion=%+v", held)
	}
	hudSince := AgentNode{Agent: wslive.Agent{AgentKind: wslive.AgentKindPi, Harness: "codex", Status: wslive.StatusDone, Holding: true, ActiveMs: held.ActiveMs, ActivityStartedAt: held.ActivityStartedAtMs}}.ActiveSince()
	if settledPlusOpen, hudElapsed := held.ActiveMs+(now-held.ActivityStartedAtMs), now-hudSince; settledPlusOpen != 10_000 || hudElapsed != settledPlusOpen {
		t.Fatalf("overview/HUD parity settled+open=%d hud=%d since=%d", settledPlusOpen, hudElapsed, hudSince)
	}
	if !strings.Contains(w.Body.String(), fmt.Sprintf(`"activityStartedAtMs":%d`, now-6000)) {
		t.Fatalf("raw wire lacks activityStartedAtMs: %s", w.Body.String())
	}
	if run := byID["runnunion"]; run.ActiveMs != 2000 || run.ActivityStartedAtMs != now-8000 || run.TurnStartedAtMs != now-8000 {
		t.Fatalf("runnunion=%+v", run)
	}
	if settled := byID["settledrec"]; settled.ActiveMs != 7000 || settled.ActivityStartedAtMs != 0 {
		t.Fatalf("settled record must suppress stale snapshot segment: %+v", settled)
	}
	if grace := byID["gracehold"]; grace.ActiveMs != 3000 || grace.ActivityStartedAtMs != 0 {
		t.Fatalf("grace holding=%+v", grace)
	}
	if failed, closed := byID["failedstale"], byID["closedstale"]; failed.Status != "failed" || failed.ActivityStartedAtMs != 0 || closed.Status != "closed" || closed.ActivityStartedAtMs != 0 {
		t.Fatalf("terminal stale leaked union: failed=%+v closed=%+v", failed, closed)
	}
	if legacy := byID["legacyrow"]; legacy.ActivityStartedAtMs != 0 || legacy.TurnStartedAtMs != now-9000 || legacy.StartedAtMs != now-20000 {
		t.Fatalf("legacy row synthesized a union segment: %+v", legacy)
	}
}
