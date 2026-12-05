package mcp

import "golang.org/x/sys/unix"

func studioRenameNoReplace(from int, source string, to int, target string) error {
	return unix.RenameatxNp(from, source, to, target, unix.RENAME_EXCL)
}
