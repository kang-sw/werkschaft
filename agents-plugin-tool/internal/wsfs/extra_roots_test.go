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
	// A granted root's own alias resolves before comparison too.
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(extra, alias); err != nil {
		t.Fatal(err)
	}
	f.ExtraWriteRoots = []string{alias}
	if _, err := f.writable(filepath.Join(extra, "new"), nil); err != nil {
		t.Fatal(err)
	}
	p := &extraRootProtection{parent: extra}
	if _, err := f.writable(filepath.Join(alias, "new"), p); err == nil || len(p.calls) != 2 {
		t.Fatalf("resolved protection: %v calls %v", err, p.calls)
	}
}
