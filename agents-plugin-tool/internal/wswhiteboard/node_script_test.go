package wswhiteboard

import (
	"os"
	"path/filepath"
	"testing"
)

// File-backed CommonJS avoids the Windows process command-line size limit.
func nodeTestScript(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "script.cjs")
	if err := os.WriteFile(path, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
