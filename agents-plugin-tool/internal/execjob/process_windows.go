//go:build windows

package execjob

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
	"unsafe"

	"github.com/kang-sw/devenv/internal/wsexec"
	"golang.org/x/sys/windows"
)

func configureCommand(cmd *exec.Cmd) {
	wsexec.HideWindow(cmd)
	cmd.SysProcAttr.CreationFlags |= syscall.CREATE_NEW_PROCESS_GROUP
}

// openErrorMeansAlive reports whether an OpenProcess error indicates the
// process exists but cannot be opened at the requested access level. Mirrors
// the Unix EPERM→alive mapping: ERROR_ACCESS_DENIED means the process object
// exists; all other errors (e.g. ERROR_INVALID_PARAMETER = no such PID) mean
// the process is gone.
func openErrorMeansAlive(err error) bool {
	if err == nil {
		return false
	}
	errno, ok := err.(windows.Errno)
	return ok && errno == windows.ERROR_ACCESS_DENIED
}

// processAlive reports whether pid is a live (not-yet-exited) process.
//
// OpenProcess alone is insufficient on Windows: the kernel process object
// survives termination until every handle closes, so it keeps succeeding for an
// exited-but-unreaped process (the zombie/cached-handle case). A zero-timeout
// wait disambiguates — WAIT_TIMEOUT means still running, WAIT_OBJECT_0 means the
// object is signaled (exited) — so reconcile does not keep a dead worker running.
//
// If OpenProcess returns ERROR_ACCESS_DENIED, the process exists but cannot be
// opened at the requested rights — treat as alive (mirrors Unix EPERM).
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return openErrorMeansAlive(err)
	}
	defer windows.CloseHandle(handle)
	state, err := windows.WaitForSingleObject(handle, 0)
	if err != nil {
		return false
	}
	return state == uint32(windows.WAIT_TIMEOUT)
}

// cancelProcess terminates the whole process subtree rooted at pid.
//
// This mirrors the Unix path's intent (syscall.Kill(-pgid, SIGKILL) on the
// spawned process group). Windows has no negative-PID group-signal primitive,
// so we enumerate the live process table via a Toolhelp32 snapshot, walk the
// PPID parent->child links rooted at pid, and TerminateProcess each PID
// individually. The kill is strictly PID-scoped (no image-name termination).
// The contract stays best-effort: the first error is returned while remaining
// PIDs are still attempted.
//
// Windows never reparents orphans and recycles a dead process's PID, so a
// snapshot's ParentProcessID can name an unrelated process. Boot-time session
// smss.exe exits after starting csrss.exe and wininit.exe; once its PID is
// recycled to a freshly spawned child, a PPID-only walk from that child reaches
// wininit -> services -> svchost, and terminating a critical svchost bugchecks
// the host (0xEF CRITICAL_PROCESS_DIED, observed from a codex probe KillTree).
// processTree therefore admits only processes whose CreationTime is not older
// than their parent's and the root's, and terminateProcess re-verifies that
// CreationTime on the handle it terminates through. CreationTime is wall-clock
// time, so a backward clock step can make boot-time processes look newer than
// the root; as a clock-independent backstop, a critical process
// (IsProcessCritical) is never admitted, walked through or terminated.
func cancelProcess(pid int) error {
	return cancelTree(liveTreeOps(), pid, 0)
}

// reservedMaxPID is the largest PID that never names a killable process: 0 is
// System Idle and 4 is System; negative PIDs are invalid.
const reservedMaxPID = 4

var errCriticalProcess = errors.New("refusing to terminate a critical system process")

type procInfo struct{ pid, ppid int }

// treeProc is one process admitted to a kill set together with the
// CreationTime (FILETIME ticks) verified when it was admitted.
type treeProc struct {
	pid     int
	created uint64
}

// treeOps is the operating-system seam processTree and cancelTree use; tests
// substitute a fake process table. query reports a process's CreationTime and
// whether it is critical, both read through one handle.
type treeOps struct {
	self      int
	snapshot  func() ([]procInfo, error)
	query     func(pid int) (created uint64, critical bool, err error)
	terminate func(pid int, created uint64) error
}

func liveTreeOps() treeOps {
	return treeOps{
		self:      os.Getpid(),
		snapshot:  snapshotProcesses,
		query:     queryProcess,
		terminate: terminateProcess,
	}
}

func (o treeOps) killable(pid int) bool { return pid > reservedMaxPID && pid != o.self }

// cancelTree terminates the verified tree rooted at pid. A nonzero wantRoot
// is the root CreationTime the caller already verified; a root with any other
// CreationTime is a recycled PID and nothing is killed.
func cancelTree(ops treeOps, pid int, wantRoot uint64) error {
	if !ops.killable(pid) {
		return nil
	}
	processes, listErr := processTreeWith(ops, pid, wantRoot)
	var first error
	for _, p := range processes {
		if err := ops.terminate(p.pid, p.created); err != nil && first == nil {
			first = err
		}
	}
	if first != nil {
		return first
	}
	return listErr
}

// processTree returns root followed by its verified descendants.
func processTree(root int) ([]treeProc, error) {
	return processTreeWith(liveTreeOps(), root, 0)
}

// processTreeWith returns root and its descendants in breadth-first snapshot
// order, root first so the kill stops it spawning more children while every
// captured descendant keeps its verified CreationTime for terminateProcess.
//
// The walk fails closed. A root that is reserved, this process, gone,
// unqueryable, critical, or not created at a nonzero wantRoot yields nothing. A
// child that cannot be queried (including ERROR_ACCESS_DENIED), is critical,
// or is older than its parent or the root is a stale PPID link to an unrelated
// process: it is skipped and its subtree is not walked. A snapshot error still
// returns the verified root.
func processTreeWith(ops treeOps, root int, wantRoot uint64) ([]treeProc, error) {
	if !ops.killable(root) {
		return nil, nil
	}
	rootCreated, critical, err := ops.query(root)
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return nil, nil // already gone: nothing to kill
		}
		return nil, err
	}
	if wantRoot != 0 && rootCreated != wantRoot {
		return nil, nil // the verified root is gone and its PID names another
	}
	if critical {
		return nil, errCriticalProcess
	}
	res := []treeProc{{pid: root, created: rootCreated}}
	all, listErr := ops.snapshot()
	children := map[int][]int{}
	for _, p := range all {
		children[p.ppid] = append(children[p.ppid], p.pid)
	}
	visited := map[int]bool{root: true}
	for i := 0; i < len(res); i++ {
		parent := res[i]
		for _, c := range children[parent.pid] {
			if visited[c] {
				continue
			}
			visited[c] = true
			if !ops.killable(c) {
				continue
			}
			created, critical, err := ops.query(c)
			if err != nil || critical || created < parent.created || created < rootCreated {
				continue
			}
			res = append(res, treeProc{pid: c, created: created})
		}
	}
	return res, listErr
}

// queryProcess returns pid's CreationTime in FILETIME ticks and whether it is
// critical, both read through one PROCESS_QUERY_LIMITED_INFORMATION handle.
func queryProcess(pid int) (uint64, bool, error) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0, false, err
	}
	defer windows.CloseHandle(handle)
	created, err := handleCreationTime(handle)
	if err != nil {
		return 0, false, err
	}
	critical, err := processIsCritical(handle)
	if err != nil {
		return 0, false, err
	}
	return created, critical, nil
}

func handleCreationTime(handle windows.Handle) (uint64, error) {
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return 0, err
	}
	return uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime), nil
}

var procIsProcessCritical = windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessCritical")

// processIsCritical reports whether the process behind handle is critical
// (its termination bugchecks the host). handle needs
// PROCESS_QUERY_LIMITED_INFORMATION. An unavailable API or a failed call is an
// error so callers fail closed.
func processIsCritical(handle windows.Handle) (bool, error) {
	if err := procIsProcessCritical.Find(); err != nil {
		return false, err
	}
	var critical int32 // Win32 BOOL
	r1, _, e1 := procIsProcessCritical.Call(uintptr(handle), uintptr(unsafe.Pointer(&critical)))
	if r1 == 0 {
		if errno, ok := e1.(syscall.Errno); ok && errno != 0 {
			return false, errno
		}
		return false, syscall.EINVAL
	}
	return critical != 0, nil
}

// cancelPersistedProcess cancels the tree of a job PID read from a persisted
// record and reports whether it did. The record is stamped just before the
// process starts, so its CreationTime must fall near startedAt; a PID recycled
// after the job ended (or after a reboot) names a process created outside that
// window. The verified CreationTime is passed to the tree walk, so a PID
// recycled after this check is not killed either. Unverifiable cases report
// false and kill nothing.
func cancelPersistedProcess(pid int, startedAt string) bool {
	return cancelPersistedWith(liveTreeOps(), pid, startedAt)
}

func cancelPersistedWith(ops treeOps, pid int, startedAt string) bool {
	if !ops.killable(pid) {
		return false
	}
	started, err := time.Parse(time.RFC3339Nano, startedAt)
	if err != nil {
		return false
	}
	created, critical, err := ops.query(pid)
	if err != nil || critical || created == 0 || !creationNearStart(filetimeToTime(created), started) {
		return false
	}
	_ = cancelTree(ops, pid, created)
	return true
}

const (
	// persistedStartClockSlack tolerates clock adjustment between the record
	// stamp and process creation.
	persistedStartClockSlack = 10 * time.Second
	// persistedStartDelay bounds the work between the record stamp and the
	// process start (record write, script spill, CreateProcess).
	persistedStartDelay = 2 * time.Minute
)

func creationNearStart(created, started time.Time) bool {
	return !created.Before(started.Add(-persistedStartClockSlack)) && !created.After(started.Add(persistedStartDelay))
}

func filetimeToTime(ticks uint64) time.Time {
	ft := windows.Filetime{LowDateTime: uint32(ticks), HighDateTime: uint32(ticks >> 32)}
	return time.Unix(0, ft.Nanoseconds())
}

func snapshotProcesses() ([]procInfo, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snapshot)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snapshot, &entry); err != nil {
		return nil, err
	}
	var res []procInfo
	for {
		res = append(res, procInfo{pid: int(entry.ProcessID), ppid: int(entry.ParentProcessID)})
		if err := windows.Process32Next(snapshot, &entry); err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				break
			}
			return res, err
		}
	}
	return res, nil
}

// terminateProcess terminates pid only if it is still the process whose
// CreationTime was verified as created and it is not critical. The checks and
// the termination use the same handle, so a PID recycled after the tree walk is
// never killed. Strictly PID-scoped; an already-exited process (invalid pid or
// recycled PID) is not an error.
func terminateProcess(pid int, created uint64) error {
	if pid <= reservedMaxPID || pid == os.Getpid() {
		return nil
	}
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return nil
		}
		return err
	}
	defer windows.CloseHandle(handle)
	return terminateChecked(created,
		func() (uint64, error) { return handleCreationTime(handle) },
		func() (bool, error) { return processIsCritical(handle) },
		func() error { return windows.TerminateProcess(handle, 1) })
}

// terminateChecked is terminateProcess's decision on one open handle: kill only
// when the handle's CreationTime equals created and the process is not
// critical. A failed query refuses with its error; a CreationTime mismatch
// means the verified process is gone and refuses without error.
func terminateChecked(created uint64, current func() (uint64, error), isCritical func() (bool, error), kill func() error) error {
	now, err := current()
	if err != nil {
		return err
	}
	if now != created {
		return nil // the verified process is gone and its PID names another
	}
	critical, err := isCritical()
	if err != nil {
		return err
	}
	if critical {
		return errCriticalProcess
	}
	return kill()
}
