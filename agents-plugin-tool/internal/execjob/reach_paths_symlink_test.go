package execjob

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWorkingDirCanonicalAliases(t *testing.T) {
	base := wstestutil.CanonicalTempDir(t)
	root, extra, outside := filepath.Join(base, "root"), filepath.Join(base, "extra"), filepath.Join(base, "outside")
	for _, dir := range []string{filepath.Join(root, "sub"), filepath.Join(extra, "sub"), outside} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	alias, grant := filepath.Join(base, "alias"), filepath.Join(base, "grant")
	pointAlias(t, alias, root)
	pointAlias(t, grant, extra)
	escape := filepath.Join(root, "escape")
	pointAlias(t, escape, outside)
	pointAlias(t, filepath.Join(extra, "escape"), outside)
	for _, r := range []string{root, alias} {
		for _, wd := range []string{"", "sub", root, alias, filepath.Join(alias, "sub")} {
			want := root
			if wd == "sub" || wd == filepath.Join(alias, "sub") {
				want = filepath.Join(root, "sub")
			}
			for _, resolve := range []func(string, string) (string, error){ResolveWorkingDir, func(r, w string) (string, error) { return ResolveWorkingDirRoots(r, []string{grant}, w) }} {
				got, err := resolve(r, wd)
				if err != nil || got != want {
					t.Errorf("resolve(%q,%q) = %q, %v; want %q", r, wd, got, err, want)
				}
			}
		}
	}
	for _, wd := range []string{extra, grant, filepath.Join(extra, "sub"), filepath.Join(grant, "sub")} {
		got, err := ResolveWorkingDirRoots(root, []string{grant}, wd)
		want, _ := filepath.EvalSymlinks(wd)
		if err != nil || got != want {
			t.Errorf("grant %q = %q, %v; want %q", wd, got, err, want)
		}
	}
	for _, wd := range []string{outside, escape, filepath.Join(extra, "escape")} {
		if got, err := ResolveWorkingDir(root, wd); err == nil {
			t.Errorf("accepted outside %q as %q", wd, got)
		}
		if got, err := ResolveWorkingDirRoots(root, []string{grant}, wd); err == nil {
			t.Errorf("accepted outside grant %q as %q", wd, got)
		}
	}
	if got, err := ResolveWorkingDir(root, "missing"); err != nil || got != filepath.Join(root, "missing") {
		t.Fatalf("missing: %q, %v", got, err)
	}
}
