//go:build windows

package wsdashboard

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/kang-sw/devenv/internal/childenv"
)

// startDetached starts exe in its own process group with its own hidden
// console. This cold start asks for breakaway, probes for remaining Job
// membership, and warns if the daemon must share the caller's Job lifetime.
// Only access-denied creation errors retry without breakaway. Prepared
// replacements require explicit job-lifetime permission; strict Electron
// starts keep their existing marker and retry contract without a probe.
//
// CREATE_NO_WINDOW, not DETACHED_PROCESS: a console-less parent makes Windows
// allocate a new, visible console for every console-subsystem child, so a
// DETACHED_PROCESS daemon flashes a window for each git/ssh/shell it runs.
// With a hidden console of its own, children and grandchildren inherit it and
// open no window, and the console is still not the host terminal's.
func startDetached(exe string, args []string, dir string) (*exec.Cmd, error) {
	return startDetachedWithPipes(exe, args, dir, nil, nil, detachCold)
}

func startDetachedWithPipes(exe string, args []string, dir string, stdin, stdout *os.File, mode detachMode) (*exec.Cmd, error) {
	return startDetachedWithEnvironment(exe, args, dir, stdin, stdout, mode, nil)
}

// startDetachedWithEnvironment starts exe with env, or with this process's
// environment without an ended job's GOTMPDIR when env is nil.
func startDetachedWithEnvironment(exe string, args []string, dir string, stdin, stdout *os.File, mode detachMode, env []string) (*exec.Cmd, error) {
	if env == nil {
		env = childenv.ScrubInheritedGoTmp(os.Environ(), true)
	}
	start := func(flags uint32) (*exec.Cmd, error) {
		cmd := exec.Command(exe, args...)
		cmd.Dir = dir
		cmd.Env = env
		if stdin != nil {
			cmd.Stdin = stdin
		}
		if stdout != nil {
			cmd.Stdout = stdout
		}
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags, HideWindow: true}
		return cmd, startWithStderr(cmd, dir)
	}
	warn := func(message string) { fmt.Fprintln(os.Stderr, message) }
	jobLifetime := os.Getenv("WS_MCP_DAEMON_JOB_LIFETIME") == "1"
	return startWindowsDetachedWith(mode, jobLifetime, start, detachedProcessInJob, func(cmd *exec.Cmd) {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}, warn)
}

const windowsDetachedBaseFlags = uint32(windows.CREATE_NO_WINDOW | syscall.CREATE_NEW_PROCESS_GROUP | windows.NORMAL_PRIORITY_CLASS)

func startElectronDetachedWith(jobLifetime bool, start func(uint32) (*exec.Cmd, error), log func(string)) (*exec.Cmd, error) {
	flags := windowsDetachedBaseFlags
	if jobLifetime {
		log("daemon spawn mode=job-lifetime (daemon may end when the containing job closes)")
	} else {
		flags |= windows.CREATE_BREAKAWAY_FROM_JOB
		log("daemon spawn mode=breakaway")
	}
	cmd, err := start(flags)
	if !jobLifetime && errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		// Numeric, locale-independent signal: do not retry arbitrary spawn errors.
		log("WS_DAEMON_BREAKAWAY_DENIED=5")
	}
	return cmd, err
}

func startWindowsDetachedWith(mode detachMode, jobLifetime bool, start func(uint32) (*exec.Cmd, error), inJob func(*exec.Cmd) (bool, error), terminate func(*exec.Cmd), warn func(string)) (*exec.Cmd, error) {
	if mode == detachStrict {
		// Electron retries only after the numeric breakaway-denied marker.
		return startElectronDetachedWith(jobLifetime, start, warn)
	}
	return (detachedStarter{
		startBreakaway: func() (*exec.Cmd, error) { return start(windowsDetachedBaseFlags | windows.CREATE_BREAKAWAY_FROM_JOB) },
		startInJob:     func() (*exec.Cmd, error) { return start(windowsDetachedBaseFlags) },
		denied:         func(err error) bool { return errors.Is(err, windows.ERROR_ACCESS_DENIED) },
		inJob:          inJob,
		terminate:      terminate,
		warn:           warn,
		jobLifetime:    jobLifetime,
	}).start(mode)
}

var detachedIsProcessInJob = windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")

func detachedProcessInJob(cmd *exec.Cmd) (bool, error) {
	// cmd.Process still owns its original handle, preventing PID reuse while
	// this query handle is opened. Probe before readiness or background Wait.
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(cmd.Process.Pid))
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(h)
	var inJob int32
	r, _, err := detachedIsProcessInJob.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&inJob)))
	if r == 0 {
		return false, err
	}
	return inJob != 0, nil
}
