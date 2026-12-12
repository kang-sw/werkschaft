package wsdashboard

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func squadHotfixHome(t *testing.T) string {
	t.Helper()
	home := wstestutil.CanonicalTempDir(t)
	for _, key := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "TMPDIR", "TMP", "TEMP", "WS_SHARD_LOG_DIR"} {
		t.Setenv(key, home)
	}
	for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_CONFIG", "GIT_CONFIG_COUNT", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GITHUB_TOKEN", "GH_TOKEN", "OPENAI_API_KEY", "ANTHROPIC_API_KEY"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "no-config"))
	return home
}
func squadHotfixGit(t *testing.T, root string, args ...string) {
	t.Helper()
	if out, err := (wsgit.ExecRunner{}).RunGit(context.Background(), root, args...); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}
func squadHotfixRepo(t *testing.T, home, name string) string {
	t.Helper()
	root := filepath.Join(home, name)
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	squadHotfixGit(t, root, "init", "-b", "develop")
	squadHotfixGit(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-m", "initial")
	return root
}

func TestSquadHotfixRecognition(t *testing.T) {
	home := squadHotfixHome(t)
	root := squadHotfixRepo(t, home, "repo")
	squadHotfixGit(t, root, "branch", "feature/x")
	cases := []struct{ name, head, want string }{
		{"develop", "ref: refs/heads/hotfix/develop\n", "develop"},
		{"slash", "ref: refs/heads/hotfix/feature/x\n", "feature/x"},
		{"missing", "ref: refs/heads/hotfix/missing\n", ""},
		{"nested", "ref: refs/heads/hotfix/hotfix/x\n", ""},
		{"detached", "0123456789012345678901234567890123456789\n", ""},
		{"ordinary", "ref: refs/heads/develop\n", ""},
		{"empty", "ref: refs/heads/hotfix/\n", ""},
		{"unknown", "ref: refs/heads/.invalid\n", ""},
		{"reftable", "ref: refs/heads/.invalid (reftable)\n", ""},
		{"revision syntax", "ref: refs/heads/hotfix/develop^0", ""},
		{"lock suffix", "ref: refs/heads/hotfix/develop.lock", ""},
		{"dot segment", "ref: refs/heads/hotfix/../develop", ""},
		{"multiline", "ref: refs/heads/hotfix/develop\nextra\n", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "HEAD"), []byte(tc.head), 0600); err != nil {
				t.Fatal(err)
			}
			got := evaluateSquadHotfix(context.Background(), nil, root, dir, nil)
			if got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
			parsed := parseSquadHotfixHEAD(tc.head)
			if tc.want != "" && parsed != tc.want {
				t.Fatalf("parse=%q", parsed)
			}
		})
	}
}

func squadHotfixWant(t *testing.T, d *Daemon, id, want string) {
	t.Helper()
	wstestutil.Wait(t, "hotfix view "+id, func() (bool, string) {
		v, ok := d.SquadFor(id)
		return ok && v.HotfixOrig == want, fmt.Sprintf("%+v eligible=%v", v, ok)
	})
}

func TestSquadHotfixRealWorktrees(t *testing.T) {
	home := squadHotfixHome(t)
	root := squadHotfixRepo(t, home, "main")
	linked := filepath.Join(home, "linked")
	squadHotfixGit(t, root, "worktree", "add", "-b", "feature/x", linked)
	other := squadHotfixRepo(t, home, "other")
	d, now := squadFixture(t)
	d.hotfix.closed = false
	t.Cleanup(d.hotfix.close)
	d.rail = newRailLister(nil, nil, nil)
	d.rail.repos[root] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: root}, {Path: linked}}}
	d.rail.repos[other] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: other}}}
	for _, tc := range []struct{ id, path, repo string }{{"main", root, root}, {"a", linked, root}, {"b", linked, root}, {"other", other, other}} {
		squadPut(d, squadSession(tc.id, tc.path, tc.repo, *now))
	}
	var hooks atomic.Int64
	d.SetSquadChanged(func() { hooks.Add(1) })
	squadHotfixWant(t, d, "a", "")
	// Watch admission is complete only once the initial evaluation finishes.
	wstestutil.Wait(t, "three watches", func() (bool, string) {
		d.hotfix.mu.Lock()
		defer d.hotfix.mu.Unlock()
		return len(d.hotfix.watches) == 3, fmt.Sprint(len(d.hotfix.watches))
	})
	squadHotfixGit(t, linked, "checkout", "-b", "hotfix/feature/x")
	squadHotfixWant(t, d, "a", "feature/x")
	squadHotfixWant(t, d, "b", "feature/x")
	squadHotfixWant(t, d, "main", "")
	squadHotfixWant(t, d, "other", "")
	if hooks.Load() == 0 {
		t.Fatal("entry did not notify")
	}
	d.layout.mu.Lock()
	d.layout.doc.Workspaces[root] = &railLayoutWS{Order: []string{"b", "a"}}
	d.layout.mu.Unlock()
	d.squadDirty()
	squadWant(t, d, "a", "b")
	squadHotfixWant(t, d, "a", "feature/x")
	squadHotfixWant(t, d, "b", "feature/x")
	before := hooks.Load()
	squadHotfixGit(t, linked, "checkout", "feature/x")
	squadHotfixWant(t, d, "a", "")
	if hooks.Load() <= before {
		t.Fatal("exit did not notify")
	}
}

// A controllable watch exposes event and evaluation boundaries, so unchanged
// evaluations and late results are asserted without observation-window sleeps.
type squadHotfixWatchFixture struct {
	changed, failed func()
	stopped         chan struct{}
}

func TestSquadHotfixRestartAndOperationCounts(t *testing.T) {
	home := squadHotfixHome(t)
	root := squadHotfixRepo(t, home, "repo")
	squadHotfixGit(t, root, "checkout", "-b", "hotfix/develop")
	d, now := squadFixture(t)
	d.hotfix.closed = false
	d.rail = newRailLister(nil, nil, nil)
	d.rail.repos[root] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: root}}}
	t.Cleanup(d.hotfix.close)
	armed := make(chan squadHotfixWatchFixture, 1)
	evaluated := make(chan struct{}, 16)
	d.hotfix.evaluated = func() { evaluated <- struct{}{} }
	d.hotfix.startFile = func(_ string, changed, failed func()) (func(), error) {
		stopped := make(chan struct{})
		armed <- squadHotfixWatchFixture{changed, failed, stopped}
		return func() { close(stopped) }, nil
	}
	var spawns atomic.Int64
	d.hotfix.runner = wsgit.ExecRunner{Env: []string{"GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0"}, Output: func(_ context.Context, cmd *exec.Cmd, _ []string) ([]byte, error) {
		spawns.Add(1)
		return cmd.CombinedOutput()
	}}
	squadPut(d, squadSession("a", root, root, *now))
	var hooks atomic.Int64
	d.SetSquadChanged(func() { hooks.Add(1) })
	d.SquadFor("a")
	var watch squadHotfixWatchFixture
	wstestutil.Wait(t, "watch armed", func() (bool, string) {
		select {
		case watch = <-armed:
			return true, ""
		default:
			return false, "pending"
		}
	})
	wstestutil.WaitSignal(t, "initial evaluation", evaluated)
	squadHotfixWant(t, d, "a", "develop")
	if spawns.Load() != 1 {
		t.Fatalf("restart spawns %d", spawns.Load())
	}
	// Ordinary turn reads perform no file or git work.
	before := wsstate.FileIOCounters()["file_io_total"]
	calls := spawns.Load()
	for range 100 {
		d.SquadFor("a")
	}
	if n := wsstate.FileIOCounters()["file_io_total"] - before; n != 0 || spawns.Load() != calls {
		t.Fatalf("reads=%d spawns=%d", n, spawns.Load()-calls)
	}
	checkEvent := func(want string, wantSpawns int64, wantHooks int64) {
		t.Helper()
		before := wsstate.FileIOCounters()["file_io_read_file"]
		allBefore := wsstate.FileIOCounters()["file_io_total"]
		calls, notifications := spawns.Load(), hooks.Load()
		watch.changed()
		wstestutil.WaitSignal(t, "event evaluated", evaluated)
		squadHotfixWant(t, d, "a", want)
		wantReads := int64(1)
		if want != "" {
			wantReads++ // commondir resolution for ref-watch admission
		}
		t.Logf("event want=%q reads=%d total=%d git=%d", want, wsstate.FileIOCounters()["file_io_read_file"]-before, wsstate.FileIOCounters()["file_io_total"]-allBefore, spawns.Load()-calls)
		if reads := wsstate.FileIOCounters()["file_io_read_file"] - before; reads != wantReads || spawns.Load()-calls != wantSpawns || hooks.Load()-notifications != wantHooks {
			t.Fatalf("reads=%d spawns=%d hooks=%d", reads, spawns.Load()-calls, hooks.Load()-notifications)
		}
	}
	checkEvent("develop", 1, 0)
	squadHotfixGit(t, root, "checkout", "develop")
	checkEvent("", 0, 1)
	squadHotfixGit(t, root, "checkout", "hotfix/develop")
	checkEvent("develop", 1, 1)
	// Watch failure clears the live fact, stops the watch, and allows retry.
	watch.failed()
	wstestutil.WaitSignal(t, "failed watch stopped", watch.stopped)
	squadHotfixWant(t, d, "a", "")
	wstestutil.Wait(t, "replacement armed", func() (bool, string) {
		select {
		case watch = <-armed:
			return true, ""
		default:
			return false, "pending"
		}
	})
	wstestutil.WaitSignal(t, "replacement evaluation", evaluated)
	squadHotfixWant(t, d, "a", "develop")
	d.hotfix.close()
	wstestutil.WaitSignal(t, "shutdown stopped watch", watch.stopped)
	beforeHooks := hooks.Load()
	watch.changed()
	watch.failed()
	if hooks.Load() != beforeHooks {
		t.Fatal("notification after shutdown")
	}
	t.Log("entry: HEAD reads=1 commondir reads=1 git spawns=1; exit: HEAD reads=1 git spawns=0; unchanged turns: file reads=0 git spawns=0")
}

func TestSquadHotfixRemovalGeneration(t *testing.T) {
	home := squadHotfixHome(t)
	root := squadHotfixRepo(t, home, "repo")
	squadHotfixGit(t, root, "checkout", "-b", "hotfix/develop")
	d, now := squadFixture(t)
	d.hotfix.closed = false
	d.rail = newRailLister(nil, nil, nil)
	d.rail.repos[root] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: root}}}
	t.Cleanup(d.hotfix.close)
	entered, release := make(chan struct{}), make(chan struct{})
	// Release even if an assertion fails, then join during cleanup.
	var releaseOnce sync.Once
	releaseProbe := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseProbe)
	d.hotfix.runner = squadHotfixRunnerFunc(func(context.Context, string, ...string) ([]byte, error) {
		close(entered)
		<-release
		return []byte("oid"), nil
	})
	squadPut(d, squadSession("a", root, root, *now))
	d.SquadFor("a")
	wstestutil.WaitSignal(t, "verification entered", entered)
	d.hotfix.mu.Lock()
	old := d.hotfix.watches[admissionPathKey(root)]
	d.hotfix.mu.Unlock()
	s := d.index.sessions["a"].session
	s.Hidden = true
	squadPut(d, s)
	d.SquadFor("a")
	// Direct publication models a stale successful verification, independently
	// of context cancellation. The removed generation must never restore state.
	before := d.squad.dirty.Load()
	d.publishSquadHotfix(admissionPathKey(root), old, "develop", false)
	if d.hotfix.orig(admissionPathKey(root)) != "" || d.squad.dirty.Load() != before {
		t.Fatal("stale generation published")
	}
	releaseProbe()
	wstestutil.WaitSignal(t, "removed watch stopped", old.done)
	if d.squad.dirty.Load() != before {
		t.Fatal("late dirty after removal")
	}
}

type squadHotfixRunnerFunc func(context.Context, string, ...string) ([]byte, error)

func (f squadHotfixRunnerFunc) RunGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	return f(ctx, root, args...)
}

func TestSquadHotfixSupersededProbe(t *testing.T) {
	home := squadHotfixHome(t)
	root := squadHotfixRepo(t, home, "repo")
	squadHotfixGit(t, root, "checkout", "-b", "hotfix/develop")
	d, now := squadFixture(t)
	d.hotfix.closed = false
	t.Cleanup(d.hotfix.close)
	d.rail = newRailLister(nil, nil, nil)
	d.rail.repos[root] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: root}}}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	releaseProbe := func() { once.Do(func() { close(release) }) }
	t.Cleanup(releaseProbe)
	var changed func()
	d.hotfix.startFile = func(_ string, event, _ func()) (func(), error) {
		changed = event
		return func() {}, nil
	}
	d.hotfix.runner = squadHotfixRunnerFunc(func(context.Context, string, ...string) ([]byte, error) {
		close(entered)
		<-release
		return []byte("oid"), nil
	})
	var stale atomic.Bool
	check := func() {
		if d.hotfix.orig(admissionPathKey(root)) != "" {
			stale.Store(true)
		}
	}
	evaluated := make(chan struct{}, 16)
	d.hotfix.evaluated = func() { check(); evaluated <- struct{}{} }
	d.SetSquadChanged(check)
	squadPut(d, squadSession("a", root, root, *now))
	d.SquadFor("a")
	wstestutil.WaitSignal(t, "probe held after reading HEAD", entered)
	squadHotfixGit(t, root, "checkout", "develop")
	changed()
	releaseProbe()
	wstestutil.WaitSignal(t, "current HEAD published", evaluated)
	squadHotfixWant(t, d, "a", "")
	d.hotfix.close()
	if stale.Load() {
		t.Fatal("superseded active result published")
	}
}

func TestSquadHotfixOriginalRefEvents(t *testing.T) {
	for _, linked := range []bool{false, true} {
		for _, mode := range []string{"loose", "packed", "slash"} {
			t.Run(fmt.Sprintf("linked=%v/%s", linked, mode), func(t *testing.T) {
				home := squadHotfixHome(t)
				root := squadHotfixRepo(t, home, "repo")
				orig := "target"
				if mode == "slash" {
					orig = "feature/x"
				}
				squadHotfixGit(t, root, "branch", orig)
				checkout := root
				if linked {
					checkout = filepath.Join(home, "linked")
					squadHotfixGit(t, root, "worktree", "add", "-b", "other", checkout)
				}
				d, now := squadFixture(t)
				d.hotfix.closed = false
				t.Cleanup(d.hotfix.close)
				d.rail = newRailLister(nil, nil, nil)
				d.rail.repos[root] = railRepo{Read: true, Entries: []railWorktreeEntry{{Path: checkout}}}
				evaluated := make(chan struct{}, 128)
				d.hotfix.evaluated = func() { evaluated <- struct{}{} }
				squadPut(d, squadSession("a", checkout, root, *now))
				d.SquadFor("a")
				wstestutil.WaitSignal(t, "HEAD watch armed", evaluated)
				squadHotfixGit(t, checkout, "checkout", "-b", "hotfix/"+orig)
				squadHotfixWant(t, d, "a", orig)
				if mode == "packed" {
					squadHotfixGit(t, checkout, "pack-refs", "--all")
				}
				squadHotfixGit(t, checkout, "branch", "-D", orig)
				squadHotfixWant(t, d, "a", "")
				if mode == "slash" {
					if _, err := os.Stat(filepath.Join(root, ".git", "refs", "heads", "feature")); !os.IsNotExist(err) {
						t.Fatalf("expected pruned ref parent: %v", err)
					}
				}
				squadHotfixGit(t, checkout, "branch", orig, "HEAD")
				squadHotfixWant(t, d, "a", orig)
				d.hotfix.close()
			})
		}
	}
}
