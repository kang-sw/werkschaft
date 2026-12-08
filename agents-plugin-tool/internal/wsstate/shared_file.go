package wsstate

import (
	"io"
	"os"
	"time"
)

// FileID is a file's identity: volume/device and file index/inode. Zero is unknown.
type FileID struct{ Volume, Index uint64 }

// FileStamp is the identity, size and modification time from one probe.
type FileStamp struct {
	ID      FileID
	Size    int64
	ModTime time.Time
}

// OpenAppendShared opens with create/append/write access and shares delete on Windows.
func OpenAppendShared(path string, perm os.FileMode) (*os.File, error) {
	countFileIO("open_file")
	return openAppendShared(path, perm)
}

// OpenReadShared opens read-only and shares read/write/delete on Windows.
func OpenReadShared(path string) (*os.File, error) {
	countFileIO("open")
	return openReadShared(path)
}

// ReadFileShared reads through one share-delete open, without retries or sleeps.
func ReadFileShared(path string) ([]byte, error) {
	countFileIO("read_file")
	f, err := openReadShared(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// ReplaceFileOnce replaces dst with src without retries or sleeps. Windows falls
// back to one MoveFileEx attempt only when POSIX rename is unsupported.
func ReplaceFileOnce(src, dst string) error {
	return replaceFileOnce(src, dst, fileIOSite(2, "open_file"), fileIOSite(2, "atomic_replace"))
}

// StatHandle returns an open handle's identity, size and modification time.
func StatHandle(f *os.File) (FileStamp, error) {
	countFileIO("stat")
	return statHandle(f)
}

// StatPath probes path with one counted stat and no lazy identity opens.
func StatPath(path string) (FileStamp, error) {
	countFileIO("stat")
	return statPath(path)
}

// SameFileAsPath compares handle and path identities. A missing path is false.
// Only the path side counts as a stat at the caller's site.
func SameFileAsPath(f *os.File, path string) (bool, error) {
	countFileIO("stat")
	a, err := statHandle(f)
	if err != nil {
		return false, err
	}
	b, err := statPath(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return a.ID != (FileID{}) && a.ID == b.ID, nil
}
