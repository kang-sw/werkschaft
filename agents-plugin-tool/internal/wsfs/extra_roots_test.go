package wsfs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type extraRootProtection struct {
	parent string
	calls  []string
}

func (p *extraRootProtection) CheckPath(path string) error {
	p.calls = append(p.calls, path)
	if within(p.parent, path) {
		return errors.New("protected parent")
	}
	return nil
}
func (p *extraRootProtection) CheckOpened(*os.File, os.FileInfo) error { return nil }

func TestExtraWriteRoots(t *testing.T) {
	root, extra, outside := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	f := &Files{Root: root, Authority: AuthorityWorkdirWrite, ExtraWriteRoots: []string{extra}}
	target := filepath.Join(extra, "new")
	if got, err := f.writable(target, nil); err != nil || got != target {
		t.Fatalf("grant: %q %v", got, err)
	}
	if _, err := f.writable(filepath.Join(outside, "new"), nil); err == nil {
		t.Fatal("outside admitted")
	}
	p := &extraRootProtection{parent: extra}
	if _, err := f.writable(target, p); err == nil || len(p.calls) != 1 {
		t.Fatalf("protected parent: %v calls %v", err, p.calls)
	}
	f.Authority = AuthorityReadOnly
	if _, err := f.writable(target, nil); err == nil {
		t.Fatal("read-only admitted")
	}
	f.Authority = AuthorityFull
	if _, err := f.writable(filepath.Join(outside, "new"), nil); err != nil {
		t.Fatal(err)
	}
}

func TestExtraWriteRootsSymlinks(t *testing.T) {
	root, extra, outside := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	link := filepath.Join(extra, "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip(err)
	}
	f := &Files{Root: root, Authority: AuthorityWorkdirWrite, ExtraWriteRoots: []string{extra}}
	if _, err := f.writable(filepath.Join(link, "new"), nil); err == nil {
		t.Fatal("symlink escape admitted")
	}
	// A target reached through an alias is judged where it resolves, and the
	// protection sees both spellings.
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(extra, alias); err != nil {
		t.Fatal(err)
	}
	if got, err := f.writable(filepath.Join(alias, "new"), nil); err != nil || got != filepath.Join(extra, "new") {
		t.Fatalf("alias target: %q %v", got, err)
	}
	p := &extraRootProtection{parent: extra}
	if _, err := f.writable(filepath.Join(alias, "new"), p); err == nil || len(p.calls) != 2 {
		t.Fatalf("resolved protection: %v calls %v", err, p.calls)
	}
	// The stored root is the canonical boundary: a root that is itself an
	// alias is not re-resolved to wherever it points now.
	f.ExtraWriteRoots = []string{alias}
	if _, err := f.writable(filepath.Join(extra, "new"), nil); err == nil {
		t.Fatal("non-canonical stored root re-resolved")
	}
}

func TestExtraWriteRootsReplacedRoot(t *testing.T) {
	root, parent, outside := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	granted := filepath.Join(parent, "granted")
	if err := os.Mkdir(granted, 0o755); err != nil {
		t.Fatal(err)
	}
	f := &Files{Root: root, Authority: AuthorityWorkdirWrite, ExtraWriteRoots: []string{granted}}
	if _, err := f.writable(filepath.Join(granted, "new"), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(granted); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, granted); err != nil {
		t.Skip(err)
	}
	if got, err := f.writable(filepath.Join(granted, "new"), nil); err == nil {
		t.Fatalf("replaced granted root moved the boundary to %q", got)
	}
}
