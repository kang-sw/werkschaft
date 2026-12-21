package wsholdergo

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

func queryProcessIdentity(pid int) (processIdentity, error) {
	p, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if errors.Is(err, unix.ESRCH) || errors.Is(err, unix.ENOENT) {
		return processIdentity{}, os.ErrNotExist
	}
	if err != nil {
		// SysctlKinfoProc reports EIO for an empty result too. Do not treat
		// arbitrary query failure as death: require the kernel's ESRCH proof.
		if errors.Is(unix.Kill(pid, 0), unix.ESRCH) {
			return processIdentity{}, os.ErrNotExist
		}
		return processIdentity{}, err
	}
	if p.Proc.P_stat == 5 {
		return processIdentity{}, os.ErrNotExist
	} // sys/proc.h SZOMB
	t := p.Proc.P_starttime
	return processIdentity{started: time.Unix(int64(t.Sec), int64(t.Usec)*1000).UTC()}, nil
}

// CTL_KERN and KERN_PROCARGS2 (sys/sysctl.h): the sysctl returning a
// process's argc followed by its NUL-separated argv strings.
const (
	ctlKern        = 1
	kernProcArgs2  = 49
	procArgsMaxLen = 64 << 10
)

// processImagePath returns the executable path of pid from its
// KERN_PROCARGS2 argv[0]. The raw SYS_PROC_INFO pidpath flavor rejects
// Go/C callers with EINVAL on current macOS, while this sysctl is the
// same source ps uses. Only an absolute argv[0] is verifiable: a bare
// name cannot be resolved against the target's cwd, so it refuses
// rather than guessing (the caller then hashes the file for the
// content proof; a relative or short name is unverifiable).
func processImagePath(pid int) (string, error) {
	mib := []int32{ctlKern, kernProcArgs2, int32(pid)}
	buf := make([]byte, procArgsMaxLen)
	size := uintptr(len(buf))
	_, _, errno := syscall.RawSyscall6(unix.SYS_SYSCTL, uintptr(unsafe.Pointer(&mib[0])), uintptr(len(mib)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, 0)
	if errno != 0 {
		return "", fmt.Errorf("kern.procargs2 for pid %d: %w", pid, errno)
	}
	if size < 4 {
		return "", fmt.Errorf("kern.procargs2 for pid %d returned no argv", pid)
	}
	if argc := binary.LittleEndian.Uint32(buf[:4]); argc == 0 {
		return "", fmt.Errorf("kern.procargs2 for pid %d returned argc 0", pid)
	}
	rest := buf[4:size]
	end := bytes.IndexByte(rest, 0)
	if end <= 0 {
		return "", fmt.Errorf("kern.procargs2 for pid %d returned an empty argv0", pid)
	}
	path := string(rest[:end])
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("kern.procargs2 for pid %d returned a non-absolute argv0 %q", pid, path)
	}
	return path, nil
}
