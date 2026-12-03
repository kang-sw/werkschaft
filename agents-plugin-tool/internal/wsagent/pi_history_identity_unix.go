//go:build !windows

package wsagent

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func retiredPiFileIdentity(_ string, info os.FileInfo) (string, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat == nil {
		return "", errors.New("retired Pi file has no identity")
	}
	// The archive's hard link holds the old inode, so a replaced source cannot
	// reuse it while that complete archive exists.
	return fmt.Sprintf("ino:%d:%d", uint64(stat.Dev), uint64(stat.Ino)), nil
}
