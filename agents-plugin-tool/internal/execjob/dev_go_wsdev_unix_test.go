//go:build wsdev && !windows

package execjob

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// devAssertRootRefused checks a refused root: no per-job directory, the
// ws-owned inherited value unset, and exactly one refusal log line naming
// root and reason.
func devAssertRootRefused(t *testing.T, fx *hostedFixture, logs *devLogBuf, root, reason string) {
	t.Helper()
	if fx.h.dev.root != "" || !slices.Contains(fx.h.dev.owned, root) {
		t.Fatalf("dev state root=%q owned=%q", fx.h.dev.root, fx.h.dev.owned)
	}
	if n := logs.count("per-job GOTMPDIR disabled"); n != 1 || logs.count(reason) != 1 || logs.count(root) != 1 {
		t.Fatalf("refusal logged %d times: %q", n, logs.String())
	}
	v, err := fx.launch(context.Background(), nil, HostedLaunch{Environ: devTestEnviron("GOTMPDIR=" + filepath.Join(root, "stale")), Async: true})
	if err != nil {
		t.Fatal(err)
	}
	env := fx.holders.spawnOf(v.HolderID).Env
	if _, tmp := env["GOTMPDIR"]; tmp || env["GOFLAGS"] != "-trimpath" {
		t.Fatalf("refused root launch env=%v", env)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Fatalf("refused root got %d entries", len(entries))
	}
	fx.holders.exit(v.HolderID, 0)
}

// TestDevGoRootPrivate: an accepted root is created 0700 and owned by the
// effective uid.
func TestDevGoRootPrivate(t *testing.T) {
	fx, logs := devOpenLogged(t, t.TempDir())
	info, err := os.Lstat(fx.h.dev.root)
	if err != nil || info.Mode().Perm() != 0o700 || logs.String() != "" {
		t.Fatalf("root %q info=%v err=%v log=%q", fx.h.dev.root, info, err, logs.String())
	}
}

// TestDevGoRootOwnerRefused: a root another uid owns (the deterministic name
// pre-created in a shared /tmp) disables per-job directories.
func TestDevGoRootOwnerRefused(t *testing.T) {
	prev := devRootOwner
	devRootOwner = func(os.FileInfo) (int, bool) { return os.Geteuid() + 1, true }
	t.Cleanup(func() { devRootOwner = prev })
	exitDir := t.TempDir()
	root, _ := devGoTmpRoots(exitDir)
	t.Cleanup(func() { _ = os.Remove(root) })
	fx, logs := devOpenLogged(t, exitDir)
	devAssertRootRefused(t, fx, logs, root, "not the effective uid")
}

// TestDevGoRootModeRefused: a pre-existing root with group or other
// permission bits disables per-job directories and is left as found.
func TestDevGoRootModeRefused(t *testing.T) {
	exitDir := t.TempDir()
	root, _ := devGoTmpRoots(exitDir)
	devMkdir(t, root)
	t.Cleanup(func() { _ = os.Remove(root) })
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	fx, logs := devOpenLogged(t, exitDir)
	devAssertRootRefused(t, fx, logs, root, "group or other access")
	if info, err := os.Lstat(root); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("refused root changed: %v %v", info, err)
	}
}
