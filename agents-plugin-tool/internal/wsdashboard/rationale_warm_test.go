package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsrationalecache"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// recordingWarmer delegates to a real manager and records the daemon's calls
// in order.
type recordingWarmer struct {
	m       *wsrationalecache.Manager
	errs    map[string]error
	mu      sync.Mutex
	events  []string
	enabled chan struct{}
}

func (r *recordingWarmer) Warm(ctx context.Context, runner wsgit.StdinStreamRunner, root string) error {
	err := r.errs[root]
	if err == nil && r.m != nil {
		err = r.m.Warm(ctx, runner, root)
	}
	r.mu.Lock()
	r.events = append(r.events, "warm "+root+" "+errString(err))
	r.mu.Unlock()
	return err
}

func (r *recordingWarmer) EnableLazyBackfill() {
	if r.m != nil {
		r.m.EnableLazyBackfill()
	}
	r.mu.Lock()
	r.events = append(r.events, "enable")
	r.mu.Unlock()
	close(r.enabled)
}

func (r *recordingWarmer) Close() error {
	if r.m != nil {
		return r.m.Close()
	}
	return nil
}

func (r *recordingWarmer) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.events...)
}

func errString(err error) string {
	if err == nil {
		return "ok"
	}
	return err.Error()
}

// stdinCountingRunner is real git that counts StreamGitStdin calls: a
// backfill feeds missing OIDs through stdin, a complete cache never does.
type stdinCountingRunner struct {
	wsgit.ExecRunner
	stdin atomic.Int32
}

func (r *stdinCountingRunner) StreamGitStdin(ctx context.Context, root string, stdin io.Reader, consume func(io.Reader) error, args ...string) error {
	r.stdin.Add(1)
	return r.ExecRunner.StreamGitStdin(ctx, root, stdin, consume, args...)
}

// blockedGitRunner blocks every git call until its ctx ends.
type blockedGitRunner struct {
	startedOnce, canceledOnce sync.Once
	started, canceled         chan struct{}
}

func (r *blockedGitRunner) block(ctx context.Context) error {
	r.startedOnce.Do(func() { close(r.started) })
	<-ctx.Done()
	r.canceledOnce.Do(func() { close(r.canceled) })
	return ctx.Err()
}

func (r *blockedGitRunner) RunGit(ctx context.Context, _ string, _ ...string) ([]byte, error) {
	return nil, r.block(ctx)
}

func (r *blockedGitRunner) StreamGit(ctx context.Context, _ string, _ func(io.Reader) error, _ ...string) error {
	return r.block(ctx)
}

func (r *blockedGitRunner) StreamGitStdin(ctx context.Context, _ string, _ io.Reader, _ func(io.Reader) error, _ ...string) error {
	return r.block(ctx)
}

// rationaleWarmRepo is a repository with two commits.
func rationaleWarmRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	gitRun(t, repo, "init", "-q")
	gitCommit(t, repo, "a")
	gitCommit(t, repo, "b")
	return repo
}

func writeWorkspacesFile(t *testing.T, paths ...string) string {
	t.Helper()
	doc := workspacesDoc{Version: 1}
	for _, p := range paths {
		doc.Workspaces = append(doc.Workspaces, workspaceRecord{Path: p})
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "workspaces.json")
	if err := os.WriteFile(file, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestRationaleWarmUpAfterDelayWarmsDistinctClonesThenEnablesLazy(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a disk-backed dashboard daemon with real git")
	}
	repo := rationaleWarmRepo(t)
	plain := t.TempDir()
	dir := t.TempDir()
	src := newFakeSource()
	now := time.Now()
	// Two sessions in one clone, a stored workspace of the same clone, and a
	// session outside any repository: one clone to warm.
	for id, project := range map[string]string{"warmrepoaa": repo, "warmrepobb": repo, "warmplaincc": plain} {
		register(t, dir, id, project, now)
		src.set(id, SessionData{})
	}
	m := wsrationalecache.NewManager(wsrationalecache.Options{State: wsstate.Options{CacheHome: t.TempDir()}})
	t.Cleanup(func() { _ = m.Close() })
	rec := &recordingWarmer{m: m, enabled: make(chan struct{})}
	fire := make(chan time.Time)
	asked := make(chan struct{})
	var askedFor atomic.Int64
	after := func(d time.Duration) <-chan time.Time {
		askedFor.Store(int64(d))
		close(asked)
		return fire
	}
	d, err := StartDaemon(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Version: "test", noGitBadge: true,
		Sessions: src, WorkspacesFile: writeWorkspacesFile(t, repo),
		rationaleWarmer: rec, rationaleWarmAfter: after,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	// The delay is requested only once the initial refresh is done, and
	// nothing is warmed (nor lazy enabled) until it fires.
	wstestutil.WaitSignal(t, "warm-up requested its post-boot delay", asked)
	select {
	case <-d.InitialRefreshDone():
	default:
		t.Fatal("warm-up started its delay before the initial refresh")
	}
	if got := time.Duration(askedFor.Load()); got != rationaleWarmDelay || got < 30*time.Second || got > 60*time.Second {
		t.Fatalf("warm-up delay = %v, want rationaleWarmDelay (%v) within 30–60s", got, rationaleWarmDelay)
	}
	if ev := rec.snapshot(); len(ev) != 0 {
		t.Fatalf("warm-up acted before its delay fired: %v", ev)
	}
	close(fire)
	wstestutil.WaitSignal(t, "warm-up enabled lazy backfill", rec.enabled)

	want := []string{"warm " + repo + " ok", "enable"}
	if ev := rec.snapshot(); len(ev) != len(want) || ev[0] != want[0] || ev[1] != want[1] {
		t.Fatalf("warm-up events = %q, want %q (one deduped clone, then lazy)", ev, want)
	}
	// The pass left the clone complete: re-warming feeds git no missing OIDs.
	counting := &stdinCountingRunner{}
	if err := m.Warm(context.Background(), counting, repo); err != nil {
		t.Fatalf("re-warm after pass: %v", err)
	}
	if n := counting.stdin.Load(); n != 0 {
		t.Fatalf("re-warm after pass backfilled %d chunk(s); the warm-up left the cache incomplete", n)
	}
}

func TestRationaleWarmUpCloseCancelsBlockedGit(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a disk-backed dashboard daemon with real git")
	}
	repo := rationaleWarmRepo(t)
	m := wsrationalecache.NewManager(wsrationalecache.Options{State: wsstate.Options{CacheHome: t.TempDir()}})
	t.Cleanup(func() { _ = m.Close() })
	runner := &blockedGitRunner{started: make(chan struct{}), canceled: make(chan struct{})}
	now := make(chan time.Time)
	close(now)
	d, err := StartDaemon(DaemonOptions{
		Dir: t.TempDir(), Home: t.TempDir(), Version: "test", noGitBadge: true,
		WorkspacesFile: writeWorkspacesFile(t, repo),
		RationaleCache: m, rationaleRunner: runner,
		rationaleWarmAfter: func(time.Duration) <-chan time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	wstestutil.WaitSignal(t, "warm-up blocked in git", runner.started)

	go d.Close()
	waitDone(t, d)
	select {
	case <-runner.canceled:
	default:
		t.Fatal("Close returned without canceling the warm-up's git")
	}
	select {
	case <-d.rationaleWarmDone:
	default:
		t.Fatal("Close returned before joining the warm-up")
	}
	if err := m.Warm(context.Background(), nil, repo); !errors.Is(err, wsrationalecache.ErrClosed) {
		t.Fatalf("daemon-owned cache after Close: Warm = %v, want ErrClosed", err)
	}
}

func TestRationaleWarmUpOffWithoutCache(t *testing.T) {
	d := startTestDaemon(t, t.TempDir(), "1.0.0")
	if d.rationaleCache != nil || d.rationaleWarmDone != nil || d.rationaleWarmCancel != nil {
		t.Fatal("a daemon without RationaleCache scheduled a warm-up")
	}
}

// TestRationaleWarmUpRootsSkipDeletedWorktreeAheadOfLiveSession: a session
// indexed while its worktree existed, whose worktree was then removed, sorts
// ahead of a live session of the same clone (same git common directory); the
// stale one must not consume the clone's dedupe slot, so the live clone is
// still warmed.
func TestRationaleWarmUpRootsSkipDeletedWorktreeAheadOfLiveSession(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a disk-backed dashboard daemon with real git")
	}
	base := t.TempDir()
	live := filepath.Join(base, "b-live")
	if err := os.Mkdir(live, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, live, "init", "-q")
	gitCommit(t, live, "a")
	gone := filepath.Join(base, "a-gone") // sorts first; removed after indexing
	if err := os.Mkdir(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	common := filepath.Join(live, ".git")
	dir := t.TempDir()
	src := newFakeSource()
	beat := stampFor(time.Now())
	for id, project := range map[string]string{"warmgoneaa": gone, "warmlivebb": live} {
		reg := Registration{ReplyID: id, Project: project, Harness: "claude", RegisteredAt: beat, HeartbeatAt: beat, GitCommonDir: common}
		if err := WriteRegistration(dir, reg); err != nil {
			t.Fatal(err)
		}
		src.set(id, SessionData{})
	}
	d, err := StartDaemon(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Version: "test", noGitBadge: true,
		Sessions: src, WorkspacesFile: writeWorkspacesFile(t),
		// No backstop or SSE refresh drops the removed worktree's row before
		// the roots are listed.
		PollInterval: time.Hour, refreshInterval: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	wstestutil.WaitSignal(t, "initial refresh indexed both sessions", d.InitialRefreshDone())
	indexed := func() []string {
		var projects []string
		for _, s := range d.index.Sessions() {
			projects = append(projects, s.Project)
		}
		return projects
	}
	if got := indexed(); len(got) != 2 || got[0] != gone || got[1] != live {
		t.Fatalf("indexed projects = %q, want the soon-deleted worktree ahead of the live one", got)
	}
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	if got := d.rationaleWarmRoots(); len(got) != 1 || got[0] != live {
		t.Fatalf("warm roots = %q, want only the live worktree %q", got, live)
	}
	if got := indexed(); len(got) != 2 {
		t.Fatalf("indexed projects after listing roots = %q; the stale row was dropped, so the regression was not exercised", got)
	}
}

func TestRationaleWarmUpSkipsLeaseHeldAndRepoTooLargeAndContinues(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a disk-backed dashboard daemon with real git")
	}
	repoLease := rationaleWarmRepo(t)
	repoLarge := rationaleWarmRepo(t)
	repoOK := rationaleWarmRepo(t)

	m := wsrationalecache.NewManager(wsrationalecache.Options{State: wsstate.Options{CacheHome: t.TempDir()}})
	t.Cleanup(func() { _ = m.Close() })

	leaseErr := fmt.Errorf("wrapped: %w", wsrationalecache.ErrLeaseHeld)
	largeErr := fmt.Errorf("wrapped: %w", wsrationalecache.ErrRepoTooLarge)
	rec := &recordingWarmer{
		m: m,
		errs: map[string]error{
			repoLease: leaseErr,
			repoLarge: largeErr,
		},
		enabled: make(chan struct{}),
	}
	var logBuf syncBuffer
	now := make(chan time.Time)
	close(now)
	d, err := StartDaemon(DaemonOptions{
		Dir: t.TempDir(), Home: t.TempDir(), Version: "test", noGitBadge: true,
		Log:                &logBuf,
		WorkspacesFile:     writeWorkspacesFile(t, repoLease, repoLarge, repoOK),
		rationaleWarmer:    rec,
		rationaleWarmAfter: func(time.Duration) <-chan time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	wstestutil.WaitSignal(t, "warm-up finished", d.rationaleWarmDone)
	select {
	case <-rec.enabled:
	default:
		t.Fatal("warm-up did not call EnableLazyBackfill after per-clone skips")
	}

	want := []string{
		"warm " + repoLease + " " + leaseErr.Error(),
		"warm " + repoLarge + " " + largeErr.Error(),
		"warm " + repoOK + " ok",
		"enable",
	}
	ev := rec.snapshot()
	if len(ev) != len(want) {
		t.Fatalf("warm-up events = %q, want %q", ev, want)
	}
	for i := range want {
		if ev[i] != want[i] {
			t.Fatalf("warm-up events[%d] = %q, want %q (all=%q)", i, ev[i], want[i], ev)
		}
	}

	logs := logBuf.String()
	for _, wantLine := range []string{
		fmt.Sprintf("dashboard: rationale warm-up %s: lease held elsewhere; skipped\n", repoLease),
		fmt.Sprintf("dashboard: rationale warm-up %s: repository exceeds cache size limit; skipped\n", repoLarge),
		"dashboard: rationale warm-up clones=3 warmed=1 ",
	} {
		if !strings.Contains(logs, wantLine) {
			t.Fatalf("warm-up log missing %q\nfull log:\n%s", wantLine, logs)
		}
	}
}
