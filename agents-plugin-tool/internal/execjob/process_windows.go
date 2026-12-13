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
// CreationTime on the handle it terminates through.
func cancelProcess(pid int) error {
	return cancelTree(liveTreeOps(), pid)
}

// reservedMaxPID is the largest PID that never names a killable process: 0 is
// System Idle and 4 is System; negative PIDs are invalid.
const reservedMaxPID = 4

type procInfo struct{ pid, ppid int }

// treeProc is one process admitted to a kill set together with the
// CreationTime (FILETIME ticks) verified when it was admitted.
type treeProc struct {
	pid     int
	created uint64
}

// treeOps is the operating-system seam processTree and cancelTree use; tests
// substitute a fake process table.
type treeOps struct {
	self         int
	snapshot     func() ([]procInfo, error)
	creationTime func(pid int) (uint64, error)
	terminate    func(pid int, created uint64) error
}

func liveTreeOps() treeOps {
	return treeOps{
		self:         os.Getpid(),
		snapshot:     snapshotProcesses,
		creationTime: processCreationTime,
		terminate:    terminateProcess,
	}
}

func (o treeOps) killable(pid int) bool { return pid > reservedMaxPID && pid != o.self }

func cancelTree(ops treeOps, pid int) error {
	if !ops.killable(pid) {
		return nil
	}
	processes, listErr := processTreeWith(ops, pid)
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
	return processTreeWith(liveTreeOps(), root)
}

// processTreeWith returns root and its descendants in breadth-first snapshot
// order, root first so the kill stops it spawning more children while every
// captured descendant keeps its verified CreationTime for terminateProcess.
//
// The walk fails closed. A root that is reserved, this process, gone, or
// unqueryable yields nothing. A child whose CreationTime cannot be read
// (including ERROR_ACCESS_DENIED), or is older than its parent's or the root's,
// is a stale PPID link to an unrelated process: it is skipped and its subtree is
// not walked. A snapshot error still returns the verified root.
func processTreeWith(ops treeOps, root int) ([]treeProc, error) {
	if !ops.killable(root) {
		return nil, nil
	}
	rootCreated, err := ops.creationTime(root)
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return nil, nil // already gone: nothing to kill
		}
		return nil, err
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
			created, err := ops.creationTime(c)
			if err != nil || created < parent.created || created < rootCreated {
				continue
			}
			res = append(res, treeProc{pid: c, created: created})
		}
	}
	return res, listErr
}

// processCreationTime returns pid's CreationTime in FILETIME ticks.
func processCreationTime(pid int) (uint64, error) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(handle)
	return handleCreationTime(handle)
}

func handleCreationTime(handle windows.Handle) (uint64, error) {
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return 0, err
	}
	return uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime), nil
}

// persistedProcessMatches reports whether pid still names the process a job
// record stamped startedAt for. The record is stamped just before the process
// starts, so its CreationTime must fall near startedAt; a PID recycled after
// the job ended (or after a reboot) names a process created outside that
// window. Unverifiable cases report false so a stale PID is never killed.
func persistedProcessMatches(pid int, startedAt string) bool {
	if pid <= reservedMaxPID || pid == os.Getpid() {
		return false
	}
	started, err := time.Parse(time.RFC3339Nano, startedAt)
	if err != nil {
		return false
	}
	created, err := processCreationTime(pid)
	if err != nil {
		return false
	}
	return creationNearStart(filetimeToTime(created), started)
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
// CreationTime was verified as created. The identity check and the termination
// use the same handle, so a PID recycled after the tree walk is never killed.
// Strictly PID-scoped; an already-exited process (invalid pid or recycled PID)
// is not an error.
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
	current, err := handleCreationTime(handle)
	if err != nil {
		return err
	}
	if current != created {
		return nil // the verified process is gone and its PID names another
	}
	return windows.TerminateProcess(handle, 1)
}
