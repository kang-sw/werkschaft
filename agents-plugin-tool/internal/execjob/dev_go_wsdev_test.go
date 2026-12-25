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

// devGoEnvChecked runs devGoEnv over a copy of environ whose spare capacity
// holds sentinels, and fails if the input slice or its backing array changed.
func devGoEnvChecked(t *testing.T, environ []string, owned, dir string) []string {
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
			if got := devGoEnvChecked(t, tc.in, "", ""); !slices.Equal(got, tc.want) {
				t.Fatalf("devGoEnv(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestDevGoEnvGoTmpDir(t *testing.T) {
	owned := filepath.Join(t.TempDir(), "exec-exits", devGoTmpName)
	dir := filepath.Join(owned, "job")
	stale := filepath.Join(owned, "old")
	ext := filepath.Join(t.TempDir(), "ext")
	cases := []struct {
		name       string
		in         []string
		owned, dir string
		want       []string
	}{
		{"unset gets dir", nil, owned, dir, []string{"GOTMPDIR=" + dir}},
		{"empty gets dir", []string{"GOTMPDIR="}, owned, dir, []string{"GOTMPDIR=" + dir}},
		{"caller kept", []string{"GOTMPDIR=" + ext}, owned, dir, []string{"GOTMPDIR=" + ext}},
		{"caller lower key canonical", []string{"gotmpdir=" + ext}, owned, dir, []string{"GOTMPDIR=" + ext}},
		{"stale upper then caller lower", []string{"GOTMPDIR=" + stale, "gotmpdir=" + ext}, owned, dir, []string{"GOTMPDIR=" + ext}},
		{"caller upper then stale lower", []string{"GOTMPDIR=" + ext, "gotmpdir=" + stale}, owned, dir, []string{"GOTMPDIR=" + dir}},
		{"owned root replaced", []string{"GOTMPDIR=" + owned}, owned, dir, []string{"GOTMPDIR=" + dir}},
		{"prefix sibling is caller", []string{"GOTMPDIR=" + owned + "2"}, owned, dir, []string{"GOTMPDIR=" + owned + "2"}},
		{"owned without dir unset", []string{"GOTMPDIR=" + ext, "gotmpdir=" + stale}, owned, "", nil},
		{"no owned root keeps value", []string{"GOTMPDIR=" + stale}, "", "", []string{"GOTMPDIR=" + stale}},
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

func TestDevGoLegacyLaunchEnv(t *testing.T) {
	opts := wsstate.Options{CacheHome: filepath.Join(t.TempDir(), "cache")}
	cache, err := wsstate.CacheRoot(opts)
	if err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(cache, "dashboard", "exec-exits", devGoTmpName, "job")
	ext := filepath.Join(t.TempDir(), "ext")
	cases := []struct {
		name     string
		in, want []string
	}{
		{"no GOTMPDIR", []string{"A=1"}, []string{"A=1", "GOFLAGS=-trimpath"}},
		{"owned unset", []string{"GOTMPDIR=" + stale}, []string{"GOFLAGS=-trimpath"}},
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
	stale := filepath.Join(cache, "dashboard", "exec-exits", devGoTmpName, "job")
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
	if devExists(filepath.Dir(stale)) {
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
			dir := filepath.Join(fx.exitDir, devGoTmpName, v.ID)
			if tc.local {
				_, lower := env["goflags"]
				if env["GOFLAGS"] != "-v -trimpath" || lower || env["GOTMPDIR"] != dir || !devExists(dir) {
					t.Fatalf("local spawn env GOFLAGS=%q lower=%t GOTMPDIR=%q dir=%t", env["GOFLAGS"], lower, env["GOTMPDIR"], devExists(dir))
				}
			} else {
				entries, _ := os.ReadDir(filepath.Join(fx.exitDir, devGoTmpName))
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
			root := filepath.Join(fx.exitDir, devGoTmpName)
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
	root := filepath.Join(exitDir, devGoTmpName)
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
// per-job directories (-trimpath stays) and an inherited ws-owned GOTMPDIR
// is unset rather than kept; nothing outside is swept or created.
func TestDevGoUnsafeRootDisables(t *testing.T) {
	for _, link := range []string{"root", "exitDir"} {
		t.Run(link, func(t *testing.T) {
			real := t.TempDir()
			external := devMkdir(t, filepath.Join(t.TempDir(), "external"))
			orphan := devMkdir(t, filepath.Join(external, "orphan"))
			exitDir := real
			if link == "root" {
				if os.Symlink(external, filepath.Join(real, devGoTmpName)) != nil {
					t.Skip("symlinks unavailable")
				}
			} else {
				exitDir = filepath.Join(t.TempDir(), "exits")
				if os.Symlink(real, exitDir) != nil {
					t.Skip("symlinks unavailable")
				}
			}
			fx := &hostedFixture{t: t, holders: newFakeExecHolders(), sessions: newFakeExecSessions(), store: newMemHostedStore(), exitDir: exitDir}
			fx.open(time.Hour)
			defer fx.h.Close()
			if fx.h.dev.root != "" || fx.h.dev.owned != filepath.Join(exitDir, devGoTmpName) {
				t.Fatalf("dev state root=%q owned=%q", fx.h.dev.root, fx.h.dev.owned)
			}
			stale := filepath.Join(exitDir, devGoTmpName, "old")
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
			if link == "exitDir" && devExists(filepath.Join(real, devGoTmpName)) {
				t.Fatal("root created through a linked ExitDir")
			}
			fx.holders.exit(v.HolderID, 0)
		})
	}
	h := &Hosted{opts: HostedOptions{ExitDir: filepath.Join("rel", "exits")}}
	h.devInit()
	if h.dev.root != "" || h.dev.owned != "" {
		t.Fatalf("relative ExitDir root=%q owned=%q", h.dev.root, h.dev.owned)
	}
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
