package mcp

import (
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
)

const studioDirectPinnedLink = true

func studioLinkPinned(from int, source string, to int, target string, sourceFD int, direct bool) error {
	// /proc/self/fd binds linkat to the already checked inode without requiring
	// CAP_DAC_READ_SEARCH (unlike AT_EMPTY_PATH). Fall back only when procfs is
	// unavailable; callers validate every published link against the source FD.
	err := unix.Linkat(unix.AT_FDCWD, fmt.Sprintf("/proc/self/fd/%d", sourceFD), to, target, unix.AT_SYMLINK_FOLLOW)
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) {
		if direct {
			return unix.ENOSYS
		}
		return unix.Linkat(from, source, to, target, 0)
	}
	return err
}
