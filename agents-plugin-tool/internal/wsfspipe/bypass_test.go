package wsfspipe_test

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsfspipe"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPipeBypassAdmissionHasNoEffects(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	// Part 1 PoC 1/4/5/6 and the fd>2 panic must fail before even the
	// preceding trusted extension runs. Stock shell syntax never reaches it.
	for _, script := range []string{
		`cat <(echo secret)`, `echo >(cat)`, `echo x >&7 | cat`, `cat 3<input`,
		`read -s value`, `read value`, `echo ~root`, `echo ~nobody/file`,
		`/bin/cat input`, `env`, `sh -c true`, `command cat input`,
		`eval 'cat input'`, `source input`, `. input`, `trap true EXIT`,
		`alias x=cat`, `unalias x`, `enable cat`, `builtin echo x`,
		`exec cat`, `kill 0`, `wait`, `jobs`, `fg`, `bg`, `shopt`, `ulimit`, `umask`,
		`echo x >> out`, `cat <> input`, `echo x >| out`, `echo x &> out`,
		`true &`, `select x in a; do true; done`, `coproc cat`,
		`$COMMAND input`, `e'va'l 'cat input'`, `echo $(cat input)`,
		`printf '%s\n' input | xargs sh`,
	} {
		t.Run(script, func(t *testing.T) {
			var calls, guards int
			probe := func(context.Context, wsfspipe.VFS, io.Reader, io.Writer, io.Writer, wsfspipe.Budget, []string, []string) (int, error) {
				calls++
				return 0, nil
			}
			got, err := wsfspipe.Run(context.Background(), wsfspipe.Options{Dir: dir, Script: "probe; " + script, Guard: &pipelineGuard{path: func(string) error { guards++; return nil }}, Extensions: map[string]wsfspipe.ExtensionBuiltin{"probe": probe}})
			if err == nil || calls != 0 || guards != 0 || got.Stdout != "" {
				t.Fatalf("admission effects: result=%+v err=%v calls=%d guards=%d", got, err, calls, guards)
			}
			if _, err := os.Stat(filepath.Join(dir, "out")); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("unexpected output file: %v", err)
			}
		})
	}
}

func TestPipeBypassNoHostPathLookup(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	// An executable-looking file exists on the host PATH but is not a command
	// registration. It must be refused, never looked up or spawned.
	pipelineFile(t, dir, "unregistered-command", "fixture, not an executable")
	t.Setenv("PATH", dir)
	for _, script := range []string{`unregistered-command`, `echo input | xargs unregistered-command`} {
		if _, err := wsfspipe.Run(context.Background(), wsfspipe.Options{Dir: dir, Script: script, Guard: &pipelineGuard{}}); err == nil {
			t.Fatalf("host PATH admitted %q", script)
		}
	}
}

func TestPipeBypassGuardedHostHandlers(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipelineFile(t, dir, "secret", "must-not-leak")
	// Part 1 PoC 2/8: each operation has a real host target, so falling
	// through to host stat/open/readdir would succeed and expose it.
	for _, operation := range []string{
		`cat secret`, `cat <secret`, `stat secret`, `cd secret`,
		`test -r secret`, `[ -w secret ]`, `[ -x secret ]`, `[ -e secret ]`,
		`find secret -maxdepth 0`, `printf '%s\n' secret | xargs cat`,
	} {
		t.Run(operation, func(t *testing.T) {
			var paths int
			guard := &pipelineGuard{path: func(p string) error {
				if filepath.Base(p) == "secret" {
					paths++
					return fs.ErrPermission
				}
				return nil
			}}
			got := pipelineRun(t, wsfspipe.Options{Dir: dir, Script: operation + `; true`, Guard: guard})
			if paths == 0 || got.ExitCode == 0 || strings.Contains(got.Stdout, "must-not-leak") || got.Stderr == "" {
				t.Fatalf("guard bypass: %+v checks=%d", got, paths)
			}
		})
	}
	for _, script := range []string{`ls -1`, `find . -maxdepth 1`, `printf '%s\n' *`} {
		t.Run(script, func(t *testing.T) {
			var hidden int
			g := &pipelineGuard{hide: func(_, _ string, e fs.DirEntry) bool {
				if e.Name() == "secret" {
					hidden++
					return true
				}
				return false
			}}
			got := pipelineRun(t, wsfspipe.Options{Dir: dir, Script: script, Guard: g})
			if got.ExitCode != 0 || hidden == 0 || strings.Contains(got.Stdout, "secret") {
				t.Fatalf("enumeration fallback: %+v hidden=%d", got, hidden)
			}
		})
	}
}

func TestPipeBypassOpenedHandleDenial(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipelineFile(t, dir, "secret", "must-not-leak")
	for _, script := range []string{`cat secret | wc -c`, `stat secret | cat`, `test -r secret || true`} {
		t.Run(script, func(t *testing.T) {
			var refused int
			g := &pipelineGuard{opened: func(f *os.File, info fs.FileInfo) (string, error) {
				if !info.IsDir() {
					refused++
					return "", fs.ErrPermission
				}
				return f.Name(), nil
			}}
			got := pipelineRun(t, wsfspipe.Options{Dir: dir, Script: script + `; true`, Guard: g})
			if refused == 0 || got.ExitCode == 0 || strings.Contains(got.Stdout, "must-not-leak") {
				t.Fatalf("opened-handle denial erased: %+v refused=%d", got, refused)
			}
		})
	}
}

func pipelineSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink privilege unavailable: %v", err)
		}
		t.Fatal(err)
	}
}

func TestPipeBypassSymlinkDotDotReach(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	outside := wstestutil.CanonicalTempDir(t)
	child := filepath.Join(outside, "child")
	if err := os.Mkdir(child, 0o700); err != nil {
		t.Fatal(err)
	}
	pipelineFile(t, outside, "secret", "must-not-leak")
	pipelineSymlink(t, child, filepath.Join(dir, "link"))
	for _, script := range []string{
		`cat link/../secret`, `cat <link/../secret`, `stat link/../secret`,
		`test -r link/../secret`, `cd link/..`, `find link/.. -maxdepth 1`,
		`printf '%s\n' link/../secret | xargs cat`, `printf '%s\n' link/../*`,
	} {
		t.Run(script, func(t *testing.T) {
			var raw bool
			g := &pipelineGuard{path: func(p string) error {
				if strings.Contains(filepath.ToSlash(p), "/link/..") {
					raw = true
				}
				resolved, err := filepath.EvalSymlinks(p)
				if err != nil {
					return err
				}
				rel, err := filepath.Rel(dir, resolved)
				if err != nil {
					return err
				}
				if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
					return fs.ErrPermission
				}
				return nil
			}}
			got := pipelineRun(t, wsfspipe.Options{Dir: dir, Script: script + `; true`, Guard: g})
			if !raw || got.ExitCode == 0 || strings.Contains(got.Stdout, "must-not-leak") || strings.Contains(got.Stdout, "secret") {
				t.Fatalf("physical reach: %+v raw=%v", got, raw)
			}
		})
	}
}

func TestPipelineFindExplicitAndEnumeratedSymlinks(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	outside := wstestutil.CanonicalTempDir(t)
	pipelineFile(t, outside, "data", "payload\n")
	pipelineSymlink(t, outside, filepath.Join(dir, "link"))
	for _, tc := range []struct{ script, want string }{
		{`find link -type f -print0 | xargs -0 -r cat`, "payload\n"},
		{`find . -type f -print0 | xargs -0 -r cat`, ""},
		{`find . -type l`, "./link\n"},
	} {
		t.Run(tc.script, func(t *testing.T) {
			pipelineWant(t, pipelineRun(t, wsfspipe.Options{Dir: dir, Script: tc.script}), tc.want)
		})
	}
}
