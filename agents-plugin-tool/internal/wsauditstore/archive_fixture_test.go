package wsauditstore

import (
	"os"
	"path/filepath"
	"testing"
)

// Every audit fixture keeps both sibling roots inside the testing temp parent.
// Keep this call the same width as t.TempDir() for oversized legacy test files.
func tempRoot(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "audit")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	return root
}
