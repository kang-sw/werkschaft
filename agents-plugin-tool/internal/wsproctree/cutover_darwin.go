//go:build darwin

package wsproctree

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

type darwinCutoverBackend struct{}

func newProductionCutoverBackend() CutoverBackend { return darwinCutoverBackend{} }

func (darwinCutoverBackend) SelfPID() int { return os.Getpid() }

func (darwinCutoverBackend) CurrentUser(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return fmt.Sprintf("uid:%d", unix.Geteuid()), nil
}

func (darwinCutoverBackend) List(ctx context.Context) ([]ProcInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	kps, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	out := make([]ProcInfo, 0, len(kps))
	for i := range kps {
		p := darwinProcInfo(&kps[i])
		// Fetch procargs for Python and family-shaped comm values,
		// including truncated forms, so the actual executable path
		// can replace the truncated comm before classification.
		if isPythonImageName(p.Image) || darwinFamilyShapedComm(p.Image) {
			fillDarwinArgv(&p)
		}
		out = append(out, p)
	}
	return out, nil
}

// darwinFamilyShapedComm reports a comm that may name a ws-mcp family
// executable. Every family name shares the "ws-mcp" prefix, and the
// 16-byte P_comm truncates a staged starter ws-mcp-<16 hex> to
// ws-mcp-<9 hex>, which neither the canonical nor the Linux 15-byte
// truncation matcher recognizes; without procargs such a row keeps an
// unverified truncated image and blocks the census instead of being
// proven (or excluded) from its real executable path.
func darwinFamilyShapedComm(image string) bool {
	return matchCutoverImageName(image) || isTruncatedCutoverImageName(image) ||
		strings.HasPrefix(strings.ToLower(strings.TrimSpace(image)), "ws-mcp")
}

func (darwinCutoverBackend) Inspect(ctx context.Context, pid int) (ProcInfo, bool, error) {
	if err := ctx.Err(); err != nil {
		return ProcInfo{}, false, err
	}
	if pid <= 0 {
		return ProcInfo{}, false, nil
	}
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		if errors.Is(err, unix.ESRCH) || errors.Is(err, unix.ENOENT) {
			return ProcInfo{}, false, nil
		}
		if errors.Is(unix.Kill(pid, 0), unix.ESRCH) {
			return ProcInfo{}, false, nil
		}
		return ProcInfo{}, false, err
	}
	p := darwinProcInfo(kp)
	if p.Zombie {
		return ProcInfo{}, false, nil
	}
	fillDarwinArgv(&p)
	return p, true, nil
}

// darwinProcInfo converts one kinfo_proc. P_comm is a [17]byte field
// holding at most 16 chars plus a NUL, which is exactly
// "ws-mcp-dashboard"; staged builds truncate to the same base and
// still match. A decoded 16-char comm could equally be the
// truncation of a longer lookalike name (for example
// ws-mcp-dashboard-extra), so it is flagged
// ImageTruncatedUnverified until a verified executable path
// replaces it. PPID is e_ppid (current parent), so a reparented
// process reports its new parent here.
func darwinProcInfo(kp *unix.KinfoProc) ProcInfo {
	comm := kp.Proc.P_comm
	name, truncated := darwinCommImage(comm[:])
	t := kp.Proc.P_starttime
	birthTime := time.Unix(int64(t.Sec), int64(t.Usec)*1000).UTC()
	return ProcInfo{
		PID:                      int(kp.Proc.P_pid),
		PPID:                     int(kp.Eproc.Ppid),
		Image:                    name,
		UID:                      fmt.Sprintf("uid:%d", kp.Eproc.Ucred.Uid),
		Birth:                    fmt.Sprintf("%d.%06d", t.Sec, t.Usec),
		BirthTime:                birthTime,
		Zombie:                   kp.Proc.P_stat == 5, // SZOMB
		ImageTruncatedUnverified: truncated,
	}
}

// darwinCommImage decodes a fixed-size P_comm field. The second
// result reports whether the decoded name may be a truncation of a
// longer actual name: P_comm is [17]byte (16 chars + NUL), so any
// decoded name of at least 16 chars — including the exactly-16
// NUL-terminated form — filled the comm capacity and is ambiguous,
// while a shorter name is exact. Such an image is unverified until
// a trustworthy executable path replaces it.
func darwinCommImage(comm []byte) (string, bool) {
	if idx := bytes.IndexByte(comm, 0); idx >= 0 {
		name := string(comm[:idx])
		return name, len(name) >= 16
	}
	return string(comm), len(comm) >= 16
}

// fillDarwinArgv reads KERN_PROCARGS2 for one process. On success it
// records argv and prefers the kernel-reported actual executable
// path over the 16-byte truncated comm: the executable identity
// (ImagePath and its basename) comes from that path, so a longer
// lookalike name sharing the truncated comm prefix (for example
// ws-mcp-dashboard-extra) is never mistaken for the canonical
// truncated name. A read failure on a Python image leaves a
// strictly non-authorizing denied hint instead of silent exclusion,
// and any failure on a buffer-filling comm leaves the truncated
// image unverified (blocked in the core, never authorized).
func fillDarwinArgv(p *ProcInfo) {
	execPath, argv, err := darwinProcArgs(p.PID)
	if err != nil {
		applyDarwinProcArgsFailure(p)
		return
	}
	applyDarwinProcArgs(p, execPath, argv)
}

// applyDarwinProcArgsFailure records a failed KERN_PROCARGS2 read.
// A Python image gets the non-authorizing denied hint; a
// buffer-filling (16-byte) image is marked truncated-unverified so
// the core blocks it instead of authorizing the possible longer
// lookalike name. Without a verified executable path this never
// clears on listing, targeted recheck, or signal paths.
func applyDarwinProcArgsFailure(p *ProcInfo) {
	if osPythonImage(*p) {
		p.CmdlineAccessDenied = true
	}
	if len(p.Image) >= 16 {
		p.ImageTruncatedUnverified = true
	}
}

// applyDarwinProcArgs records a parsed KERN_PROCARGS2 result on p,
// preferring the actual executable path over the truncated comm.
// Only the kernel-reported executable path establishes identity:
// argv[0] never substitutes for it, so an empty execPath leaves a
// truncated comm unverified (the core blocks it) even when argv[0]
// claims a canonical or lookalike path. A nonempty execPath with a
// basename replaces the image and clears the unverified flag.
func applyDarwinProcArgs(p *ProcInfo, execPath string, argv []string) {
	p.Cmdline = argv
	p.CmdlineKnown = true
	if execPath == "" {
		if len(p.Image) >= 16 {
			p.ImageTruncatedUnverified = true
		}
		return
	}
	p.ImagePath = execPath
	if base := baseName(execPath); base != "" {
		p.Image = base
		p.ImageTruncatedUnverified = false
	}
}

const (
	ctlKernDarwin  = 1
	kernProcArgs2  = 49
	procArgsMaxLen = 64 << 10
)

func darwinProcArgs(pid int) (string, []string, error) {
	mib := []int32{ctlKernDarwin, kernProcArgs2, int32(pid)}
	buf := make([]byte, procArgsMaxLen)
	size := uintptr(len(buf))
	_, _, errno := syscall.RawSyscall6(unix.SYS_SYSCTL, uintptr(unsafe.Pointer(&mib[0])), uintptr(len(mib)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, 0)
	if errno != 0 {
		return "", nil, fmt.Errorf("kern.procargs2 for pid %d: %w", pid, errno)
	}
	return parseKernProcArgs2(buf[:size])
}

// parseKernProcArgs2 decodes a KERN_PROCARGS2 buffer exactly:
// a native-int argc, then the executable path as a NUL-terminated
// string, then a run of NUL padding bytes, then exactly argc
// NUL-terminated argv strings. The padding run is skipped whole
// (never counted as empty argv elements), and a buffer that ends
// before argc complete strings is an error, never a partial argv.
func parseKernProcArgs2(buf []byte) (string, []string, error) {
	if len(buf) < 4 {
		return "", nil, errors.New("kern.procargs2 returned no argv")
	}
	argc := binary.LittleEndian.Uint32(buf[:4])
	if argc == 0 {
		return "", nil, errors.New("kern.procargs2 returned argc 0")
	}
	rest := buf[4:]
	end := bytes.IndexByte(rest, 0)
	if end < 0 {
		return "", nil, errors.New("kern.procargs2 executable path is unterminated")
	}
	execPath := string(rest[:end])
	rest = rest[end+1:]
	// Skip the alignment padding run after the executable path.
	for len(rest) > 0 && rest[0] == 0 {
		rest = rest[1:]
	}
	if uint64(argc) > uint64(len(rest)) {
		return "", nil, errors.New("kern.procargs2 argv is truncated")
	}
	out := make([]string, 0, argc)
	for i := uint32(0); i < argc; i++ {
		end := bytes.IndexByte(rest, 0)
		if end < 0 {
			return "", nil, errors.New("kern.procargs2 argv is truncated")
		}
		out = append(out, string(rest[:end]))
		rest = rest[end+1:]
	}
	if len(out) == 0 {
		return "", nil, errors.New("kern.procargs2 returned an empty argv")
	}
	return execPath, out, nil
}

func (darwinCutoverBackend) Terminate(ctx context.Context, p ProcInfo, force bool) error {
	return terminateCutoverPosix(ctx, p, force, verifyDarwinProcess)
}

// verifyDarwinProcess re-reads one process and proves it is still the
// expected incarnation owned by the expected user. gone=true means the
// PID no longer names a live process.
func verifyDarwinProcess(pid int, expectBirth, expectUID string) (gone bool, err error) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		if errors.Is(err, unix.ESRCH) || errors.Is(err, unix.ENOENT) || errors.Is(unix.Kill(pid, 0), unix.ESRCH) {
			return true, nil
		}
		return false, err
	}
	p := darwinProcInfo(kp)
	if p.Zombie {
		return true, nil
	}
	if expectBirth == "" {
		return false, fmt.Errorf("pid %d birth proof is missing", pid)
	}
	if p.Birth != expectBirth {
		return true, nil // reused: the expected incarnation is gone
	}
	if expectUID == "" || p.UID != expectUID {
		return false, fmt.Errorf("pid %d owner %q is not proven same-user %q", pid, p.UID, expectUID)
	}
	return false, nil
}
