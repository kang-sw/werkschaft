package wslockremote

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type syntheticIrregularInfo struct{}

func (syntheticIrregularInfo) Name() string       { return "cloud-dir" }
func (syntheticIrregularInfo) Size() int64        { return 0 }
func (syntheticIrregularInfo) Mode() fs.FileMode  { return fs.ModeIrregular }
func (syntheticIrregularInfo) ModTime() time.Time { return time.Time{} }
func (syntheticIrregularInfo) IsDir() bool        { return false }
func (syntheticIrregularInfo) Sys() any           { return nil }

func TestIsReparsePointBasicAndModeIrregularNotRejected(t *testing.T) {
	dir := t.TempDir()
	reg := filepath.Join(dir, "file.txt")
	putSync(t, dir, "file.txt", "data")

	dirInfo, err := os.Lstat(dir)
	mustSync(t, err)
	if IsReparsePoint(dir, dirInfo) {
		t.Fatal("regular directory misclassified as reparse point")
	}

	regInfo, err := os.Lstat(reg)
	mustSync(t, err)
	if IsReparsePoint(reg, regInfo) {
		t.Fatal("regular file misclassified as reparse point")
	}

	// Synthetic ModeIrregular without FILE_ATTRIBUTE_REPARSE_POINT / ModeSymlink
	// (such as non-surrogate cloud placeholders) must not be blindly treated as a
	// name-surrogate reparse link.
	if IsReparsePoint(dir, syntheticIrregularInfo{}) {
		t.Fatal("non-surrogate ModeIrregular misclassified as reparse point")
	}

	link := filepath.Join(dir, "sym")
	makeSyncLink(t, "file.txt", link)
	linkInfo, err := os.Lstat(link)
	mustSync(t, err)
	if !IsReparsePoint(link, linkInfo) {
		t.Fatal("symlink not detected by IsReparsePoint")
	}
}
