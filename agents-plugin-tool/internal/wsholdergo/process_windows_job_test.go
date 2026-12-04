//go:build windows

package wsholdergo

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
)

const (
	windowsHolderJobFixtureEnv = "WS_HOLDER_JOB_FIXTURE"
	// windowsHolderJobOwnerEnv names the test process whose exit ends every
	// fixture process, so an escaped leaf can never outlive its test run even
	// when a failure abandons it before its explicit cleanup is registered.
	windowsHolderJobOwnerEnv = "WS_HOLDER_JOB_FIXTURE_OWNER"
)

// TestWindowsHolderJobBreakaway is a native fixture for the parent tests. It
// deliberately has no behavior unless started with the private environment.
func TestWindowsHolderJobBreakaway(t *testing.T) {
	switch os.Getenv(windowsHolderJobFixtureEnv) {
	case "":
		return
	case "root":
		windowsHolderJobFixtureRoot(t)
	case "leaf":
		// The leaf publishes nothing: its stdio is the null device, so the
		// root's "grandchild:<pid>" line is the only readiness publication.
		windowsHolderJobBlock()
	case "probe":
		return
	default:
		t.Fatalf("unknown Windows Job fixture mode %q", os.Getenv(windowsHolderJobFixtureEnv))
	}
}

func windowsHolderJobFixtureRoot(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	mode := os.Getenv("WS_HOLDER_JOB_FIXTURE_MODE")
	cmd := exec.Command(exe, "-test.run=^TestWindowsHolderJobBreakaway$", "--", "leaf")
	cmd.Env = append(os.Environ(), windowsHolderJobFixtureEnv+"=leaf")
	// Nil stdio is the null device: the leaf shares no pipe with the root,
	// so it cannot interleave output with, or hold open, the root's stdout.
	if mode == "breakaway" {
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_BREAKAWAY_FROM_JOB}
	}
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "grandchild start: %v\n", err)
		os.Exit(2)
	}
	fmt.Fprintf(os.Stdout, "grandchild:%d\n", cmd.Process.Pid)
	// Keep the root in the production Job until the parent closes it.
	windowsHolderJobBlock()
}

// windowsHolderJobBlock parks a fixture process until it is killed or the
// owning test process exits. The wait is independent of the root's pipe
// handles and of Job membership.
func windowsHolderJobBlock() {
	pid, err := strconv.Atoi(os.Getenv(windowsHolderJobOwnerEnv))
	if err != nil || pid <= 0 {
		os.Exit(3)
	}
	owner, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		os.Exit(3)
	}
	_, _ = windows.WaitForSingleObject(owner, windows.INFINITE)
	os.Exit(0)
}

func TestWindowsHolderJobContainsNormalGrandchild(t *testing.T) {
	windowsHolderJobBreakawayBaseline(t)
	windowsHolderJobTree(t, "normal")
}

func TestWindowsHolderJobAllowsExplicitBreakawayGrandchild(t *testing.T) {
	windowsHolderJobBreakawayBaseline(t)
	windowsHolderJobTree(t, "breakaway")
}

func windowsHolderJobBreakawayBaseline(t *testing.T) {
	t.Helper()
	var inJob int32
	ok, _, err := serviceKernel.NewProc("IsProcessInJob").Call(
		uintptr(windows.CurrentProcess()), 0, uintptr(unsafe.Pointer(&inJob)),
	)
	if ok == 0 {
		t.Fatal(err)
	}
	t.Logf("test process Job baseline: inJob=%t", inJob != 0)
	if testing.Short() {
		t.Skip("native Windows Job fixture skipped in short mode")
	}
	if inJob == 0 {
		return
	}
	// A runner Job may forbid breakaway before our own child Job is created.
	// Probe that environment boundary once, without changing the test process.
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	probe := exec.Command(exe, "-test.run=^TestWindowsHolderJobBreakaway$", "--", "probe")
	probe.Env = append(os.Environ(), windowsHolderJobFixtureEnv+"=probe")
	probe.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_BREAKAWAY_FROM_JOB}
	if err := probe.Run(); err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Skipf("environment Job forbids CREATE_BREAKAWAY_FROM_JOB: %v", err)
		}
		t.Fatalf("breakaway environment probe: %v", err)
	}
}

func windowsHolderJobTree(t *testing.T, mode string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	proc, err := (nativeStarter{}).Start(context.Background(), SpawnSpec{
		Argv: []string{exe, "-test.run=^TestWindowsHolderJobBreakaway$", "--", "root"},
		Cwd:  cwd,
		Env: []string{
			windowsHolderJobFixtureEnv + "=root", "WS_HOLDER_JOB_FIXTURE_MODE=" + mode,
			windowsHolderJobOwnerEnv + "=" + strconv.Itoa(os.Getpid()),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	root, ok := proc.(*windowsProcess)
	if !ok {
		t.Fatalf("native starter returned %T, want *windowsProcess", proc)
	}
	rootPID := root.PID()
	rootHandle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(rootPID))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(rootHandle)
	closed := false
	defer func() {
		if !closed {
			_ = root.SignalTree("KILL")
			_ = root.Close()
		}
	}()

	leafPID := windowsHolderJobReadGrandchild(t, root)
	leafHandle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(leafPID))
	if err != nil {
		t.Fatal(err)
	}
	escapedCleanup := mode == "breakaway"
	t.Cleanup(func() {
		if escapedCleanup {
			_ = windows.TerminateProcess(leafHandle, 1)
			_, _ = windows.WaitForSingleObject(leafHandle, windows.INFINITE)
		}
		windows.CloseHandle(leafHandle)
	})
	leafInJob := windowsHolderJobMembership(t, leafHandle, root.job)
	if want := mode == "normal"; leafInJob != want {
		t.Fatalf("grandchild Job membership=%t, want %t for mode=%s", leafInJob, want, mode)
	}

	// Production Close waits for an empty Job before closing its handle. This
	// fixture intentionally closes the last Job handle directly, mirroring the
	// final close-on-close step so KILL_ON_JOB_CLOSE—not TerminateJobObject—is
	// what kills a normal tree.
	root.closeHandles()
	closed = true
	windowsHolderJobWait(t, rootHandle, "root process terminated")
	if mode == "normal" {
		windowsHolderJobWait(t, leafHandle, "contained grandchild terminated")
		return
	}
	windowsHolderJobObserveAlive(t, leafHandle)
	if err := windows.TerminateProcess(leafHandle, 1); err != nil && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Fatal(err)
	}
	windowsHolderJobWait(t, leafHandle, "breakaway grandchild cleanup")
	escapedCleanup = false
}

func windowsHolderJobReadGrandchild(t *testing.T, root *windowsProcess) int {
	t.Helper()
	reader := bufio.NewReader(root.Stdout())
	type result struct {
		line string
		err  error
	}
	ready := make(chan result, 1)
	go func() {
		// Skip any unrelated output (test framework noise) rather than
		// assuming the publication is the first line.
		for {
			line, err := reader.ReadString('\n')
			if err != nil || strings.HasPrefix(line, "grandchild:") {
				ready <- result{line: line, err: err}
				return
			}
		}
	}()
	var got result
	wstestutil.Wait(t, "grandchild readiness publication", func() (bool, string) {
		select {
		case got = <-ready:
			return true, fmt.Sprintf("line=%q error=%v", got.line, got.err)
		default:
			return false, "waiting for grandchild-ready line"
		}
	})
	if got.err != nil {
		t.Fatalf("grandchild readiness: %v", got.err)
	}
	parts := strings.Split(strings.TrimSpace(got.line), ":")
	if len(parts) != 2 || parts[0] != "grandchild" {
		t.Fatalf("grandchild readiness line=%q", got.line)
	}
	pid, err := strconv.Atoi(parts[1])
	if err != nil || pid <= 0 {
		t.Fatalf("grandchild pid=%q error=%v", parts[1], err)
	}
	return pid
}

func windowsHolderJobMembership(t *testing.T, process, job windows.Handle) bool {
	t.Helper()
	var contained int32
	ok, _, err := serviceKernel.NewProc("IsProcessInJob").Call(uintptr(process), uintptr(job), uintptr(unsafe.Pointer(&contained)))
	if ok == 0 {
		t.Fatal(err)
	}
	return contained != 0
}

func windowsHolderJobWait(t *testing.T, handle windows.Handle, label string) {
	t.Helper()
	wstestutil.Wait(t, label, func() (bool, string) {
		state, err := windows.WaitForSingleObject(handle, 0)
		return err == nil && state == windows.WAIT_OBJECT_0, fmt.Sprintf("state=%d error=%v", state, err)
	})
}

func windowsHolderJobObserveAlive(t *testing.T, handle windows.Handle) {
	t.Helper()
	// A positive observation window makes survival independent of scheduling
	// immediately after the owning Job handle closes.
	started := time.Now()
	var exited string
	wstestutil.WaitFor(t, time.Second, "breakaway grandchild remains alive after Job close", func() (bool, string) {
		state, err := windows.WaitForSingleObject(handle, 0)
		if err != nil || state != uint32(windows.WAIT_TIMEOUT) {
			exited = fmt.Sprintf("state=%d error=%v", state, err)
			return true, exited
		}
		if time.Since(started) >= 500*time.Millisecond {
			return true, "alive through observation window"
		}
		return false, "breakaway grandchild still running"
	})
	if exited != "" {
		t.Fatalf("breakaway grandchild did not survive Job close: %s", exited)
	}
}
