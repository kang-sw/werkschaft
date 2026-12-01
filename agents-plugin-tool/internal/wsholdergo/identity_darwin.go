package wsholdergo

import (
	"errors"
	"golang.org/x/sys/unix"
	"os"
	"time"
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
