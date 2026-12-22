package wsdashboard

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/net/websocket"
)

func TestFreshGitWatchRefreshesAnAlreadySharedRoot(t *testing.T) {
	fake := newFakeGit()
	g, _ := newTestWatcher(t, fake)
	g.gap = 0
	g.probe = func(string) (string, error) { return "unchanged", nil }
	a := g.watch("/repo")
	defer a()
	expectRead(t, fake, "/repo")
	_ = nextWait(t, fake, gitReadInterval)
	b := g.watchFresh("/repo")
	expectRead(t, fake, "/repo")
	_ = nextWait(t, fake, gitReadInterval)
	b() // A remains visible while B hides and resumes.
	b = g.watchFresh("/repo")
	defer b()
	expectRead(t, fake, "/repo")
	if fake.readCount("/repo") != 3 {
		t.Fatal("shared visible resumption suppressed a complete read")
	}
}

func TestFreshRailWatchRefreshesWithAnotherViewer(t *testing.T) {
	fake := &railFakeRead{reads: map[string]int{}}
	timers := newFakeGit()
	stop := make(chan struct{})
	defer close(stop)
	l := newRailLister(fake.read, nil, stop)
	l.after = timers.after
	var clock atomic.Int64
	clock.Store(time.Unix(1700000000, 0).UnixNano())
	l.now = func() time.Time { return time.Unix(0, clock.Load()) }
	l.probe = func(string) (string, error) { return "unchanged", nil }
	l.lists(map[string][]Registration{"/repo": nil})
	a := l.watch()
	defer a()
	_ = nextWait(t, timers, 3*time.Minute)
	b := l.watchFresh()
	tick := nextWait(t, timers, gitRefreshGap)
	for range 10 {
		release := l.watchFresh()
		release()
	}
	if fake.count("/repo") != 1 {
		t.Fatal("resumption inside the minimum gap launched git")
	}
	clock.Add(int64(gitRefreshGap))
	tick.ch <- l.now()
	_ = nextWait(t, timers, 3*time.Minute)
	if fake.count("/repo") != 2 {
		t.Fatal("resumption burst did not coalesce into one forced read")
	}
	b()
	b = l.watchFresh()
	tick = nextWait(t, timers, gitRefreshGap)
	b()
	a()
	clock.Add(int64(gitRefreshGap))
	tick.ch <- l.now()
	waitFor(t, "hidden rail gap to stop", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return !l.running })
	if fake.count("/repo") != 2 {
		t.Fatal("gap expiry read without consumers")
	}
	// The clock has passed the gap; a fresh viewer must force unchanged
	// metadata even after the previous worker exited without a read.
	b = l.watchFresh()
	defer b()
	_ = nextWait(t, timers, 3*time.Minute)
	if fake.count("/repo") != 3 {
		t.Fatal("visible rail resumption suppressed a complete read")
	}
}

// recvRetentionRegion receives the first region event named name whose
// HTML contains want, under the unified wait budget.
func recvRetentionRegion(t *testing.T, events <-chan sseEvent, name, want string) regionEvent {
	t.Helper()
	var got regionEvent
	wstestutil.Wait(t, "region event", func() (bool, string) {
		select {
		case ev, ok := <-events:
			if !ok || ev.name != "region" {
				return false, "non-region or closed event"
			}
			var re regionEvent
			if err := json.Unmarshal([]byte(ev.data), &re); err != nil {
				return false, "malformed region event"
			}
			if re.Name == name && strings.Contains(re.HTML, want) {
				got = re
				return true, ""
			}
			return false, "region mismatch"
		default:
			return false, "pending"
		}
	})
	return got
}

// TestVisibilitySessionGitDisplayReconnectRetainsWithoutRespawn: the actual
// display=1 WebSocket path over a frame=1 fragment page. The first
// connection reads once; after it closes the worker exits and its gate is
// retained passive-idle. An ordinary display=1 reconnect to the same
// worktree probes (non-forced) and the unchanged gate suppresses any new
// read while the retained badge is served; a forced hide/show on that
// connection (visibility false then true) goes through watchFresh and
// re-reads. Probe signals and timer registrations are the barriers.
func TestVisibilitySessionGitDisplayReconnectRetainsWithoutRespawn(t *testing.T) {
	git := newFakeGit()
	f := startPageFixture(t, gitBadgeOn(git))
	// Resolved identity for the fixture project: a bare .git directory is
	// enough for lookupGitAdminDir; reads/probes stay injected.
	if err := os.MkdirAll(filepath.Join(f.project, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	id := gitIdentityFor(f.project)
	if id.admin == "" || id.worktreeKey == "" {
		t.Fatalf("fixture project did not resolve: %+v", id)
	}
	clock := &gitRetentionClock{now: time.Unix(1700000000, 0)}
	timers := newFakeGit()
	f.d.git.gap = 0
	f.d.git.now = clock.Now
	f.d.git.after = timers.after
	probeEntered := make(chan string, 16)
	var probeCalls, freshCalls atomic.Int32
	f.d.git.probe = func(root string) (string, error) {
		probeCalls.Add(1)
		probeEntered <- root
		return "stamp-1", nil
	}
	f.d.git.probeFresh = func(root string) (string, error) {
		freshCalls.Add(1)
		probeEntered <- root
		return "stamp-1", nil
	}

	// First display=1 connection on the fragment page: one ordinary read.
	first := openWS(t, f.base, "/s/livesession/events?frame=1&display=1", f.base, true)
	if got := recvRetention(t, "first probe", probeEntered); got != id.worktree {
		t.Fatalf("first probe in %q, want operational top %q", got, id.worktree)
	}
	if got := recvRetention(t, "first git read", git.reads); got != id.worktree {
		t.Fatalf("first read in %q, want operational top %q", got, id.worktree)
	}
	_ = recvRetention(t, "first interval wait", timers.waits)
	firstRegion := recvRetentionRegion(t, first.events, regionGit, `data-ahead="1"`)
	if !strings.Contains(firstRegion.HTML, `data-state="ok"`) {
		t.Fatalf("first git region = %q, want ok carrier", firstRegion.HTML)
	}
	completedKey := f.d.git.badge(f.project).WorktreeKey
	if completedKey != id.worktreeKey {
		t.Fatalf("completed badge key = %q, want %q", completedKey, id.worktreeKey)
	}

	// Disconnect: worker exits, badge+gate retained passive-idle.
	if err := first.conn.Close(); err != nil {
		t.Fatal(err)
	}
	waitRetentionIdle(t, f.d.git, 1)

	if code, _, body := fetchFragment(t, http.MethodGet, f.base+"/s/boardsession/fragment?frame=1&regions=git"); code != http.StatusOK {
		t.Fatalf("board fragment = %d: %s", code, body)
	} else {
		var answer fragmentAnswer
		if err := json.Unmarshal([]byte(body), &answer); err != nil {
			t.Fatal(err)
		}
		gitRegion, ok := answer.Regions[regionGit]
		if !ok || !strings.Contains(gitRegion.HTML, `data-state="ok"`) || !strings.Contains(gitRegion.HTML, `data-ahead="1"`) {
			t.Fatalf("board fragment git region = %+v, want retained ok counts", gitRegion)
		}
	}
	if watched(f.d.git) != 0 {
		t.Fatalf("board fragment acquired git watch: %d", watched(f.d.git))
	}

	// Ordinary display=1 reconnect to the switched worktree: probe runs, the
	// unchanged retained gate suppresses the read (timer barrier), and the
	// retained badge is what the stream serves.
	second := openWS(t, f.base, "/s/boardsession/events?frame=1&display=1", f.base, true)
	if got := recvRetention(t, "reconnect probe", probeEntered); got != id.worktree {
		t.Fatalf("reconnect probe in %q", got)
	}
	_ = recvRetention(t, "reconnect suppression wait", timers.waits)
	if n := git.readCount(id.worktree); n != 1 {
		t.Fatalf("ordinary reconnect reads = %d, want 1 (no respawn)", n)
	}
	if probeCalls.Load() != 2 || freshCalls.Load() != 0 {
		t.Fatalf("probe/fresh calls = %d/%d, want 2/0 on ordinary reconnect", probeCalls.Load(), freshCalls.Load())
	}
	_ = recvRetentionRegion(t, second.events, regionGit, `data-ahead="1"`)
	if retained := f.d.git.badge(f.project); retained == nil || retained.State != gitOK || retained.WorktreeKey != completedKey {
		t.Fatalf("retained badge on reconnect = %+v", retained)
	}

	// Forced hide/show on the same connection: hide releases the watch
	// (worker exits, retention holds), show acquires watchFresh.
	if err := websocket.Message.Send(second.conn, `{"event":"visibility","visible":false}`); err != nil {
		t.Fatal(err)
	}
	waitRetentionIdle(t, f.d.git, 1)
	if err := websocket.Message.Send(second.conn, `{"event":"visibility","visible":true}`); err != nil {
		t.Fatal(err)
	}
	if got := recvRetention(t, "forced probe", probeEntered); got != id.worktree {
		t.Fatalf("forced probe in %q", got)
	}
	if got := recvRetention(t, "forced read", git.reads); got != id.worktree {
		t.Fatalf("forced read in %q", got)
	}
	_ = recvRetention(t, "forced interval wait", timers.waits)
	if freshCalls.Load() != 1 {
		t.Fatalf("fresh probe calls = %d, want 1 via watchFresh", freshCalls.Load())
	}
	if n := git.readCount(id.worktree); n != 2 {
		t.Fatalf("reads after hide/show = %d, want 2", n)
	}
	_ = recvRetentionRegion(t, second.events, regionGit, `data-ahead="2"`)
	if err := second.conn.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestVisibilitySessionGitAliasResumeCatchesUpWithoutReadChange: two
// sessions spell one worktree differently (A = project top, B = a
// subdirectory). B joins straight via display=1 with no new read, hides,
// and A then refreshes the shared badge to new counts through its own
// spelling. When B resumes, its forced read finds those same counts, so
// the unchanged-read suppression wakes nobody; B must still re-render to
// the current counts through the targeted admission wake for its newly
// reacquired spelling.
func TestVisibilitySessionGitAliasResumeCatchesUpWithoutReadChange(t *testing.T) {
	var ahead, readCount atomic.Int32
	ahead.Store(1)
	reads := make(chan string, 16)
	read := func(root string) GitBadge {
		readCount.Add(1)
		reads <- root
		return GitBadge{State: gitOK, Root: root, Repo: wslive.Repo{Branch: "main", Ahead: int(ahead.Load())}}
	}
	f := startPageFixture(t, func(o *DaemonOptions) { o.noGitBadge = false; o.gitRead = read })
	sub := filepath.Join(f.project, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(f.project, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	register(t, f.dir, "boardsession", sub, time.Now())
	f.d.Index().Refresh()
	wstestutil.Wait(t, "boardsession sub project", func() (bool, string) {
		s, ok := f.d.Index().Session("boardsession")
		return ok && s.Project == sub, "current project: " + s.Project
	})
	id := gitIdentityFor(f.project)
	if id.admin == "" {
		t.Fatalf("fixture project did not resolve: %+v", id)
	}
	clock := &gitRetentionClock{now: time.Unix(1700000000, 0)}
	timers := newFakeGit()
	f.d.git.gap = 0
	f.d.git.now = clock.Now
	f.d.git.after = timers.after
	probeEntered := make(chan string, 16)
	probe := func(root string) (string, error) { probeEntered <- root; return "stamp-1", nil }
	f.d.git.probe = probe
	f.d.git.probeFresh = probe

	a := openWS(t, f.base, "/s/livesession/events?frame=1&display=1", f.base, true)
	defer a.conn.Close()
	if got := recvRetention(t, "A read", reads); got != id.worktree {
		t.Fatalf("A read in %q, want %q", got, id.worktree)
	}
	_ = recvRetention(t, "A interval wait", timers.waits)
	_ = recvRetentionRegion(t, a.events, regionGit, `data-ahead="1"`)

	b := openWS(t, f.base, "/s/boardsession/events?frame=1&display=1", f.base, true)
	defer b.conn.Close()
	_ = recvRetentionRegion(t, b.events, regionGit, `data-ahead="1"`)
	// B's ordinary admission joins the running root without waking its
	// worker: the alias registration is the barrier, and no read can run
	// (no tick fired, no refresh) before it.
	wstestutil.Wait(t, "B spelling admitted", func() (bool, string) {
		return retentionAliasLen(f.d.git) == 2, "aliases"
	})
	if n := readCount.Load(); n != 1 {
		t.Fatalf("straight display=1 join reads = %d, want 1", n)
	}

	if err := websocket.Message.Send(b.conn, `{"event":"visibility","visible":false}`); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "B spelling released", func() (bool, string) {
		return retentionAliasLen(f.d.git) == 1, "aliases"
	})

	ahead.Store(2)
	if code, _, body := postJSON(t, f.base+"/s/livesession/git", f.base, ""); code != http.StatusNoContent {
		t.Fatalf("A git refresh = %d: %s", code, body)
	}
	_ = recvRetention(t, "A refresh read", reads)
	_ = recvRetention(t, "A refresh interval wait", timers.waits)
	_ = recvRetentionRegion(t, a.events, regionGit, `data-ahead="2"`)

	if err := websocket.Message.Send(b.conn, `{"event":"visibility","visible":true}`); err != nil {
		t.Fatal(err)
	}
	_ = recvRetentionRegion(t, b.events, regionGit, `data-ahead="2"`)
	if got := recvRetention(t, "B resume forced read", reads); got != id.worktree {
		t.Fatalf("B resume read in %q, want %q", got, id.worktree)
	}
	_ = recvRetention(t, "B resume interval wait", timers.waits)
	if n := readCount.Load(); n != 3 {
		t.Fatalf("reads = %d, want 3 (initial, A refresh, B forced)", n)
	}
}

// TestGitBadgeRenderSourceResolvesIdentityOncePerSource: recurring
// renders through one session page source (the hidden/filtered stream
// path) resolve the project identity only on the source's first render;
// a fresh source (new stream or fragment) is a cold lookup again.
func TestGitBadgeRenderSourceResolvesIdentityOncePerSource(t *testing.T) {
	git := newFakeGit()
	f := startPageFixture(t, gitBadgeOn(git))
	if err := os.MkdirAll(filepath.Join(f.project, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	var resolves atomic.Int32
	f.d.git.resolveIdentity = func(root string) gitIdentity {
		resolves.Add(1)
		return gitIdentityFor(root)
	}
	src := f.d.sessionPageSource("livesession", "en", "")
	pr := src.render(nil)
	if !pr.ok || pr.view == nil || pr.view.Git == nil {
		t.Fatalf("first render = %+v", pr)
	}
	if pr.view.Git.State != gitPending || pr.view.Git.WorktreeKey == "" {
		t.Fatalf("first render git = %+v, want pending with worktree key", pr.view.Git)
	}
	bound := resolves.Load()
	if bound < 1 {
		t.Fatalf("first render resolved %d times, want at least 1", bound)
	}
	for range 3 {
		pr = src.render(nil)
		if !pr.ok || pr.view == nil || pr.view.Git == nil {
			t.Fatalf("recurring render = %+v", pr)
		}
	}
	if n := resolves.Load(); n != bound {
		t.Fatalf("recurring renders resolved identity (%d -> %d), want RAM-only reuse", bound, n)
	}
	fresh := f.d.sessionPageSource("livesession", "en", "")
	_ = fresh.render(nil)
	if n := resolves.Load(); n != bound+1 {
		t.Fatalf("fresh source resolves = %d, want %d (one cold resolve)", n, bound+1)
	}
}
