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
// query reports for the PID instead of created and critical.
type fakeProc struct {
	pid, ppid int
	created   uint64
	critical  bool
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
		query: func(pid int) (uint64, bool, error) {
			f.queried = append(f.queried, pid)
			for _, p := range f.procs {
				if p.pid == pid {
					return p.created, p.critical, p.err
				}
			}
			return 0, false, windows.ERROR_INVALID_PARAMETER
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
		got, err := processTreeWith(f.ops(fakeSelf), root, 0)
		if err != nil || len(got) != 0 {
			t.Fatalf("root %d: processTreeWith = %v, %v; want empty", root, got, err)
		}
		if err := cancelTree(f.ops(fakeSelf), root, 0); err != nil {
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
	got, err := processTreeWith(f.ops(fakeSelf), 100, 0)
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
	if err := cancelTree(f.ops(fakeSelf), root, 0); err != nil {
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
	got, err := processTreeWith(f.ops(fakeSelf), 100, 0)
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
	if err := cancelTree(denied.ops(fakeSelf), 100, 0); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Fatalf("cancelTree on denied root = %v, want ERROR_ACCESS_DENIED", err)
	}
	if len(denied.terminated) != 0 {
		t.Fatalf("terminated %v under an unverifiable root", denied.terminated)
	}
	// A root that is gone has orphans whose PPID may be recycled at any time:
	// nothing is killed and nothing is reported.
	gone := &fakeTable{procs: children}
	if err := cancelTree(gone.ops(fakeSelf), 100, 0); err != nil {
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
	if err := cancelTree(f.ops(fakeSelf), 100, 0); err != nil {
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
	got, err := processTreeWith(f.ops(fakeSelf), 100, 0)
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
	if err := cancelTree(f.ops(fakeSelf), 100, 0); !errors.Is(err, snapErr) {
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
	if err := cancelTree(f.ops(fakeSelf), 100, 0); !errors.Is(err, termErr) {
		t.Fatalf("cancelTree = %v, want %v", err, termErr)
	}
	if want := []int{100, 200, 300}; !reflect.DeepEqual(pids(f.terminated), want) {
		t.Fatalf("terminated %v, want %v", pids(f.terminated), want)
	}
}

// TestProcessTreeCriticalBackstopSurvivesClockStep models a backward clock
// step after boot: boot-time processes now carry CreationTimes later than the
// root's, so the CreationTime order admits them. IsProcessCritical must still
// stop the walk at wininit, so only the root is killed.
func TestProcessTreeCriticalBackstopSurvivesClockStep(t *testing.T) {
	const root, wininit, services, svchost = 9208, 600, 700, 1108
	f := &fakeTable{procs: []fakeProc{
		{pid: root, ppid: 5000, created: 1000},
		{pid: wininit, ppid: root, created: 2000, critical: true},
		{pid: services, ppid: wininit, created: 2005},
		{pid: svchost, ppid: services, created: 2010, critical: true},
	}}
	if err := cancelTree(f.ops(fakeSelf), root, 0); err != nil {
		t.Fatal(err)
	}
	if want := []treeProc{{pid: root, created: 1000}}; !reflect.DeepEqual(f.terminated, want) {
		t.Fatalf("terminated %v, want only %v", f.terminated, want)
	}
	if want := []int{root, wininit}; !reflect.DeepEqual(f.queried, want) {
		t.Fatalf("queried %v, want %v (no walk below a critical process)", f.queried, want)
	}
}

func TestCancelTreeRefusesCriticalRoot(t *testing.T) {
	f := &fakeTable{procs: []fakeProc{
		{pid: 1108, ppid: 700, created: 1000, critical: true},
		{pid: 2000, ppid: 1108, created: 1001},
	}}
	if err := cancelTree(f.ops(fakeSelf), 1108, 0); !errors.Is(err, errCriticalProcess) {
		t.Fatalf("cancelTree(critical root) = %v, want errCriticalProcess", err)
	}
	if len(f.terminated) != 0 {
		t.Fatalf("terminated %v under a critical root", f.terminated)
	}
}

func TestCancelTreeRefusesRecycledVerifiedRoot(t *testing.T) {
	f := &fakeTable{procs: []fakeProc{
		{pid: 100, ppid: 1, created: 2000},
		{pid: 200, ppid: 100, created: 2001},
	}}
	if err := cancelTree(f.ops(fakeSelf), 100, 1000); err != nil {
		t.Fatalf("cancelTree(recycled root) = %v, want nil", err)
	}
	if len(f.terminated) != 0 {
		t.Fatalf("terminated %v though the root's CreationTime changed", f.terminated)
	}
	if err := cancelTree(f.ops(fakeSelf), 100, 2000); err != nil {
		t.Fatal(err)
	}
	if want := []int{100, 200}; !reflect.DeepEqual(pids(f.terminated), want) {
		t.Fatalf("terminated %v, want %v", pids(f.terminated), want)
	}
}

func TestCancelPersistedWithRefusesCriticalAndUnverified(t *testing.T) {
	started := time.Date(2026, 12, 14, 7, 0, 0, 0, time.UTC)
	ticks := uint64(started.Add(time.Second).UnixNano()/100) + 116444736000000000
	stamp := started.Format(time.RFC3339Nano)
	for name, proc := range map[string]fakeProc{
		"critical":     {pid: 100, ppid: 1, created: ticks, critical: true},
		"access":       {pid: 100, ppid: 1, created: ticks, err: windows.ERROR_ACCESS_DENIED},
		"out-of-range": {pid: 100, ppid: 1, created: ticks + uint64(time.Hour/100)},
	} {
		f := &fakeTable{procs: []fakeProc{proc}}
		if cancelPersistedWith(f.ops(fakeSelf), 100, stamp) || len(f.terminated) != 0 {
			t.Fatalf("%s: cancelPersistedWith killed %v", name, f.terminated)
		}
	}
	f := &fakeTable{procs: []fakeProc{{pid: 100, ppid: 1, created: ticks}}}
	if !cancelPersistedWith(f.ops(fakeSelf), 100, stamp) {
		t.Fatal("cancelPersistedWith(matching process) = false")
	}
	if want := []treeProc{{100, ticks}}; !reflect.DeepEqual(f.terminated, want) {
		t.Fatalf("terminated %v, want %v", f.terminated, want)
	}
}

func TestTerminateCheckedRefusals(t *testing.T) {
	queryErr := errors.New("query failed")
	for _, tc := range []struct {
		name     string
		current  uint64
		curErr   error
		critical bool
		critErr  error
		wantErr  error
		wantKill bool
	}{
		{name: "match", current: 1000, wantKill: true},
		{name: "creation mismatch", current: 1001},
		{name: "creation query error", curErr: queryErr, wantErr: queryErr},
		{name: "critical", current: 1000, critical: true, wantErr: errCriticalProcess},
		{name: "critical query error", current: 1000, critErr: queryErr, wantErr: queryErr},
	} {
		killed := false
		err := terminateChecked(1000,
			func() (uint64, error) { return tc.current, tc.curErr },
			func() (bool, error) { return tc.critical, tc.critErr },
			func() error { killed = true; return nil })
		if !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) || killed != tc.wantKill {
			t.Errorf("%s: err %v killed %v; want err %v killed %v", tc.name, err, killed, tc.wantErr, tc.wantKill)
		}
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
	for _, pid := range []int{-1, 0, 4} {
		if err := terminateProcess(pid, 0); err != nil {
			t.Fatalf("terminateProcess(%d) = %v, want nil refusal", pid, err)
		}
	}
	// With this process's real CreationTime every other check passes, so only
	// the self guard keeps the test binary alive past this call.
	self := os.Getpid()
	if err := terminateProcess(self, queryCreationTime(t, self)); err != nil {
		t.Fatalf("terminateProcess(self) = %v, want nil refusal", err)
	}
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
	created := queryCreationTime(t, pid)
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
	created := queryCreationTime(t, cmd.Process.Pid)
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
	if _, critical, err := queryProcess(cmd.Process.Pid); err != nil || critical {
		t.Fatalf("queryProcess(exited, unwaited child) = critical %v, %v", critical, err)
	}
	tree, err := processTree(cmd.Process.Pid)
	if err != nil || len(tree) == 0 || tree[0].pid != cmd.Process.Pid {
		t.Fatalf("processTree(exited, unwaited child) = %v, %v; want root first", tree, err)
	}
	if err := KillTree(cmd.Process.Pid); err != nil && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Fatalf("KillTree(exited, unwaited child) = %v", err)
	}
}

// queryCreationTime returns a live process's CreationTime through queryProcess.
func queryCreationTime(t *testing.T, pid int) uint64 {
	t.Helper()
	created, critical, err := queryProcess(pid)
	if err != nil {
		t.Fatalf("queryProcess(%d): %v", pid, err)
	}
	if critical {
		t.Fatalf("queryProcess(%d): critical", pid)
	}
	return created
}

// TestCancelPersistedProcess drives Abort's persisted-PID path on a live
// sleeper. Every refused stamp must leave it running: the test then ends it
// with a distinctive exit code, which would read 1 had a refused call killed
// it. A matching stamp then cancels it.
func TestCancelPersistedProcess(t *testing.T) {
	before := time.Now().UTC()
	cmd, done := startSleeper(t)
	pid := cmd.Process.Pid
	for _, stamp := range []string{
		before.Add(-time.Hour).Format(time.RFC3339Nano), // process created an hour after the stamp
		before.Add(time.Hour).Format(time.RFC3339Nano),  // process created an hour before the stamp
		"not-a-time",
	} {
		if cancelPersistedProcess(pid, stamp) {
			t.Fatalf("cancelPersistedProcess(%q) = true, want refusal", stamp)
		}
	}
	for _, reserved := range []int{0, 4, os.Getpid()} {
		if cancelPersistedProcess(reserved, before.Format(time.RFC3339Nano)) {
			t.Fatalf("cancelPersistedProcess(%d) = true, want refusal", reserved)
		}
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
		t.Fatalf("sleeper exit code = %d, want 77 (a refused cancelPersistedProcess killed it)", code)
	}

	cmd2, done2 := startSleeper(t)
	if !cancelPersistedProcess(cmd2.Process.Pid, before.Format(time.RFC3339Nano)) {
		t.Fatalf("cancelPersistedProcess(live job, its own start stamp) = false")
	}
	waitExecSignal(t, "persisted job exits", done2)
	if code := cmd2.ProcessState.ExitCode(); code != 1 {
		t.Fatalf("persisted job exit code = %d, want 1", code)
	}
}

// TestProcessIsCriticalOnSpawnedChild checks the live IsProcessCritical call
// on an ordinary child: available, successful, and not critical.
func TestProcessIsCriticalOnSpawnedChild(t *testing.T) {
	cmd, _ := startSleeper(t)
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(cmd.Process.Pid))
	if err != nil {
		t.Fatalf("open sleeper: %v", err)
	}
	defer windows.CloseHandle(handle)
	critical, err := processIsCritical(handle)
	if err != nil || critical {
		t.Fatalf("processIsCritical(spawned child) = %v, %v; want false, nil", critical, err)
	}
	if critical, err := processIsCritical(windows.Handle(0)); err == nil {
		t.Fatalf("processIsCritical(invalid handle) = %v, nil; want an error", critical)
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
