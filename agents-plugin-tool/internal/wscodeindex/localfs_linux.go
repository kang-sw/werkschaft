//go:build linux

package wscodeindex

import (
	"fmt"

	"golang.org/x/sys/unix"
)

func isNetworkFS(dir string) (bool, string, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return false, "", err
	}
	// f_type width varies by architecture; the magic occupies the low 32 bits.
	magic := uint32(st.Type)
	if name, ok := linuxNetworkFSMagics[magic]; ok {
		return true, name, nil
	}
	return false, fmt.Sprintf("0x%x", magic), nil
}
