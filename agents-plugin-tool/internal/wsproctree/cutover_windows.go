//go:build windows

package wsproctree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"unsafe"

	"golang.org/x/sys/windows"
)

const supportedCutover = true

// A complete Toolhelp32 snapshot proves a parent PID that names an
// already-exited creator (or a recycled PID born after the child):
// such links are normalized in cutoverAncestryMode instead of
// blocking every kill on an ancestry chain that can never reach
// a parentless process.
const cutoverExitedParentOK = true

type windowsCutoverBackend struct{}

func newProductionCutoverBackend() CutoverBackend { return windowsCutoverBackend{} }

func (windowsCutoverBackend) SelfPID() int { return os.Getpid() }

func (windowsCutoverBackend) CurrentUser(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	h, err := windows.GetCurrentProcess()
	if err != nil {
		return "", err
	}
	return windowsCurrentUserSID(h)
}

func windowsCurrentUserSID(process windows.Handle) (string, error) {
	var token windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token); err != nil {
		return "", err
	}
	defer token.Close()
	tu, err := token.GetTokenUser()
	if err != nil {
		return "", err
	}
	if tu == nil || tu.User.Sid == nil {
		return "", errors.New("token user SID is missing")
	}
	return tu.User.Sid.String(), nil
}

// List snapshots the process table with Toolhelp32 (native, in process;
// no PowerShell), then enriches candidates and python-named processes
// with birth time, owner SID, full image path, and — for python images
// only — the command line from ProcessCommandLineInformation on a
// limited-query handle. No process memory is ever read.
func (windowsCutoverBackend) List(ctx context.Context) ([]ProcInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(h, &entry); err != nil {
		return nil, err
	}
	var out []ProcInfo
	for {
		p := ProcInfo{
			PID:   int(entry.ProcessID),
			PPID:  int(entry.ParentProcessID),
			Image: windows.UTF16ToString(entry.ExeFile[:]),
		}
		enrichWindowsProc(&p, false)
		out = append(out, p)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := windows.Process32Next(h, &entry); err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				break
			}
			return nil, err
		}
	}
	return out, nil
}

func (windowsCutoverBackend) Inspect(ctx context.Context, pid int) (ProcInfo, bool, error) {
	if err := ctx.Err(); err != nil {
		return ProcInfo{}, false, err
	}
	if pid <= 0 {
		return ProcInfo{}, false, nil
	}
	// One limited-query handle across identity, image, and (Python
	// only) command-line reads, so the caller proofs bind to one
	// incarnation. No VM-read or full-query right is ever requested.
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return ProcInfo{}, false, nil
		}
		return ProcInfo{}, false, err
	}
	defer windows.CloseHandle(h)
	p, gone := windowsProcFromHandle(pid, h)
	if gone {
		return ProcInfo{}, false, nil
	}
	return p, true, nil
}

// enrichWindowsProc fills birth/owner (and, for candidate or
// python-like images, image path and — Python only — command line)
// from a fresh limited-query handle. Failures leave fields empty:
// the caller treats an empty owner or birth on a candidate as a
// proof gap, never as proof. A failed OpenProcess on a Python row
// (other than a genuinely exited PID) or a failed Python
// command-line read sets the non-authorizing CmdlineAccessDenied hint.
func enrichWindowsProc(p *ProcInfo, full bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(p.PID))
	if err != nil {
		applyWindowsOpenProcessFailure(p, err)
		return
	}
	defer windows.CloseHandle(h)
	var creation, exit, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &creation, &exit, &kernel, &user) == nil {
		if exit.HighDateTime != 0 || exit.LowDateTime != 0 {
			p.Zombie = true
			return
		}
		ticks := filetimeTicks(creation)
		p.Birth = strconv.FormatInt(ticks, 10)
		p.BirthTime = windowsFiletimeBirthTime(ticks)
	}
	if sid, err := windowsCurrentUserSID(h); err == nil {
		p.UID = sid
	}
	if full || matchCutoverImageName(p.Image) || isPythonImageName(p.Image) || isCutoverRotatedDashboardAsideName(p.Image) {
		applyWindowsProcessImagePath(p, h)
	}
	// Command lines are read for Python images only: they are the
	// sole Windows family whose root proof lives in argv. A denied
	// read becomes a blocking hint, never a silent exclusion.
	if osPythonImage(*p) {
		if argv, err := windowsCommandLine(h); err == nil {
			p.Cmdline = argv
			p.CmdlineKnown = true
		} else {
			p.CmdlineAccessDenied = true
		}
	}
}

// applyWindowsOpenProcessFailure records a failed OpenProcess in
// enrichWindowsProc. Except for ERROR_INVALID_PARAMETER (the PID
// no longer names a live process: genuinely exited, so no hint),
// a failure to open a Python Toolhelp row sets the strictly
// non-authorizing CmdlineAccessDenied hint, exactly like a failed
// Python command-line read on an opened handle: the core reports
// the row as a blocked incomplete-proof gap instead of silently
// dropping it to a false zero-survivor claim. It never authorizes
// anything and never applies to non-Python images (their missing
// owner/birth already blocks them in the core).
func applyWindowsOpenProcessFailure(p *ProcInfo, err error) {
	if err == nil || errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return
	}
	if osPythonImage(*p) {
		p.CmdlineAccessDenied = true
	}
}

func windowsProcFromHandle(pid int, h windows.Handle) (ProcInfo, bool) {
	p := ProcInfo{PID: pid}
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		return p, false
	}
	if exit.HighDateTime != 0 || exit.LowDateTime != 0 {
		return p, true
	}
	ticks := filetimeTicks(creation)
	p.Birth = strconv.FormatInt(ticks, 10)
	p.BirthTime = windowsFiletimeBirthTime(ticks)
	if sid, err := windowsCurrentUserSID(h); err == nil {
		p.UID = sid
	}
	applyWindowsProcessImagePath(&p, h)
	// Command lines are re-read at kill time for Python images (the
	// legacy-holder root proof) and for canonical ws-mcp family
	// images (the stalled-starter daemon-start proof, whose argv
	// lives only in this targeted Inspect; Toolhelp rows never carry
	// it). A denied Python read sets the non-authorizing hint and
	// leaves CmdlineKnown false, which makes the kill-time recheck
	// fail closed.
	if windowsShouldReadCommandLine(p) {
		if argv, err := windowsCommandLine(h); err == nil {
			p.Cmdline = argv
			p.CmdlineKnown = true
		} else if osPythonImage(p) {
			p.CmdlineAccessDenied = true
		}
	}
	return p, false
}

// windowsShouldReadCommandLine gates the targeted Inspect command-
// line read: Python images (legacy-holder argv proof) and canonical
// ws-mcp family executable images (stalled-starter argv[1] proof).
// An argv0 claim alone never qualifies a non-family image.
func windowsShouldReadCommandLine(p ProcInfo) bool {
	return osPythonImage(p) || canonicalFamilyImage(p)
}

// applyWindowsProcessImagePath resolves a process's image identity
// on the already-open limited-query handle h, shared by the List
// enrichment and the kill-time Inspect so both paths report the
// same identity for one incarnation. Ordinary images keep the
// prior behavior (the DOS QueryFullProcessImageNameW(0) path wins).
// A strictly recognized rotated dashboard aside (see
// cutover_windows_image.go) is never reported under its aside name
// and never authorized from the Toolhelp basename alone: the native
// name (QueryFullProcessImageNameW PROCESS_NAME_NATIVE) is read on
// this same handle and the DOS drive is mapped through
// QueryDosDevice, and only an exact same-directory, same-volume
// match reconstructs the canonical DOS path. Unavailable or
// mismatched corroboration leaves the non-authorizing hint instead
// of a false zero. A failed DOS query leaves the row untouched,
// exactly as before. Owner and birth proof are the caller's and are
// untouched here, so termination reproof is unchanged.
func applyWindowsProcessImagePath(p *ProcInfo, h windows.Handle) {
	dosPath, err := processImagePathOnHandleFlags(h, 0)
	if err != nil {
		return
	}
	var nativePath string
	var dosDevices []string
	if isCutoverRotatedDashboardAsideName(dosPath) {
		nativePath, _ = processImagePathOnHandleFlags(h, windows.PROCESS_NAME_NATIVE)
		if nativePath != "" {
			dosDevices = windowsDosDevicesForPath(dosPath)
		}
	}
	canonical, verdict := resolveCutoverRotatedDashboardImage(dosPath, nativePath, dosDevices)
	applyCutoverRotatedImageVerdict(p, dosPath, canonical, verdict)
}

// windowsDosDevicesForPath returns the QueryDosDeviceW target(s) for
// the drive letter of a DOS path (e.g. \Device\HarddiskVolume3),
// decoding the API's multi-string result. Any failure returns nil,
// which the resolver treats as unavailable corroboration.
func windowsDosDevicesForPath(dosPath string) []string {
	if len(dosPath) < 2 || dosPath[1] != ':' {
		return nil
	}
	name, err := windows.UTF16PtrFromString(dosPath[:2])
	if err != nil {
		return nil
	}
	for size := uint32(1024); size <= 32*1024; size *= 2 {
		buf := make([]uint16, size)
		n, err := windows.QueryDosDevice(name, &buf[0], size)
		if err != nil {
			if errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) {
				continue
			}
			return nil
		}
		if int(n) > len(buf) {
			return nil
		}
		var out []string
		start := 0
		for i := 0; i <= int(n); i++ {
			if i == int(n) || buf[i] == 0 {
				if segment := windows.UTF16ToString(buf[start:i]); segment != "" {
					out = append(out, segment)
				}
				start = i + 1
			}
		}
		return out
	}
	return nil
}

func processImagePathOnHandleFlags(handle windows.Handle, flags uint32) (string, error) {
	var size uint32 = 1024
	for {
		buf := make([]uint16, size)
		n := size
		if err := windows.QueryFullProcessImageName(handle, flags, &buf[0], &n); err != nil {
			if errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) && n > size {
				size = n
				continue
			}
			return "", err
		}
		return windows.UTF16ToString(buf[:n]), nil
	}
}

// windowsCommandLine reads a Python target's command line through
// the OS ProcessCommandLineInformation query on a limited-query
// handle: the kernel returns an inline copy of the string, so no
// manual process-memory walking is ever involved.
// The returned string is split with CommandLineToArgvW quoting
// rules (parseWindowsCommandLine). Callers invoke this for Python
// images only.
func windowsCommandLine(h windows.Handle) ([]string, error) {
	const maxCommandLineInformationBytes = 1 << 20
	size := uint32(8192)
	for {
		buf := make([]byte, size)
		var retLen uint32
		err := windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, unsafe.Pointer(&buf[0]), size, &retLen)
		if err != nil {
			if errors.Is(err, windows.STATUS_INFO_LENGTH_MISMATCH) && retLen > size && retLen <= maxCommandLineInformationBytes {
				size = retLen
				continue
			}
			return nil, err
		}
		s, err := decodeWindowsCommandLineInformation(buf, retLen, uintptr(unsafe.Pointer(&buf[0])))
		if err != nil {
			return nil, err
		}
		return parseWindowsCommandLine(s), nil
	}
}

// Terminate re-verifies birth and owner on the same handle it holds
// across TerminateProcess, waits briefly for exit on that handle, and
// reports denial as an error. force is accepted for interface symmetry;
// Windows has no polite form.
func (windowsCutoverBackend) Terminate(ctx context.Context, p ProcInfo, force bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(p.PID))
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return nil // already gone; enumeration re-proves
		}
		return err
	}
	defer windows.CloseHandle(h)
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		return err
	}
	if exit.HighDateTime != 0 || exit.LowDateTime != 0 {
		return nil
	}
	if p.Birth == "" || p.UID == "" {
		return errors.New("process birth/owner proof is missing before termination")
	}
	want, err := strconv.ParseInt(p.Birth, 10, 64)
	if err != nil || filetimeTicks(creation) != want {
		return errors.New("process incarnation changed before termination")
	}
	ownH, err := windows.GetCurrentProcess()
	if err != nil {
		return err
	}
	own, err := windowsCurrentUserSID(ownH)
	if err != nil {
		return err
	}
	sid, err := windowsCurrentUserSID(h)
	if err != nil || sid == "" || sid != own {
		return errors.New("process owner is not proven same-user")
	}
	if p.UID != sid {
		return errors.New("process owner changed before termination")
	}
	if err := windows.TerminateProcess(h, 1); err != nil {
		return err
	}
	ret, err := windows.WaitForSingleObject(h, 5000)
	if err != nil {
		return err
	}
	if ret != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("process did not exit within the termination wait (wait result %#x)", ret)
	}
	return nil
}
