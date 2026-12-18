//go:build !windows

package mcp

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/pythonresolve"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// hostedTestProcessEnded reports whether pid has exited. On Linux, a killed
// child may stay as a zombie (Z/X) until reaped, during which kill(pid, 0)
// still succeeds; match internal/wsholder/zombie_linux.go.
func hostedTestProcessEnded(pid int) bool {
	if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		return true
	}
	if runtime.GOOS != "linux" {
		return false
	}
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
			return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
		}
		return false
	}
	end := strings.LastIndexByte(string(raw), ')')
	if end < 0 {
		return false
	}
	fields := strings.Fields(string(raw)[end+1:])
	return len(fields) > 0 && (fields[0] == "Z" || fields[0] == "X")
}

// TestHostedExecStopEndsTheJobsProcessGroup: exec.stop ends the job's
// shell and the children it started in the background, not only the
// direct child.
func TestHostedExecStopEndsTheJobsProcessGroup(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	fx := newHostedExecFixture(t, 10*time.Second)
	text, isErr := fx.call("exec.shell", map[string]any{"cmd": "sleep 30 & sleep 30 & wait", "async": true})
	if isErr {
		t.Fatal(text)
	}
	id := lineValue(t, execIDLine, text)
	view, err := fx.hosted.Get("lead", id)
	if err != nil || view.PID == 0 {
		t.Fatalf("job = %+v, %v", view, err)
	}
	var children []int
	waitExec(t, "the shell's two background children", func() bool {
		out, _ := exec.Command("pgrep", "-P", strconv.Itoa(view.PID)).Output()
		children = children[:0]
		for _, f := range strings.Fields(string(out)) {
			if pid, err := strconv.Atoi(f); err == nil {
				children = append(children, pid)
			}
		}
		return len(children) == 2
	})
	if text, isErr := fx.call("exec.stop", map[string]any{"exec_id": id}); isErr || !strings.Contains(text, "status: stopped") {
		t.Fatalf("stop = %v %s", isErr, text)
	}
	for _, pid := range append([]int{view.PID}, children...) {
		waitExec(t, "process "+strconv.Itoa(pid)+" to end", func() bool {
			return hostedTestProcessEnded(pid)
		})
	}
}

// TestHostedExecDetachedProcessIsOutsideTheGuarantee: a process that leaves
// the job's process group (setsid) is not ended by exec.stop; the test ends
// it itself.
func TestHostedExecDetachedProcessIsOutsideTheGuarantee(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	python, prefix, err := pythonresolve.ResolveWithDeadline(runtime.GOOS, os.Getenv, nil, wstestutil.WaitDeadline(t))
	if err != nil {
		t.Fatalf("python3: %v", err)
	}
	fx := newHostedExecFixture(t, 10*time.Second)
	ack := filepath.Join(fx.root, "detached-alive")
	script := `import os, signal, sys
pid = os.fork()
if pid == 0:
    os.setsid()
    signal.alarm(int(sys.argv[2]))  # Bound an orphan if the test fails before reading its PID.
    signal.signal(signal.SIGUSR1, lambda *_: open(sys.argv[1], "w").close())
    print("detached:", os.getpid(), flush=True)
    while True:
        signal.pause()
os.waitpid(pid, 0)
`
	seconds := int(time.Until(wstestutil.WaitDeadline(t)).Seconds()) + 1
	args := append(prefix, "-c", script, ack, strconv.Itoa(seconds))
	text, isErr := fx.call("exec.run", map[string]any{"exe": python, "args": args, "async": true})
	if isErr {
		t.Fatal(text)
	}
	id := lineValue(t, execIDLine, text)
	var detached int
	wstestutil.Wait(t, "the detached child's PID", func() (bool, string) {
		text, _ := fx.call("exec.tail", map[string]any{"exec_id": id})
		for _, line := range strings.Split(text, "\n") {
			value, ok := strings.CutPrefix(strings.TrimSpace(line), "detached: ")
			if pid, err := strconv.Atoi(value); ok && err == nil && pid > 1 {
				detached = pid
				return true, line
			}
		}
		return false, text
	})
	t.Cleanup(func() { _ = syscall.Kill(detached, syscall.SIGKILL) })
	if text, isErr := fx.call("exec.stop", map[string]any{"exec_id": id}); isErr || !strings.Contains(text, "status: stopped") {
		t.Fatalf("stop = %s", text)
	}
	// A zombie can pass kill(pid, 0). Require a response after the job ended.
	if err := syscall.Kill(detached, syscall.SIGUSR1); err != nil {
		t.Fatalf("signal detached child after stop: %v", err)
	}
	wstestutil.Wait(t, "detached child acknowledges signal after stop", func() (bool, string) {
		if hostedTestProcessEnded(detached) {
			t.Fatal("the detached process ended with the job")
		}
		_, err := os.Stat(ack)
		return err == nil, ack
	})
}
