//go:build windows

package wsstate

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsSharedAppendReplace(t *testing.T) { TestSharedAppendReplace(t) }

func TestWindowsSharedReadReplace(t *testing.T) {
	for _, shared := range []bool{true, false} {
		t.Run(map[bool]string{true: "shared", false: "plain"}[shared], func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, "src")
			dst := filepath.Join(dir, "dst")
			for _, p := range []string{src, dst} {
				if err := os.WriteFile(p, []byte("data"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var f *os.File
			var err error
			if shared {
				f, err = OpenReadShared(dst)
			} else {
				f, err = os.Open(dst)
			}
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			before := FileIOCounters()
			err = ReplaceFileOnce(src, dst)
			if shared && err != nil {
				t.Fatal(err)
			}
			if !shared && !isTransientReplaceError(err) {
				t.Fatalf("expected sharing/access error, got %v", err)
			}
			sharedCheckCounts(t, before, "atomic_replace", 1)
		})
	}
}
