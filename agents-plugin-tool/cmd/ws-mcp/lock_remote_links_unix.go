//go:build !windows

package main

import (
	"os"
	"path/filepath"
)

func createRemoteLink(linkPath, target string) error { return os.Symlink(target, linkPath) }
func readRemoteLink(linkPath string, info os.FileInfo) (string, bool, error) {
	if info.Mode()&os.ModeSymlink == 0 {
		return "", false, nil
	}
	target, err := os.Readlink(linkPath)
	return target, true, err
}
func sameRemoteLinkTarget(existing, want string) bool {
	return filepath.Clean(existing) == filepath.Clean(want)
}
