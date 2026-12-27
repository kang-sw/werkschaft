//go:build wsdev

package execjob

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// devTestEnviron is a controlled launch environment: the host's own GOFLAGS
// or GOTMPDIR never reaches the assertions.
func devTestEnviron(extra ...string) []string {
	return append([]string{"PATH=" + os.Getenv("PATH")}, extra...)
}

func devExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func devMkdir(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// devSetTempDir points the gotmp root's temp directory at dir for one test;
// such tests must not run in parallel.
func devSetTempDir(t *testing.T, dir string) {
	t.Helper()
	prev := devTempDir
	devTempDir = func() string { return dir }
	t.Cleanup(func() { devTempDir = prev })
}

// devLogBuf collects a Hosted's log lines.
type devLogBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *devLogBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *devLogBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// count reports the log lines containing substr.
func (l *devLogBuf) count(substr string) int {
	n := 0
	for _, line := range strings.Split(l.String(), "\n") {
		if strings.Contains(line, substr) {
			n++
		}
	}
	return n
}

// devOpenLogged opens and starts a Hosted over exitDir, as hostedFixture.open
// does, with its log captured; the Hosted closes at test end.
func devOpenLogged(t *testing.T, exitDir string) (*hostedFixture, *devLogBuf) {
	t.Helper()
	fx := &hostedFixture{t: t, holders: newFakeExecHolders(), sessions: newFakeExecSessions(), store: newMemHostedStore(), exitDir: exitDir}
	logs := &devLogBuf{}
	h, err := NewHosted(HostedOptions{Holders: fx.holders, Store: fx.store, Sessions: fx.sessions, ExitDir: exitDir, Window: time.Hour, Log: logs})
	if err != nil {
		t.Fatal(err)
	}
	fx.holders.mu.Lock()
	fx.holders.sink = h
	fx.holders.mu.Unlock()
	fx.h = h
	h.Start()
	t.Cleanup(func() { _ = h.Close() })
	return fx, logs
}

// devGoEnvChecked runs devGoEnv over a copy of environ whose spare capacity
// holds sentinels, and fails if the input slice or its backing array changed.
func devGoEnvChecked(t *testing.T, environ []string, owned []string, dir string) []string {
	t.Helper()
	backing := make([]string, len(environ), len(environ)+4)
	copy(backing, environ)
	full := backing[:cap(backing)]
	for i := len(environ); i < len(full); i++ {
		full[i] = "SPARE=1"
	}
	before := slices.Clone(full)
	out := devGoEnv(backing, owned, dir)
	if !slices.Equal(full, before) {
		t.Fatalf("input mutated: %q -> %q", before, full)
	}
	return out
}

func devKeyEntries(environ []string, key string) []string {
	var out []string
	for _, kv := range environ {
		if k, _, _ := strings.Cut(kv, "="); strings.EqualFold(k, key) {
			out = append(out, kv)
		}
	}
	return out
}

func TestDevGoEnvGoFlags(t *testing.T) {
	cases := []struct {
		name     string
		in, want []string
	}{
		{"empty", nil, []string{"GOFLAGS=-trimpath"}},
		{"append", []string{"A=1", "GOFLAGS=-mod=mod"}, []string{"A=1", "GOFLAGS=-mod=mod -trimpath"}},
		{"blank", []string{"GOFLAGS=  "}, []string{"GOFLAGS=-trimpath"}},
		{"stale upper then lower override", []string{"GOFLAGS=-trimpath", "PATH=/bin", "goflags=-v"}, []string{"PATH=/bin", "GOFLAGS=-v -trimpath"}},
		{"present under case-variant key", []string{"goflags=-mod=mod -trimpath"}, []string{"GOFLAGS=-mod=mod -trimpath"}},
		{"double dash with value", []string{"GOFLAGS=--trimpath=false"}, []string{"GOFLAGS=--trimpath=false"}},
		{"quoted token", []string{`GOFLAGS="-trimpath"`}, []string{`GOFLAGS="-trimpath"`}},
		{"quoted substring", []string{`GOFLAGS=-ldflags='-X m.v=-trimpath'`}, []string{`GOFLAGS=-ldflags='-X m.v=-trimpath' -trimpath`}},
		{"unterminated quote", []string{`GOFLAGS=-ldflags='x -trimpath`}, []string{`GOFLAGS=-ldflags='x -trimpath`}},
		{"optout", []string{"WS_LOCK_DISABLE_TRIMPATH=1"}, []string{"WS_LOCK_DISABLE_TRIMPATH=1"}},
		{"optout collapses spellings", []string{"GOFLAGS=-a", "goflags=-b", "ws_lock_disable_trimpath=1"}, []string{"ws_lock_disable_trimpath=1", "GOFLAGS=-b"}},
		{"optout overridden later", []string{"WS_LOCK_DISABLE_TRIMPATH=1", "ws_lock_disable_trimpath=0"}, []string{"WS_LOCK_DISABLE_TRIMPATH=1", "ws_lock_disable_trimpath=0", "GOFLAGS=-trimpath"}},
		{"optout only 1", []string{"WS_LOCK_DISABLE_TRIMPATH=true"}, []string{"WS_LOCK_DISABLE_TRIMPATH=true", "GOFLAGS=-trimpath"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := devGoEnvChecked(t, tc.in, nil, ""); !slices.Equal(got, tc.want) {
				t.Fatalf("devGoEnv(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestDevGoEnvGoTmpDir(t *testing.T) {
	root, old := devGoTmpRoots(filepath.Join(t.TempDir(), "exec-exits"))
	owned := []string{root, old}
	dir := filepath.Join(root, "job")
	stale := filepath.Join(root, "old")
	staleOld := filepath.Join(old, "job")
	ext := filepath.Join(t.TempDir(), "ext")
	cases := []struct {
		name  string
		in    []string
		owned []string
		dir   string
		want  []string
	}{
		{"unset gets dir", nil, owned, dir, []string{"GOTMPDIR=" + dir}},
		{"empty gets dir", []string{"GOTMPDIR="}, owned, dir, []string{"GOTMPDIR=" + dir}},
		{"caller kept", []string{"GOTMPDIR=" + ext}, owned, dir, []string{"GOTMPDIR=" + ext}},
		{"caller lower key canonical", []string{"gotmpdir=" + ext}, owned, dir, []string{"GOTMPDIR=" + ext}},
		{"stale upper then caller lower", []string{"GOTMPDIR=" + stale, "gotmpdir=" + ext}, owned, dir, []string{"GOTMPDIR=" + ext}},
		{"caller upper then stale lower", []string{"GOTMPDIR=" + ext, "gotmpdir=" + stale}, owned, dir, []string{"GOTMPDIR=" + dir}},
		{"owned root replaced", []string{"GOTMPDIR=" + root}, owned, dir, []string{"GOTMPDIR=" + dir}},
		{"old root value replaced", []string{"GOTMPDIR=" + staleOld}, owned, dir, []string{"GOTMPDIR=" + dir}},
		{"old root itself replaced", []string{"GOTMPDIR=" + old}, owned, dir, []string{"GOTMPDIR=" + dir}},
		{"prefix sibling is caller", []string{"GOTMPDIR=" + root + "2"}, owned, dir, []string{"GOTMPDIR=" + root + "2"}},
		{"old prefix sibling is caller", []string{"GOTMPDIR=" + old + "2"}, owned, dir, []string{"GOTMPDIR=" + old + "2"}},
		{"owned without dir unset", []string{"GOTMPDIR=" + ext, "gotmpdir=" + stale}, owned, "", nil},
		{"old root without dir unset", []string{"GOTMPDIR=" + staleOld}, owned, "", nil},
		{"no owned root keeps value", []string{"GOTMPDIR=" + stale}, nil, "", []string{"GOTMPDIR=" + stale}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := devGoEnvChecked(t, tc.in, tc.owned, tc.dir)
			if tmp := devKeyEntries(got, "GOTMPDIR"); !slices.Equal(tmp, tc.want) {
				t.Fatalf("GOTMPDIR entries = %q, want %q (env %q)", tmp, tc.want, got)
			}
			if flags := devKeyEntries(got, "GOFLAGS"); !slices.Equal(flags, []string{"GOFLAGS=-trimpath"}) {
				t.Fatalf("GOFLAGS entries = %q", flags)
			}
		})
	}
}

func TestDevGoTmpOwnedBoundary(t *testing.T) {
	posixRoot := "/ws/exec-exits/gotmp"
	winRoot := `C:\ws\exec-exits\gotmp`
	cases := []struct {
		value, root string
		windows     bool
		want        bool
	}{
		{posixRoot, posixRoot, false, true},
		{posixRoot + "/job", posixRoot, false, true},
		{posixRoot + "/job/", posixRoot, false, true},
		{posixRoot + "/../gotmp/job", posixRoot, false, true},
		{posixRoot + "2/job", posixRoot, false, false},
		{posixRoot + "/..", posixRoot, false, false},
		{"/ws/exec-exits", posixRoot, false, false},
		{"/WS/EXEC-EXITS/GOTMP/job", posixRoot, false, false},
		{"", posixRoot, false, false},
		{posixRoot + "/job", "", false, false},
		{`c:\WS\exec-exits\GOTMP\job`, winRoot, true, true},
		{`C:/ws/exec-exits/gotmp/job`, winRoot, true, true},
		{`c:\ws\exec-exits\gotmp\job`, `C:/ws/exec-exits/gotmp/`, true, true},
		{winRoot, winRoot, true, true},
		{`c:\WS\EXEC-EXITS\GOTMP\`, winRoot, true, true},
		{winRoot + `2\job`, winRoot, true, false},
		{`C:\ws\exec-exits`, winRoot, true, false},
		{winRoot + `\..\other`, winRoot, true, false},
		{"", winRoot, true, false},
	}
	for _, tc := range cases {
		if got := devGoTmpOwned(tc.value, tc.root, tc.windows); got != tc.want {
			t.Errorf("devGoTmpOwned(%q, %q, %t) = %t, want %t", tc.value, tc.root, tc.windows, got, tc.want)
		}
	}
}

// TestDevGoLegacyLaunchEnv: a legacy launch derives the same ws-owned roots
// from the state options as a Hosted over that cache's ExitDir, and unsets an
// inherited value under either.
func TestDevGoLegacyLaunchEnv(t *testing.T) {
	opts := wsstate.Options{CacheHome: filepath.Join(t.TempDir(), "cache")}
	cache, err := wsstate.CacheRoot(opts)
	if err != nil {
		t.Fatal(err)
	}
	exitDir := devMkdir(t, filepath.Join(cache, "dashboard", "exec-exits"))
	fx := &hostedFixture{t: t, holders: newFakeExecHolders(), sessions: newFakeExecSessions(), store: newMemHostedStore(), exitDir: exitDir}
	fx.open(time.Hour)
	defer fx.h.Close()
	root, old := fx.h.dev.root, filepath.Join(exitDir, devGoTmpName)
	if root == "" || devGoTmpOwned(root, cache, false) || !slices.Equal(fx.h.dev.owned, []string{root, old}) {
		t.Fatalf("hosted roots root=%q owned=%q", root, fx.h.dev.owned)
	}
	stale := filepath.Join(root, "job")
	staleOld := filepath.Join(old, "job")
	ext := filepath.Join(t.TempDir(), "ext")
	cases := []struct {
		name     string
		in, want []string
	}{
		{"no GOTMPDIR", []string{"A=1"}, []string{"A=1", "GOFLAGS=-trimpath"}},
		{"owned unset", []string{"GOTMPDIR=" + stale}, []string{"GOFLAGS=-trimpath"}},
		{"old root unset", []string{"GOTMPDIR=" + staleOld}, []string{"GOFLAGS=-trimpath"}},
		{"owned lower overrides caller", []string{"GOTMPDIR=" + ext, "gotmpdir=" + stale}, []string{"GOFLAGS=-trimpath"}},
		{"caller kept", []string{"GOTMPDIR=" + ext}, []string{"GOFLAGS=-trimpath", "GOTMPDIR=" + ext}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := slices.Clone(tc.in)
			if got := devLegacyLaunchEnv(in, opts); !slices.Equal(got, tc.want) {
				t.Fatalf("devLegacyLaunchEnv(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if !slices.Equal(in, tc.in) {
				t.Fatalf("input mutated: %q", in)
			}
		})
	}
}

// TestDevGoHelperProcess is the child of TestDevGoLegacyLaunchReachesChild.
func TestDevGoHelperProcess(t *testing.T) {
	if os.Getenv("DEVGO_HELPER_PROCESS") != "1" {
		return
	}
	tmp, set := os.LookupEnv("GOTMPDIR")
	fmt.Fprintf(os.Stdout, "%s|%s|%t\n", os.Getenv("GOFLAGS"), tmp, set)
	os.Exit(0)
}

func TestDevGoLegacyLaunchReachesChild(t *testing.T) {
	cacheHome := filepath.Join(t.TempDir(), "cache")
	t.Setenv("WS_CACHE_HOME", cacheHome)
	cache, err := wsstate.CacheRoot(wsstate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	gotmp, old := devGoTmpRoots(filepath.Join(cache, "dashboard", "exec-exits"))
	stale := filepath.Join(gotmp, "job")
	root := gitRoot(t)
	base := devTestEnviron("DEVGO_HELPER_PROCESS=1", "GOFLAGS=-v", "GOTMPDIR="+stale)
	if tmp := os.Getenv("TMPDIR"); tmp != "" {
		base = append(base, "TMPDIR="+tmp)
	}
	res, err := Launch(LaunchOptions{Root: root, Cmd: os.Args[0], Args: []string{"-test.run=^TestDevGoHelperProcess$"}, Environ: base})
	if err != nil {
		t.Fatal(err)
	}
	res = waitLaunchTerminal(t, root, res)
	if res.Status != stateSucceeded || strings.TrimSpace(res.Stdout) != "-v -trimpath||false" {
		t.Fatalf("legacy launch = %#v", res)
	}
	if devExists(gotmp) || devExists(old) {
		t.Fatal("legacy launch created a Go temp root")
	}
}

// TestDevGoHostedLaunchBoundary: every local payload (exec.run, local
// exec.locked, hold mode) reaches Spawn with -trimpath and its own GOTMPDIR;
// remote payloads and probes reach Spawn with the caller env untouched and
// create no directory.
func TestDevGoHostedLaunchBoundary(t *testing.T) {
	payload, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		local bool
		req   HostedLaunch
	}{
		{"run", true, HostedLaunch{Tool: "exec.run", Argv: []string{payload}}},
		{"locked", true, HostedLaunch{Tool: "exec.locked", Argv: []string{payload}, Lock: &LockSpec{}}},
		{"hold", true, HostedLaunch{Tool: "exec.locked", Argv: []string{payload}, Lock: &LockSpec{Profile: "builder", Mode: "hold", Lane: "build"}}},
		{"remote", false, HostedLaunch{Tool: "exec.locked", Argv: []string{"only-on-target", "x"}, Lock: &LockSpec{Profile: "builder", Lane: "build"}}},
		{"probe", false, HostedLaunch{Tool: "exec.run", Argv: []string{"only-on-target", "x"}, Probe: &ProbeSpec{Profile: "builder", Project: "project"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newHostedFixture(t, time.Hour)
			defer fx.h.Close()
			fx.h.opts.LockBinary = "/native/ws-mcp"
			fx.h.opts.LockProfileFile = filepath.Join(t.TempDir(), "missing")
			environ := devTestEnviron("GOFLAGS=-mod=vendor", "goflags=-v")
			req := tc.req
			req.Environ, req.Async = slices.Clone(environ), true
			v, err := fx.launch(context.Background(), nil, req)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(req.Environ, environ) {
				t.Fatalf("request environ mutated: %q", req.Environ)
			}
			env := fx.holders.spawnOf(v.HolderID).Env
			if root, _ := devGoTmpRoots(fx.exitDir); fx.h.dev.root != root {
				t.Fatalf("root = %q, want %q", fx.h.dev.root, root)
			}
			dir := filepath.Join(fx.h.dev.root, v.ID)
			if tc.local {
				_, lower := env["goflags"]
				if env["GOFLAGS"] != "-v -trimpath" || lower || env["GOTMPDIR"] != dir || !devExists(dir) {
					t.Fatalf("local spawn env GOFLAGS=%q lower=%t GOTMPDIR=%q dir=%t", env["GOFLAGS"], lower, env["GOTMPDIR"], devExists(dir))
				}
			} else {
				entries, _ := os.ReadDir(fx.h.dev.root)
				if !maps.Equal(env, environMap(environ)) || len(entries) != 0 || strings.Contains(strings.Join(fx.holders.spawnOf(v.HolderID).Argv, " "), "-trimpath") {
					t.Fatalf("remote spawn env=%v entries=%d", env, len(entries))
				}
			}
			fx.holders.exit(v.HolderID, 0)
			eventuallyExec(t, "the job's Go temp directory removed", func() bool { return !devExists(dir) })
		})
	}
}

// TestDevGoHostedTerminalCleanup: the job's directory exists at Spawn and is
// removed on every terminal path through the single cleanup owner.
func TestDevGoHostedTerminalCleanup(t *testing.T) {
	for _, path := range []string{"exit", "kill", "stop", "cancel", "holderGone", "launchFailed", "spawnError", "stopBeforeSpawn"} {
		t.Run(path, func(t *testing.T) {
			fx := newHostedFixture(t, time.Hour)
			defer fx.h.Close()
			root := fx.h.dev.root
			var atSpawn atomic.Int32
			fx.holders.beforeSpawn = func(string) {
				entries, _ := os.ReadDir(root)
				atSpawn.Store(int32(len(entries)))
			}
			req := HostedLaunch{Environ: devTestEnviron(), Async: true}
			ctx := context.Background()
			switch path {
			case "cancel":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				defer cancel()
				req.Async = false
				fx.holders.onSpawn = func(string) { cancel() }
			case "spawnError":
				fx.holders.spawnErr = errors.New("no such file")
			case "stopBeforeSpawn":
				fx.holders.beforeLaunch = func() {
					fx.h.mu.Lock()
					var id string
					for key := range fx.h.jobs {
						id = key
					}
					fx.h.mu.Unlock()
					if _, err := fx.h.Stop("lead", id); err != nil {
						t.Errorf("early stop: %v", err)
					}
				}
			}
			v, err := fx.launch(ctx, nil, req)
			switch path {
			case "cancel":
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancelled launch = %+v, %v", v, err)
				}
			case "spawnError":
				if err == nil || v.State != HostedFailed {
					t.Fatalf("spawn failure = %+v, %v", v, err)
				}
			case "stopBeforeSpawn":
				if !errors.Is(err, errClosedBeforeStart) {
					t.Fatalf("early stop launch = %+v, %v", v, err)
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
			}
			dir := filepath.Join(root, v.ID)
			if path == "stopBeforeSpawn" {
				if atSpawn.Load() != 0 || devExists(dir) {
					t.Fatal("a job closed before its spawn got a Go temp directory")
				}
				return
			}
			if atSpawn.Load() != 1 {
				t.Fatalf("directories at spawn = %d", atSpawn.Load())
			}
			if path != "spawnError" && fx.holders.spawnOf(v.HolderID).Env["GOTMPDIR"] != dir {
				t.Fatalf("spawn GOTMPDIR = %q", fx.holders.spawnOf(v.HolderID).Env["GOTMPDIR"])
			}
			switch path {
			case "exit":
				fx.holders.exit(v.HolderID, 0)
			case "kill":
				sig := 9
				fx.holders.emit(v.HolderID, wsholder.Event{Event: "exit", Signal: &sig})
			case "stop":
				if _, err := fx.h.Stop("lead", v.ID); err != nil {
					t.Fatal(err)
				}
			case "holderGone":
				fx.holders.mu.Lock()
				session := fx.holders.launched[v.HolderID].Session
				fx.holders.mu.Unlock()
				fx.h.HolderGone(wsholder.Descriptor{ID: v.HolderID, Session: session}, wsholder.Exit{})
			case "launchFailed":
				code := -1
				fx.holders.emit(v.HolderID, wsholder.Event{Event: "exit", ExitCode: &code, Reason: "launch_failed", Detail: "starter refused"})
			}
			eventuallyExec(t, "terminal cleanup of the Go temp directory", func() bool {
				fx.h.mu.Lock()
				defer fx.h.mu.Unlock()
				j := fx.h.jobs[v.ID]
				return j != nil && j.row.Terminal() && j.dev.gotmp == "" && !j.scriptCleaning && !devExists(dir)
			})
		})
	}
}

// TestDevGoPrepareLaunch covers the launch hook's branches directly: a job
// that ended mid-launch claims its fresh directory at once, a caller-set
// GOTMPDIR creates nothing, and a failed mkdir launches without one.
func TestDevGoPrepareLaunch(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	root := fx.h.dev.root
	admitRetentionJob(t, fx.h, "lead", "ended", 1, 1, true)
	admitRetentionJob(t, fx.h, "lead", "caller", 2, 2, false)
	admitRetentionJob(t, fx.h, "lead", "blocked", 3, 3, false)

	env, closed := fx.h.devPrepareLaunch(fx.h.jobs["ended"], "ended", nil)
	if !closed || env != nil || devExists(filepath.Join(root, "ended")) || fx.h.jobs["ended"].dev.gotmp != "" || fx.h.jobs["ended"].scriptCleaning {
		t.Fatalf("ended job: closed=%t env=%q", closed, env)
	}

	ext := filepath.Join(t.TempDir(), "ext")
	env, closed = fx.h.devPrepareLaunch(fx.h.jobs["caller"], "caller", []string{"GOTMPDIR=" + ext})
	if closed || !slices.Equal(devKeyEntries(env, "GOTMPDIR"), []string{"GOTMPDIR=" + ext}) || devExists(filepath.Join(root, "caller")) || fx.h.jobs["caller"].dev.gotmp != "" {
		t.Fatalf("caller GOTMPDIR: closed=%t env=%q", closed, env)
	}

	if err := os.WriteFile(filepath.Join(root, "blocked"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	env, closed = fx.h.devPrepareLaunch(fx.h.jobs["blocked"], "blocked", []string{"GOTMPDIR=" + filepath.Join(root, "stale")})
	if closed || len(devKeyEntries(env, "GOTMPDIR")) != 0 || !slices.Contains(env, "GOFLAGS=-trimpath") || fx.h.jobs["blocked"].dev.gotmp != "" || !fx.h.dev.mkdirLogged.Load() {
		t.Fatalf("mkdir failure: closed=%t env=%q", closed, env)
	}
}

// TestDevGoStartSweep: Hosted.Start removes a predecessor's orphan
// directories without following links or touching plain files; a later sweep
// removes unknown and terminal jobs' directories and adopts a live job's,
// which its own end removes.
func TestDevGoStartSweep(t *testing.T) {
	exitDir := t.TempDir()
	root, _ := devGoTmpRoots(exitDir)
	orphan := devMkdir(t, filepath.Join(root, "orphan", "go-build1"))
	if err := os.WriteFile(filepath.Join(root, "loose"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	external := devMkdir(t, filepath.Join(t.TempDir(), "external"))
	keep := filepath.Join(external, "keep")
	if err := os.WriteFile(keep, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	linked := os.Symlink(external, filepath.Join(root, "linked")) == nil
	fx := &hostedFixture{t: t, holders: newFakeExecHolders(), sessions: newFakeExecSessions(), store: newMemHostedStore(), exitDir: exitDir}
	fx.open(time.Hour)
	defer fx.h.Close()
	if devExists(filepath.Dir(orphan)) || !devExists(filepath.Join(root, "loose")) || !devExists(keep) {
		t.Fatal("startup sweep removed the wrong entries")
	}
	if linked && !devExists(filepath.Join(root, "linked")) {
		t.Fatal("startup sweep removed a link")
	}

	admitRetentionJob(t, fx.h, "lead", "running", 1, 1, false)
	admitRetentionJob(t, fx.h, "lead", "ended", 2, 2, true)
	for _, id := range []string{"running", "ended", "unknown"} {
		devMkdir(t, filepath.Join(root, id))
	}
	fx.h.sweepDevGoTmp()
	fx.h.mu.Lock()
	running, ended := fx.h.jobs["running"], fx.h.jobs["ended"]
	adopted := running.dev.gotmp == filepath.Join(root, "running") && fx.h.retentionGuardedLocked(running)
	settled := ended.dev.gotmp == "" && !ended.scriptCleaning
	fx.h.mu.Unlock()
	if !adopted || !devExists(running.dev.gotmp) || !settled || devExists(filepath.Join(root, "ended")) || devExists(filepath.Join(root, "unknown")) || !devExists(keep) {
		t.Fatalf("sweep adopted=%t settled=%t", adopted, settled)
	}
	fx.h.mu.Lock()
	cleanup := fx.h.endLocked(running)
	fx.h.mu.Unlock()
	fx.h.finishScriptCleanup(cleanup)
	if devExists(filepath.Join(root, "running")) || running.dev.gotmp != "" {
		t.Fatal("adopted directory survived its job's end")
	}
}

// TestDevGoUnsafeRootDisables: a linked gotmp root or ExitDir disables
// per-job directories (-trimpath stays) with one log line, and an inherited
// ws-owned GOTMPDIR is unset rather than kept; nothing outside is swept or
// created.
func TestDevGoUnsafeRootDisables(t *testing.T) {
	for _, link := range []string{"root", "exitDir"} {
		t.Run(link, func(t *testing.T) {
			real := t.TempDir()
			external := devMkdir(t, filepath.Join(t.TempDir(), "external"))
			orphan := devMkdir(t, filepath.Join(external, "orphan"))
			exitDir := real
			if link == "root" {
				root, _ := devGoTmpRoots(exitDir)
				if os.Symlink(external, root) != nil {
					t.Skip("symlinks unavailable")
				}
				t.Cleanup(func() { _ = os.Remove(root) })
			} else {
				exitDir = filepath.Join(t.TempDir(), "exits")
				if os.Symlink(real, exitDir) != nil {
					t.Skip("symlinks unavailable")
				}
			}
			root, old := devGoTmpRoots(exitDir)
			fx, logs := devOpenLogged(t, exitDir)
			if fx.h.dev.root != "" || fx.h.dev.legacy != "" || !slices.Equal(fx.h.dev.owned, []string{root, old}) {
				t.Fatalf("dev state root=%q legacy=%q owned=%q", fx.h.dev.root, fx.h.dev.legacy, fx.h.dev.owned)
			}
			stale := filepath.Join(root, "old")
			v, err := fx.launch(context.Background(), nil, HostedLaunch{Root: real, Environ: devTestEnviron("GOTMPDIR=" + stale), Async: true})
			if err != nil {
				t.Fatal(err)
			}
			env := fx.holders.spawnOf(v.HolderID).Env
			_, tmp := env["GOTMPDIR"]
			entries, _ := os.ReadDir(external)
			if env["GOFLAGS"] != "-trimpath" || tmp || !devExists(orphan) || len(entries) != 1 {
				t.Fatalf("env=%v external entries=%d", env, len(entries))
			}
			if link == "exitDir" && (devExists(filepath.Join(real, devGoTmpName)) || devExists(root)) {
				t.Fatal("root created for a linked ExitDir")
			}
			if n := logs.count("per-job GOTMPDIR disabled"); n != 1 {
				t.Fatalf("refusal logged %d times: %q", n, logs.String())
			}
			fx.holders.exit(v.HolderID, 0)
		})
	}
	h := &Hosted{opts: HostedOptions{ExitDir: filepath.Join("rel", "exits")}}
	h.devInit()
	if h.dev.root != "" || len(h.dev.owned) != 0 {
		t.Fatalf("relative ExitDir root=%q owned=%q", h.dev.root, h.dev.owned)
	}
}

// TestDevGoRootUnderCacheRefused: a temp directory beneath a guarded cache
// root (the cache above ExitDir, the default cache root, the home default
// cache root, or a link resolving into one) disables per-job directories
// with one log line, creates nothing inside the cache, and still unsets an
// inherited ws-owned GOTMPDIR.
func TestDevGoRootUnderCacheRefused(t *testing.T) {
	for _, where := range []string{"exitCache", "defaultCache", "homeCache", "linkedCache"} {
		t.Run(where, func(t *testing.T) {
			cache := devMkdir(t, filepath.Join(t.TempDir(), "cache"))
			exitDir := t.TempDir()
			tmp := filepath.Join(cache, "tmp")
			switch where {
			case "exitCache":
				exitDir = devMkdir(t, filepath.Join(cache, "dashboard", "exec-exits"))
			case "defaultCache":
				t.Setenv(wsstate.EnvCacheHome, cache)
			case "homeCache":
				home := t.TempDir()
				t.Setenv(wsstate.EnvCacheHome, "")
				t.Setenv("HOME", home)
				t.Setenv("USERPROFILE", home)
				cache = devMkdir(t, filepath.Join(home, ".cache", wsstate.DefaultCacheDirName))
				tmp = filepath.Join(cache, "tmp")
			case "linkedCache":
				exitDir = devMkdir(t, filepath.Join(cache, "dashboard", "exec-exits"))
				link := filepath.Join(t.TempDir(), "link")
				if os.Symlink(cache, link) != nil {
					t.Skip("symlinks unavailable")
				}
				tmp = filepath.Join(link, "tmp")
			}
			devSetTempDir(t, tmp)
			root, old := devGoTmpRoots(exitDir)
			fx, logs := devOpenLogged(t, exitDir)
			if fx.h.dev.root != "" || !slices.Equal(fx.h.dev.owned, []string{root, old}) {
				t.Fatalf("dev state root=%q owned=%q", fx.h.dev.root, fx.h.dev.owned)
			}
			if devExists(filepath.Join(cache, "tmp")) {
				t.Fatal("refused root created inside the cache")
			}
			if n := logs.count("protected cache root"); n != 1 || logs.count(root) != 1 {
				t.Fatalf("refusal logged %d times: %q", n, logs.String())
			}
			v, err := fx.launch(context.Background(), nil, HostedLaunch{Environ: devTestEnviron("GOTMPDIR=" + filepath.Join(root, "stale")), Async: true})
			if err != nil {
				t.Fatal(err)
			}
			env := fx.holders.spawnOf(v.HolderID).Env
			if _, tmp := env["GOTMPDIR"]; tmp || env["GOFLAGS"] != "-trimpath" {
				t.Fatalf("refused root launch env=%v", env)
			}
			fx.holders.exit(v.HolderID, 0)
		})
	}
}

// TestDevGoOldRootTransition: leftovers of the old <ExitDir>/gotmp root are
// reclaimed with the sweep predicate (orphan and terminal removed, running
// kept until its own end), the emptied old root is removed, and an inherited
// value under it is replaced by the new per-job directory. A linked old root
// is never swept.
func TestDevGoOldRootTransition(t *testing.T) {
	t.Run("plain", func(t *testing.T) {
		exitDir := t.TempDir()
		old := filepath.Join(exitDir, devGoTmpName)
		orphan := devMkdir(t, filepath.Join(old, "orphan", "go-build1"))
		loose := filepath.Join(old, "loose")
		if err := os.WriteFile(loose, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		fx, _ := devOpenLogged(t, exitDir)
		if fx.h.dev.legacy != old || fx.h.dev.root == "" || devExists(filepath.Dir(orphan)) || !devExists(loose) {
			t.Fatalf("startup sweep legacy=%q root=%q orphan=%t", fx.h.dev.legacy, fx.h.dev.root, devExists(filepath.Dir(orphan)))
		}
		if err := os.Remove(loose); err != nil {
			t.Fatal(err)
		}
		admitRetentionJob(t, fx.h, "lead", "running", 1, 1, false)
		admitRetentionJob(t, fx.h, "lead", "ended", 2, 2, true)
		for _, id := range []string{"running", "ended", "unknown"} {
			devMkdir(t, filepath.Join(old, id))
		}
		fx.h.sweepDevGoTmp()
		fx.h.mu.Lock()
		running, ended := fx.h.jobs["running"], fx.h.jobs["ended"]
		adopted := running.dev.gotmp == filepath.Join(old, "running") && fx.h.retentionGuardedLocked(running)
		settled := ended.dev.gotmp == "" && !ended.scriptCleaning
		fx.h.mu.Unlock()
		if !adopted || !settled || devExists(filepath.Join(old, "ended")) || devExists(filepath.Join(old, "unknown")) || !devExists(filepath.Join(old, "running")) {
			t.Fatalf("old-root sweep adopted=%t settled=%t", adopted, settled)
		}
		fx.h.mu.Lock()
		cleanup := fx.h.endLocked(running)
		fx.h.mu.Unlock()
		fx.h.finishScriptCleanup(cleanup)
		if devExists(filepath.Join(old, "running")) || running.dev.gotmp != "" || devExists(old) {
			t.Fatalf("old root after the running job's end: exists=%t", devExists(old))
		}
		v, err := fx.launch(context.Background(), nil, HostedLaunch{Environ: devTestEnviron("GOTMPDIR=" + filepath.Join(old, "stale")), Async: true})
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(fx.h.dev.root, v.ID)
		if got := fx.holders.spawnOf(v.HolderID).Env["GOTMPDIR"]; got != dir || devExists(old) {
			t.Fatalf("old-root inherited GOTMPDIR became %q", got)
		}
		fx.holders.exit(v.HolderID, 0)
		eventuallyExec(t, "the job's Go temp directory removed", func() bool { return !devExists(dir) })
	})
	t.Run("linked", func(t *testing.T) {
		exitDir := t.TempDir()
		external := devMkdir(t, filepath.Join(t.TempDir(), "external"))
		orphan := devMkdir(t, filepath.Join(external, "orphan"))
		old := filepath.Join(exitDir, devGoTmpName)
		if os.Symlink(external, old) != nil {
			t.Skip("symlinks unavailable")
		}
		fx, _ := devOpenLogged(t, exitDir)
		if fx.h.dev.legacy != "" || fx.h.dev.root == "" || !devExists(orphan) || !devExists(old) {
			t.Fatalf("linked old root legacy=%q root=%q orphan=%t", fx.h.dev.legacy, fx.h.dev.root, devExists(orphan))
		}
		if err := fx.h.removeDevGoTmp(filepath.Join(old, "orphan")); !errors.Is(err, errDevGoTmpForeign) || !devExists(orphan) {
			t.Fatalf("removeDevGoTmp through a linked old root = %v", err)
		}
	})
}

// TestDevGoRemoveRootSwap: removal acts only on a direct child of the root
// devInit set up; a replaced or linked root is foreign (and its cleanup
// abandoned, not handed back), a vanished root counts as removed.
func TestDevGoRemoveRootSwap(t *testing.T) {
	for _, swap := range []string{"replaced", "linked", "vanished", "notChild"} {
		t.Run(swap, func(t *testing.T) {
			fx, j := scriptCleanupFixture(t)
			root := fx.h.dev.root
			var calls atomic.Int32
			fx.h.dev.remove = func(path string) error { calls.Add(1); return os.RemoveAll(path) }
			dir := filepath.Join(root, j.row.ID)
			switch swap {
			case "replaced":
				if err := os.Rename(root, root+".old"); err != nil {
					t.Fatal(err)
				}
				devMkdir(t, dir)
			case "linked":
				external := devMkdir(t, filepath.Join(t.TempDir(), "external"))
				devMkdir(t, filepath.Join(external, j.row.ID))
				if err := os.Rename(root, root+".old"); err != nil {
					t.Fatal(err)
				}
				if os.Symlink(external, root) != nil {
					t.Skip("symlinks unavailable")
				}
			case "vanished":
				if err := os.RemoveAll(root); err != nil {
					t.Fatal(err)
				}
				if err := fx.h.removeDevGoTmp(dir); err != nil || calls.Load() != 0 {
					t.Fatalf("vanished root: %v calls=%d", err, calls.Load())
				}
				return
			case "notChild":
				nested := devMkdir(t, filepath.Join(root, "a", "b"))
				for _, p := range []string{nested, root, filepath.Join(root, ".."), filepath.Join(t.TempDir(), j.row.ID)} {
					if err := fx.h.removeDevGoTmp(p); !errors.Is(err, errDevGoTmpForeign) {
						t.Errorf("removeDevGoTmp(%q) = %v", p, err)
					}
				}
				if !devExists(nested) || calls.Load() != 0 {
					t.Fatal("a non-child path was removed")
				}
				return
			}
			if err := fx.h.removeDevGoTmp(dir); !errors.Is(err, errDevGoTmpForeign) {
				t.Fatalf("swapped root: %v", err)
			}
			fx.h.mu.Lock()
			j.dev.gotmp = dir
			fx.h.mu.Unlock()
			if err := fx.h.retireHolder(j, j.row.HolderID); err != nil {
				t.Fatal(err)
			}
			fx.h.mu.Lock()
			abandoned := j.dev.gotmp == "" && !j.scriptCleaning
			fx.h.mu.Unlock()
			if !abandoned || !devExists(dir) || calls.Load() != 0 {
				t.Fatalf("foreign cleanup abandoned=%t exists=%t calls=%d", abandoned, devExists(dir), calls.Load())
			}
		})
	}
}

// TestDevGoCleanupDualArtifactAndHandback: one claim owns both the script
// and the directory; each failed removal is handed back independently, keeps
// the job retention-guarded, and a retry settles it.
func TestDevGoCleanupDualArtifactAndHandback(t *testing.T) {
	for _, fail := range []string{"none", "script", "dir", "both"} {
		t.Run(fail, func(t *testing.T) {
			fx, j := scriptCleanupFixture(t)
			dir := devMkdir(t, filepath.Join(fx.h.dev.root, j.row.ID))
			script := j.scriptPath
			var scriptCalls, dirCalls atomic.Int32
			unlocked := func() {
				if !fx.h.mu.TryLock() {
					t.Error("artifact removal holds Hosted.mu")
				} else {
					fx.h.mu.Unlock()
				}
			}
			fx.h.scriptRemove = func(path string) error {
				unlocked()
				if scriptCalls.Add(1) == 1 && (fail == "script" || fail == "both") {
					return errors.New("unlink refused")
				}
				return os.Remove(path)
			}
			fx.h.dev.remove = func(path string) error {
				unlocked()
				if dirCalls.Add(1) == 1 && (fail == "dir" || fail == "both") {
					return errors.New("directory busy")
				}
				return os.RemoveAll(path)
			}
			fx.h.mu.Lock()
			j.dev.gotmp = dir
			first, second := fx.h.claimScriptLocked(j), fx.h.claimScriptLocked(j)
			fx.h.mu.Unlock()
			if first == nil || second != nil || first.path != script || first.dev.gotmp != dir {
				t.Fatalf("claim first=%+v second=%+v", first, second)
			}
			fx.h.finishScriptCleanup(first)
			if scriptCalls.Load() != 1 || dirCalls.Load() != 1 {
				t.Fatalf("calls script=%d dir=%d", scriptCalls.Load(), dirCalls.Load())
			}
			fx.h.mu.Lock()
			scriptBack, dirBack := j.scriptPath == script, j.dev.gotmp == dir
			guarded := fx.h.retentionGuardedLocked(j)
			fx.h.opts.MaxHistoryJobs = 0
			dropped, _, _ := fx.h.pruneHistoryLocked()
			fx.h.mu.Unlock()
			scriptFailed, dirFailed := fail == "script" || fail == "both", fail == "dir" || fail == "both"
			if scriptBack != scriptFailed || dirBack != dirFailed || devExists(script) != scriptFailed || devExists(dir) != dirFailed {
				t.Fatalf("handback script=%t dir=%t", scriptBack, dirBack)
			}
			if fail != "none" && (!guarded || len(dropped) != 0) {
				t.Fatalf("failed cleanup unguarded=%t dropped=%d", !guarded, len(dropped))
			}
			if fail == "none" {
				return
			}
			fx.h.retryScripts()
			fx.h.mu.Lock()
			settled := j.scriptPath == "" && j.dev.gotmp == "" && !j.scriptCleaning
			fx.h.mu.Unlock()
			if !settled || devExists(script) || devExists(dir) {
				t.Fatal("retry left an artifact")
			}
			fx.h.pruneBeforeAdmit()
			fx.h.mu.Lock()
			_, retained := fx.h.jobs[j.row.ID]
			fx.h.mu.Unlock()
			if retained {
				t.Fatal("settled cleanup left the job pinned")
			}
		})
	}
}
