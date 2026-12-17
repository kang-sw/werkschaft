//go:build windows

package wslock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
)

func newWindowsAdmissionAnchor(t *testing.T) (*windowsAnchor, string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// env_exit writes the marker before reading stdin. Keep the writer open
	// so only the controller can end a successfully resumed payload.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
	dir := t.TempDir()
	marker := filepath.Join(dir, "started")
	anchor, notice, err := StartAnchor(uuid.NewString(), AnchorSpec{
		Argv:  []string{exe, "-test.run=^TestWindowsAnchorHelperProcess$"},
		Dir:   dir,
		Stdin: r,
		Env: isolatedAnchorTestEnv(t,
			"WSLOCK_ANCHOR_TEST_HELPER=1",
			"WSLOCK_ANCHOR_HELPER_MODE=env_exit",
			"WSLOCK_ANCHOR_MARKER="+marker,
		),
	}, StartDomainOptions{})
	if err != nil {
		t.Fatalf("StartAnchor: %v (notice=%q)", err, notice)
	}
	t.Cleanup(func() {
		if err := anchor.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	wa := anchor.(*windowsAnchor)
	return wa, marker
}

// The test defers release before launching any calls so a failed assertion
// also frees the hook before cleanup closes the anchor and joins the calls.
func windowsAdmissionBarrier(t *testing.T) (hook func(), entered <-chan struct{}, release func()) {
	t.Helper()
	arrived := make(chan struct{})
	ctx, resume := wstestutil.WaitContext(t)
	return func() {
		close(arrived)
		<-ctx.Done()
		if ctx.Err() != context.Canceled {
			t.Errorf("admission barrier: %v", ctx.Err())
		}
	}, arrived, resume
}

func windowsAdmissionCall(t *testing.T, wa *windowsAnchor, name string, call func() error) func() error {
	t.Helper()
	done := make(chan struct{})
	var err error
	go func() {
		defer close(done)
		err = call()
	}()
	join := func() error {
		t.Helper()
		wstestutil.WaitSignal(t, name+" returned", done)
		return err
	}
	t.Cleanup(func() {
		if t.Failed() {
			_ = wa.Close()
			_ = join()
		}
	})
	return join
}

func startWindowsAdmissionWait(t *testing.T, wa *windowsAnchor) func() error {
	t.Helper()
	waiting := make(chan struct{})
	wa.beforeWait = func() { close(waiting) }
	wait := windowsAdmissionCall(t, wa, "Wait", wa.Wait)
	wstestutil.WaitSignal(t, "Wait pinned anchor", waiting)
	return wait
}

func pinWindowsPayload(t *testing.T, pid uint32) windows.Handle {
	t.Helper()
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if err != nil {
		t.Fatalf("open payload %d: %v", pid, err)
	}
	t.Cleanup(func() { _ = windows.CloseHandle(h) })
	return h
}

func waitWindowsProcessExit(t *testing.T, h windows.Handle) {
	t.Helper()
	wstestutil.Wait(t, "pinned process terminated", func() (bool, string) {
		state, err := windows.WaitForSingleObject(h, 0)
		return err == nil && state == windows.WAIT_OBJECT_0, fmt.Sprintf("state=%d err=%v", state, err)
	})
}

func TestWindowsAnchorAdmissionWithdrawal(t *testing.T) {
	for _, stage := range []string{"beforeStart", "beforeOpen", "beforeAssign", "afterAssign", "beforeResume"} {
		for _, action := range []string{"Abort", "cancel"} {
			t.Run(stage+"/"+action, func(t *testing.T) {
				wa, marker := newWindowsAdmissionAnchor(t)
				pause, entered, release := windowsAdmissionBarrier(t)
				defer release()
				ctx, cancel := wstestutil.WaitContext(t)
				defer cancel()
				var last string
				var pid uint32
				checkpoint := func(name string, p uint32) {
					last = name
					if name == stage {
						pid = p
						pause()
					}
				}
				wa.beforeStart = func() { checkpoint("beforeStart", 0) }
				wa.beforeOpen = func(p uint32) { checkpoint("beforeOpen", p) }
				wa.beforeAssign = func(p uint32) { checkpoint("beforeAssign", p) }
				wa.afterAssign = func(p uint32) { checkpoint("afterAssign", p) }
				wa.beforeResume = func(p uint32) { checkpoint("beforeResume", p) }
				wa.afterResume = func(p uint32) { checkpoint("afterResume", p) }
				wait := startWindowsAdmissionWait(t, wa)
				admit := windowsAdmissionCall(t, wa, "Admit", func() error {
					return wa.Admit(ctx, StartGatePayload{})
				})
				wstestutil.WaitSignal(t, stage, entered)
				var payload windows.Handle
				if stage != "beforeStart" {
					payload = pinWindowsPayload(t, pid)
					if count, err := probeThreadSuspendCount(pid); err != nil || count == 0 {
						t.Fatalf("payload %d suspend count=%d err=%v", pid, count, err)
					}
				}
				wa.mu.Lock()
				admitting, admitted := wa.admitting, wa.admitted
				wa.mu.Unlock()
				if got := wa.PayloadPID(); got != 0 || !admitting || admitted {
					t.Fatalf("pending PID=%d admitting=%v admitted=%v", got, admitting, admitted)
				}

				want := os.ErrClosed
				if action == "cancel" {
					cancel()
					want = context.Canceled
					release()
				} else {
					if err := windowsAdmissionCall(t, wa, "Abort", wa.Abort)(); err != nil {
						t.Fatalf("Abort: %v", err)
					}
				}
				// Abort must settle both processes while Admit is stalled.
				// Context cancellation is handled by Admit after release.
				if payload != 0 {
					waitWindowsProcessExit(t, payload)
				}
				if err := wait(); !isWindowsAnchorAbort(err) {
					t.Fatalf("Wait=%v, want withdrawn anchor", err)
				}
				release()
				err := admit()
				if !errors.Is(err, want) || last != stage || wa.PayloadPID() != 0 {
					t.Fatalf("Admit=%v last=%s PID=%d, want %v at %s with no PID", err, last, wa.PayloadPID(), want, stage)
				}
				if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("withdrawn payload marker: %v", err)
				}
				if err := wa.Abort(); err != nil {
					t.Fatalf("repeat Abort: %v", err)
				}
			})
		}
	}
}

func isWindowsAnchorAbort(err error) bool {
	var exit *AnchorExitError
	return errors.As(err, &exit) && exit.Code == supervisorAbortExit
}

func TestWindowsAnchorAdmissionResumeWins(t *testing.T) {
	wa, marker := newWindowsAdmissionAnchor(t)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	pause, entered, release := windowsAdmissionBarrier(t)
	defer release()
	var pid uint32
	wa.afterResume = func(p uint32) {
		if wa.admitted || wa.payloadCmd != nil || !wa.admitting {
			t.Error("admission published before the resume hook")
		}
		pid = p
		pause()
	}
	wait := startWindowsAdmissionWait(t, wa)
	admit := windowsAdmissionCall(t, wa, "Admit", func() error {
		return wa.Admit(ctx, StartGatePayload{})
	})
	wstestutil.WaitSignal(t, "resumed before PID publication", entered)
	payload := pinWindowsPayload(t, pid)
	if wa.mu.TryLock() {
		wa.mu.Unlock()
		t.Fatal("resume and PID publication are not serialized")
	}

	cancel()
	aborting := make(chan struct{})
	var observed int
	abort := windowsAdmissionCall(t, wa, "Abort", func() error {
		close(aborting)
		err := wa.Abort()
		observed = wa.PayloadPID()
		return err
	})
	wstestutil.WaitSignal(t, "Abort competing with publication", aborting)
	release()
	if err := abort(); err != nil || observed != int(pid) {
		t.Fatalf("Abort=%v observed PID=%d, want %d", err, observed, pid)
	}
	if err := admit(); err != nil || wa.PayloadPID() != int(pid) {
		t.Fatalf("Admit=%v PID=%d, want success with PID %d", err, wa.PayloadPID(), pid)
	}
	wstestutil.Wait(t, "committed payload executed", func() (bool, string) {
		data, err := os.ReadFile(marker)
		return string(data) == "ran" && err == nil, fmt.Sprintf("marker=%q err=%v", data, err)
	})
	if state, err := windows.WaitForSingleObject(payload, 0); err != nil || state != uint32(windows.WAIT_TIMEOUT) {
		t.Fatalf("payload exited before Fence: state=%d err=%v", state, err)
	}
	if err := wa.Fence(testContext(t)); err != nil {
		t.Fatalf("Fence: %v", err)
	}
	waitWindowsProcessExit(t, payload)
	var exit *exec.ExitError
	if err := wait(); !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("Wait=%v, want fenced payload exit 1", err)
	}
	if empty, err := wa.Empty(); !empty || err != nil || wa.PayloadPID() != int(pid) {
		t.Fatalf("after Fence: empty=%v err=%v PID=%d, want empty and retained PID %d", empty, err, wa.PayloadPID(), pid)
	}
}

func TestWindowsAnchorAdmissionCleanupTimeout(t *testing.T) {
	wa, _ := newWindowsAdmissionAnchor(t)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	pause, entered, release := windowsAdmissionBarrier(t)
	defer release()
	var pid uint32
	wa.beforeAssign = func(p uint32) {
		pid = p
		pause()
	}
	var waits int
	var budget uint32
	wa.cleanupWait = func(h windows.Handle, ms uint32) (uint32, error) {
		waits++
		budget = ms
		if got, err := windows.GetProcessId(h); err != nil || got != pid {
			t.Errorf("cleanup handle PID=%d err=%v, want %d", got, err, pid)
		}
		return uint32(windows.WAIT_TIMEOUT), nil
	}
	admit := windowsAdmissionCall(t, wa, "Admit", func() error {
		return wa.Admit(ctx, StartGatePayload{})
	})
	wstestutil.WaitSignal(t, "payload outside job", entered)
	payload := pinWindowsPayload(t, pid)
	cancel()
	release()
	err := admit()
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, context.Canceled) {
		t.Fatalf("Admit=%v, want cancellation and cleanup timeout", err)
	}
	if waits != 1 || budget > 100 {
		t.Fatalf("cleanup waits=%d budget=%dms, want one wait capped at 100ms", waits, budget)
	}
	waitWindowsProcessExit(t, payload)
	if err := windowsAdmissionCall(t, wa, "Wait", wa.Wait)(); !isWindowsAnchorAbort(err) || wa.PayloadPID() != 0 {
		t.Fatalf("Wait=%v PID=%d, want withdrawn anchor", err, wa.PayloadPID())
	}
}

func TestWindowsAnchorAdmissionClosePinnedHandles(t *testing.T) {
	for _, method := range []string{"Admit", "Wait", "Fence"} {
		t.Run(method, func(t *testing.T) {
			wa, _ := newWindowsAdmissionAnchor(t)
			ctx := testContext(t)
			pause, entered, release := windowsAdmissionBarrier(t)
			defer release()
			var pid uint32
			var call func() error
			switch method {
			case "Admit":
				wa.beforeAssign = func(p uint32) {
					pid = p
					pause()
				}
				call = func() error { return wa.Admit(ctx, StartGatePayload{}) }
			case "Wait":
				wa.beforeWait = pause
				call = wa.Wait
			case "Fence":
				wa.beforeFence = pause
				call = func() error { return wa.Fence(ctx) }
			}
			join := windowsAdmissionCall(t, wa, method, call)
			wstestutil.WaitSignal(t, method+" pinned handles", entered)
			var payload windows.Handle
			if method == "Admit" {
				payload = pinWindowsPayload(t, pid)
			}
			if err := windowsAdmissionCall(t, wa, "Close", wa.Close)(); err != nil {
				t.Fatalf("Close: %v", err)
			}
			if err := wa.Admit(ctx, StartGatePayload{}); !errors.Is(err, os.ErrClosed) {
				t.Fatalf("Admit while closing: %v", err)
			}
			// Check kernel handles while the sole user is still paused.
			for _, job := range []windows.Handle{wa.job, wa.subJob} {
				if _, err := jobActiveProcesses(job); err != nil {
					t.Fatalf("premature job close: %v", err)
				}
			}
			if state, err := windows.WaitForSingleObject(wa.wakeEvent, 0); err != nil || state != windows.WAIT_OBJECT_0 {
				t.Fatalf("wake event state=%d err=%v", state, err)
			}
			waitWindowsProcessExit(t, wa.proc)
			if payload != 0 {
				waitWindowsProcessExit(t, payload)
			}
			release()
			err := join()
			switch method {
			case "Admit":
				if !errors.Is(err, os.ErrClosed) || wa.PayloadPID() != 0 {
					t.Fatalf("Admit=%v PID=%d", err, wa.PayloadPID())
				}
			case "Wait":
				if !isWindowsAnchorAbort(err) {
					t.Fatalf("Wait: %v", err)
				}
			case "Fence":
				if err != nil {
					t.Fatalf("Fence: %v", err)
				}
			}
			if wa.job != 0 || wa.subJob != 0 || wa.proc != 0 || wa.wakeEvent != 0 {
				t.Fatalf("handles after last release: job=%d sub=%d proc=%d event=%d", wa.job, wa.subJob, wa.proc, wa.wakeEvent)
			}
			if method != "Wait" {
				if err := windowsAdmissionCall(t, wa, "Wait", wa.Wait)(); !isWindowsAnchorAbort(err) {
					t.Fatalf("Wait after Close: %v", err)
				}
			}
		})
	}
}
