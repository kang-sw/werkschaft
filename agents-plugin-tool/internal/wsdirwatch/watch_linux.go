//go:build linux

package wsdirwatch

import "golang.org/x/sys/unix"

const (
	linuxNamespaceMask = unix.IN_ONLYDIR | unix.IN_DELETE_SELF | unix.IN_MOVE_SELF

	linuxWatchMask = unix.IN_ONLYDIR |
		unix.IN_MODIFY |
		unix.IN_CLOSE_WRITE |
		unix.IN_ATTRIB |
		unix.IN_CREATE |
		unix.IN_DELETE |
		unix.IN_MOVED_FROM |
		unix.IN_MOVED_TO |
		unix.IN_DELETE_SELF |
		unix.IN_MOVE_SELF

	linuxChangeMask = unix.IN_MODIFY |
		unix.IN_CLOSE_WRITE |
		unix.IN_ATTRIB |
		unix.IN_CREATE |
		unix.IN_DELETE |
		unix.IN_MOVED_FROM |
		unix.IN_MOVED_TO

	linuxFailMask = unix.IN_Q_OVERFLOW |
		unix.IN_UNMOUNT |
		unix.IN_DELETE_SELF |
		unix.IN_MOVE_SELF |
		unix.IN_IGNORED
)

func platformStart(dir string, changed func(string), failed func()) (func(), error) {
	return startLinuxDirectory(dir, linuxWatchMask, changed, failed)
}

func platformNamespaceStart(dir string, invalid func()) (func(), error) {
	return startLinuxDirectory(dir, linuxNamespaceMask, nil, invalid)
}

func startLinuxDirectory(dir string, mask uint32, changed func(string), failed func()) (func(), error) {
	return sharedLinuxSubscribe(dir, mask == linuxWatchMask, changed, failed)
}
