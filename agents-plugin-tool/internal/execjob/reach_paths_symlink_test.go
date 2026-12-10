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

func TestRemoteWorkingDirCanonicalAliases(t *testing.T) {
	base := wstestutil.CanonicalTempDir(t)
	root := filepath.Join(base, "root")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(base, "alias")
	pointAlias(t, alias, root)
	h := &Hosted{opts: HostedOptions{LockBinary: "ws-mcp"}}
	for _, cwd := range []string{"", "sub"} {
		resolved, err := ResolveWorkingDir(alias, cwd)
		if err != nil {
			t.Fatal(err)
		}
		req := HostedLaunch{Root: alias, Cwd: resolved, Probe: &ProbeSpec{Profile: "builder"}}
		spec := LockSpec{Profile: "builder", TimeoutSet: true}
		if err := prepareRemoteLock(&req, &spec); err != nil || spec.RemoteCwd != cwd {
			t.Fatalf("lock cwd %q: %+v, %v", cwd, spec, err)
		}
		if err := h.prepareProbe(&req); err != nil || req.Probe.RemoteCwd != cwd {
			t.Fatalf("probe cwd %q: %+v, %v", cwd, req.Probe, err)
		}
	}
	outside := filepath.Join(base, "outside")
	if err := os.Mkdir(outside, 0755); err != nil {
		t.Fatal(err)
	}
	pointAlias(t, filepath.Join(root, "outward"), outside)
	for _, cwd := range []string{outside, filepath.Join(root, "outward", "missing", "child")} {
		if _, err := ResolveWorkingDir(alias, cwd); err == nil {
			t.Fatalf("resolver accepted %q", cwd)
		}
		req := HostedLaunch{Root: alias, Cwd: cwd, Probe: &ProbeSpec{Profile: "builder"}}
		spec := LockSpec{Profile: "builder", TimeoutSet: true}
		if err := prepareRemoteLock(&req, &spec); err == nil {
			t.Fatalf("lock accepted %q", cwd)
		}
		if err := h.prepareProbe(&req); err == nil {
			t.Fatalf("probe accepted %q", cwd)
		}
		if _, err := ResolveWorkingDirRoots(alias, []string{root}, cwd); err == nil {
			t.Fatalf("grant accepted %q", cwd)
		}
	}
}
