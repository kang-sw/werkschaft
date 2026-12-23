//go:build windows

package wsproctree

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const supportedCutover = true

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
// with birth time, owner SID, full image path, and — for python images —
// the command line read from the process PEB.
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
	// One handle across identity and image reads, so the caller proofs
	// bind to one incarnation.
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ, false, uint32(pid))
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return ProcInfo{}, false, nil
		}
		// Access can be refused for the richer rights while the limited
		// query still works; identity without command line is the
		// honest fallback (CmdlineKnown stays false).
		h, err = windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
		if err != nil {
			if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
				return ProcInfo{}, false, nil
			}
			return ProcInfo{}, false, err
		}
	}
	defer windows.CloseHandle(h)
	p, gone := windowsProcFromHandle(pid, h, true)
	if gone {
		return ProcInfo{}, false, nil
	}
	return p, true, nil
}

// enrichWindowsProc fills birth/owner (and, when full is set or the
// image is python-like, image path and command line) from a fresh
// limited handle. Failures leave fields empty: the caller treats an
// empty owner or birth on a candidate as a proof gap, never as proof.
func enrichWindowsProc(p *ProcInfo, full bool) {
	wantCmdline := full || isPythonImageName(p.Image) || isPythonImageName(p.ImagePath)
	access := uint32(windows.PROCESS_QUERY_LIMITED_INFORMATION)
	if wantCmdline {
		access |= windows.PROCESS_QUERY_INFORMATION | windows.PROCESS_VM_READ
	}
	h, err := windows.OpenProcess(access, false, uint32(p.PID))
	if err != nil && wantCmdline {
		h, err = windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(p.PID))
	}
	if err != nil {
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
	if full || matchCutoverImageName(p.Image) || wantCmdline {
		if path, err := processImagePathOnHandle(h); err == nil {
			p.ImagePath = path
			if base := pathBaseWin(path); base != "" {
				p.Image = base
			}
		}
	}
	if wantCmdline {
		if argv, err := windowsCommandLine(h); err == nil {
			p.Cmdline = argv
			p.CmdlineKnown = true
		}
	}
}

func windowsProcFromHandle(pid int, h windows.Handle, full bool) (ProcInfo, bool) {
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
	if path, err := processImagePathOnHandle(h); err == nil {
		p.ImagePath = path
		p.Image = pathBaseWin(path)
	}
	if full {
		if argv, err := windowsCommandLine(h); err == nil {
			p.Cmdline = argv
			p.CmdlineKnown = true
		}
	}
	return p, false
}

func pathBaseWin(p string) string {
	p = strings.TrimRight(p, `\`)
	if i := strings.LastIndexAny(p, `\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

func processImagePathOnHandle(handle windows.Handle) (string, error) {
	var size uint32 = 1024
	for {
		buf := make([]uint16, size)
		n := size
		if err := windows.QueryFullProcessImageName(handle, 0, &buf[0], &n); err != nil {
			if errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) && n > size {
				size = n
				continue
			}
			return "", err
		}
		return windows.UTF16ToString(buf[:n]), nil
	}
}

// processBasicInformation is PROCESS_BASIC_INFORMATION (64-bit layout).
type processBasicInformation struct {
	ExitStatus                   int32
	_                            uint32
	PebBaseAddress               uintptr
	AffinityMask                 uintptr
	BasePriority                 int32
	_                            uint32
	UniqueProcessID              uintptr
	InheritedFromUniqueProcessID uintptr
}

// windowsCommandLine reads the target's command line through its PEB:
// ProcessBasicInformation gives the PEB, whose ProcessParameters field
// (offset 0x20) points at RTL_USER_PROCESS_PARAMETERS, whose CommandLine
// UNICODE_STRING sits at offset 0x28 on 64-bit Windows. WOW64 (32-bit)
// targets have a different PEB layout and report unknown instead of
// guessing.
func windowsCommandLine(h windows.Handle) ([]string, error) {
	var wow bool
	if err := windows.IsWow64Process(h, &wow); err == nil && wow {
		return nil, errors.New("32-bit process command line is not readable")
	}
	var pbi processBasicInformation
	var retLen uint32
	if err := windows.NtQueryInformationProcess(h, windows.ProcessBasicInformation, unsafe.Pointer(&pbi), uint32(unsafe.Sizeof(pbi)), &retLen); err != nil {
		return nil, err
	}
	if pbi.PebBaseAddress == 0 {
		return nil, errors.New("process has no PEB")
	}
	paramsPtr, err := readWindowsPointer(h, pbi.PebBaseAddress+0x20)
	if err != nil {
		return nil, err
	}
	if paramsPtr == 0 {
		return nil, errors.New("process parameters are missing")
	}
	// UNICODE_STRING at params+0x28: Length u16, MaxLength u16, pad, Buffer ptr.
	rawStr, err := readWindowsBytes(h, paramsPtr+0x28, 16)
	if err != nil {
		return nil, err
	}
	length := binary.LittleEndian.Uint16(rawStr[0:2])
	buffer := uintptr(binary.LittleEndian.Uint64(rawStr[8:16]))
	if length == 0 || buffer == 0 || length > 32*1024 {
		return nil, errors.New("process command line is unavailable")
	}
	b, err := readWindowsBytes(h, buffer, uintptr(length))
	if err != nil {
		return nil, err
	}
	u16 := make([]uint16, len(b)/2)
	for i := range u16 {
		u16[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return parseWindowsCommandLine(windows.UTF16ToString(u16)), nil
}

func readWindowsPointer(h windows.Handle, addr uintptr) (uintptr, error) {
	b, err := readWindowsBytes(h, addr, 8)
	if err != nil {
		return 0, err
	}
	return uintptr(binary.LittleEndian.Uint64(b)), nil
}

func readWindowsBytes(h windows.Handle, addr uintptr, n uintptr) ([]byte, error) {
	buf := make([]byte, n)
	var read uintptr
	if err := windows.ReadProcessMemory(h, addr, &buf[0], n, &read); err != nil {
		return nil, err
	}
	if read != n {
		return nil, fmt.Errorf("short process memory read: %d of %d bytes", read, n)
	}
	return buf, nil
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
