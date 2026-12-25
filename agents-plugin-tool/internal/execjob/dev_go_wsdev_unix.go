//go:build wsdev && !windows

package execjob

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// devRootOwner is an unexported test seam reporting the uid owning the gotmp
// root, so the owner refusal is testable without a second account.
var devRootOwner = func(info os.FileInfo) (int, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}

// devCheckRootOwner refuses a root another user could have pre-created or can
// write into: a shared /tmp lets anyone create the deterministic name first.
func devCheckRootOwner(info os.FileInfo) error {
	uid, ok := devRootOwner(info)
	if !ok {
		return errors.New("owner unknown")
	}
	if euid := os.Geteuid(); uid != euid {
		return fmt.Errorf("owned by uid %d, not the effective uid %d", uid, euid)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		return fmt.Errorf("mode %#o grants group or other access", perm)
	}
	return nil
}
