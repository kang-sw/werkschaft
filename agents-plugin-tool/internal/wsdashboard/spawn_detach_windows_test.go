//go:build windows

package wsdashboard

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
)

func TestDetachedWindowsJobLifetime(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: native Job objects and helper processes")
	}
	const helperEnv = "WS_DASHBOARD_DETACH_JOB_TEST"
	mode := os.Getenv(helperEnv)
	if mode == "child" {
		// The parent's open pipe deliberately holds the child alive so the
		// starter can query ownership and test termination before admission.
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	var baseline int32
	r, _, err := detachedIsProcessInJob.Call(uintptr(windows.CurrentProcess()), 0, uintptr(unsafe.Pointer(&baseline)))
	if r == 0 {
		t.Fatal(err)
	}
	t.Logf("baseline pid=%d IsProcessInJob=%t", os.Getpid(), baseline != 0)
	if baseline != 0 {
		t.Skip("environment: runner already contains the test process in a Job")
	}
	if mode == "" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		for _, jobMode := range []string{"deny", "nested"} {
			t.Run(jobMode, func(t *testing.T) {
				ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 30*time.Second))
				defer cancel()
				cmd := exec.CommandContext(ctx, exe, "-test.v", "-test.run=^TestDetachedWindowsJobLifetime$")
				cmd.Env = append(os.Environ(), helperEnv+"="+jobMode)
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("native %s: %v\n%s", jobMode, err, out)
				}
				t.Logf("%s", out)
			})
		}
		return
	}

	assignJob := func(flags uint32) {
		t.Helper()
		job, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		// The helper itself is in these Jobs. Closing the handles must not
		// kill the helper before it reports; children are killed/reaped below.
		t.Cleanup(func() { _ = windows.CloseHandle(job) })
		limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
		limits.BasicLimitInformation.LimitFlags = flags
		if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
			t.Fatal(err)
		}
		if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
			t.Fatal(err)
		}
	}
	assignJob(0) // A denying outer Job, independent of runner membership.
	if mode == "nested" {
		assignJob(windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK)
	}
	t.Setenv("WS_MCP_DAEMON_JOB_LIFETIME", "")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"-test.run=^TestDetachedWindowsJobLifetime$"}
	t.Setenv(helperEnv, "child")
	// Prove the fixture's OS behavior before asserting policy: nested
	// breakaway creation succeeds, yet the denying ancestor still owns it.
	input, gate, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	defer gate.Close()
	probe := exec.Command(exe, args...)
	probe.Stdin = input
	probe.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windowsDetachedBaseFlags | windows.CREATE_BREAKAWAY_FROM_JOB, HideWindow: true}
	err = probe.Start()
	if mode == "nested" {
		if err != nil {
			t.Fatalf("nested breakaway creation: %v", err)
		}
		contained, queryErr := detachedProcessInJob(probe)
		_ = probe.Process.Kill()
		_ = probe.Wait()
		if queryErr != nil || !contained {
			t.Fatalf("nested breakaway probe = %v, %v", contained, queryErr)
		}
		t.Log("breakaway creation succeeded; child remains in denying ancestor Job")
	} else {
		if err == nil {
			_ = probe.Process.Kill()
			_ = probe.Wait()
			t.Fatal("denying Job allowed breakaway creation")
		}
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Fatalf("denying Job start = %v", err)
		}
	}
	for _, tc := range []struct {
		name       string
		mode       detachMode
		optIn      bool
		wantDenied bool
	}{
		{"replace", detachReplace, false, true},
		{"replace opt-in", detachReplace, true, false},
		{"cold", detachCold, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value := ""
			if tc.optIn {
				value = "1"
			}
			t.Setenv("WS_MCP_DAEMON_JOB_LIFETIME", value)
			stderr, err := os.CreateTemp(t.TempDir(), "stderr")
			if err != nil {
				t.Fatal(err)
			}
			defer stderr.Close()
			previous := os.Stderr
			os.Stderr = stderr
			defer func() { os.Stderr = previous }()
			cmd, err := startDetachedWithPipes(exe, args, t.TempDir(), input, nil, tc.mode)
			if tc.wantDenied {
				if cmd != nil || err == nil || !strings.Contains(err.Error(), "breakaway denied") || !strings.Contains(err.Error(), "WS_MCP_DAEMON_JOB_LIFETIME=1") {
					t.Fatalf("replacement = %v, %v", cmd, err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				contained, queryErr := detachedProcessInJob(cmd)
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				if queryErr != nil || !contained {
					t.Fatalf("permitted child = %v, %v", contained, queryErr)
				}
			}
			if _, err := stderr.Seek(0, io.SeekStart); err != nil {
				t.Fatal(err)
			}
			warning, err := io.ReadAll(stderr)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(warning), breakawayWarning) == tc.wantDenied {
				t.Fatalf("warning = %q", warning)
			}
		})
	}
}
