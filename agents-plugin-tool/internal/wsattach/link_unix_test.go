//go:build unix

package wsattach

import (
	"os"
	"path/filepath"
	"testing"
)

type unknownLinkInfo struct{ os.FileInfo }

func (unknownLinkInfo) Sys() any { return nil }

func TestSingleLinkUnknownMetadataRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordinary")
	writeTestFile(t, path, []byte("ordinary"))
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if singleLink(f, unknownLinkInfo{info}) {
		t.Fatal("unknown link metadata was accepted as single-link")
	}
}
