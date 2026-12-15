package execjob

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstore"
)

func mustRun(t *testing.T, dir, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s %v failed: %v\n%s", name, args, err, string(out))
	}
}

func gitRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	mustRun(t, root, "git", "init")
	mustRun(t, root, "git", "config", "user.email", "a@example.com")
	mustRun(t, root, "git", "config", "user.name", "A")
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, root, "git", "add", ".")
	mustRun(t, root, "git", "commit", "-m", "init")
	return root
}

// firstLine is s up to its first line break.
func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return strings.TrimSuffix(line, "\r")
}

// sameDirectory reports whether a and b name one existing directory.
func sameDirectory(a, b string) bool {
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ia, ib)
}

// waitLaunchTerminal returns res once it has reached a terminal state.
// Store.Launch intentionally returns stateRunning with ResultReady=false if a
// command takes longer than ForegroundWindow (5s) under load; polling Result
// until ResultReady avoids spurious failures on slow runners.
func waitLaunchTerminal(t *testing.T, root string, res Response) Response {
	t.Helper()
	if res.ResultReady {
		return res
	}
	got := res
	eventuallyExec(t, "execjob launch terminal "+res.ExecKey, func() bool {
		var err error
		got, err = Result(root, res.ExecKey)
		if err != nil {
			t.Fatalf("Result(%q): %v", res.ExecKey, err)
		}
		return got.ResultReady
	})
	return got
}

func TestLaunchResultRawReadersAndWorkingDir(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := gitRoot(t)
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := Launch(LaunchOptions{Root: root, WorkingDir: "sub", Cmd: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--", "flow"}, Env: map[string]string{"GO_WANT_HELPER_PROCESS": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	res = waitLaunchTerminal(t, root, res)
	// The job runs in the resolver's spelling of the directory, which can
	// differ from the one the test built (a Windows temp path comes back from
	// the resolver in its long form, not 8.3 short; macOS through /private),
	// so compare the directories, not their spellings.
	if res.Status != stateSucceeded || !sameDirectory(firstLine(res.Stdout), filepath.Join(root, "sub")) || !strings.Contains(res.Stderr, "errline") {
		t.Fatalf("launch response = %#v", res)
	}
	if !regexp.MustCompile(`^exec-[0-9a-f]{8}$`).MatchString(res.ExecKey) {
		t.Fatalf("exec key was not short: %s", res.ExecKey)
	}
	got, err := Result(root, res.ExecKey)
	if err != nil || !strings.Contains(got.Stdout, "beta42") {
		t.Fatalf("Result = %#v, %v", got, err)
	}
	tail, err := Tail(root, res.ExecKey, "stdout", 1)
	if err != nil || tail.Text != "beta42\n" {
		t.Fatalf("Tail = %#v, %v", tail, err)
	}
	read, err := Read(root, res.ExecKey, "stderr", 0, 100)
	if err != nil || !strings.Contains(read.Text, "errline") || read.NextOffset == 0 {
		t.Fatalf("Read = %#v, %v", read, err)
	}
	grep, err := Grep(root, res.ExecKey, "stdout", `beta\d+`, 0, 0, 5, true)
	if err != nil || len(grep.Matches) != 1 {
		t.Fatalf("Grep = %#v, %v", grep, err)
	}
	if _, err := Launch(LaunchOptions{Root: root, WorkingDir: "../escape", Cmd: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--", "ok"}, Env: map[string]string{"GO_WANT_HELPER_PROCESS": "1"}}); err == nil {
		t.Fatal("relative working_dir escaped worktree root")
	}
}

// A job runs under LaunchOptions.Environ, the hosting connection's
// environment, with Env on top; nothing of this process's environment leaks
// in once a base is given.
func TestLaunchEnvironOverridesTheProcessEnvironment(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("EXECJOB_BASE", "process")
	root := gitRoot(t)
	base := []string{"EXECJOB_BASE=hello", "GO_WANT_HELPER_PROCESS=1", "PATH=" + os.Getenv("PATH")}
	if tmp := os.Getenv("TMPDIR"); tmp != "" {
		base = append(base, "TMPDIR="+tmp)
	}
	res, err := Launch(LaunchOptions{Root: root, Cmd: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--", "env"}, Environ: base, Env: map[string]string{"EXECJOB_OVERLAY": "arg"}})
	if err != nil {
		t.Fatal(err)
	}
	res = waitLaunchTerminal(t, root, res)
	if res.Status != stateSucceeded || strings.TrimSpace(res.Stdout) != "hello/arg" {
		t.Fatalf("launch response = %#v, want stdout hello/arg", res)
	}
	res, err = Launch(LaunchOptions{Root: root, Cmd: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--", "env"}, Env: map[string]string{"GO_WANT_HELPER_PROCESS": "1", "EXECJOB_OVERLAY": "arg"}})
	if err != nil {
		t.Fatal(err)
	}
	res = waitLaunchTerminal(t, root, res)
	if strings.TrimSpace(res.Stdout) != "process/arg" {
		t.Fatalf("without Environ the process environment is the base: %#v", res)
	}
}

func TestLongLargeAndAbort(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := gitRoot(t)
	long, err := Launch(LaunchOptions{Root: root, Cmd: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--", "slowabort"}, Env: map[string]string{"GO_WANT_HELPER_PROCESS": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	if long.Status != stateRunning || long.Stdout != "" || !strings.Contains(long.Guidance, "exec.ask") {
		t.Fatalf("long launch = %#v", long)
	}
	aborted, err := Abort(root, long.ExecKey)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for !aborted.ResultReady && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
		aborted, _ = Status(root, long.ExecKey)
	}
	if aborted.Status != stateCancelled {
		t.Fatalf("abort did not become cancelled: %#v", aborted)
	}
	partial, err := Tail(root, long.ExecKey, "stdout", 10)
	if err != nil || !strings.Contains(partial.Text, "start") {
		t.Fatalf("partial tail = %#v, %v", partial, err)
	}

	waiting, err := Launch(LaunchOptions{Root: root, Cmd: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--", "slow"}, Env: map[string]string{"GO_WANT_HELPER_PROCESS": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	// Launch itself already blocks up to ForegroundWindow (5s) before
	// returning, so at most ~1s of the "slow" helper's 6s sleep remains when
	// this call starts. A short timeout here (previously 2s, ~1s of slack)
	// races that remainder under load; use a generous multiple of
	// ForegroundWindow+the helper's nominal duration instead, matching the
	// poll-until-terminal pattern used for the MCP-level equivalent in
	// internal/mcp/server_test.go.
	waited, err := ResultWithTimeout(root, waiting.ExecKey, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if waited.Status != stateSucceeded || !strings.Contains(waited.Stdout, "done") {
		t.Fatalf("waited result = %#v", waited)
	}

	large, err := Launch(LaunchOptions{Root: root, Cmd: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--", "large"}, Env: map[string]string{"GO_WANT_HELPER_PROCESS": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	large = waitLaunchTerminal(t, root, large)
	if large.Stdout != "" || large.CombinedBytes <= InlineBudget || !strings.Contains(large.Guidance, "exec.raw.*") {
		t.Fatalf("large launch = %#v", large)
	}
	largeResult, err := Result(root, large.ExecKey)
	if err != nil {
		t.Fatal(err)
	}
	if largeResult.Stdout != "" || !strings.Contains(largeResult.Guidance, "exec.ask") {
		t.Fatalf("large result = %#v", largeResult)
	}
}

// TestAbortWaitsForProcessExit pins the deterministic wait added to Abort:
// the cancelled process must have actually exited by the time Abort returns,
// not merely be "probably dead after a fixed sleep." It asserts processAlive
// immediately after Abort returns, with no retry/poll loop -- unlike
// TestLongLargeAndAbort's delay-tolerant Status polling, which passes with or
// without the deterministic wait and so does not pin this behavior. Under the
// old fixed-100ms-sleep implementation this immediate check would be flaky
// (false on a loaded/slow runner where SIGKILL reaping had not completed
// within 100ms), so a pass here is non-tautological evidence of the wait.
func TestAbortWaitsForProcessExit(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := gitRoot(t)
	launched, err := Launch(LaunchOptions{Root: root, Cmd: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--", "slowabort"}, Env: map[string]string{"GO_WANT_HELPER_PROCESS": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	if launched.Status != stateRunning || launched.PID <= 0 {
		t.Fatalf("launch = %#v", launched)
	}
	if !processAlive(launched.PID) {
		t.Fatalf("process %d not alive before abort", launched.PID)
	}

	if _, err := Abort(root, launched.ExecKey); err != nil {
		t.Fatal(err)
	}
	if processAlive(launched.PID) {
		t.Fatalf("process %d still alive immediately after Abort returned (deterministic wait regressed)", launched.PID)
	}
}

func TestReconcileLostRunningWorker(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := gitRoot(t)
	key := "exec-1-0000000000000001"
	dir, err := (Store{}).jobDir(root, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stdout"), []byte("partial\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stderr"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "combined"), []byte("partial\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := ts()
	if err := (Store{}).writeRecord(root, Record{SchemaVersion: schemaVersion, ExecKey: key, Status: stateRunning, Root: root, WorkingDir: root, PID: 999999999, StartedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	got, err := Status(root, key)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != stateFailed || !strings.Contains(got.Error, "worker is no longer active") || got.StdoutBytes == 0 {
		t.Fatalf("reconciled status = %#v", got)
	}
}

func TestSQLiteMetadataSurvivesRestartAndNoStateJSONAuthority(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := gitRoot(t)
	res, err := Launch(LaunchOptions{Root: root, Cmd: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--", "execjob-sqlite"}, Env: map[string]string{"GO_WANT_HELPER_PROCESS": "1"}, Stdin: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	res = waitLaunchTerminal(t, root, res)
	if res.Status != stateSucceeded || !strings.Contains(res.Stdout, "execjob-sqlite") {
		t.Fatalf("launch = %#v", res)
	}
	state, err := (Store{}).statePath(root, res.ExecKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatalf("state.json write authority still present, stat err=%v", err)
	}
	store, err := wsstore.NewManager(wsstore.Options{}).Open(root)
	if err != nil {
		t.Fatal(err)
	}
	job, ok, err := store.ExecJob(context.Background(), res.ExecKey)
	store.Close()
	if err != nil || !ok {
		t.Fatalf("sqlite exec job ok=%t err=%v", ok, err)
	}
	if job.EnvJSON == "" || !job.StdinPresent || job.StdinBytes != 3 || job.StdoutPath == "" || job.CleanupState != "completed" {
		t.Fatalf("stored job = %#v", job)
	}
	active.Delete(activeKey(root, res.ExecKey))
	got, err := Result(root, res.ExecKey)
	if err != nil || !strings.Contains(got.Stdout, "execjob-sqlite") {
		t.Fatalf("result after restart = %#v err=%v", got, err)
	}
}

func TestShellLaunchUsesSQLiteMetadataAndNoStateJSON(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := gitRoot(t)
	res, err := Launch(LaunchOptions{Root: root, Command: "echo shell-sqlite", ShellMode: true})
	if err != nil {
		t.Fatal(err)
	}
	res = waitLaunchTerminal(t, root, res)
	if res.Status != stateSucceeded || !strings.Contains(res.Stdout, "shell-sqlite") {
		t.Fatalf("shell launch = %#v", res)
	}
	state, err := (Store{}).statePath(root, res.ExecKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatalf("shell state.json write authority present, stat err=%v", err)
	}
	store, err := wsstore.NewManager(wsstore.Options{}).Open(root)
	if err != nil {
		t.Fatal(err)
	}
	job, ok, err := store.ExecJob(context.Background(), res.ExecKey)
	store.Close()
	if err != nil || !ok {
		t.Fatalf("shell sqlite job ok=%t err=%v", ok, err)
	}
	if job.Command == "" || job.Shell == "" || job.StdoutPath == "" {
		t.Fatalf("shell stored job = %#v", job)
	}
}

func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	args := os.Args
	for i, arg := range args {
		if arg == "--" && i+1 < len(args) {
			switch args[i+1] {
			case "flow":
				wd, _ := os.Getwd()
				_, _ = os.Stdout.WriteString(wd + "\nalpha\nbeta42\n")
				_, _ = os.Stderr.WriteString("errline\n")
			case "slow":
				_, _ = os.Stdout.WriteString("start\n")
				time.Sleep(6 * time.Second)
				_, _ = os.Stdout.WriteString("done\n")
			case "slowabort":
				// Long sleep so abort deterministically lands while the job is
				// still running, even after the 5s ForegroundWindow and under
				// Windows scheduling/kill latency. Abort reaps it promptly, so
				// the test does not wait the full duration.
				_, _ = os.Stdout.WriteString("start\n")
				time.Sleep(30 * time.Second)
				_, _ = os.Stdout.WriteString("done\n")
			case "large":
				_, _ = os.Stdout.WriteString(strings.Repeat("x", 5000))
			case "env":
				_, _ = os.Stdout.WriteString(os.Getenv("EXECJOB_BASE") + "/" + os.Getenv("EXECJOB_OVERLAY") + "\n")
			case "spawnparent":
				// args: -- spawnparent <childPidFile>
				runSpawnParent(args[i+2])
			case "spawnchild":
				// args: -- spawnchild <childPidFile>
				runSpawnChild(args[i+2])
			default:
				_, _ = os.Stdout.WriteString(args[i+1] + "\n")
			}
			os.Exit(0)
		}
	}
	os.Exit(2)
}

func TestLegacyFileBackedImportAndCorruptRecovery(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := gitRoot(t)
	key := "exec-1-00000000000000aa"
	now := ts()
	rec := Record{SchemaVersion: schemaVersion, ExecKey: key, Status: stateSucceeded, Root: root, WorkingDir: root, StartedAt: now, UpdatedAt: now, CompletedAt: now, StdoutBytes: 7, CombinedBytes: 7}
	writeLegacyState(t, root, key, rec, []byte("legacy\n"), nil, []byte("legacy\n"))
	got, err := Result(root, key)
	if err != nil || got.Stdout != "legacy\n" {
		t.Fatalf("legacy result = %#v err=%v", got, err)
	}
	store, err := wsstore.NewManager(wsstore.Options{}).Open(root)
	if err != nil {
		t.Fatal(err)
	}
	_, ok, err := store.ExecJob(context.Background(), key)
	store.Close()
	if err != nil || !ok {
		t.Fatalf("legacy not imported ok=%t err=%v", ok, err)
	}

	badKey := "exec-1-00000000000000bb"
	badDir, err := (Store{}).jobDir(root, badKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(badDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badDir, "state.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	bad, err := Status(root, badKey)
	if err != nil || bad.Status != stateFailed || !strings.Contains(bad.Error, "cannot be migrated") {
		t.Fatalf("corrupt legacy status = %#v err=%v", bad, err)
	}
}

func TestMissingPayloadReportedAsRecoverableConsistencyState(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := gitRoot(t)
	cases := []struct {
		stream string
		arg    string
	}{
		{"stdout", "payload"},
		{"stderr", "stderr-payload"},
		{"combined", "payload"},
	}
	for _, tc := range cases {
		t.Run(tc.stream, func(t *testing.T) {
			res, err := Launch(LaunchOptions{Root: root, Cmd: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--", tc.arg}, Env: map[string]string{"GO_WANT_HELPER_PROCESS": "1"}})
			if err != nil {
				t.Fatal(err)
			}
			res = waitLaunchTerminal(t, root, res)
			p, _, err := (Store{}).streamPathFromStore(root, res.ExecKey, tc.stream)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			status, err := Status(root, res.ExecKey)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(status.Error, "recoverable consistency state") || !strings.Contains(status.Error, tc.stream) {
				t.Fatalf("missing payload status = %#v", status)
			}
			got, err := Result(root, res.ExecKey)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(got.Error, "recoverable consistency state") || !strings.Contains(got.Error, tc.stream) {
				t.Fatalf("missing payload result = %#v", got)
			}
			if _, err := Tail(root, res.ExecKey, tc.stream, 1); err == nil || !strings.Contains(err.Error(), "recoverable consistency state") {
				t.Fatalf("Tail missing %s err=%v", tc.stream, err)
			}
			if _, err := Read(root, res.ExecKey, tc.stream, 0, 100); err == nil || !strings.Contains(err.Error(), "recoverable consistency state") {
				t.Fatalf("Read missing %s err=%v", tc.stream, err)
			}
			if _, err := Grep(root, res.ExecKey, tc.stream, "payload", 0, 0, 5, false); err == nil || !strings.Contains(err.Error(), "recoverable consistency state") {
				t.Fatalf("Grep missing %s err=%v", tc.stream, err)
			}
		})
	}
}

func writeLegacyState(t *testing.T, root, key string, rec Record, stdout, stderr, combined []byte) {
	t.Helper()
	dir, err := (Store{}).jobDir(root, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"stdout": stdout, "stderr": stderr, "combined": combined} {
		if data == nil {
			data = []byte{}
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), append(raw, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestLaunchResolvesABareCommandOnTheEnvironPATH: with Environ set, a bare
// Cmd is looked up on that environment's PATH, not this process's. A server
// the dashboard daemon hosts runs the launcher's tools, not the daemon's.
func TestLaunchResolvesABareCommandOnTheEnvironPATH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake command is a POSIX shell script")
	}
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := gitRoot(t)
	fakeDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(fakeDir, "execjob-only-on-environ"), []byte("#!/bin/sh\necho from-environ-path\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := Launch(LaunchOptions{Root: root, Cmd: "execjob-only-on-environ", Environ: []string{"PATH=" + fakeDir + string(os.PathListSeparator) + os.Getenv("PATH")}})
	if err != nil {
		t.Fatal(err)
	}
	res = waitLaunchTerminal(t, root, res)
	if res.Status != stateSucceeded || strings.TrimSpace(res.Stdout) != "from-environ-path" {
		t.Fatalf("launch on the environ PATH = %#v", res)
	}
	if res, err := Launch(LaunchOptions{Root: root, Cmd: "execjob-only-on-environ"}); err == nil && res.Status == stateSucceeded {
		t.Fatalf("the process PATH resolved a command only the environ PATH has: %#v", res)
	}
}

func TestActiveRootsAndObserverFollowAJobsLifetime(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := gitRoot(t)
	var mu sync.Mutex
	var seen []map[string]int
	SetActiveObserver(func() {
		// Called with no execjob lock held: ActiveRoots (and a Load) must
		// not deadlock from inside it.
		roots := ActiveRoots()
		mu.Lock()
		seen = append(seen, roots)
		mu.Unlock()
	})
	t.Cleanup(func() { SetActiveObserver(nil) })
	if got := ActiveRoots()[filepath.Clean(root)]; got != 0 {
		t.Fatalf("before launch: ActiveRoots()[root] = %d, want 0", got)
	}
	res, err := Launch(LaunchOptions{Root: root, Cmd: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--", "ok"}, Env: map[string]string{"GO_WANT_HELPER_PROCESS": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	res = waitLaunchTerminal(t, root, res)
	if res.Status != stateSucceeded {
		t.Fatalf("launch: %+v", res)
	}
	// If Launch exceeded ForegroundWindow, waitLaunchTerminal may observe
	// ResultReady right before finalize's trailing notifyActive() runs.
	eventuallyExec(t, "active observer leave", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(seen) >= 2
	})
	mu.Lock()
	got := append([]map[string]int(nil), seen...)
	mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("observer calls = %d (%v), want 2 (enter, leave)", len(got), got)
	}
	if got[0][filepath.Clean(root)] != 1 {
		t.Fatalf("on enter: ActiveRoots = %v, want %s:1", got[0], root)
	}
	if got[1][filepath.Clean(root)] != 0 {
		t.Fatalf("on leave: ActiveRoots = %v, want no %s", got[1], root)
	}
	if n := ActiveRoots()[filepath.Clean(root)]; n != 0 {
		t.Fatalf("after: ActiveRoots()[root] = %d, want 0", n)
	}
	// A cleared observer is not called.
	SetActiveObserver(nil)
	res2, err := Launch(LaunchOptions{Root: root, Cmd: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--", "ok"}, Env: map[string]string{"GO_WANT_HELPER_PROCESS": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	waitLaunchTerminal(t, root, res2)
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 {
		t.Fatalf("cleared observer was called: %d calls", len(seen))
	}
}

// Done is evaluated at ResultWithContext's wait select. It is an entry event,
// so cancellation cannot accidentally cover only the already-cancelled fast path.
type enteredResultContext struct {
	context.Context
	entered chan struct{}
	once    sync.Once
}

func (c *enteredResultContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.entered) })
	return c.Context.Done()
}

func TestResultWithContextEndsAWaitWhenTheContextEnds(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := gitRoot(t)
	res, err := Launch(LaunchOptions{Root: root, Cmd: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--", "slowabort"}, Env: map[string]string{"GO_WANT_HELPER_PROCESS": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = Abort(root, res.ExecKey) }()
	if baseline, err := Result(root, res.ExecKey); err != nil || terminal(baseline.Status) {
		t.Fatalf("baseline = %+v, %v; want running", baseline, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	observed := &enteredResultContext{Context: ctx, entered: make(chan struct{})}
	done := make(chan struct{})
	var out Response
	var resultErr error
	t.Cleanup(func() { cancel(); waitExecSignal(t, "result caller joined", done) })
	go func() {
		defer close(done)
		out, resultErr = ResultWithContext(observed, root, res.ExecKey, time.Minute)
	}()
	waitExecSignal(t, "result wait entered", observed.entered)
	cancel()
	waitExecSignal(t, "cancelled result returned", done)
	if resultErr != nil || terminal(out.Status) {
		t.Fatalf("cancelled result = %+v, %v; want running", out, resultErr)
	}
}

func TestWaitLaunchTerminalPollsNonReadyResponse(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := gitRoot(t)
	res, err := Launch(LaunchOptions{
		Root: root,
		Cmd:  os.Args[0],
		Args: []string{"-test.run=TestHelperProcess", "--", "waited-ok"},
		Env:  map[string]string{"GO_WANT_HELPER_PROCESS": "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate Launch returning at ForegroundWindow expiry with ResultReady=false
	// so waitLaunchTerminal deterministically exercises its eventuallyExec poll path.
	nonReady := Response{ExecKey: res.ExecKey, Status: stateRunning, ResultReady: false}
	got := waitLaunchTerminal(t, root, nonReady)
	if !got.ResultReady || got.Status != stateSucceeded || strings.TrimSpace(got.Stdout) != "waited-ok" {
		t.Fatalf("waitLaunchTerminal = %#v, want succeeded with waited-ok", got)
	}
}
