package wsstate

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestDirStampMetadataParity(t *testing.T) {
	dir := t.TempDir()
	a, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	stamp := DirStampOf(a)
	if stamp.Identity == "" || MatchDirStamp(stamp, b) != SameDirMetadata(a, b) {
		t.Fatal("same directory stamp lost identity")
	}
	other, err := os.Stat(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if MatchDirStamp(stamp, other) != SameDirMetadata(a, other) {
		t.Fatal("other directory stamp diverged from SameDirMetadata")
	}
	// On Windows, two directories created within the same system clock tick
	// share identical Win32FileAttributeData (CreationTime and LastWriteTime);
	// Windows CreationTime discrimination is tested deterministically in
	// dir_stamp_windows_test.go. Non-Windows always distinguishes by dev/ino.
	if runtime.GOOS != "windows" && MatchDirStamp(stamp, other) {
		t.Fatal("distinct directory matched")
	}
	if MatchDirStamp(DirStamp{}, a) || MatchDirStamp(stamp, nil) {
		t.Fatal("invalid identity matched")
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(dir, old, old); err != nil {
		t.Fatal(err)
	}
	c, _ := os.Stat(dir)
	if MatchDirStamp(stamp, c) || SameDirMetadata(a, c) {
		t.Fatal("mtime change matched")
	}
	path := filepath.Join(dir, "file")
	if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	file, _ := os.Stat(path)
	if DirStampOf(file) != (DirStamp{}) {
		t.Fatal("regular file accepted")
	}
}
