//go:build unix && !linux

package mcp

import "golang.org/x/sys/unix"

const studioDirectPinnedLink = false

func studioLinkPinned(from int, source string, to int, target string, sourceFD int, direct bool) error {
	return unix.Linkat(from, source, to, target, 0)
}
