package wsfs

import (
	"context"
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"os"
	"path/filepath"
	"testing"
)

func TestOutsideTargetClassification(t *testing.T) {
	root, extra, cache, out := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	scratch := filepath.Join(cache, "scratch", "own")
	f := Files{Root: root, Authority: AuthorityWorkdirWrite, ExtraWriteRoots: []string{extra}, ScratchBase: cache, ScratchWriteRoot: scratch}
	for _, p := range []string{filepath.Join(root, "x"), filepath.Join(extra, "x"), filepath.Join(scratch, "x")} {
		if _, c, e := f.ClassifyWrite(p); c != WriteTargetInBoundary || e != nil {
			t.Fatalf("%s: %v %v", p, c, e)
		}
	}
	f.Cwd = root
	for _, p := range []string{"x", filepath.Join(root, "x"), filepath.Join(extra, "x"), filepath.Join(scratch, "x")} {
		if !f.LexicallyInBoundary(p) {
			t.Fatalf("lexical %s", p)
		}
	}
	for _, p := range []string{filepath.Join(out, "x"), scratch, filepath.Join(root, "..", "x"), ""} {
		if f.LexicallyInBoundary(p) {
			t.Fatalf("lexical %s", p)
		}
	}
	// A worktree link out of the roots passes the lexical check, so a caller
	// skipping the classifier offers no approval, and the mutation refuses it.
	escape := filepath.Join(root, "escape")
	if err := os.Symlink(out, escape); err != nil {
		t.Fatal(err)
	}
	if !f.LexicallyInBoundary(filepath.Join(escape, "x")) {
		t.Fatal("lexical link")
	}
	if _, err := f.writable(filepath.Join(escape, "x"), nil); err == nil {
		t.Fatal("link escape admitted")
	}
	p := filepath.Join(out, "x")
	target, c, e := f.ClassifyWrite(p)
	_, writeErr := f.writable(p, nil)
	if target != p || c != WriteTargetOutside || e == nil || writeErr.Error() != e.Error() {
		t.Fatalf("%s %v %v %v", target, c, e, writeErr)
	}
	git := filepath.Join(out, ".git")
	if err := os.Mkdir(git, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(out, "link")
	if err := os.Symlink(git, link); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(out, "dangling")
	if err := os.Symlink(filepath.Join(out, "missing"), dangling); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(git, "config"), filepath.Join(link, "config"), dangling} {
		if _, c, e := f.ClassifyWrite(p); c != WriteTargetDenied || e == nil {
			t.Fatalf("hard guard %s: %v %v", p, c, e)
		}
	}
	f.Protection = func() FileProtection { return &extraRootProtection{parent: out} }
	if _, c, e := f.ClassifyWrite(p); c != WriteTargetDenied || e == nil {
		t.Fatal(c, e)
	}
	f.Protection = nil
	f.Authority = AuthorityReadOnly
	if _, c, e := f.ClassifyWrite(p); c != WriteTargetDenied || e == nil {
		t.Fatal(c, e)
	}
	f.Authority = AuthorityFull
	if _, c, e := f.ClassifyWrite(p); c != WriteTargetInBoundary || e != nil {
		t.Fatal(c, e)
	}
}

func TestOutsideTargetExactMutation(t *testing.T) {
	for _, tool := range []string{"write", "edit"} {
		t.Run(tool, func(t *testing.T) {
			root, out := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
			target := filepath.Join(out, "file")
			f := Files{Root: root, Authority: AuthorityWorkdirWrite, ApprovedOutsideTarget: target}
			mutate := func(p string) error {
				raw, _ := json.Marshal(map[string]any{"path": p, "content": "new", "edits": []map[string]string{{"oldText": "old", "newText": "new"}}})
				var err error
				if tool == "edit" {
					_, err = f.Edit(context.Background(), raw)
				} else {
					_, err = f.Write(context.Background(), raw)
				}
				return err
			}
			if err := os.WriteFile(target, []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := mutate(target); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(target)
			if err != nil || string(data) != "new" {
				t.Fatal(string(data), err)
			}
			for _, p := range []string{filepath.Join(out, "sibling"), out, filepath.Join(target, "child")} {
				if err := mutate(p); err == nil {
					t.Fatalf("admitted %s", p)
				}
			}
			git := filepath.Join(out, ".git", "config")
			f.ApprovedOutsideTarget = git
			if err := mutate(git); err == nil {
				t.Fatal("git allowed")
			}
			f.ApprovedOutsideTarget = target
			f.Authority = AuthorityReadOnly
			if err := mutate(target); err == nil {
				t.Fatal("read only allowed")
			}
			f.Authority = AuthorityFull
			if err := mutate(filepath.Join(out, "sibling")); tool == "write" && err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestOutsideTargetParentSwap(t *testing.T) {
	root, out, other := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	parent := filepath.Join(out, "parent")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(parent, "file")
	f := Files{Root: root, Authority: AuthorityWorkdirWrite}
	approved, class, err := f.ClassifyWrite(target)
	if class != WriteTargetOutside || err == nil {
		t.Fatal(class, err)
	}
	f.ApprovedOutsideTarget = approved
	if err := os.Rename(parent, parent+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, parent); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]string{"path": target, "content": "forbidden"})
	if _, err := f.Write(context.Background(), raw); err == nil {
		t.Fatal("swapped target allowed")
	}
	if _, err := os.Stat(filepath.Join(other, "file")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
