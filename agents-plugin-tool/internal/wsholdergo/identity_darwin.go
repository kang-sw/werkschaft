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
		return processIdentity{}, err
	}
	t := p.Proc.P_starttime
	return processIdentity{started: time.Unix(int64(t.Sec), int64(t.Usec)*1000).UTC()}, nil
}
