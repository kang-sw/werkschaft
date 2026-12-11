//go:build windows

package main

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
)

func TestRemoteClaimWindowsRegularBusyAndDirectory(t *testing.T) {
	TestRemoteClaimLockRegularBusyAndDirectory(t)
}

func TestRemoteClaimWindowsBreakawayAlwaysPromotes(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	profile := claimTestProfile(t, root)
	p, s := claimTestStart(t, root, profile)
	s.JobBreakaway = true
	s.Cwd = "tree"
	p.send(t, s)
	state, notices := claimTestSyncing(t, p)
	claimTestMode(t, s, state, notices, remotePromotedBreakaway)
	claimTestBegin(t, p, s, state)
	// Uncontended breakaway must never own either shared-workspace lock.
	claimTestFree(t, s)
	claimTestFinish(t, p, state.WorkDir)
	pruneExists(t, state.WorkDir, false)
	claimTestFree(t, s)
}
func TestRemoteClaimWindowsWorkerDeathContainsPayloadTree(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	profile := claimTestProfile(t, root)
	p, s := claimTestStart(t, root, profile)
	s.Argv = []string{s.Argv[0], "remote-fixture", "tree", "0"}
	pids := remoteHold(t, p, s)
	claim, payload := remoteClaimPaths(s)
	for _, path := range []string{claim, payload} {
		if f, err := remoteClaimLock(path, false); !errors.Is(err, errRemoteClaimBusy) {
			if f != nil {
				_ = f.Close()
			}
			t.Fatalf("live lock %s: %v", path, err)
		}
	}
	// Process handles do not pin the Job. Keeping a peer Job handle open here
	// would itself defeat KILL_ON_JOB_CLOSE and invalidate the death assertion.
	for _, pid := range pids {
		handle, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = windows.TerminateProcess(handle, 1); _ = windows.CloseHandle(handle) })
	}
	if err := p.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "worker death joined", p.done)
	for _, pid := range pids {
		handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			continue
		} // already reaped
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(handle)
		wstestutil.Wait(t, "payload tree terminated after worker death", func() (bool, string) {
			state, err := windows.WaitForSingleObject(handle, 0)
			return err == nil && state == windows.WAIT_OBJECT_0, "process still active"
		})
	}
	wstestutil.Wait(t, "payload lock freed by Job close", func() (bool, string) {
		f, err := remoteClaimLock(payload, false)
		if err != nil {
			return false, err.Error()
		}
		_ = f.Close()
		return true, ""
	})
	claimTestFree(t, s)
	// OS handles are gone before another worker is allowed to reuse shared cwd.
	next, ns := claimTestStart(t, root, profile)
	next.send(t, ns)
	state, notices := claimTestSyncing(t, next)
	claimTestMode(t, ns, state, notices, "")
	if state.WorkDir != filepath.Join(s.RemoteRoot, "Projects", s.Project, "key__lane") {
		t.Fatal(state.WorkDir)
	}
	next.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
	next.control(t, wslockremote.ControlExit)
	next.wait(t, 0)
	claimTestFree(t, s)
}
