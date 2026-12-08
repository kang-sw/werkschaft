//go:build darwin

package wsdirwatch

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDarwinBoundedFileHandlesReturnsUnsupportedError(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	for _, name := range []string{"a.json", "b.json", "c.json"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	prev := maxDarwinFileHandles
	maxDarwinFileHandles = 2
	t.Cleanup(func() { maxDarwinFileHandles = prev })

	stop, err := Start(dir, func(string) {}, func() {})
	if !errors.Is(err, errors.ErrUnsupported) {
		if stop != nil {
			stop()
		}
		t.Fatalf("Start error = %v, want ErrUnsupported", err)
	}
}
