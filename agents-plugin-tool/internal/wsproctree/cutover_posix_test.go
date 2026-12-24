//go:build darwin || linux

package wsproctree

// POSIX-tagged synthetic cutover coverage (macOS + Linux). Everything
// here runs against the injected fake backend or pure helpers only:
// terminateCutoverPosix is exercised solely on paths that return
// before any syscall.Kill, so no real process is ever signalled.

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestCutoverPOSIXPlatformCensusScenario(t *testing.T) {
	cutoverPlatformScenario(t, "uid:501", "uid:502", "")
}

func TestCutoverPOSIXGoHolderArgvRootAndRecycledParent(t *testing.T) {
	stateDir := t.TempDir()
	fake := newCutoverFakeBackend(9999, "uid:501")
	installCutoverFake(t, fake)
	// Linux-flavoured identity: start-ticks only, no wall clock. The
	// Go holder root is proven by OS image+argv, needs no record.
	root := cutoverFakeProc(640, 1, "ws-mcp-dashboard", "uid:501")
	root.Birth = "848484"
	root.BirthTime = time.Time{}
	root.Cmdline = []string{filepath.Join(stateDir, "bin", "ws-mcp-dashboard"), "holder", "serve", "--kind=core", "--cache-dir=" + stateDir}
	fake.add(root)
	// Born before the root's ticks: the parent PID was recycled, so
	// this elder process is not the root's child.
	elder := cutoverFakeProc(641, 640, "helper", "uid:501")
	elder.Birth = "700000"
	elder.BirthTime = time.Time{}
	fake.add(elder)
	younger := cutoverFakeProc(642, 640, "helper", "uid:501")
	younger.Birth = "900000"
	younger.BirthTime = time.Time{}
	fake.add(younger)

	got, err := Census(context.Background(), stateDir)
	if err != nil {
		t.Fatalf("Census: %v", err)
	}
	cutoverAssertSurvivorPIDs(t, got, 640, 642)
}

func TestCutoverPOSIXProcCmdlineBytes(t *testing.T) {
	got := parseProcCmdlineBytes([]byte("python3\x00script.py\x00--dir\x00/x\x00"))
	want := []string{"python3", "script.py", "--dir", "/x"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseProcCmdlineBytes = %v, want %v", got, want)
	}
	if got := parseProcCmdlineBytes(nil); len(got) != 0 {
		t.Fatalf("parseProcCmdlineBytes(nil) = %v, want empty", got)
	}
	if got := parseProcCmdlineBytes([]byte{}); len(got) != 0 {
		t.Fatalf("parseProcCmdlineBytes(empty) = %v, want empty", got)
	}
}

func TestCutoverPOSIXTerminateHelperNeverSignalsUnproven(t *testing.T) {
	proc := ProcInfo{PID: 424242, Birth: "birth-424242", UID: "uid:501"}

	// Refused PID: verify must not even run.
	called := false
	verify := func(pid int, expectBirth, expectUID string) (bool, error) {
		called = true
		return false, nil
	}
	bad := proc
	bad.PID = 1
	if err := terminateCutoverPosix(context.Background(), bad, true, verify); err == nil {
		t.Fatal("terminateCutoverPosix(pid 1) returned nil error")
	}
	if called {
		t.Fatal("verify ran for a refused PID")
	}

	// Cancelled context: refused before verify.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	called = false
	if err := terminateCutoverPosix(ctx, proc, false, verify); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled terminate err = %v, want context.Canceled", err)
	}
	if called {
		t.Fatal("verify ran under a cancelled context")
	}

	// Already gone: the helper returns before any signal.
	called = false
	gone := func(pid int, expectBirth, expectUID string) (bool, error) {
		called = true
		if expectBirth != proc.Birth || expectUID != proc.UID {
			t.Errorf("verify got (%q,%q), want the incarnation proof (%q,%q)", expectBirth, expectUID, proc.Birth, proc.UID)
		}
		return true, nil
	}
	if err := terminateCutoverPosix(context.Background(), proc, true, gone); err != nil {
		t.Fatalf("gone-process terminate: %v", err)
	}
	if !called {
		t.Fatal("verify did not run for the gone-process case")
	}

	// Verification error: propagated, no signal attempted.
	sentinel := errors.New("verify denied")
	denied := func(pid int, expectBirth, expectUID string) (bool, error) {
		return false, sentinel
	}
	if err := terminateCutoverPosix(context.Background(), proc, true, denied); !errors.Is(err, sentinel) {
		t.Fatalf("verify-error terminate err = %v, want %v", err, sentinel)
	}
}
