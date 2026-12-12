package wsclaudeimport

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMangle(t *testing.T) {
	for in, want := range map[string]string{`D:\Workspace\Repos\.ws-worktrees\devenv\x`: "D--Workspace-Repos--ws-worktrees-devenv-x", "/Users/a/my repo": "-Users-a-my-repo", "/a/한😀.": "-a-----", "a-b_!": "a-b--"} {
		if got := MangleWorkspace(in); got != want {
			t.Errorf("%q: %q != %q", in, got, want)
		}
	}
}
func TestDiscovery(t *testing.T) {
	d := isolated(t)
	root := filepath.Join(d, ".claude", "projects")
	os.MkdirAll(root, 0700)
	roots := ProjectRoots(Env{Home: d, ClaudeConfigDir: filepath.Join(d, ".claude")})
	if len(roots) != 1 {
		t.Fatal(roots)
	}
	roots = ProjectRoots(Env{Home: d, ClaudeConfigDir: filepath.Join(d, "slot"), ExcludeDirs: []string{d}})
	if len(roots) != 1 {
		t.Fatal(roots)
	}
	workspace := filepath.Join(d, "workspace")
	os.Mkdir(workspace, 0700)
	os.Mkdir(filepath.Join(root, MangleWorkspace(workspace)), 0700)
	dirs, verify := SourceDirs(roots, workspace)
	if len(dirs) != 1 || verify {
		t.Fatal(dirs, verify)
	}
	alias := filepath.Join(d, "alias")
	if e := os.Symlink(workspace, alias); e != nil {
		t.Log("symlink unavailable", e)
		return
	}
	os.Mkdir(filepath.Join(root, MangleWorkspace(alias)), 0700)
	dirs, verify = SourceDirs(roots, alias)
	if len(dirs) != 2 || !verify {
		t.Fatal(dirs, verify)
	}
	if e := os.Symlink(filepath.Join(d, ".claude"), filepath.Join(d, "aliasconfig")); e != nil {
		t.Fatal(e)
	}
	roots = ProjectRoots(Env{Home: d, ClaudeConfigDir: filepath.Join(d, "aliasconfig")})
	if len(roots) != 1 {
		t.Fatal(roots)
	}
	long := strings.Repeat("x", 210)
	os.Mkdir(filepath.Join(root, long[:200]+"suffix"), 0700)
	dirs, verify = SourceDirs([]string{root}, long)
	if len(dirs) != 1 || !verify {
		t.Fatal(dirs, verify)
	}
	if runtime.GOOS == "windows" {
		dirs, _ = SourceDirs([]string{root}, strings.ToUpper(workspace))
		if len(dirs) != 1 {
			t.Fatal(dirs)
		}
	}
}
func TestValidateAndResolve(t *testing.T) {
	d := isolated(t)
	root := filepath.Join(d, "projects")
	a := filepath.Join(root, "a")
	b := filepath.Join(root, "b")
	os.MkdirAll(a, 0700)
	os.MkdirAll(b, 0700)
	id := "abcdefgh"
	p := filepath.Join(a, id+".jsonl")
	writeRecord(t, p, "hello", "")
	for _, bad := range []string{"relative.jsonl", a, filepath.Join(d, "bad.txt")} {
		if strings.HasSuffix(bad, "txt") {
			os.WriteFile(bad, nil, 0600)
		}
		if _, _, e := ValidateSourceFile(bad); e == nil {
			t.Fatal(bad)
		}
	}
	if _, _, e := ValidateSourceFile(p); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{"../x", "short", "a/bcdefghi"} {
		if _, e := ResolveSessionID([]string{root}, nil, bad); !errors.Is(e, ErrInvalidSource) {
			t.Fatal(e)
		}
	}
	if got, e := ResolveSessionID([]string{root}, []string{a}, id); e != nil || got != p {
		t.Fatal(got, e)
	}
	writeRecord(t, filepath.Join(b, id+".jsonl"), "duplicate", "")
	if _, e := ResolveSessionID([]string{root}, nil, id); !errors.Is(e, ErrAmbiguousSession) {
		t.Fatal(e)
	}
	if _, e := ResolveSessionID([]string{root}, nil, "missingid"); !errors.Is(e, ErrSourceNotFound) {
		t.Fatal(e)
	}
	outside := filepath.Join(d, "outside.jsonl")
	writeRecord(t, outside, "outside", "")
	if e := os.Symlink(outside, filepath.Join(a, "escapeid.jsonl")); e == nil {
		if _, e := ResolveSessionID([]string{root}, nil, "escapeid"); e == nil {
			t.Fatal("escape accepted")
		}
		if got, _, e := ValidateSourceFile(filepath.Join(a, "escapeid.jsonl")); e != nil || got != outside {
			t.Fatal(got, e)
		}
	}
	huge := filepath.Join(d, "huge.jsonl")
	f, e := os.Create(huge)
	if e != nil {
		t.Fatal(e)
	}
	e = f.Truncate(MaxSourceBytes + 1)
	f.Close()
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e := ValidateSourceFile(huge); !errors.Is(e, ErrSourceTooLarge) {
		t.Fatal(e)
	}
}
