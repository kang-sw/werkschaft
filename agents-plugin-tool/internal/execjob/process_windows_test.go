//go:build windows

package execjob

import (
	"errors"
	"os"
	"os/exec"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
)

// fakeProc is one row of a fake Toolhelp32 snapshot. A non-nil err is what
// creationTime reports for the PID instead of created.
type fakeProc struct {
	pid, ppid int
	created   uint64
	err       error
}

// fakeTable drives processTreeWith/cancelTree through treeOps without
// touching real processes. It records every creation-time query and every
// terminate call.
type fakeTable struct {
	procs      []fakeProc
	snapErr    error
	queried    []int
	terminated []treeProc
	termErr    map[int]error
}

func (f *fakeTable) ops(self int) treeOps {
	return treeOps{
		self: self,
		snapshot: func() ([]procInfo, error) {
			var res []procInfo
			for _, p := range f.procs {
				res = append(res, procInfo{pid: p.pid, ppid: p.ppid})
			}
			return res, f.snapErr
		},
		creationTime: func(pid int) (uint64, error) {
			f.queried = append(f.queried, pid)
			for _, p := range f.procs {
				if p.pid == pid {
					return p.created, p.err
				}
			}
			return 0, windows.ERROR_INVALID_PARAMETER
		},
		terminate: func(pid int, created uint64) error {
			f.terminated = append(f.terminated, treeProc{pid: pid, created: created})
			return f.termErr[pid]
		},
	}
}

func pids(procs []treeProc) []int {
	res := []int{}
	for _, p := range procs {
		res = append(res, p.pid)
	}
	return res
}

const fakeSelf = 7000

func TestProcessTreeRejectsReservedAndSelfRoots(t *testing.T) {
	for _, root := range []int{-1, 0, 4, fakeSelf} {
		f := &fakeTable{procs: []fakeProc{{pid: root, ppid: 1, created: 1000}, {pid: 9000, ppid: root, created: 1001}}}
		got, err := processTreeWith(f.ops(fakeSelf), root)
		if err != nil || len(got) != 0 {
			t.Fatalf("root %d: processTreeWith = %v, %v; want empty", root, got, err)
		}
		if err := cancelTree(f.ops(fakeSelf), root); err != nil {
			t.Fatalf("root %d: cancelTree = %v", root, err)
		}
		if len(f.queried) != 0 || len(f.terminated) != 0 {
			t.Fatalf("root %d: queried %v terminated %v; want none", root, f.queried, f.terminated)
		}
	}
}

func TestProcessTreeSkipsReservedAndSelfChildrenWithoutRecursing(t *testing.T) {
	f := &fakeTable{procs: []fakeProc{
		{pid: 100, ppid: 1, created: 1000},
		{pid: 4, ppid: 100, created: 1001},
		{pid: 8100, ppid: 4, created: 1002},
		{pid: fakeSelf, ppid: 100, created: 1001},
		{pid: 8200, ppid: fakeSelf, created: 1002},
		{pid: 0, ppid: 100, created: 1001},
	}}
	got, err := processTreeWith(f.ops(fakeSelf), 100)
	if err != nil {
		t.Fatal(err)
	}
	if want := []int{100}; !reflect.DeepEqual(pids(got), want) {
		t.Fatalf("tree = %v, want %v", pids(got), want)
	}
	for _, q := range f.queried {
		if q != 100 {
			t.Fatalf("queried %v; reserved/self children must not be queried", f.queried)
		}
	}
}

// TestProcessTreeSkipsDeadParentPIDReuse reproduces the minidump: the root
// reuses the PID of boot-time smss.exe, so the snapshot lists wininit (and its
// subtree) as the root's children. Every process in that subtree, including a
// svchost spawned after the root by the older services.exe, must be excluded.
func TestProcessTreeSkipsDeadParentPIDReuse(t *testing.T) {
	const root, wininit, services, svchost, svchost2 = 9208, 600, 700, 1108, 1200
	f := &fakeTable{procs: []fakeProc{
		{pid: wininit, ppid: root, created: 100},
		{pid: services, ppid: wininit, created: 105},
		{pid: svchost, ppid: services, created: 110},
		{pid: root, ppid: 5000, created: 1000},
		{pid: svchost2, ppid: services, created: 1050},
	}}
	if err := cancelTree(f.ops(fakeSelf), root); err != nil {
		t.Fatal(err)
	}
	if want := []treeProc{{pid: root, created: 1000}}; !reflect.DeepEqual(f.terminated, want) {
		t.Fatalf("terminated %v, want only %v", f.terminated, want)
	}
	if want := []int{root, wininit}; !reflect.DeepEqual(f.queried, want) {
		t.Fatalf("queried %v, want %v (no walk below the stale link)", f.queried, want)
	}
}

func TestProcessTreeFailsClosedOnQueryError(t *testing.T) {
	f := &fakeTable{procs: []fakeProc{
		{pid: 100, ppid: 1, created: 1000},
		{pid: 200, ppid: 100, created: 1001, err: windows.ERROR_ACCESS_DENIED},
		{pid: 300, ppid: 200, created: 1002},
		{pid: 400, ppid: 100, created: 1001, err: windows.ERROR_INVALID_PARAMETER},
		{pid: 500, ppid: 400, created: 1002},
		{pid: 600, ppid: 100, created: 1003},
	}}
	got, err := processTreeWith(f.ops(fakeSelf), 100)
	if err != nil {
		t.Fatal(err)
	}
	if want := []int{100, 600}; !reflect.DeepEqual(pids(got), want) {
		t.Fatalf("tree = %v, want %v", pids(got), want)
	}
	for _, q := range f.queried {
		if q == 300 || q == 500 {
			t.Fatalf("queried %v; an unverified child's subtree must not be walked", f.queried)
		}
	}
}

func TestProcessTreeFailsClosedOnRootQueryError(t *testing.T) {
	children := []fakeProc{{pid: 200, ppid: 100, created: 1001}}
	denied := &fakeTable{procs: append([]fakeProc{{pid: 100, ppid: 1, created: 1000, err: windows.ERROR_ACCESS_DENIED}}, children...)}
	if err := cancelTree(denied.ops(fakeSelf), 100); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Fatalf("cancelTree on denied root = %v, want ERROR_ACCESS_DENIED", err)
	}
	if len(denied.terminated) != 0 {
		t.Fatalf("terminated %v under an unverifiable root", denied.terminated)
	}
	// A root that is gone has orphans whose PPID may be recycled at any time:
	// nothing is killed and nothing is reported.
	gone := &fakeTable{procs: children}
	if err := cancelTree(gone.ops(fakeSelf), 100); err != nil {
		t.Fatalf("cancelTree on gone root = %v, want nil", err)
	}
	if len(gone.terminated) != 0 {
		t.Fatalf("terminated %v under a gone root", gone.terminated)
	}
}

func TestProcessTreeIncludesVerifiedDescendantsRootFirst(t *testing.T) {
	f := &fakeTable{procs: []fakeProc{
		{pid: 300, ppid: 200, created: 1002},
		{pid: 100, ppid: 1, created: 1000},
		{pid: 200, ppid: 100, created: 1001},
		{pid: 210, ppid: 100, created: 1000}, // same tick as the root: admitted
		{pid: 310, ppid: 200, created: 1000}, // older than its parent 200: stale
	}}
	if err := cancelTree(f.ops(fakeSelf), 100); err != nil {
		t.Fatal(err)
	}
	want := []treeProc{{100, 1000}, {200, 1001}, {210, 1000}, {300, 1002}}
	if !reflect.DeepEqual(f.terminated, want) {
		t.Fatalf("terminated %v, want %v", f.terminated, want)
	}
}

func TestProcessTreeTerminatesOnSnapshotCycle(t *testing.T) {
	f := &fakeTable{procs: []fakeProc{
		{pid: 100, ppid: 300, created: 1000},
		{pid: 200, ppid: 100, created: 1000},
		{pid: 300, ppid: 200, created: 1000},
		{pid: 400, ppid: 400, created: 1000},
	}}
	got, err := processTreeWith(f.ops(fakeSelf), 100)
	if err != nil {
		t.Fatal(err)
	}
	if want := []int{100, 200, 300}; !reflect.DeepEqual(pids(got), want) {
		t.Fatalf("tree = %v, want %v", pids(got), want)
	}
}

func TestCancelTreeSnapshotErrorKillsVerifiedRootOnly(t *testing.T) {
	snapErr := errors.New("snapshot failed")
	f := &fakeTable{procs: []fakeProc{{pid: 100, ppid: 1, created: 1000}}, snapErr: snapErr}
	if err := cancelTree(f.ops(fakeSelf), 100); !errors.Is(err, snapErr) {
		t.Fatalf("cancelTree = %v, want snapshot error", err)
	}
	if want := []treeProc{{100, 1000}}; !reflect.DeepEqual(f.terminated, want) {
		t.Fatalf("terminated %v, want %v", f.terminated, want)
	}
}

func TestCancelTreeAttemptsAllAndReturnsFirstError(t *testing.T) {
	termErr := errors.New("terminate 200")
	f := &fakeTable{
		procs: []fakeProc{
			{pid: 100, ppid: 1, created: 1000},
			{pid: 200, ppid: 100, created: 1001},
			{pid: 300, ppid: 100, created: 1001},
		},
		termErr: map[int]error{200: termErr, 300: errors.New("terminate 300")},
	}
	if err := cancelTree(f.ops(fakeSelf), 100); !errors.Is(err, termErr) {
		t.Fatalf("cancelTree = %v, want %v", err, termErr)
	}
	if want := []int{100, 200, 300}; !reflect.DeepEqual(pids(f.terminated), want) {
		t.Fatalf("terminated %v, want %v", pids(f.terminated), want)
	}
}

func TestCreationNearStart(t *testing.T) {
	started := time.Date(2026, 12, 14, 7, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		offset time.Duration
		want   bool
	}{
		{0, true},
		{time.Second, true},
		{-persistedStartClockSlack, true},
		{persistedStartDelay, true},
		{-persistedStartClockSlack - time.Nanosecond, false},
		{persistedStartDelay + time.Microsecond, false},
		{-24 * time.Hour, false},
		{time.Hour, false},
	} {
		if got := creationNearStart(started.Add(tc.offset), started); got != tc.want {
			t.Errorf("creationNearStart(start%+v) = %v, want %v", tc.offset, got, tc.want)
		}
	}
}

func TestTerminateProcessRejectsReservedAndSelf(t *testing.T) {
	for _, pid := range []int{-1, 0, 4, os.Getpid()} {
		if err := terminateProcess(pid, 0); err != nil {
			t.Fatalf("terminateProcess(%d) = %v, want nil refusal", pid, err)
		}
	}
	// This test is still running, so terminateProcess(os.Getpid()) killed nothing.
}

// startSleeper starts a helper that blocks until killed and returns it with a
// channel closed once it has been reaped.
func startSleeper(t *testing.T) (*exec.Cmd, <-chan struct{}) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=TestHelperProcess", "--", "spawnchild", t.TempDir()+"/sleeper.pid")
	cmd.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1")
	configureCommand(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sleeper: %v", err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		waitExecSignal(t, "sleeper reaped", done)
	})
	return cmd, done
}

// TestTerminateProcessRefusesCreationTimeMismatch proves the TOCTOU guard: a
// CreationTime other than the live process's leaves it running. The test then
// ends the sleeper with a distinctive exit code; had the mismatched call
// terminated it (exit code 1), that first termination would have won.
func TestTerminateProcessRefusesCreationTimeMismatch(t *testing.T) {
	cmd, done := startSleeper(t)
	pid := cmd.Process.Pid
	created, err := processCreationTime(pid)
	if err != nil {
		t.Fatalf("creation time of live sleeper: %v", err)
	}
	if err := terminateProcess(pid, created+1); err != nil {
		t.Fatalf("terminateProcess(mismatch) = %v, want nil refusal", err)
	}
	if err := terminateProcess(pid, created-1); err != nil {
		t.Fatalf("terminateProcess(mismatch) = %v, want nil refusal", err)
	}
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		t.Fatalf("open sleeper: %v", err)
	}
	err = windows.TerminateProcess(handle, 77)
	_ = windows.CloseHandle(handle)
	if err != nil {
		t.Fatalf("terminate sleeper: %v", err)
	}
	waitExecSignal(t, "sleeper exits", done)
	if code := cmd.ProcessState.ExitCode(); code != 77 {
		t.Fatalf("sleeper exit code = %d, want 77 (a mismatched terminateProcess killed it)", code)
	}
}

func TestTerminateProcessKillsMatchingCreationTime(t *testing.T) {
	cmd, done := startSleeper(t)
	created, err := processCreationTime(cmd.Process.Pid)
	if err != nil {
		t.Fatalf("creation time of live sleeper: %v", err)
	}
	if err := terminateProcess(cmd.Process.Pid, created); err != nil {
		t.Fatalf("terminateProcess = %v", err)
	}
	waitExecSignal(t, "sleeper exits", done)
	if code := cmd.ProcessState.ExitCode(); code != 1 {
		t.Fatalf("sleeper exit code = %d, want 1", code)
	}
}

// TestProcessCreationTimeOfExitedUnwaitedChild pins the lifecycle KillTree
// callers rely on: a child that has exited while its parent still holds the
// handle (exec.Cmd before Wait) keeps its PID and CreationTime, so a
// cmd.Cancel racing the child's exit still verifies the root.
func TestProcessCreationTimeOfExitedUnwaitedChild(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=TestHelperProcess", "--", "large")
	cmd.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1")
	configureCommand(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _ = cmd.Wait() })
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(cmd.Process.Pid))
	if err != nil {
		t.Fatalf("open child: %v", err)
	}
	wstestutil.Wait(t, "child exits", func() (bool, string) {
		state, err := windows.WaitForSingleObject(handle, 0)
		return err == nil && state == windows.WAIT_OBJECT_0, "state=" + strconv.FormatUint(uint64(state), 10)
	})
	// Only the exec.Cmd's own handle keeps the exited process object alive now.
	_ = windows.CloseHandle(handle)
	if _, err := processCreationTime(cmd.Process.Pid); err != nil {
		t.Fatalf("creation time of exited, unwaited child: %v", err)
	}
	tree, err := processTree(cmd.Process.Pid)
	if err != nil || len(tree) == 0 || tree[0].pid != cmd.Process.Pid {
		t.Fatalf("processTree(exited, unwaited child) = %v, %v; want root first", tree, err)
	}
	if err := KillTree(cmd.Process.Pid); err != nil && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Fatalf("KillTree(exited, unwaited child) = %v", err)
	}
}

func TestPersistedProcessMatches(t *testing.T) {
	before := time.Now().UTC()
	cmd, _ := startSleeper(t)
	pid := cmd.Process.Pid
	if !persistedProcessMatches(pid, before.Format(time.RFC3339Nano)) {
		t.Fatalf("persistedProcessMatches(live job, its own start stamp) = false")
	}
	if persistedProcessMatches(pid, before.Add(-time.Hour).Format(time.RFC3339Nano)) {
		t.Fatalf("persistedProcessMatches(process created an hour after the stamp) = true")
	}
	if persistedProcessMatches(pid, before.Add(time.Hour).Format(time.RFC3339Nano)) {
		t.Fatalf("persistedProcessMatches(process created an hour before the stamp) = true")
	}
	if persistedProcessMatches(pid, "not-a-time") {
		t.Fatalf("persistedProcessMatches(unparseable stamp) = true")
	}
	if persistedProcessMatches(4, before.Format(time.RFC3339Nano)) {
		t.Fatalf("persistedProcessMatches(System) = true")
	}
}

// TestKillTreeReapsVerifiedWindowsTree spawns a real parent that starts a
// child, checks processTree admits both root-first with verified creation
// times, and checks KillTree ends both.
func TestKillTreeReapsVerifiedWindowsTree(t *testing.T) {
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
		_ = parent.Wait()
		close(parentDone)
	}()
	var childPID int
	t.Cleanup(func() {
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
	tree, err := processTree(parentPID)
	if err != nil {
		t.Fatalf("processTree: %v", err)
	}
	if len(tree) < 2 || tree[0].pid != parentPID {
		t.Fatalf("processTree = %v, want parent %d first then child %d", tree, parentPID, childPID)
	}
	found := false
	for _, p := range tree[1:] {
		if p.pid == childPID {
			found = true
			if p.created < tree[0].created {
				t.Fatalf("child created %d before parent %d", p.created, tree[0].created)
			}
		}
	}
	if !found {
		t.Fatalf("processTree = %v, missing child %d", tree, childPID)
	}

	if err := KillTree(parentPID); err != nil {
		t.Fatalf("KillTree: %v", err)
	}
	waitExecSignal(t, "killed parent reaped", parentDone)
	wstestutil.Wait(t, "killed child exits", func() (bool, string) {
		alive := aliveForTest(childPID)
		return !alive, "child alive=" + strconv.FormatBool(alive)
	})
}
