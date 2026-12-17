package wsagent

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func crashedEphemeralNamespace(t *testing.T, root string) string {
	t.Helper()
	dir, lease, err := createEphemeralNamespace(root)
	if err != nil {
		t.Fatal(err)
	}
	lease.release() // Simulate process exit, preserving the real marker and lock file.
	if err := os.Mkdir(filepath.Join(dir, "payload"), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// Startup must complete even with an active sibling or a non-regular lock file.
func checkEphemeralStartup(t *testing.T, root string, keep ...string) {
	t.Helper()
	stale := crashedEphemeralNamespace(t, root)
	done := make(chan struct{})
	go func() {
		defer close(done)
		p := NewEphemeralPool(EphemeralPoolOptions{ScratchRoot: root, SweepInterval: -1})
		_ = p.Close()
	}()
	wstestutil.WaitSignal(t, "sibling startup sweep", done)
	assertNotExist(t, stale)
	for _, path := range keep {
		if _, err := os.Lstat(path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEphemeralPoolNamespaceSweep(t *testing.T) {
	root := t.TempDir()
	live := NewEphemeralPool(EphemeralPoolOptions{ScratchRoot: root, SweepInterval: -1})
	defer live.Close()
	cwd, err := live.ensureScratchCwd()
	if err != nil {
		t.Fatal(err)
	}
	keep := []string{cwd}
	for _, prefix := range []string{"ws-ephemeral-cwd-", "ws-ephemeral-state-"} {
		dir, err := os.MkdirTemp(root, prefix+"*")
		if err != nil {
			t.Fatal(err)
		}
		keep = append(keep, dir)
	}
	for _, kind := range []string{"unmarked", "malformed", "mismatched", "replaced-lock"} {
		dir := crashedEphemeralNamespace(t, root)
		marker := filepath.Join(dir, ephemeralNamespaceMarkerName)
		switch kind {
		case "unmarked":
			err = os.Remove(marker)
		case "malformed":
			err = os.WriteFile(marker, []byte("invalid"), 0o600)
		case "mismatched":
			// Keep both file identities valid but change the token in the directory name.
			other := dir[:len(dir)-1] + "0"
			if strings.HasSuffix(dir, "0") {
				other = dir[:len(dir)-1] + "1"
			}
			err = os.Rename(dir, other)
			dir = other
		case "replaced-lock":
			lock := filepath.Join(dir, ephemeralNamespaceLockName)
			if err = os.Rename(lock, lock+".original"); err == nil {
				err = os.WriteFile(lock, nil, 0o600)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		keep = append(keep, filepath.Join(dir, "payload"))
	}
	checkEphemeralStartup(t, root, keep...)
}

func TestEphemeralPoolNamespaceSymlinks(t *testing.T) {
	for _, name := range []string{"namespace", ephemeralNamespaceMarkerName, ephemeralNamespaceLockName} {
		t.Run(name, func(t *testing.T) {
			root, outside := t.TempDir(), t.TempDir()
			dir := crashedEphemeralNamespace(t, root)
			link := dir
			if name != "namespace" {
				link = filepath.Join(dir, name)
			}
			target := filepath.Join(outside, filepath.Base(link))
			if err := os.Rename(link, target); err != nil {
				t.Fatal(err)
			}
			// Following the link would validate the original identities and marker.
			if err := os.Symlink(target, link); err != nil {
				if runtime.GOOS == "windows" {
					t.Skipf("symlink unavailable: %v", err)
				}
				t.Fatal(err)
			}
			checkEphemeralStartup(t, root, link, target, filepath.Join(dir, "payload"))
		})
	}
}
