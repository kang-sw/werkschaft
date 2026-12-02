package wsholdergo

import (
	"fmt"
	"syscall"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func reapPTYDescendant(t *testing.T, pid int) func() {
	return func() {
		wstestutil.Wait(t, "PTY descendant dead", func() (bool, string) {
			err := syscall.Kill(pid, 0)
			return err == syscall.ESRCH, fmt.Sprintf("pid=%d probe=%v", pid, err)
		})
	}
}
