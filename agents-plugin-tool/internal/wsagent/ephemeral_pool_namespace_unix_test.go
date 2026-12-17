//go:build !windows

package wsagent

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestEphemeralPoolNamespaceFIFO(t *testing.T) {
	for _, name := range []string{ephemeralNamespaceLockName, ephemeralNamespaceMarkerName} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			dir := crashedEphemeralNamespace(t, root)
			path := filepath.Join(dir, name)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := unix.Mkfifo(path, 0o600); err != nil {
				t.Fatal(err)
			}
			checkEphemeralStartup(t, root, path, filepath.Join(dir, "payload"))
		})
	}
}
