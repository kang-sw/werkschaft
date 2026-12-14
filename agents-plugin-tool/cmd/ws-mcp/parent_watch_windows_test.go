//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// Env keys that turn a re-executed test binary into the wait's helper parent.
const (
	waitParentHelperBinEnv   = "WS_MCP_TEST_WAIT_PARENT_BIN"
	waitParentHelperKeyEnv   = "WS_MCP_TEST_WAIT_PARENT_SESSION_KEY"
	waitParentHelperCacheEnv = "WS_MCP_TEST_WAIT_PARENT_CACHE_HOME"
)

// TestMailboxWaitParentHelperProcess is not a test on its own: it skips unless
// TestMailboxWait_EndsWhenParentExits re-executes the test binary as the
// wait's direct parent. It starts `mailbox wait` and blocks on that child (which
// ends at its own --timeout at the latest) so the caller can terminate it,
// which on Windows orphans the wait the way a host stopping the launcher does.
func TestMailboxWaitParentHelperProcess(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := os.Getenv(waitParentHelperBinEnv)
	if bin == "" {
		t.Skip("helper parent for TestMailboxWait_EndsWhenParentExits")
	}
	child := exec.Command(bin, "mailbox", "wait", "--session-key", os.Getenv(waitParentHelperKeyEnv), "--timeout", "60s")
	// TestMain gives this re-executed test binary its own cache. The wait
	// must still write its marker to the original test's mailbox cache.
	child.Env = append(os.Environ(), "WS_CACHE_HOME="+os.Getenv(waitParentHelperCacheEnv))
	child.Stdout = os.Stdout
	child.Stderr = os.Stderr
	if err := child.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "start mailbox wait: %v\n", err)
		os.Exit(2)
	}
	_ = child.Wait()
	os.Exit(0)
}

// TestMailboxWait_EndsWhenParentExits pins the orphaned-wait fix: when a
// mailbox wait's direct parent is terminated, the wait ends promptly through
// its interrupted path, clears its own listening marker, and records a
// cancel_wait parent-exit lifecycle event — instead of lingering until its
// --timeout.
func TestMailboxWait_EndsWhenParentExits(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildWsMCPMailboxTestBin(t)
	env := mailboxTestEnv(t)
	t.Setenv("WS_CACHE_HOME", cacheHomeFromEnv(t, env))

	const sessionKey = "amber-tide-fox"
	cacheRoot, err := wsstate.CacheRoot(wsstate.Options{})
	if err != nil {
		t.Fatalf("CacheRoot: %v", err)
	}
	lifecycleLog := filepath.Join(cacheRoot, "crash", "mcp-lifecycle.log")

	helper := exec.Command(os.Args[0], "-test.run=^TestMailboxWaitParentHelperProcess$")
	helper.Env = append(env, waitParentHelperBinEnv+"="+bin, waitParentHelperKeyEnv+"="+sessionKey,
		waitParentHelperCacheEnv+"="+cacheHomeFromEnv(t, env))
	// Use a file so killing the helper does not leave a pipe-copy goroutine
	// blocked on the orphaned child's inherited stdout handle.
	outputPath := filepath.Join(t.TempDir(), "parent-child.log")
	output, err := os.Create(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = output.Close() })
	helper.Stdout, helper.Stderr = output, output
	t.Cleanup(func() {
		if t.Failed() {
			raw, err := os.ReadFile(outputPath)
			t.Logf("helper and mailbox child output (read error %v):\n%s", err, raw)
		}
	})
	if err := helper.Start(); err != nil {
		t.Fatalf("start helper parent: %v", err)
	}
	defer func() {
		_ = helper.Process.Kill()
		_ = helper.Wait()
	}()

	var waitPID int
	wstestutil.Wait(t, "mailbox wait listening marker written", func() (bool, string) {
		marker, ok, rerr := wsmailbox.ReadListeningMarker(sessionKey)
		if rerr != nil {
			return false, rerr.Error()
		}
		if !ok {
			return false, "listening marker absent"
		}
		waitPID = marker.PID
		return true, ""
	})
	if waitPID == helper.Process.Pid {
		t.Fatalf("marker PID %d is the helper parent, want the wait child", waitPID)
	}

	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE, false, uint32(waitPID))
	if err != nil {
		t.Fatalf("open wait process %d: %v", waitPID, err)
	}
	defer windows.CloseHandle(h)
	// PID-scoped cleanup through the handle opened above: never leave a wait
	// behind if the assertions below fail.
	defer func() { _ = windows.TerminateProcess(h, 1) }()

	// The wait arms its parent watch in a goroutine with no observable signal;
	// a parent already gone at open leaves the watch disarmed by design.
	// testwait:allow-negative no parent-watch armed barrier exists in production; the parent must not die before the wait's watch goroutine opens its handle
	time.Sleep(500 * time.Millisecond)

	if err := helper.Process.Kill(); err != nil {
		t.Fatalf("kill helper parent: %v", err)
	}
	_ = helper.Wait()

	waitMS := time.Until(wstestutil.WaitDeadline(t)).Milliseconds()
	if waitMS < 0 {
		waitMS = 0
	}
	if ev, werr := windows.WaitForSingleObject(h, uint32(waitMS)); werr != nil || ev != windows.WAIT_OBJECT_0 {
		t.Fatalf("mailbox wait still running at the wait budget after its parent exited (event=%#x err=%v)", ev, werr)
	}
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		t.Fatalf("GetExitCodeProcess: %v", err)
	}
	if code != mailboxWaitExitInterrupted {
		t.Fatalf("mailbox wait exit code = %d, want the interrupted exit %d", code, mailboxWaitExitInterrupted)
	}
	if _, ok, rerr := wsmailbox.ReadListeningMarker(sessionKey); rerr != nil || ok {
		t.Fatalf("listening marker still present after the orphaned wait exited: ok=%v err=%v", ok, rerr)
	}
	raw, err := os.ReadFile(lifecycleLog)
	if err != nil {
		t.Fatalf("read lifecycle log: %v", err)
	}
	if !strings.Contains(string(raw), `"process.parent_exited"`) || !strings.Contains(string(raw), `"cancel_wait"`) {
		t.Fatalf("lifecycle log lacks the wait's parent-exit event:\n%s", raw)
	}
}

// TestWatchProcessExit_FiresOnRealExit starts a short-lived helper process,
// arms watchProcessExit against it, kills it, and asserts the callback fires
// within the global wait budget.
func TestWatchProcessExit_FiresOnRealExit(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	// ping -n keeps a headless process alive ~1s per echo without needing a
	// console; unlike `timeout`, it survives the redirected stdin that go test
	// hands its children (timeout exits immediately under redirection, which
	// would leave nothing to kill and make Process.Kill return ACCESS_DENIED).
	helper := exec.Command("ping", "127.0.0.1", "-n", "20")
	if err := helper.Start(); err != nil {
		t.Fatalf("start helper: %v", err)
	}
	defer func() {
		_ = helper.Process.Kill()
		_ = helper.Wait()
	}()

	done := make(chan struct{})
	go watchProcessExit(helper.Process.Pid, func() {
		close(done)
	})

	// watchProcessExit exposes no armed signal; an already-dead process at
	// open disarms the watch by design.
	// testwait:allow-negative no watch-armed barrier exists in production; the helper must not die before the watcher goroutine opens its handle
	time.Sleep(200 * time.Millisecond)

	if err := helper.Process.Kill(); err != nil {
		t.Fatalf("kill helper: %v", err)
	}

	wstestutil.WaitSignal(t, "watchProcessExit fires onExit", done)
}

// TestWatchProcessExit_DeadPIDNeverFires asserts that arming watchProcessExit on
// a PID that has already exited (and been reaped) returns without invoking
// onExit. This is deterministic: watchProcessExit polls the handle with a zero
// timeout at open and disarms when it is already signaled, so whether
// OpenProcess fails outright (object gone) or succeeds against a lingering /
// reaped-then-reused object (already signaled), onExit never fires. The former
// "accepted PID-reuse race" is closed by that at-open guard.
func TestWatchProcessExit_DeadPIDNeverFires(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	helper := exec.Command("ping", "127.0.0.1", "-n", "20")
	if err := helper.Start(); err != nil {
		t.Fatalf("start helper: %v", err)
	}
	pid := helper.Process.Pid
	if err := helper.Process.Kill(); err != nil {
		t.Fatalf("kill helper: %v", err)
	}
	_ = helper.Wait()

	// Causal barrier: for a dead pid watchProcessExit disarms and returns, so
	// its return proves onExit can no longer fire.
	fired := make(chan struct{})
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		watchProcessExit(pid, func() {
			close(fired)
		})
	}()
	wstestutil.WaitSignal(t, "watchProcessExit disarms for an already-dead pid", returned)
	select {
	case <-fired:
		t.Fatal("watchProcessExit fired onExit for an already-dead pid")
	default:
	}
}
