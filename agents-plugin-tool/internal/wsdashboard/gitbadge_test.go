package wsdashboard

import (
	"bufio"
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// fakeGit stands in for the git badge's read and clock: each read reports
// its root on reads and, when gate is set, waits for a value on it first;
// each wait the watcher starts is sent on waits for the test to fire.
type fakeGit struct {
	reads chan string
	gate  chan struct{}
	waits chan fakeWait

	mu    sync.Mutex
	count map[string]int
	// still, when set, makes every read report the same standing.
	still bool
}

type fakeWait struct {
	d  time.Duration
	ch chan time.Time
}

func newFakeGit() *fakeGit {
	return &fakeGit{reads: make(chan string, 64), waits: make(chan fakeWait, 64), count: map[string]int{}}
}

func (f *fakeGit) read(root string) GitBadge {
	if f.gate != nil {
		<-f.gate
	}
	f.mu.Lock()
	f.count[root]++
	n := f.count[root]
	if f.still {
		n = 1
	}
	f.mu.Unlock()
	f.reads <- root
	return GitBadge{State: gitOK, Root: root, Repo: wslive.Repo{Branch: "main", Upstream: "origin/main", Ahead: n}}
}

func (f *fakeGit) readCount(root string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.count[gitKey(root)]
}

func (f *fakeGit) after(d time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	f.waits <- fakeWait{d: d, ch: ch}
	return ch
}

// newTestWatcher is a watcher on f's read and clock.
func newTestWatcher(t *testing.T, f *fakeGit) (*gitWatcher, chan string) {
	t.Helper()
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	changed := make(chan string, 64)
	g := newGitWatcher(f.read, func(root string) { changed <- root }, stop)
	g.after = f.after
	return g, changed
}

func expectRead(t *testing.T, f *fakeGit, root string) {
	t.Helper()
	select {
	case got := <-f.reads:
		// The watcher reads a root by its key, filepath.Clean's spelling
		// ("\\repo" on Windows).
		if got != gitKey(root) {
			t.Fatalf("read %q, want %q", got, gitKey(root))
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("no read of %q", root)
	}
}

// expectReads accepts concurrent reads in any order, but requires each root
// exactly as many times as it appears in roots.
func expectReads(t *testing.T, f *fakeGit, roots ...string) {
	t.Helper()
	want := make([]string, len(roots))
	for i, root := range roots {
		want[i] = gitKey(root)
	}
	got := make([]string, 0, len(roots))
	deadline := time.After(2 * time.Second)
	for range roots {
		select {
		case root := <-f.reads:
			got = append(got, root)
		case <-deadline:
			t.Fatalf("reads %q, want %q (in any order)", got, want)
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("reads %q, want %q (in any order)", got, want)
	}
}

func expectNoRead(t *testing.T, f *fakeGit) {
	t.Helper()
	select {
	case got := <-f.reads:
		t.Fatalf("unexpected read of %q", got)
	case <-time.After(100 * time.Millisecond):
	}
}

// nextWait is the next wait the watcher starts that lasts d (d < 0: any
// wait shorter than the interval, which is the refresh gap's).
func nextWait(t *testing.T, f *fakeGit, d time.Duration) fakeWait {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case w := <-f.waits:
			if w.d == d || (d < 0 && w.d < gitReadInterval) {
				return w
			}
		case <-deadline:
			t.Fatalf("no wait of %v", d)
		}
	}
}

func watched(g *gitWatcher) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.roots)
}

// TestGitWatcherReadsWhileViewedOnly pins the watcher's life: the first
// viewer starts a root and reads it at once, each interval reads again, and
// the last viewer's leaving ends it, after which nothing is read and a
// refresh asks for nothing.
func TestGitWatcherReadsWhileViewedOnly(t *testing.T) {
	f := newFakeGit()
	g, changed := newTestWatcher(t, f)
	if b := g.badge("/repo"); b == nil || b.State != gitPending {
		t.Fatalf("badge before any viewer = %+v, want pending", b)
	}
	release := g.watch("/repo")
	expectRead(t, f, "/repo")
	if got := <-changed; got != gitKey("/repo") {
		t.Fatalf("changed %q", got)
	}
	if b := g.badge("/repo"); b.State != gitOK || b.Ahead != 1 || b.At == 0 {
		t.Fatalf("badge after the first read = %+v", b)
	}

	nextWait(t, f, gitReadInterval).ch <- time.Now()
	expectRead(t, f, "/repo")
	<-changed // the read is stored before the change is told
	if b := g.badge("/repo"); b.Ahead != 2 {
		t.Fatalf("badge after the interval read = %+v", b)
	}

	release()
	release() // idempotent
	waitFor(t, "the root to be dropped", func() bool { return watched(g) == 0 })
	expectNoRead(t, f)
	if g.refresh("/repo") {
		t.Fatal("refresh of an unwatched root reported a read")
	}
	if b := g.badge("/repo"); b.State != gitPending {
		t.Fatalf("badge after the last viewer left = %+v, want pending", b)
	}
	if f.readCount("/repo") != 2 {
		t.Fatalf("reads = %d, want 2", f.readCount("/repo"))
	}
}

// TestGitWatcherWakesOnlyOnAChangedRead: a read that finds the standing
// the last one found (only its At differs) tells no change, so no page on
// the root re-renders; the badge still holds the newer read.
func TestGitWatcherWakesOnlyOnAChangedRead(t *testing.T) {
	f := newFakeGit()
	f.still = true
	g, changed := newTestWatcher(t, f)
	release := g.watch("/repo")
	defer release()
	expectRead(t, f, "/repo")
	<-changed // the first read always changes the pending badge
	first := g.badge("/repo").At

	time.Sleep(5 * time.Millisecond) // a later At
	nextWait(t, f, gitReadInterval).ch <- time.Now()
	expectRead(t, f, "/repo")
	nextWait(t, f, gitReadInterval)
	select {
	case got := <-changed:
		t.Fatalf("an unchanged read told a change of %q", got)
	case <-time.After(100 * time.Millisecond):
	}
	if b := g.badge("/repo"); b.At <= first {
		t.Fatalf("badge At = %d after the second read, want past %d", b.At, first)
	}
}

// TestGitWatcherSharesARootBetweenViewers: pages of one root share its one
// goroutine and its reads; the root stops only when its last viewer leaves.
func TestGitWatcherSharesARootBetweenViewers(t *testing.T) {
	f := newFakeGit()
	g, _ := newTestWatcher(t, f)
	a := g.watch("/repo")
	expectRead(t, f, "/repo")
	b := g.watch("/repo/") // the same root, spelled differently
	other := g.watch("/other")
	expectRead(t, f, "/other")
	expectNoRead(t, f)
	if n := watched(g); n != 2 {
		t.Fatalf("watched roots = %d, want 2", n)
	}

	a()
	if !g.refresh("/repo") {
		t.Fatal("a root with a viewer left refused a refresh")
	}
	nextWait(t, f, -1).ch <- time.Now()
	expectRead(t, f, "/repo")

	b()
	other()
	waitFor(t, "both roots to be dropped", func() bool { return watched(g) == 0 })
	if f.readCount("/repo") != 2 || f.readCount("/other") != 1 {
		t.Fatalf("reads = %v", f.count)
	}
}

// TestGitWatcherFoldsRefreshRequests: requests that arrive while a read runs
// or inside the gap after it fold into one read at the gap's end, and no
// read of a root ever overlaps another.
func TestGitWatcherFoldsRefreshRequests(t *testing.T) {
	f := newFakeGit()
	f.gate = make(chan struct{})
	g, _ := newTestWatcher(t, f)
	release := g.watch("/repo")
	defer release()
	for range 5 {
		if !g.refresh("/repo") {
			t.Fatal("refresh refused")
		}
	}
	f.gate <- struct{}{} // the first read finishes
	expectRead(t, f, "/repo")
	for range 5 {
		g.refresh("/repo")
	}
	gap := nextWait(t, f, -1)
	if gap.d <= 0 || gap.d > gitRefreshGap {
		t.Fatalf("gap wait %v, want within (0, %v]", gap.d, gitRefreshGap)
	}
	gap.ch <- time.Now()
	f.gate <- struct{}{}
	expectRead(t, f, "/repo")
	// No request is left: the next wait is the interval's, and no read
	// waits at the gate.
	nextWait(t, f, gitReadInterval)
	select {
	case f.gate <- struct{}{}:
		t.Fatal("a third read started")
	case <-time.After(100 * time.Millisecond):
	}
	if n := f.readCount("/repo"); n != 2 {
		t.Fatalf("reads = %d, want 2", n)
	}
}

// TestGitWatcherEndsWithTheDaemon: a daemon stop ends a root's goroutine
// even while a viewer remains.
func TestGitWatcherEndsWithTheDaemon(t *testing.T) {
	f := newFakeGit()
	stop := make(chan struct{})
	g := newGitWatcher(f.read, func(string) {}, stop)
	g.after = f.after
	g.watch("/repo")
	expectRead(t, f, "/repo")
	nextWait(t, f, gitReadInterval)
	close(stop)
	g.refresh("/repo")
	expectNoRead(t, f)
}

// TestGitDataRendersEachState pins the git region's markup: a hidden data
// carrier (#gitdata) the Git page's branch line reads by key. It carries the
// branch, its abbreviation (with the goal and impl marks), the upstream
// standing, the change counts, the detached form, the read failure's reason,
// the pending form, and the no-repository state the page's empty state
// follows; nothing renders without a git read. Values are attribute-escaped.
func TestGitDataRendersEachState(t *testing.T) {
	repo := func(r wslive.Repo) *GitBadge { return &GitBadge{State: gitOK, Root: "/p", Repo: r, At: 42} }
	impl := repo(wslive.Repo{Branch: "impl/develop/261108-feat-x", Upstream: "origin/impl/develop/261108-feat-x"})
	impl.Ticket = "Feature <x>"
	cases := []struct {
		name  string
		badge *GitBadge
		want  []string
		not   []string
	}{
		{"clean, in sync", repo(wslive.Repo{Branch: "main", Upstream: "origin/main"}),
			[]string{`<span class="gp-data" id="gitdata" hidden data-state="ok" data-at="42" data-branch="main"`, `data-upstream="origin/main" data-ahead="0" data-behind="0" data-staged="0" data-modified="0" data-untracked="0"`},
			[]string{"data-detached", "data-goal", "data-impl", "data-ticket", "data-err"}},
		{"dirty", repo(wslive.Repo{Branch: "main", Upstream: "origin/main", Modified: 2, Staged: 1, Untracked: 3}),
			[]string{`data-staged="1" data-modified="2" data-untracked="3"`},
			nil},
		{"ahead and behind", repo(wslive.Repo{Branch: "topic", Upstream: "origin/topic", Ahead: 2, Behind: 1}),
			[]string{`data-ahead="2" data-behind="1"`},
			nil},
		{"impl branch with its ticket", impl,
			[]string{`data-branch="impl/develop/261108-feat-x" data-short="261108-feat-x" data-impl=""`, `data-ticket="Feature &lt;x&gt;"`},
			[]string{"data-goal"}},
		{"goal branch", repo(wslive.Repo{Branch: "goal/main/ship-it"}),
			[]string{`data-short="ship-it" data-goal=""`},
			[]string{"data-impl"}},
		{"goal and impl branch", repo(wslive.Repo{Branch: "goal/main/g/impl/x/fix-it"}),
			[]string{`data-short="fix-it" data-goal="" data-impl=""`},
			nil},
		{"detached", repo(wslive.Repo{Branch: "abc1234", Detached: true, Modified: 1}),
			[]string{`data-branch="abc1234" data-detached=""`, `data-modified="1"`},
			nil},
		{"escaped branch", repo(wslive.Repo{Branch: `<b>"x`}),
			[]string{`data-branch="&lt;b&gt;&#34;x"`},
			[]string{"<b>"}},
		{"read failure", &GitBadge{State: gitFailed, Root: "/p", Err: "timed out after 10s", At: 42},
			[]string{`data-state="failed" data-at="42" data-err="timed out after 10s"`},
			[]string{"data-branch", "data-ahead"}},
		{"pending", &GitBadge{State: gitPending, Root: "/p"},
			[]string{`data-state="pending" data-at="0"`},
			[]string{"data-branch", "data-err"}},
		{"no repository", &GitBadge{State: gitNoRepo, Root: "/p", At: 42},
			[]string{`data-state="norepo" data-at="42"`},
			[]string{"data-branch", "data-err"}},
	}
	for _, c := range cases {
		for _, adapter := range []bool{false, true} {
			regions, err := renderSessionRegions(SessionView{ReplyID: "x", Adapter: adapter, Git: c.badge}, nil)
			if err != nil {
				t.Fatal(err)
			}
			html := string(regions[regionGit].HTML)
			for _, w := range c.want {
				if !strings.Contains(html, w) {
					t.Errorf("%s (adapter %v): missing %q in %s", c.name, adapter, w, html)
				}
			}
			for _, n := range c.not {
				if strings.Contains(html, n) {
					t.Errorf("%s (adapter %v): unexpected %q in %s", c.name, adapter, n, html)
				}
			}
			for _, n := range []string{`id="ghandle"`, `class="gh `} {
				if strings.Contains(html, n) {
					t.Errorf("%s (adapter %v): the retired git handle %q in %s", c.name, adapter, n, html)
				}
			}
		}
	}
	regions, err := renderSessionRegions(SessionView{ReplyID: "x"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if html := regions[regionGit].HTML; html != "" {
		t.Errorf("no git read renders %q, want nothing", html)
	}
}

// TestGitDataCarriesOpaqueWorktreeKeyForEveryViewer: pending and completed
// carriers expose the server-derived opaque identity to both local/system-open
// and non-system-open sessions, without putting the worktree or admin path in
// the DOM.
func TestGitDataCarriesOpaqueWorktreeKeyForEveryViewer(t *testing.T) {
	const (
		worktree = "/private/worktrees/project-a"
		admin    = "/private/worktrees/project-a/.git/worktrees/project-a"
		key      = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	)
	carrier := func(t *testing.T, badge *GitBadge, sysOpen bool) string {
		t.Helper()
		regions, err := renderSessionRegions(SessionView{ReplyID: "x", Git: badge}, nil)
		if err != nil {
			t.Fatal(err)
		}
		page, err := renderSessionPage(SessionView{ReplyID: "x", Git: badge}, regions, sysOpen, "")
		if err != nil {
			t.Fatal(err)
		}
		start := strings.Index(page, `<span class="gp-data" id="gitdata"`)
		if start < 0 {
			t.Fatalf("page has no #gitdata: %s", page)
		}
		end := strings.Index(page[start:], `></span>`)
		if end < 0 {
			t.Fatalf("#gitdata has no closing span: %s", page[start:])
		}
		return page[start : start+end]
	}

	for _, sysOpen := range []bool{false, true} {
		for _, badge := range []*GitBadge{
			{State: gitPending, Root: worktree, WorktreeKey: key},
			{State: gitOK, Root: worktree, WorktreeKey: key, Repo: wslive.Repo{Branch: "main", Modified: 2}},
		} {
			html := carrier(t, badge, sysOpen)
			if !strings.Contains(html, `data-worktree-key="`+key+`"`) {
				t.Errorf("SysOpen=%v state=%s missing opaque key in %s", sysOpen, badge.State, html)
			}
			if !strings.Contains(html, `data-state="`+badge.State+`"`) {
				t.Errorf("SysOpen=%v missing state %s in %s", sysOpen, badge.State, html)
			}
			if strings.Contains(html, worktree) || strings.Contains(html, admin) {
				t.Errorf("SysOpen=%v state=%s leaked raw identity in %s", sysOpen, badge.State, html)
			}
		}
	}
}

// TestGitPageMarkup pins the Git page's static markup: one #gitpage root,
// hidden until the gallery's Git page host (#gitdock) adopts it, outside the
// top bar and the drawer, carrying the git region, the action strip (icon-
// only fetch, pull, and push named by aria-label; no commit action), the
// review pill, the Worktrees button with the popover it controls, and one
// panel: the commit graph. No tabs, no change list, no region grid. The
// retired drawer git sheet and handle are gone. A page without a git read
// still carries the page (its empty state shows) but no data carrier.
func TestGitPageMarkup(t *testing.T) {
	view := SessionView{ReplyID: "x", Git: &GitBadge{State: gitPending, Root: "/p"}}
	regions, err := renderSessionRegions(view, nil)
	if err != nil {
		t.Fatal(err)
	}
	page, err := renderSessionPage(view, regions, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(page, `id="gitpage"`); n != 1 {
		t.Fatalf("pages carry %d #gitpage roots", n)
	}
	root, data, strip, acts, pill, btn, pop, glog, empty := strings.Index(page, `<div class="gp-page" id="gitpage" hidden>`), strings.Index(page, `id="gitdata"`),
		strings.Index(page, `class="gp-strip"`), strings.Index(page, `class="gp-acts"`), strings.Index(page, `id="gppill"`), strings.Index(page, `id="gpwtbtn"`),
		strings.Index(page, `id="gpwtpop"`), strings.Index(page, `<section class="gp-card glog" id="glog"`), strings.Index(page, `id="gpempty"`)
	if root < 0 || data < root || strip < data || acts < strip || pill < acts || btn < pill || pop < btn || glog < pop || empty < glog {
		t.Fatalf("git page order: root %d, data %d, strip %d, actions %d, pill %d, worktrees button %d, popover %d, graph %d, empty %d", root, data, strip, acts, pill, btn, pop, glog, empty)
	}
	acts0 := page[acts : strings.Index(page[acts:], `</span>`)+acts]
	if strings.Contains(page[root:empty], `data-tab=`) {
		t.Error("the git page carries a tab state")
	}
	for _, w := range []string{`data-git="fetch" data-busy=`, `aria-label="Fetch">`, `aria-label="Pull">`, `aria-label="Push">`} {
		if !strings.Contains(acts0, w) {
			t.Errorf("the strip actions lack %q", w)
		}
	}
	if strings.Contains(acts0, "<span") {
		t.Errorf("the strip actions carry a text label: %s", acts0)
	}
	for _, w := range []string{`aria-haspopup="dialog" aria-controls="gpwtpop" aria-expanded="false"`, `id="wtcount" hidden`, `<div class="gp-wtpop" id="gpwtpop" role="dialog" aria-label=`} {
		if !strings.Contains(page, w) {
			t.Errorf("the Worktrees button or popover lacks %q", w)
		}
	}
	top := page[strings.Index(page, `<div class="top">`):root]
	if strings.Contains(page, `id="drawer"`) {
		t.Error("git page retains retired search drawer")
	}
	for _, n := range []string{"gitdata", "gitpage", "ghandle"} {
		if strings.Contains(top, n) {
			t.Errorf("the top bar or drawer carries %q", n)
		}
	}
	for _, w := range []string{`data-git="fetch"`, `data-git="pull"`, `data-git="push"`, `id="glrows"`, `aria-label="commit graph"`, `data-lost="the dashboard did not answer"`,
		`id="gpempty"`, `id="gptoast"`} {
		if !strings.Contains(page, w) {
			t.Errorf("the git page lacks %q", w)
		}
	}
	for _, n := range []string{`data-git="commit"`, "gitpop", `id="gbody"`, `id="ghandle"`, `id="p-worktrees"`, `gp-tabs`, `data-gp-tab`, `id="gfiles"`, `id="gpanel"`,
		`gp-regions`, `id="wtcard"`} {
		if strings.Contains(page, n) {
			t.Errorf("the page carries %q", n)
		}
	}

	view.Git = nil
	regions, err = renderSessionRegions(view, nil)
	if err != nil {
		t.Fatal(err)
	}
	if page, err = renderSessionPage(view, regions, false, ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page, `id="gitpage"`) || strings.Contains(page, `id="gitdata"`) {
		t.Error("a page without a git read lacks the git page or carries a data carrier")
	}
}

// TestReadGitBadge pins the daemon's read on real repositories: branch,
// upstream standing, and counts; a detached HEAD; a root that is not a
// repository; and a root git cannot enter, which fails with git's reason.
func TestReadGitBadge(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	base := t.TempDir()
	origin, work := filepath.Join(base, "origin"), filepath.Join(base, "work")
	gitRun(t, base, "init", "-q", "-b", "main", origin)
	gitCommit(t, origin, "a")
	gitRun(t, base, "clone", "-q", origin, work)
	gitCommit(t, work, "b")
	if err := os.WriteFile(filepath.Join(work, "a"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "new"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}

	b := readGitBadge(work)
	if b.State != gitOK || b.Branch != "main" || b.Detached || b.Upstream != "origin/main" || b.Ahead != 1 || b.Behind != 0 || b.Modified != 1 || b.Untracked != 1 || b.Staged != 0 {
		t.Fatalf("work tree badge = %+v", b)
	}
	gitRun(t, work, "checkout", "-q", "--detach")
	if b = readGitBadge(work); b.State != gitOK || !b.Detached || b.Branch == "" || b.Upstream != "" {
		t.Fatalf("detached badge = %+v", b)
	}
	if b = readGitBadge(t.TempDir()); b.State != gitNoRepo || b.Err != "" {
		t.Fatalf("non-repository badge = %+v", b)
	}
	if b = readGitBadge(filepath.Join(base, "missing")); b.State != gitFailed || b.Err == "" {
		t.Fatalf("missing root badge = %+v", b)
	}
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	if testing.Short() {
		t.Skip("requires a real Git subprocess fixture")
	}

	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
}

func gitCommit(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, dir, "add", name)
	gitRun(t, dir, "commit", "-q", "-m", name)
}

// gitBadgeOn runs a fixture daemon with the git badge on f's read.
func gitBadgeOn(f *fakeGit) func(*DaemonOptions) {
	return func(o *DaemonOptions) {
		o.noGitBadge = false
		o.gitRead = f.read
	}
}

// TestGitRefreshRouteAndStream pins the badge end to end: the page renders
// it pending, an open stream starts the root's read and sends the badge, the
// refresh route needs the daemon's own Origin, and its
// read reaches the stream; the stream's close stops the reads.
func TestGitRefreshRouteAndStream(t *testing.T) {
	git := newFakeGit()
	f := startPageFixture(t, gitBadgeOn(git))
	f.d.git.gap = 0
	route := f.base + "/s/livesession/git"

	_, page := get(t, f.base+"/s/livesession?frame=1")
	if !strings.Contains(page, `id="gitdata" hidden data-state="pending"`) {
		t.Fatalf("page lacks the pending git data")
	}
	// No page watches the root yet: nothing is read.
	if code, _, raw := postJSON(t, route, f.base, ""); code != http.StatusNoContent {
		t.Fatalf("refresh with no stream = %d %s, want 204", code, raw)
	}
	for _, origin := range []string{"", "null", "http://evil.example"} {
		if code, header, _ := postJSON(t, route, origin, ""); code != http.StatusForbidden {
			t.Errorf("refresh with Origin %q = %d, want 403", origin, code)
		} else {
			assertNoCORS(t, header)
		}
	}
	if code, _ := get(t, route); code != http.StatusMethodNotAllowed {
		t.Errorf("GET refresh = %d, want 405", code)
	}
	if code, _, _ := postJSON(t, f.base+"/s/nosuchsession/git", f.base, ""); code != http.StatusNotFound {
		t.Errorf("refresh of an unknown session = %d, want 404", code)
	}
	if n := git.readCount(f.project); n != 0 {
		t.Fatalf("reads before any stream = %d", n)
	}

	client := &http.Client{Transport: localhostTestHTTPTransport()}
	resp, err := client.Get(f.base + "/s/livesession/events?frame=1&h=" + heldOf(page) + ",mode." + newRegion(modeLive).Hash)
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan sseEvent, 16)
	go readEvents(t, bufio.NewReader(resp.Body), events)
	gitEvent := func(want string) {
		t.Helper()
		for {
			ev, ok := nextRegion(t, events, 2*time.Second)
			if !ok {
				t.Fatalf("no git region carrying %q", want)
			}
			if ev.Name == regionGit && strings.Contains(ev.HTML, want) {
				return
			}
		}
	}
	gitEvent(`data-ahead="1"`)

	if code, _, raw := postJSON(t, route, f.base, ""); code != http.StatusNoContent {
		t.Fatalf("refresh = %d %s, want 204", code, raw)
	}
	gitEvent(`data-ahead="2"`)

	resp.Body.Close()
	waitFor(t, "the root to be dropped", func() bool { return watched(f.d.git) == 0 })
	if n := git.readCount(f.project); n != 2 {
		t.Fatalf("reads = %d, want 2", n)
	}
}

// TestGitBadgeFollowsTheSnapshot pins follow on the watcher: a snapshot whose
// repo figures differ from the badge's read asks for a read, the same
// snapshot again asks for nothing even while the two still disagree, one
// that agrees with the read asks for nothing, and neither does a snapshot
// without a branch or of a root no page watches.
func TestGitBadgeFollowsTheSnapshot(t *testing.T) {
	f := newFakeGit()
	g, _ := newTestWatcher(t, f)
	g.gap = 0
	repo := func(ahead int) wslive.Repo {
		return wslive.Repo{Folder: "repo", Branch: "main", Upstream: "origin/main", Ahead: ahead}
	}
	// Before the first read lands nothing is asked for: that read is fresh.
	f.gate = make(chan struct{})
	release := g.watch("/repo")
	defer release()
	g.follow("/repo", "s1", repo(1))
	f.gate <- struct{}{}
	expectRead(t, f, "/repo") // the first read: ahead 1
	f.gate = nil
	expectNoRead(t, f)

	g.follow("/repo", "s1", repo(17))
	expectRead(t, f, "/repo") // ahead 2
	g.follow("/repo", "s1", repo(17))
	expectNoRead(t, f)

	waitFor(t, "the read to be stored", func() bool { return g.badge("/repo").Ahead == 2 })
	g.follow("/repo", "s1", repo(2)) // changed, but agrees with the read
	expectNoRead(t, f)

	g.follow("/repo", "s1", wslive.Repo{Folder: "repo"})
	g.follow("/other", "s1", repo(5))
	expectNoRead(t, f)

	g.follow("/repo", "s1", wslive.Repo{Folder: "repo", Branch: "main", Upstream: "origin/main", Ahead: 2, Modified: 1})
	expectRead(t, f, "/repo")
}

// TestGitBadgeFollowsTheStreamedSnapshot: a session page's stream hands its
// snapshot's repo figures to follow, so a snapshot change reads the badge
// again, and a snapshot that changed elsewhere does not.
func TestGitBadgeFollowsTheStreamedSnapshot(t *testing.T) {
	git := newFakeGit()
	f := startPageFixture(t, gitBadgeOn(git))
	f.d.git.gap = 0
	snapshot := func(reply string, ahead int) {
		writeSnapshot(t, f.dir, "livesession", &wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 30000,
			Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying}, Reply: &wslive.Reply{Text: reply}},
			Repo: &wslive.Repo{Folder: "p", Branch: "main", Upstream: "origin/main", Ahead: ahead}})
		// Direct broker injection also models the real index read's signal
		// invalidation; no per-render TTL bypass is involved.
		f.d.snapshots.Invalidate(f.dir, "livesession")
		f.d.broker.wake("livesession")
	}
	snapshot("first reply", 1)
	_, page := get(t, f.base+"/s/livesession?frame=1")
	client := &http.Client{Transport: localhostTestHTTPTransport()}
	resp, err := client.Get(f.base + "/s/livesession/events?frame=1&h=" + heldOf(page) + ",mode." + newRegion(modeLive).Hash)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	events := make(chan sseEvent, 64)
	go readEvents(t, bufio.NewReader(resp.Body), events)
	waitRegion := func(name, want string) {
		t.Helper()
		for {
			ev, ok := nextRegion(t, events, 5*time.Second)
			if !ok {
				t.Fatalf("no %s region carrying %q", name, want)
			}
			if ev.Name == name && strings.Contains(ev.HTML, want) {
				return
			}
		}
	}
	expectRead(t, git, f.project)
	waitRegion(regionGit, `data-ahead="1"`)

	snapshot("first reply", 17)
	expectRead(t, git, f.project)
	waitRegion(regionGit, `data-ahead="2"`)

	snapshot("second reply", 17)
	waitRegion("convlive", "second reply")
	expectNoRead(t, git)
}

// TestBadgeGitCommandUsesResolvedGit: the badge runs the git wsgit resolved
// under the current PATH, resolves again when PATH changes, and leaves the
// bare name when no git is found.
func TestBadgeGitCommandUsesResolvedGit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake git is a shell script")
	}
	fakeGitDir := func() (dir, path string) {
		dir = t.TempDir()
		path = filepath.Join(dir, "git")
		if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return dir, path
	}
	ctx := context.Background()
	dir1, git1 := fakeGitDir()
	t.Setenv("PATH", dir1)
	// Args[0] tells a resolved path from a bare "git": exec resolves a bare
	// name's Path itself, so Path alone would pass without the resolver.
	if cmd := badgeGitCommand(ctx, t.TempDir(), "status"); cmd.Path != git1 || cmd.Args[0] != git1 {
		t.Fatalf("command runs %q (args[0] %q), want the resolved %q", cmd.Path, cmd.Args[0], git1)
	}
	dir2, git2 := fakeGitDir()
	t.Setenv("PATH", dir2)
	if cmd := badgeGitCommand(ctx, t.TempDir(), "status"); cmd.Path != git2 || cmd.Args[0] != git2 {
		t.Fatalf("after a PATH change the command runs %q (args[0] %q), want %q", cmd.Path, cmd.Args[0], git2)
	}
	t.Setenv("PATH", t.TempDir())
	cmd := badgeGitCommand(ctx, t.TempDir(), "status")
	if cmd.Args[0] != "git" {
		t.Fatalf("a failed resolution must leave the bare name, got %q", cmd.Args[0])
	}
	if !slices.Contains(cmd.Env, "LC_ALL=C") {
		t.Fatalf("command env lacks LC_ALL=C")
	}
}

// --- Canonical worktree retention tests (261222 Phase 1) ---
//
// Helpers below use only wstestutil positive waits: channel receives are
// nonblocking predicates inside wstestutil.Wait, and every negative
// assertion (no read / no spawn) runs only after a causal barrier -- a
// probe signal plus the worker's next timer registration, which the worker
// reaches only after its gate decision -- so no raw sleeps or per-test
// timeouts appear in the new tests.

type gitRetentionClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *gitRetentionClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *gitRetentionClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// recvRetention receives one value from ch under the unified wait budget.
func recvRetention[T any](t *testing.T, what string, ch <-chan T) T {
	t.Helper()
	got, _ := wstestutil.WaitSignalOr(t, what, nil, ch)
	return got
}

func newRetentionWatcher(t *testing.T, read func(string) GitBadge) (*gitWatcher, chan string, *gitRetentionClock, *fakeGit) {
	t.Helper()
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	changed := make(chan string, 128)
	g := newGitWatcher(read, func(root string) { changed <- root }, stop)
	clock := &gitRetentionClock{now: time.Unix(1700000000, 0)}
	timers := newFakeGit()
	g.now = clock.Now
	g.after = timers.after
	g.gap = 0
	return g, changed, clock, timers
}

func retentionIdleLen(g *gitWatcher) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.idle)
}

func retentionAliasLen(g *gitWatcher) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.aliases)
}

func waitRetentionIdle(t *testing.T, g *gitWatcher, n int) {
	t.Helper()
	wstestutil.Wait(t, "retained idle entries", func() (bool, string) {
		if got := retentionIdleLen(g); got != n {
			return false, "idle count mismatch"
		}
		return watched(g) == 0, "worker still active"
	})
}

// retentionSyntheticRepo creates a directory whose .git directory resolves
// its admin identity without spawning git: identity lookup needs only the
// .git entry, while reads/probes are injected.
func retentionSyntheticRepo(t *testing.T, parent, name string) string {
	t.Helper()
	dir := filepath.Join(parent, name)
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func retentionSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unsupported here: %v", err)
	}
}

func retentionIsHexDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

type retentionProbe struct {
	mu      sync.Mutex
	stamp   string
	roots   []string
	entered chan string
}

func newRetentionProbe(stamp string) *retentionProbe {
	return &retentionProbe{stamp: stamp, entered: make(chan string, 128)}
}

func (p *retentionProbe) probe(root string) (string, error) {
	p.mu.Lock()
	p.roots = append(p.roots, root)
	stamp := p.stamp
	p.mu.Unlock()
	p.entered <- root
	return stamp, nil
}

func (p *retentionProbe) setStamp(s string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stamp = s
}

func (p *retentionProbe) recorded() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.roots)
}

type retentionCountingRunner struct {
	gitBadgeRunner
	calls atomic.Int32
}

func (r *retentionCountingRunner) RunGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	r.calls.Add(1)
	return r.gitBadgeRunner.RunGit(ctx, root, args...)
}

// TestGitRetentionRealRepoStableRestoreSpawnsNoGit: on a real repository the
// retained gate survives the last viewer's leaving (passive release), so an
// ordinary restore to the same worktree -- here through a subdirectory
// spelling -- probes the metadata stamp, finds it unchanged, and spawns no
// new git process. A later real stamp change (a commit) forces a fresh read
// when the interval tick fires. Barriers: probe signals and timer
// registrations, both reached only after the worker's gate decision.
func TestGitRetentionRealRepoStableRestoreSpawnsNoGit(t *testing.T) {
	work := diffRepo(t)
	run := &retentionCountingRunner{}
	readDone := make(chan string, 16)
	read := func(root string) GitBadge {
		b := readGitBadgeWith(context.Background(), run, root)
		readDone <- root
		return b
	}
	g, changed, clock, timers := newRetentionWatcher(t, read)
	probeEntered := make(chan string, 16)
	g.probe = func(root string) (string, error) {
		stamp, err := gitMetadataStamp(root)
		probeEntered <- root
		return stamp, err
	}
	id := gitIdentityFor(work)
	if id.admin == "" || id.worktreeKey == "" {
		t.Fatalf("real repo did not resolve: %+v", id)
	}

	release := g.watch(work)
	if got := recvRetention(t, "first real read", readDone); got != id.worktree {
		t.Fatalf("first read ran in %q, want operational top %q", got, id.worktree)
	}
	_ = recvRetention(t, "first changed wake", changed)
	_ = recvRetention(t, "first interval wait", timers.waits)
	_ = recvRetention(t, "first probe signal", probeEntered)
	firstCalls := run.calls.Load()
	if firstCalls != 2 {
		t.Fatalf("clean real read spawns = %d, want 2", firstCalls)
	}
	completed := g.badge(work)
	if completed == nil || completed.State != gitOK || completed.WorktreeKey != id.worktreeKey {
		t.Fatalf("completed badge = %+v, want ok with key %q", completed, id.worktreeKey)
	}

	// Passive release: the worker exits and the badge+gate stay idle.
	release()
	waitRetentionIdle(t, g, 1)
	if retained := g.badge(work); retained == nil || retained.State != gitOK || retained.WorktreeKey != id.worktreeKey || retained.Branch != completed.Branch {
		t.Fatalf("retained badge = %+v", retained)
	}

	// Ordinary restore through a nested spelling: probe runs on the
	// operational top, the unchanged stamp suppresses the read, and the
	// suppression is proven by the next timer registration.
	sub := filepath.Join(work, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	release = g.watch(sub)
	defer release()
	if got := recvRetention(t, "restore probe", probeEntered); got != id.worktree {
		t.Fatalf("restore probe ran in %q, want operational top %q", got, id.worktree)
	}
	suppressWait := recvRetention(t, "suppression interval wait", timers.waits)
	if calls := run.calls.Load(); calls != firstCalls {
		t.Fatalf("stable ordinary restore spawned git: calls %d -> %d, want zero new", firstCalls, calls)
	}
	select {
	case root := <-readDone:
		t.Fatalf("stable ordinary restore re-read %q", root)
	default:
	}
	if restored := g.badge(work); restored == nil || restored.State != gitOK || restored.WorktreeKey != id.worktreeKey {
		t.Fatalf("restored badge = %+v", restored)
	}

	// A real metadata stamp change re-reads on the next tick.
	gitCommit(t, work, "b")
	suppressWait.ch <- clock.Now()
	if got := recvRetention(t, "read after stamp change", readDone); got != id.worktree {
		t.Fatalf("stamp-change read ran in %q", got)
	}
	_ = recvRetention(t, "interval wait after stamp-change read", timers.waits)
	if calls := run.calls.Load(); calls <= firstCalls {
		t.Fatalf("stamp change did not re-read: calls = %d", calls)
	}
}

// TestGitRetentionStampSafetyForcedAndIdleRefresh: with a fake clock, fake
// timer and injected probe, retention re-reads exactly on safety-deadline
// expiry, stamp change, forced refresh, watchFresh and idle-refresh
// invalidation -- and suppresses an unchanged ordinary restore in between.
func TestGitRetentionStampSafetyForcedAndIdleRefresh(t *testing.T) {
	parent := t.TempDir()
	repo := retentionSyntheticRepo(t, parent, "repo")
	id := gitIdentityFor(repo)
	if id.admin == "" {
		t.Fatalf("synthetic repo did not resolve: %+v", id)
	}
	f := newFakeGit()
	g, changed, clock, timers := newRetentionWatcher(t, f.read)
	probe := newRetentionProbe("stamp-1")
	g.probe = probe.probe
	g.probeFresh = probe.probe

	expectPhaseRead := func(wantCount int) {
		t.Helper()
		if got := recvRetention(t, "fake read", f.reads); got != id.worktree {
			t.Fatalf("read ran in %q, want operational top %q", got, id.worktree)
		}
		_ = recvRetention(t, "changed wake", changed)
		_ = recvRetention(t, "interval wait", timers.waits)
		_ = recvRetention(t, "phase probe signal", probe.entered)
		if n := f.readCount(id.worktree); n != wantCount {
			t.Fatalf("reads = %d, want %d", n, wantCount)
		}
	}
	releaseIdle := func() {
		t.Helper()
		waitRetentionIdle(t, g, 1)
	}

	release := g.watch(repo)
	expectPhaseRead(1)
	release()
	releaseIdle()

	// Safety deadline: same stamp, clock at/past gate+gitSafetyInterval.
	clock.Advance(gitSafetyInterval)
	release = g.watch(repo)
	expectPhaseRead(2)
	release()
	releaseIdle()

	// Stamp change.
	probe.setStamp("stamp-2")
	release = g.watch(repo)
	expectPhaseRead(3)

	// Unchanged ordinary restore is suppressed (probe + timer barriers).
	release()
	releaseIdle()
	release = g.watch(repo)
	defer release()
	_ = recvRetention(t, "unchanged restore probe", probe.entered)
	_ = recvRetention(t, "unchanged restore suppressed wait", timers.waits)
	if n := f.readCount(id.worktree); n != 3 {
		t.Fatalf("unchanged restore re-read: reads = %d, want 3", n)
	}

	// Forced refresh while watched.
	if !g.refresh(repo) {
		t.Fatal("refresh of watched root refused")
	}
	expectPhaseRead(4)
	release()
	releaseIdle()

	// watchFresh forces even with an unchanged stamp.
	release = g.watchFresh(repo)
	expectPhaseRead(5)
	release()
	releaseIdle()

	// Refresh while idle performs no hidden read but invalidates the
	// retained gate, so the next ordinary restore re-reads.
	if g.refresh(repo) {
		t.Fatal("idle refresh reported a watched read")
	}
	if n := f.readCount(id.worktree); n != 5 {
		t.Fatalf("idle refresh read hidden: reads = %d, want 5", n)
	}
	release = g.watch(repo)
	expectPhaseRead(6)
	release()
	releaseIdle()
}

// TestGitWorktreeAliasDedupAndWakePerSpelling: subdirectory,
// trailing-separator and dot spellings of one worktree resolve to one
// canonical key and one watcher; a changed read wakes every actively
// watched spelling exactly once; spellings die with their last viewer.
func TestGitWorktreeAliasDedupAndWakePerSpelling(t *testing.T) {
	parent := t.TempDir()
	repo := retentionSyntheticRepo(t, parent, "repo")
	sub := filepath.Join(repo, "sub")

	base := gitIdentityFor(repo)
	if base.admin == "" || !retentionIsHexDigest(base.worktreeKey) {
		t.Fatalf("identity = %+v", base)
	}
	if strings.Contains(base.worktreeKey, repo) || base.worktreeKey == base.admin || base.worktreeKey == gitKey(repo) {
		t.Fatalf("worktree key %q is not opaque", base.worktreeKey)
	}
	for name, spelling := range map[string]string{
		"trailing separator": repo + string(filepath.Separator),
		"dot":                filepath.Join(repo, "."),
		"dotdot":             filepath.Join(repo, "sub", ".."),
		"nested":             sub,
	} {
		got := gitIdentityFor(spelling)
		if got.key != base.key || got.worktreeKey != base.worktreeKey || got.worktree != base.worktree || got.admin != base.admin {
			t.Errorf("%s spelling %q identity = %+v, want %+v", name, spelling, got, base)
		}
	}
	if runtime.GOOS == "windows" {
		mixedCase := filepath.Join(parent, "RePo", "sUb")
		if got := gitIdentityFor(mixedCase); got.key != base.key {
			t.Errorf("windows case spelling identity = %+v, want key of %+v", got, base)
		}
		native := filepath.Join(parent, "repo", "sub")
		if got := gitIdentityFor(native); got.key != base.key {
			t.Errorf("windows native-separator identity = %+v, want key of %+v", got, base)
		}
		if got := gitKey(strings.ReplaceAll(repo, string(filepath.Separator), "/")); got != gitKey(repo) {
			t.Errorf("windows alternate-separator gitKey = %q, want %q", got, gitKey(repo))
		}
	}

	f := newFakeGit()
	g, changed, _, timers := newRetentionWatcher(t, f.read)
	probe := newRetentionProbe("stamp-1")
	g.probe = probe.probe
	g.probeFresh = probe.probe

	if pending := g.badge(repo); pending == nil || pending.State != gitPending || pending.WorktreeKey != base.worktreeKey {
		t.Fatalf("pending badge = %+v, want pending with opaque key", pending)
	}
	releaseTop := g.watch(repo)
	_ = recvRetention(t, "first read", f.reads)
	_ = recvRetention(t, "first changed wake", changed)
	_ = recvRetention(t, "first interval wait", timers.waits)

	releaseSub := g.watch(sub)
	// Admission of a new spelling to a badged root wakes that spelling
	// alone, synchronously outside the lock, before any read it triggers.
	if got := recvRetention(t, "sub admission wake", changed); got != gitKey(sub) {
		t.Fatalf("sub admission wake = %q, want %q", got, gitKey(sub))
	}
	if n := watched(g); n != 1 {
		t.Fatalf("watched roots = %d, want 1 canonical root", n)
	}
	if n := retentionAliasLen(g); n != 2 {
		t.Fatalf("active spellings = %d, want 2", n)
	}
	if n := f.readCount(base.worktree); n != 1 {
		t.Fatalf("deduped spellings read %d times, want 1", n)
	}

	// One forced re-read wakes each watched spelling exactly once.
	if !g.refresh(repo) {
		t.Fatal("refresh refused")
	}
	_ = recvRetention(t, "second read", f.reads)
	woke := map[string]int{}
	for range 2 {
		woke[recvRetention(t, "per-spelling wake", changed)]++
	}
	for _, spelling := range []string{repo, sub} {
		if woke[gitKey(spelling)] != 1 {
			t.Fatalf("wakes = %v, want one per watched spelling", woke)
		}
	}
	_ = recvRetention(t, "second interval wait", timers.waits)

	releaseTop()
	releaseSub()
	waitRetentionIdle(t, g, 1)
	if n := retentionAliasLen(g); n != 0 {
		t.Fatalf("spellings survived their viewers: %d", n)
	}
	if retained := g.badge(repo); retained == nil || retained.State != gitOK || retained.WorktreeKey != base.worktreeKey {
		t.Fatalf("retained badge = %+v", retained)
	}
}

// TestGitWorktreeSymlinkAliasDedupAndWake isolates the optional symlink
// privilege from the portable alias and Windows path checks above.
func TestGitWorktreeSymlinkAliasDedupAndWake(t *testing.T) {
	parent := t.TempDir()
	repo := retentionSyntheticRepo(t, parent, "repo")
	link := filepath.Join(parent, "link")
	if err := os.Symlink(repo, link); err != nil {
		t.Skipf("symlink unsupported here: %v", err)
	}
	base := gitIdentityFor(repo)
	if got := gitIdentityFor(link); got.key != base.key || got.worktreeKey != base.worktreeKey {
		t.Fatalf("symlink identity = %+v, want %+v", got, base)
	}
	f := newFakeGit()
	g, changed, _, timers := newRetentionWatcher(t, f.read)
	probe := newRetentionProbe("stamp-1")
	g.probe = probe.probe
	g.probeFresh = probe.probe

	releaseRepo := g.watch(repo)
	_ = recvRetention(t, "symlink first read", f.reads)
	_ = recvRetention(t, "symlink first wake", changed)
	_ = recvRetention(t, "symlink first interval wait", timers.waits)
	releaseLink := g.watch(link)
	if got := recvRetention(t, "link admission wake", changed); got != gitKey(link) {
		t.Fatalf("link admission wake = %q, want %q", got, gitKey(link))
	}
	if watched(g) != 1 || retentionAliasLen(g) != 2 || f.readCount(base.worktree) != 1 {
		t.Fatalf("symlink watcher state: roots=%d aliases=%d reads=%d", watched(g), retentionAliasLen(g), f.readCount(base.worktree))
	}
	if !g.refresh(repo) {
		t.Fatal("symlink refresh refused")
	}
	_ = recvRetention(t, "symlink second read", f.reads)
	woke := map[string]int{}
	for range 2 {
		woke[recvRetention(t, "symlink per-spelling wake", changed)]++
	}
	for _, spelling := range []string{repo, link} {
		if woke[gitKey(spelling)] != 1 {
			t.Fatalf("symlink wakes = %v, want one per spelling", woke)
		}
	}
	_ = recvRetention(t, "symlink second interval wait", timers.waits)
	releaseRepo()
	releaseLink()
	waitRetentionIdle(t, g, 1)
}

// TestGitBadgeSlotReusesIdentityPerSource: one page source's slot
// resolves identity once for a stable project and then serves every
// recurring render (here the hidden sub-spelling's, after its watch is
// released) from RAM: no filesystem discovery, yet always the newest
// active or retained badge, past idle TTL expiry to pending. A project
// change re-resolves.
func TestGitBadgeSlotReusesIdentityPerSource(t *testing.T) {
	parent := t.TempDir()
	repo := retentionSyntheticRepo(t, parent, "repo")
	other := retentionSyntheticRepo(t, parent, "other")
	sub := filepath.Join(repo, "sub")

	f := newFakeGit()
	g, changed, clock, timers := newRetentionWatcher(t, f.read)
	probe := newRetentionProbe("stamp-1")
	g.probe = probe.probe
	g.probeFresh = probe.probe
	var resolves atomic.Int32
	g.resolveIdentity = func(root string) gitIdentity {
		resolves.Add(1)
		return gitIdentityFor(root)
	}

	releaseTop := g.watch(repo)
	_ = recvRetention(t, "slot first read", f.reads)
	_ = recvRetention(t, "slot first wake", changed)
	_ = recvRetention(t, "slot first interval wait", timers.waits)
	releaseSub := g.watch(sub)
	if got := recvRetention(t, "slot sub admission wake", changed); got != gitKey(sub) {
		t.Fatalf("sub admission wake = %q, want %q", got, gitKey(sub))
	}

	resolves.Store(0)
	slot := &gitBadgeSlot{}
	b := slot.badge(g, sub)
	if b == nil || b.Ahead != 1 || resolves.Load() != 1 {
		t.Fatalf("bound slot badge = %+v resolves=%d, want ahead 1 with one resolve", b, resolves.Load())
	}
	for range 3 {
		if b = slot.badge(g, sub); b == nil || b.Ahead != 1 {
			t.Fatalf("repeated slot badge = %+v", b)
		}
	}
	if n := resolves.Load(); n != 1 {
		t.Fatalf("repeated renders resolved %d times, want 1", n)
	}

	// Hidden: sub's watch released, top spelling refreshes the shared
	// badge. Slot renders keep consulting the newest badge, RAM only.
	releaseSub()
	wstestutil.Wait(t, "sub alias released", func() (bool, string) {
		return retentionAliasLen(g) == 1, "aliases"
	})
	if !g.refresh(repo) {
		t.Fatal("refresh refused")
	}
	_ = recvRetention(t, "slot refresh read", f.reads)
	if got := recvRetention(t, "slot refresh wake", changed); got != gitKey(repo) {
		t.Fatalf("refresh wake = %q, want only the visible spelling %q", got, gitKey(repo))
	}
	_ = recvRetention(t, "slot refresh interval wait", timers.waits)
	for range 3 {
		if b = slot.badge(g, sub); b == nil || b.Ahead != 2 {
			t.Fatalf("hidden slot badge = %+v, want newest ahead 2", b)
		}
	}
	if n := resolves.Load(); n != 1 {
		t.Fatalf("hidden renders resolved %d times, want 1", n)
	}

	// Idle retention serves the slot until its TTL expires; expiry falls
	// back to pending under the same bound identity, still unresolved-free.
	releaseTop()
	waitRetentionIdle(t, g, 1)
	if b = slot.badge(g, sub); b == nil || b.Ahead != 2 || b.State != gitOK {
		t.Fatalf("retained slot badge = %+v, want newest retained", b)
	}
	clock.Advance(gitBadgeIdleTTL + time.Second)
	if b = slot.badge(g, sub); b == nil || b.State != gitPending {
		t.Fatalf("expired slot badge = %+v, want pending", b)
	}
	if n := resolves.Load(); n != 1 {
		t.Fatalf("idle renders resolved %d times, want 1", n)
	}

	// A project change rebinds and re-resolves exactly once.
	wantKey := gitIdentityFor(other).worktreeKey
	if b = slot.badge(g, other); b == nil || b.State != gitPending || b.WorktreeKey != wantKey {
		t.Fatalf("rebound slot badge = %+v, want other pending %q", b, wantKey)
	}
	if n := resolves.Load(); n != 2 {
		t.Fatalf("project change resolves = %d, want 2", n)
	}
}

// TestGitDisplayPendingCompletedRetainedOpaqueKey: the opaque digest is
// present identically on pending, completed and retained badges of a
// resolved root, absent for an unresolved root, and an unresolved root is
// never retained.
func TestGitDisplayPendingCompletedRetainedOpaqueKey(t *testing.T) {
	parent := t.TempDir()
	repo := retentionSyntheticRepo(t, parent, "repo")
	plain := filepath.Join(parent, "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	id := gitIdentityFor(repo)
	if id.worktreeKey == "" || gitIdentityFor(plain).worktreeKey != "" {
		t.Fatalf("resolved/unresolved keys: %+v / %+v", id, gitIdentityFor(plain))
	}
	f := newFakeGit()
	gate := make(chan struct{}, 4)
	f.gate = gate
	t.Cleanup(func() { close(gate) })
	g, changed, _, timers := newRetentionWatcher(t, f.read)
	probe := newRetentionProbe("stamp-1")
	g.probe = probe.probe
	g.probeFresh = probe.probe

	if b := g.badge(repo); b == nil || b.State != gitPending || b.WorktreeKey != id.worktreeKey || b.Root != repo {
		t.Fatalf("pending before watch = %+v", b)
	}
	if b := g.badge(plain); b == nil || b.State != gitPending || b.WorktreeKey != "" {
		t.Fatalf("pending unresolved = %+v, want empty key", b)
	}
	release := g.watch(repo)
	if b := g.badge(repo); b == nil || b.State != gitPending || b.WorktreeKey != id.worktreeKey {
		t.Fatalf("pending during first read = %+v", b)
	}
	f.gate <- struct{}{}
	_ = recvRetention(t, "first read", f.reads)
	_ = recvRetention(t, "changed wake", changed)
	_ = recvRetention(t, "interval wait", timers.waits)
	if b := g.badge(repo); b == nil || b.State != gitOK || b.WorktreeKey != id.worktreeKey || !retentionIsHexDigest(b.WorktreeKey) {
		t.Fatalf("completed badge = %+v", b)
	}
	release()
	waitRetentionIdle(t, g, 1)
	if b := g.badge(repo); b == nil || b.State != gitOK || b.WorktreeKey != id.worktreeKey {
		t.Fatalf("retained badge = %+v", b)
	}

	// Unresolved root: read while watched, dropped outright on release.
	f.gate = nil
	releasePlain := g.watch(plain)
	_ = recvRetention(t, "plain read", f.reads)
	_ = recvRetention(t, "plain interval wait", timers.waits)
	releasePlain()
	waitRetentionIdle(t, g, 1) // unchanged: only the resolved repo is retained
	if b := g.badge(plain); b == nil || b.State != gitPending || b.WorktreeKey != "" {
		t.Fatalf("unresolved after release = %+v, want pending without key", b)
	}
}

// TestGitWorktreeLinkedSeparation: linked worktrees sharing a common dir
// keep distinct canonical keys, badges and retained entries, while every
// probe/read runs in the operational worktree top -- never the admin dir.
func TestGitWorktreeLinkedSeparation(t *testing.T) {
	mainDir, linkedDir, _ := makeLinkedWorktreeFixture(t)
	// Expected operational tops derived independently from the fixture
	// directories (symlink-resolved), never from the identity code under
	// test: a regression returning an admin directory as the top must fail.
	wantMainTop, err := filepath.EvalSymlinks(mainDir)
	if err != nil {
		t.Fatal(err)
	}
	wantLinkedTop, err := filepath.EvalSymlinks(linkedDir)
	if err != nil {
		t.Fatal(err)
	}
	idMain := gitIdentityFor(mainDir)
	idLinked := gitIdentityFor(linkedDir)
	if idMain.worktree != wantMainTop || idLinked.worktree != wantLinkedTop {
		t.Fatalf("tops = %q/%q, want fixture tops %q/%q", idMain.worktree, idLinked.worktree, wantMainTop, wantLinkedTop)
	}
	if idMain.worktree == idMain.admin || idLinked.worktree == idLinked.admin {
		t.Fatalf("admin returned as operational top: main=%+v linked=%+v", idMain, idLinked)
	}
	if idMain.admin == "" || idLinked.admin == "" || idMain.key == idLinked.key || idMain.worktreeKey == "" || idMain.worktreeKey == idLinked.worktreeKey {
		t.Fatalf("linked identities merged: main=%+v linked=%+v", idMain, idLinked)
	}
	if idMain.admin == idLinked.admin || idMain.worktree == idLinked.worktree {
		t.Fatalf("linked admin/top merged: main=%+v linked=%+v", idMain, idLinked)
	}

	var mu sync.Mutex
	readRoots := []string{}
	reads := make(chan string, 16)
	read := func(root string) GitBadge {
		mu.Lock()
		readRoots = append(readRoots, root)
		mu.Unlock()
		reads <- root
		branch := "main-branch"
		if root == wantLinkedTop {
			branch = "linked-branch"
		}
		return GitBadge{State: gitOK, Root: root, Repo: wslive.Repo{Branch: branch}}
	}
	g, changed, _, timers := newRetentionWatcher(t, read)
	probe := newRetentionProbe("stamp-1")
	g.probe = probe.probe
	g.probeFresh = probe.probe

	releaseMain := g.watch(mainDir)
	_ = recvRetention(t, "main read", reads)
	_ = recvRetention(t, "main changed", changed)
	_ = recvRetention(t, "main interval wait", timers.waits)
	releaseLinked := g.watch(linkedDir)
	_ = recvRetention(t, "linked read", reads)
	_ = recvRetention(t, "linked changed", changed)
	_ = recvRetention(t, "linked interval wait", timers.waits)
	if n := watched(g); n != 2 {
		t.Fatalf("watched roots = %d, want 2 linked worktrees", n)
	}
	mainBadge, linkedBadge := g.badge(mainDir), g.badge(linkedDir)
	if mainBadge.Branch != "main-branch" || linkedBadge.Branch != "linked-branch" || mainBadge.WorktreeKey != idMain.worktreeKey || linkedBadge.WorktreeKey != idLinked.worktreeKey {
		t.Fatalf("linked badges bled: main=%+v linked=%+v", mainBadge, linkedBadge)
	}

	releaseMain()
	releaseLinked()
	waitRetentionIdle(t, g, 2)
	if b := g.badge(mainDir); b.Branch != "main-branch" || b.WorktreeKey != idMain.worktreeKey {
		t.Fatalf("retained main = %+v", b)
	}
	if b := g.badge(linkedDir); b.Branch != "linked-branch" || b.WorktreeKey != idLinked.worktreeKey {
		t.Fatalf("retained linked = %+v", b)
	}

	// Operational top, never admin: every recorded probe/read root is one
	// of the two worktree tops.
	mu.Lock()
	for _, root := range readRoots {
		if root != wantMainTop && root != wantLinkedTop {
			t.Errorf("read ran in %q, want a worktree top", root)
		}
	}
	mu.Unlock()
	for _, root := range probe.recorded() {
		if root != wantMainTop && root != wantLinkedTop {
			t.Errorf("probe ran in %q, want a worktree top", root)
		}
	}
}

// TestGitIdleTTLExpiryAndCapEviction: an entry expires exactly at its TTL
// (fake clock), the cache holds at most idleCap entries, and eviction
// removes exactly the least recently used entry (a badge touch counts as
// use), keeping the list size bounded -- the O(1) LRU behavior.
func TestGitIdleTTLExpiryAndCapEviction(t *testing.T) {
	parent := t.TempDir()
	repos := map[string]string{}
	for _, name := range []string{"a", "b", "c", "d"} {
		repos[name] = retentionSyntheticRepo(t, parent, name)
	}
	f := newFakeGit()
	f.still = true
	g, _, clock, timers := newRetentionWatcher(t, f.read)
	g.idleTTL = time.Minute
	g.idleCap = 3
	probe := newRetentionProbe("stamp-1")
	g.probe = probe.probe
	g.probeFresh = probe.probe

	watchReadRelease := func(name string, idleWant int) {
		t.Helper()
		release := g.watch(repos[name])
		_ = recvRetention(t, "read of "+name, f.reads)
		_ = recvRetention(t, "interval wait of "+name, timers.waits)
		release()
		waitRetentionIdle(t, g, idleWant)
	}

	// TTL: retained until idleSince+TTL, pending at exactly that instant.
	watchReadRelease("a", 1)
	clock.Advance(g.idleTTL)
	if b := g.badge(repos["a"]); b == nil || b.State != gitPending {
		t.Fatalf("badge at TTL expiry = %+v, want pending", b)
	}
	if n := retentionIdleLen(g); n != 0 {
		t.Fatalf("expired entry kept: idle = %d", n)
	}
	watchReadRelease("a", 1)
	watchReadRelease("b", 2)
	watchReadRelease("c", 3)

	// Touch a (LRU order a,c,b), then adding d evicts exactly b.
	if b := g.badge(repos["a"]); b.State != gitOK {
		t.Fatalf("touch badge = %+v", b)
	}
	watchReadRelease("d", 3)
	g.mu.Lock()
	listLen := g.idleList.Len()
	g.mu.Unlock()
	if listLen != 3 {
		t.Fatalf("idle list len = %d, want cap 3", listLen)
	}
	if b := g.badge(repos["b"]); b == nil || b.State != gitPending {
		t.Fatalf("evicted b = %+v, want pending", b)
	}
	for _, name := range []string{"a", "c", "d"} {
		if b := g.badge(repos[name]); b == nil || b.State != gitOK {
			t.Fatalf("retained %s = %+v, want ok", name, b)
		}
	}
}

// TestGitRetentionRetargetedSymlinkNoBleed: after a symlink is retargeted
// from one worktree to another while idle, lookups through it resolve the
// new worktree -- the old worktree's retained counts never bleed through.
func TestGitRetentionRetargetedSymlinkNoBleed(t *testing.T) {
	parent := t.TempDir()
	repoA := retentionSyntheticRepo(t, parent, "a")
	repoB := retentionSyntheticRepo(t, parent, "b")
	idA, idB := gitIdentityFor(repoA), gitIdentityFor(repoB)
	link := filepath.Join(parent, "link")
	retentionSymlink(t, repoA, link)

	read := func(root string) GitBadge {
		branch := "branch-b"
		if root == idA.worktree {
			branch = "branch-a"
		}
		return GitBadge{State: gitOK, Root: root, Repo: wslive.Repo{Branch: branch}}
	}
	g, changed, _, timers := newRetentionWatcher(t, read)
	probe := newRetentionProbe("stamp-1")
	g.probe = probe.probe
	g.probeFresh = probe.probe

	release := g.watch(link)
	_ = recvRetention(t, "changed wake for a", changed)
	_ = recvRetention(t, "interval wait for a", timers.waits)
	if b := g.badge(link); b == nil || b.Branch != "branch-a" || b.WorktreeKey != idA.worktreeKey {
		t.Fatalf("badge via link to a = %+v", b)
	}
	release()
	waitRetentionIdle(t, g, 1)

	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	retentionSymlink(t, repoB, link)
	if b := g.badge(link); b == nil || b.State != gitPending || b.WorktreeKey != idB.worktreeKey {
		t.Fatalf("retargeted badge = %+v, want b pending (no bleed from a)", b)
	}
	release = g.watch(link)
	defer release()
	_ = recvRetention(t, "changed wake for b", changed)
	_ = recvRetention(t, "interval wait for b", timers.waits)
	if b := g.badge(repoA); b == nil || b.Branch != "branch-a" {
		t.Fatalf("a retained after retarget = %+v", b)
	}
	if b := g.badge(link); b == nil || b.Branch != "branch-b" || b.WorktreeKey != idB.worktreeKey {
		t.Fatalf("b badge via retargeted link = %+v", b)
	}
	release()
	waitRetentionIdle(t, g, 2)
}

// TestGitRetentionFastReattachNoOverlap: releasing and immediately
// reattaching while a read is in flight joins the same worker (reads never
// overlap, and the burst still reads once), and a fast reattach after the
// worker exits restores the retained gate non-forced, suppressing a
// redundant read.
func TestGitRetentionFastReattachNoOverlap(t *testing.T) {
	parent := t.TempDir()
	repo := retentionSyntheticRepo(t, parent, "repo")
	id := gitIdentityFor(repo)
	entered := make(chan struct{}, 4)
	gate := make(chan struct{}, 1)
	t.Cleanup(func() { close(gate) })
	var inFlight, maxInFlight, reads atomic.Int32
	read := func(root string) GitBadge {
		cur := inFlight.Add(1)
		for {
			max := maxInFlight.Load()
			if cur <= max || maxInFlight.CompareAndSwap(max, cur) {
				break
			}
		}
		entered <- struct{}{}
		<-gate
		inFlight.Add(-1)
		reads.Add(1)
		return GitBadge{State: gitOK, Root: root, Repo: wslive.Repo{Branch: "main", Ahead: 1}}
	}
	g, changed, _, timers := newRetentionWatcher(t, read)
	probe := newRetentionProbe("stamp-1")
	g.probe = probe.probe
	g.probeFresh = probe.probe

	release := g.watch(repo)
	_ = recvRetention(t, "restore probe signal", probe.entered)
	wstestutil.WaitSignal(t, "read entered", entered)
	// Viewer leaves and a new one attaches while the read is in flight:
	// the join is synchronous, so this cannot race the worker's exit.
	release()
	release = g.watch(repo)
	gate <- struct{}{}
	_ = recvRetention(t, "changed wake", changed)
	_ = recvRetention(t, "post-read interval wait", timers.waits)
	// The consumed-through wake loop probes again (non-forced) and the
	// fresh gate suppresses a second read.
	if got := recvRetention(t, "post-read probe", probe.entered); got != id.worktree {
		t.Fatalf("post-read probe in %q", got)
	}
	_ = recvRetention(t, "suppression interval wait", timers.waits)
	if n := reads.Load(); n != 1 {
		t.Fatalf("fast reattach burst reads = %d, want 1", n)
	}

	// Fast reattach after the worker has exited on idle retention.
	release()
	waitRetentionIdle(t, g, 1)
	release = g.watch(repo)
	defer release()
	_ = recvRetention(t, "idle-restore probe", probe.entered)
	_ = recvRetention(t, "idle-restore suppressed wait", timers.waits)
	if n := reads.Load(); n != 1 {
		t.Fatalf("idle fast reattach reads = %d, want still 1", n)
	}
	if m := maxInFlight.Load(); m != 1 {
		t.Fatalf("concurrent reads peaked at %d, want 1", m)
	}
	release()
	waitRetentionIdle(t, g, 1)
}
