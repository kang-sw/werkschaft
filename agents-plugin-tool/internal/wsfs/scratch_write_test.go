package wsfs

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func scratchFixture(t *testing.T, level Authority) (*Files, ScratchBinding) {
	t.Helper()
	b := ScratchBinding{CacheRoot: wstestutil.CanonicalTempDir(t), RootReplyID: "rootaaa", ReplyID: "childbbb"}
	root := wstestutil.CanonicalTempDir(t)
	return &Files{Root: root, Cwd: root, Authority: level, ScratchBase: b.CacheRoot, ScratchWriteRoot: b.WriteRoot(level)}, b
}
func scratchWrite(f *Files, path, content string) error {
	raw, _ := json.Marshal(map[string]string{"path": path, "content": content})
	_, err := f.Write(context.Background(), raw)
	return err
}

func TestScratchReadOnlyHardLinks(t *testing.T) {
	for _, sibling := range []bool{false, true} {
		for _, edit := range []bool{false, true} {
			t.Run(fmt.Sprintf("sibling=%v/edit=%v", sibling, edit), func(t *testing.T) {
				f, b := scratchFixture(t, AuthorityReadOnly)
				outside := filepath.Join(f.Root, "original")
				if sibling {
					outside = filepath.Join(b.SessionDir(), "agents", "other", "original")
				}
				if err := os.MkdirAll(filepath.Dir(outside), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(b.ChildDir(), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(outside, []byte("original"), 0600); err != nil {
					t.Fatal(err)
				}
				target := filepath.Join(b.ChildDir(), "linked")
				if err := os.Link(outside, target); err != nil {
					t.Skipf("hard link unsupported: %v", err)
				}
				if edit {
					if err := scratchEdit(f, target, "original", "changed"); err != nil {
						t.Fatal(err)
					}
				} else {
					if err := scratchWrite(f, target, "changed"); err != nil {
						t.Fatal(err)
					}
				}
				if data, err := os.ReadFile(outside); err != nil || string(data) != "original" {
					t.Fatalf("outside changed: %q %v", data, err)
				}
			})
		}
	}
}

func TestScratchNoReadOnlyWrites(t *testing.T) {
	b := ScratchBinding{CacheRoot: wstestutil.CanonicalTempDir(t), RootReplyID: "root", ReplyID: "child", NoReadOnlyWrites: true}
	if b.WriteRoot(AuthorityReadOnly) != "" {
		t.Fatal("read-only writes admitted")
	}
	for _, level := range []Authority{AuthorityWorkdirWrite, AuthorityFull} {
		if b.WriteRoot(level) != b.SessionDir() {
			t.Fatal("write authority lost")
		}
	}
}
func scratchEdit(f *Files, path, old, newText string) error {
	raw, _ := json.Marshal(map[string]any{"path": path, "edits": []map[string]string{{"oldText": old, "newText": newText}}})
	_, err := f.Edit(context.Background(), raw)
	return err
}
func TestScratchReadOnlyLazyWritesAndDeltas(t *testing.T) {
	f, _ := scratchFixture(t, AuthorityReadOnly)
	if _, err := os.Stat(f.ScratchWriteRoot); !os.IsNotExist(err) {
		t.Fatalf("boundary already exists: %v", err)
	}
	path := filepath.Join(f.ScratchWriteRoot, "sub", "dir", "file")
	var deltas []int64
	f.Written = func(target string, delta int64) {
		if target != path {
			t.Errorf("target %s", target)
		}
		deltas = append(deltas, delta)
	}
	for _, content := range []string{"abc", "abcdef", "a"} {
		if err := scratchWrite(f, path, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := scratchEdit(f, path, "a", "xyz"); err != nil {
		t.Fatal(err)
	}
	if err := scratchWrite(f, filepath.Join(f.Root, "refused"), "x"); err == nil {
		t.Fatal("repo write admitted")
	}
	if !reflect.DeepEqual(deltas, []int64{3, 3, -5, 2}) {
		t.Fatalf("deltas %v", deltas)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "xyz" {
		t.Fatalf("content %q: %v", data, err)
	}
}
func TestScratchReadOnlyRefusals(t *testing.T) {
	for _, kind := range []string{"none", "repo", "session", "sibling", "traversal", "boundary", "invalid", "relativebase", "relativeboundary", "equalbase", "git"} {
		t.Run(kind, func(t *testing.T) {
			f, b := scratchFixture(t, AuthorityReadOnly)
			target := filepath.Join(f.ScratchWriteRoot, "x")
			switch kind {
			case "none":
				f.ScratchWriteRoot = ""
			case "repo":
				target = filepath.Join(f.Root, "x")
			case "session":
				target = filepath.Join(b.SessionDir(), "x")
			case "sibling":
				target = filepath.Join(b.SessionDir(), "agents", "otherccc", "x")
			case "traversal":
				target = f.ScratchWriteRoot + string(filepath.Separator) + "../otherccc/x"
			case "boundary":
				target = f.ScratchWriteRoot
			case "invalid":
				f.ScratchWriteRoot = wstestutil.CanonicalTempDir(t)
				target = filepath.Join(f.ScratchWriteRoot, "x")
			case "relativebase":
				f.ScratchBase = "relative"
			case "relativeboundary":
				f.ScratchWriteRoot = "relative"
			case "equalbase":
				f.ScratchWriteRoot = f.ScratchBase
			case "git":
				target = filepath.Join(f.ScratchWriteRoot, ".git", "x")
			}
			err := scratchWrite(f, target, "x")
			if err == nil {
				t.Fatal("write admitted")
			}
			if kind == "none" && err.Error() != "this session is read-only: it may not edit or write files" {
				t.Fatal(err)
			}
			if _, err := os.Stat(target); !os.IsNotExist(err) {
				t.Fatalf("target created: %v", err)
			}
			entries, err := os.ReadDir(b.CacheRoot)
			if err != nil || len(entries) != 0 {
				t.Fatalf("cache changed: %v %v", entries, err)
			}
		})
	}
}
func TestScratchLinksRefused(t *testing.T) {
	for _, kind := range []string{"inside", "root", "child", "regular"} {
		t.Run(kind, func(t *testing.T) {
			f, b := scratchFixture(t, AuthorityReadOnly)
			link := f.ScratchWriteRoot
			if kind == "root" {
				link = b.SessionDir()
			}
			if kind == "inside" {
				link = filepath.Join(link, "link")
			}
			if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
				t.Fatal(err)
			}
			if kind == "regular" {
				if err := os.WriteFile(link, []byte("x"), 0600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Symlink(f.Root, link); err != nil {
				t.Skip(err)
			}
			target := filepath.Join(f.ScratchWriteRoot, "x")
			if kind == "inside" {
				target = filepath.Join(link, "x")
			}
			if err := scratchWrite(f, target, "x"); err == nil {
				t.Fatal("link write admitted")
			}
			entries, err := os.ReadDir(f.Root)
			if err != nil || len(entries) != 0 {
				t.Fatalf("repo touched: %v %v", entries, err)
			}
		})
	}
}
func TestScratchWorkdirAndFull(t *testing.T) {
	f, b := scratchFixture(t, AuthorityWorkdirWrite)
	for _, path := range []string{filepath.Join(b.SessionDir(), "x"), filepath.Join(b.SessionDir(), "agents", "otherccc", "x"), filepath.Join(f.Root, "x")} {
		if err := scratchWrite(f, path, "x"); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{filepath.Join(wstestutil.CanonicalTempDir(t), "x"), filepath.Join(b.CacheRoot, "dashboard", "x"), filepath.Join(b.CacheRoot, "proj", "x")} {
		if err := scratchWrite(f, path, "x"); err == nil || !strings.Contains(err.Error(), "scratch folder") {
			t.Fatalf("refusal %v", err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("target created")
		}
	}
	f.Authority = AuthorityFull
	if err := scratchWrite(f, filepath.Join(wstestutil.CanonicalTempDir(t), "x"), "x"); err != nil {
		t.Fatal(err)
	}
}
