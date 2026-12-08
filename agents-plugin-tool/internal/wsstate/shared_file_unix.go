//go:build !windows

package wsstate

import (
	"os"
	"syscall"
)

func openAppendShared(path string, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, perm)
}
func openReadShared(path string) (*os.File, error) { return os.Open(path) }
func replaceFileOnce(src, dst, _, site string) error {
	countFileIOAt(site)
	return os.Rename(src, dst)
}
func stampInfo(info os.FileInfo, err error) (FileStamp, error) {
	if err != nil {
		return FileStamp{}, err
	}
	s := FileStamp{Size: info.Size(), ModTime: info.ModTime()}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		s.ID = FileID{uint64(st.Dev), uint64(st.Ino)}
	}
	return s, nil
}
func statHandle(f *os.File) (FileStamp, error) { return stampInfo(f.Stat()) }
func statPath(path string) (FileStamp, error)  { return stampInfo(os.Stat(path)) }
