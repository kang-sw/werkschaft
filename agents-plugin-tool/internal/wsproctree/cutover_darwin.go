//go:build darwin

package wsproctree

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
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
		if isPythonImageName(p.Image) || matchCutoverImageName(p.Image) {
			fillDarwinArgv(&p)
		}
		out = append(out, p)
	}
	return out, nil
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

// darwinProcInfo converts one kinfo_proc. P_comm is truncated at 16
// bytes, which is exactly "ws-mcp-dashboard"; staged builds truncate
// to the same base and still match. PPID is e_ppid (current parent),
// so a reparented process reports its new parent here.
func darwinProcInfo(kp *unix.KinfoProc) ProcInfo {
	comm := kp.Proc.P_comm
	name := ""
	if idx := bytes.IndexByte(comm[:], 0); idx >= 0 {
		name = string(comm[:idx])
	} else {
		name = string(comm[:])
	}
	t := kp.Proc.P_starttime
	birthTime := time.Unix(int64(t.Sec), int64(t.Usec)*1000).UTC()
	return ProcInfo{
		PID:       int(kp.Proc.P_pid),
		PPID:      int(kp.Eproc.Ppid),
		Image:     name,
		UID:       fmt.Sprintf("uid:%d", kp.Eproc.Ucred.Uid),
		Birth:     fmt.Sprintf("%d.%06d", t.Sec, t.Usec),
		BirthTime: birthTime,
		Zombie:    kp.Proc.P_stat == 5, // SZOMB
	}
}

// fillDarwinArgv reads KERN_PROCARGS2 for one process (argc followed by
// NUL-separated argv strings). Failure leaves CmdlineKnown false.
func fillDarwinArgv(p *ProcInfo) {
	argv, err := darwinProcArgs(p.PID)
	if err != nil {
		return
	}
	p.Cmdline = argv
	p.CmdlineKnown = true
	if len(argv) > 0 && len(argv[0]) > 0 && argv[0][0] == '/' {
		p.ImagePath = argv[0]
	}
}

const (
	ctlKernDarwin  = 1
	kernProcArgs2  = 49
	procArgsMaxLen = 64 << 10
)

func darwinProcArgs(pid int) ([]string, error) {
	mib := []int32{ctlKernDarwin, kernProcArgs2, int32(pid)}
	buf := make([]byte, procArgsMaxLen)
	size := uintptr(len(buf))
	_, _, errno := syscall.RawSyscall6(unix.SYS_SYSCTL, uintptr(unsafe.Pointer(&mib[0])), uintptr(len(mib)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, 0)
	if errno != 0 {
		return nil, fmt.Errorf("kern.procargs2 for pid %d: %w", pid, errno)
	}
	return parseKernProcArgs2(buf[:size])
}

// parseKernProcArgs2 decodes a KERN_PROCARGS2 buffer: a native-int argc
// followed by argc+1 NUL-terminated strings (argv plus padding).
func parseKernProcArgs2(buf []byte) ([]string, error) {
	if len(buf) < 4 {
		return nil, errors.New("kern.procargs2 returned no argv")
	}
	argc := binary.LittleEndian.Uint32(buf[:4])
	if argc == 0 {
		return nil, errors.New("kern.procargs2 returned argc 0")
	}
	rest := buf[4:]
	var out []string
	for i := uint32(0); i < argc && len(rest) > 0; i++ {
		end := bytes.IndexByte(rest, 0)
		if end < 0 {
			break
		}
		out = append(out, string(rest[:end]))
		rest = rest[end+1:]
	}
	if len(out) == 0 {
		return nil, errors.New("kern.procargs2 returned an empty argv")
	}
	return out, nil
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
