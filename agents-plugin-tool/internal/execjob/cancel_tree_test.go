package execjob

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// runSpawnChild and runSpawnParent are dispatched by the shared
// TestHelperProcess switch in execjob_test.go (the "spawnchild" / "spawnparent"
// cases) under GO_WANT_HELPER_PROCESS=1 — that re-exec entry point lives in the
// sibling file, not here.
//
// runSpawnChild is the leaf helper: it records its own PID so the test can poll
// liveness, then blocks long enough that only the cancel path should reap it.
func runSpawnChild(pidFile string) {
	_ = os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o644)
	// testwait:allow Keep the process alive so only subtree cancellation ends it.
	time.Sleep(60 * time.Second)
	os.Exit(0)
}

// runSpawnParent is the root helper: it spawns one child (which records its PID)
// and then blocks. Cancelling the parent must reap the whole subtree, not just
// the parent PID.
func runSpawnParent(childPidFile string) {
	child := exec.Command(os.Args[0], "-test.run=TestHelperProcess", "--", "spawnchild", childPidFile)
	child.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1")
	configureCommand(child) // inherit the same killable-group setup the runner uses
	if err := child.Start(); err != nil {
		os.Exit(3)
	}
	// testwait:allow Keep the process alive so only subtree cancellation ends it.
	time.Sleep(60 * time.Second)
	os.Exit(0)
}

// TestCancelProcessReapsChildTree proves cancelProcess terminates the entire
// spawned subtree (parent + child), not only the root PID. The kill is scoped
// to this test's own spawned tree (group/PID), so it never touches unrelated
// host processes. Table-driven on runtime.GOOS only to gate the OS-specific
// liveness probe; the spawn idiom (self-exec) is identical across platforms.
func TestCancelProcessReapsChildTree(t *testing.T) {
	childPidFile := t.TempDir() + "/child.pid"

	parent := exec.Command(os.Args[0], "-test.run=TestHelperProcess", "--", "spawnparent", childPidFile)
	parent.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1")
	configureCommand(parent)
	if err := parent.Start(); err != nil {
		t.Fatalf("start parent: %v", err)
	}
	parentPID := parent.Process.Pid
	parentDone := make(chan struct{})
	go func() {
		_, _ = parent.Process.Wait()
		close(parentDone)
	}()
	var childPID int
	t.Cleanup(func() {
		_ = cancelProcess(parentPID)
		// Even a regressed cancelProcess must not leave the deliberate 60s
		// fixtures running after a failed bounded assertion.
		_ = parent.Process.Kill()
		if childPID > 0 && aliveForTest(childPID) {
			if child, err := os.FindProcess(childPID); err == nil {
				_ = child.Kill()
				_ = child.Release()
			}
		}
		waitExecSignal(t, "spawn parent cleanup", parentDone)
	})

	childPID = waitForChildPID(t, childPidFile)
	if !aliveForTest(childPID) {
		t.Fatalf("child %d not alive before cancel", childPID)
	}

	if err := cancelProcess(parentPID); err != nil {
		t.Fatalf("cancelProcess: %v", err)
	}
	// Reap the parent so its slot is released; the cancel must have reaped the
	// child independently (it is not the parent's direct waitpid target here).
	waitExecSignal(t, "cancelled parent reaped", parentDone)

	wstestutil.Wait(t, "cancelled child exits", func() (bool, string) {
		alive := aliveForTest(childPID)
		return !alive, "child alive=" + strconv.FormatBool(alive)
	})
}

func waitForChildPID(t *testing.T, pidFile string) int {
	t.Helper()
	var pid int
	wstestutil.Wait(t, "child PID publication", func() (bool, string) {
		raw, err := os.ReadFile(pidFile)
		if err != nil {
			return false, err.Error()
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(raw)))
		return err == nil && pid > 0, string(raw)
	})
	return pid
}
