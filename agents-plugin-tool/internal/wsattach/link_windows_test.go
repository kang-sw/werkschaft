//go:build windows

package wsattach

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSingleLinkHandleErrorRequiresSensitiveWalk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ordinary")
	writeTestFile(t, path, []byte("ordinary"))
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if singleLink(f, info) {
		t.Fatal("failed handle query bypassed the scan")
	}
}
