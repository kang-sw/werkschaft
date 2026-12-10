package execjob

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestReadOnlyExtraProgramAliasKeepsChecks(t *testing.T) {
	// A granted alias of a guarded program dispatches to that program's
	// checks: git.exe and Git launch git on Windows and case-insensitive
	// file systems.
	for _, alias := range []string{"git.exe", "Git", "GIT.EXE"} {
		programs := []string{alias, "Find", "sed.cmd"}
		for _, argv := range [][]string{{alias, "reset", "--hard"}, {alias, "push"}, {"Find", ".", "-delete"}, {"sed.cmd", "-i", "x"}} {
			if err := checkReadOnlyArgvReach(argv, programs); err == nil {
				t.Errorf("granted alias accepted %q", argv)
			}
		}
		if err := checkReadOnlyArgvReach([]string{alias, "status"}, programs); err != nil {
			t.Errorf("granted alias refused a read subcommand: %v", err)
		}
		if err := checkReadOnlyArgvReach([]string{alias, "status"}, nil); err == nil {
			t.Errorf("ungranted alias %q accepted", alias)
		}
		if !ReadOnlyProgramAlias(alias) {
			t.Errorf("%q not reported as an alias", alias)
		}
	}
	for _, name := range []string{"git", "make", "make.exe", "uname"} {
		if ReadOnlyProgramAlias(name) {
			t.Errorf("%q reported as an alias", name)
		}
	}
}

func TestReadOnlyExtraProgram(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uname is a Unix fixture")
	}
	if _, err := exec.LookPath("uname"); err != nil {
		t.Skip(err)
	}
	root := t.TempDir()
	reach := Reach{Programs: []string{"uname", "git", "sed"}}
	req, err := ReadOnlyArgvLaunchReach("w", "exec.run", root, root, []string{"uname"}, os.Environ(), nil, reach)
	if err != nil || !filepath.IsAbs(req.Argv[0]) {
		t.Fatalf("granted argv: %+v, %v", req, err)
	}
	req, err = ReadOnlyShellLaunchReach("w", "exec.shell", root, "", "uname -s", os.Environ(), nil, reach)
	if err != nil || !strings.Contains(req.Command, "uname") {
		t.Fatalf("granted shell: %+v, %v", req, err)
	}
	for _, line := range []string{"uname $HOME", "uname `id`", "uname > file", "uname | date", "git push", "sed -i x"} {
		if _, err := ReadOnlyShellLaunchReach("w", "exec.shell", root, "", line, os.Environ(), nil, reach); err == nil {
			t.Errorf("accepted %q", line)
		}
	}
	for _, argv := range [][]string{{"date"}, {"/bin/uname"}, {"git", "push"}, {"sed", "-i", "x"}} {
		if _, err := ReadOnlyArgvLaunchReach("w", "exec.run", root, root, argv, os.Environ(), nil, reach); err == nil {
			t.Errorf("accepted %q", argv)
		}
	}
	overlay := map[string]string{"PATH": "/tmp"}
	if _, err := ReadOnlyArgvLaunchReach("w", "exec.run", root, root, []string{"uname"}, os.Environ(), overlay, reach); err == nil {
		t.Fatal("accepted argv env override")
	}
	if _, err := ReadOnlyShellLaunchReach("w", "exec.shell", root, "", "uname", os.Environ(), overlay, reach); err == nil {
		t.Fatal("accepted shell env override")
	}
	if _, err := ReadOnlyArgvLaunch("w", "exec.run", root, root, []string{"uname"}, os.Environ(), nil); err == nil {
		t.Fatal("accepted ungranted uname")
	}
}

func TestReadOnlyResolveWorkingDirRoots(t *testing.T) {
	root, extra, outside := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	reach := Reach{Roots: []string{extra}}
	for _, cwd := range []string{root, extra, outside, filepath.Join(extra, "missing")} {
		want := cwd == root || cwd == extra
		got, err := ResolveWorkingDirRoots(root, reach.Roots, cwd)
		if (err == nil) != want {
			t.Fatalf("resolve %q: %q, %v", cwd, got, err)
		}
		for name, build := range map[string]func() (HostedLaunch, error){
			"argv": func() (HostedLaunch, error) {
				return ReadOnlyArgvLaunchReach("w", "exec.run", root, cwd, []string{"git", "status"}, os.Environ(), nil, reach)
			},
			"readonly shell": func() (HostedLaunch, error) {
				return ReadOnlyShellLaunchReach("w", "exec.shell", root, cwd, "git status", os.Environ(), nil, reach)
			},
			"shell": func() (HostedLaunch, error) {
				return ShellLaunchReach("w", "exec.shell", root, cwd, "git status", os.Environ(), nil, reach)
			},
		} {
			req, err := build()
			if (err == nil) != want {
				t.Errorf("%s cwd %q: %v", name, cwd, err)
			}
			if err == nil && (req.Cwd != cwd || len(req.ExtraRoots) != 1) {
				t.Errorf("%s lost reach: %+v", name, req)
			}
		}
	}
	for _, cwd := range []string{"", "sub", outside} {
		a, ea := ResolveWorkingDir(root, cwd)
		b, eb := ResolveWorkingDirRoots(root, nil, cwd)
		if a != b || (ea == nil) != (eb == nil) || (ea != nil && ea.Error() != eb.Error()) {
			t.Fatalf("zero reach differs for %q", cwd)
		}
	}
}

func TestReadOnlyResolveWorkingDirRootsHosted(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	root, extra, outside := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	link := filepath.Join(root, "escape")
	pointAlias(t, link, outside)
	for _, cwd := range []string{extra, link} {
		req, err := ReadOnlyArgvLaunchReach("lead", "exec.run", root, cwd, []string{"git", "status"}, os.Environ(), nil, Reach{Roots: []string{extra}})
		if cwd == link {
			if err == nil {
				t.Fatal("symlink escape accepted by resolver")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		req.Async = true
		v, err := fx.launch(context.Background(), nil, req)
		if cwd == extra {
			if err != nil || v.RealCwd != extra {
				t.Fatalf("grant: %+v %v", v, err)
			}
		} else if err == nil || v.ID != "" {
			t.Fatalf("symlink escape admitted: %+v %v", v, err)
		}
	}
}
