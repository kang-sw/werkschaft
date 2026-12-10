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
			for _, resolve := range []func(string, string) (string, error){ResolveWorkingDir, func(r, w string) (string, error) { return ResolveWorkingDirRoots(r, []string{extra}, w) }} {
				got, err := resolve(r, wd)
				if err != nil || got != want {
					t.Errorf("resolve(%q,%q) = %q, %v; want %q", r, wd, got, err, want)
				}
			}
		}
	}
	for _, wd := range []string{extra, grant, filepath.Join(extra, "sub"), filepath.Join(grant, "sub")} {
		got, err := ResolveWorkingDirRoots(root, []string{extra}, wd)
		want, _ := filepath.EvalSymlinks(wd)
		if err != nil || got != want {
			t.Errorf("grant %q = %q, %v; want %q", wd, got, err, want)
		}
	}
	for _, wd := range []string{outside, escape, filepath.Join(extra, "escape")} {
		if got, err := ResolveWorkingDir(root, wd); err == nil {
			t.Errorf("accepted outside %q as %q", wd, got)
		}
		if got, err := ResolveWorkingDirRoots(root, []string{extra}, wd); err == nil {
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

func TestGrantedWorkingDirBoundarySurvivesRedirect(t *testing.T) {
	for _, ancestor := range []bool{false, true} {
		t.Run(map[bool]string{false: "root", true: "ancestor"}[ancestor], func(t *testing.T) {
			base := wstestutil.CanonicalTempDir(t)
			root, parent, outside := filepath.Join(base, "workspace"), filepath.Join(base, "parent"), filepath.Join(base, "outside")
			grant := filepath.Join(parent, "grant")
			for _, path := range []string{root, grant, filepath.Join(outside, "grant")} {
				if err := os.MkdirAll(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			// This is the canonical boundary captured when the grant is issued.
			fixed, err := filepath.EvalSymlinks(grant)
			if err != nil {
				t.Fatal(err)
			}
			changed, target := grant, outside
			if ancestor {
				changed = parent
			}
			if err := os.Rename(changed, changed+"-saved"); err != nil {
				t.Fatal(err)
			}
			pointAlias(t, changed, target)
			if got, err := ResolveWorkingDirRoots(root, []string{fixed}, grant); err == nil {
				t.Fatalf("redirect admitted: %s", got)
			}
			resolved, err := filepath.EvalSymlinks(grant)
			if err != nil {
				t.Fatal(err)
			}
			if withinLaunchRoots(root, resolved, []string{fixed}) {
				t.Fatal("hosted recheck admitted redirect")
			}
		})
	}
}

func TestGrantedWorkingDirOSAlias(t *testing.T) {
	raw := t.TempDir()
	fixed, err := filepath.EvalSymlinks(raw)
	if err != nil {
		t.Fatal(err)
	}
	root := wstestutil.CanonicalTempDir(t)
	got, err := ResolveWorkingDirRoots(root, []string{fixed}, raw)
	if err != nil || got != fixed {
		t.Fatalf("OS alias: %q %v; want %q", got, err, fixed)
	}
	if !withinLaunchRoots(root, got, []string{fixed}) {
		t.Fatal("hosted recheck rejected OS alias")
	}
}
