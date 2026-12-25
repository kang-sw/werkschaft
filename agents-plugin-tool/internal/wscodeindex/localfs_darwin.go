//go:build darwin

package wscodeindex

import (
	"bytes"

	"golang.org/x/sys/unix"
)

func isNetworkFS(dir string) (bool, string, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return false, "", err
	}
	name := string(bytes.TrimRight(st.Fstypename[:], "\x00"))
	if st.Flags&unix.MNT_LOCAL == 0 || darwinNetworkFSNames[name] {
		return true, name, nil
	}
	return false, name, nil
}
