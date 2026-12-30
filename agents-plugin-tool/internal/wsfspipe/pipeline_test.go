package wsfspipe_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsfspipe"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// These integration tests use Run's production registrations, never a test
// command table. Command and VFS unit tests cover their individual options.
type pipelineGuard struct {
	path   func(string) error
	opened func(*os.File, fs.FileInfo) (string, error)
	hide   func(string, string, fs.DirEntry) bool
}

func (g *pipelineGuard) CheckPath(p string) error {
	if g.path != nil {
		return g.path(p)
	}
	return nil
}
func (g *pipelineGuard) CheckOpened(f *os.File, info fs.FileInfo) (string, error) {
	if g.opened != nil {
		return g.opened(f, info)
	}
	return f.Name(), nil
}
func (g *pipelineGuard) HideEntry(dir, opened string, entry fs.DirEntry) bool {
	return g.hide != nil && g.hide(dir, opened, entry)
}

func pipelineQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }

func pipelineFile(t *testing.T, dir, name, data string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func pipelineRun(t *testing.T, opts wsfspipe.Options) wsfspipe.Result {
	t.Helper()
	if opts.Guard == nil {
		opts.Guard = &pipelineGuard{}
	}
	got, err := wsfspipe.Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("Run admission: %v", err)
	}
	return got
}

func pipelineWant(t *testing.T, got wsfspipe.Result, want string) {
	t.Helper()
	if got.ExitCode != 0 || got.Stdout != want || got.Stderr != "" || got.Truncated {
		t.Fatalf("got %+v; want stdout %q and success", got, want)
	}
}

func TestPipelineProductionCommands(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipelineFile(t, dir, "input", "beta:2\nalpha:1\nbeta:2\n")
	pipelineFile(t, dir, "same", "beta:2\nalpha:1\nbeta:2\n")
	// All sixteen core names are exercised across these compositions. Nothing
	// installs extensions or patches the registration map to make them pass.
	for _, tc := range []struct{ name, script, want string }{
		{"filters", `cat input | head -n 3 | tail -n 2 | cut -d : -f 1 | tr a-z A-Z | grep -E '^(ALPHA|BETA)$' | sort | uniq | wc -l`, "2\n"},
		{"files", `find . -maxdepth 1 -name input -type f -print0 | xargs -0 -r stat -c '%s'`, "22\n"},
		{"names", `ls -1 | grep '^input$' | xargs basename | xargs dirname`, ".\n"},
		{"diff", `diff input same && printf '%s\n' equal`, "equal\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pipelineWant(t, pipelineRun(t, wsfspipe.Options{Dir: dir, Script: tc.script}), tc.want)
		})
	}
}

func TestPipelineCompoundCwdAndLiteralOperands(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	sub := filepath.Join(dir, "sub dir")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	// These are data even when delivered through find/xargs: none can become
	// shell syntax, a glob, an environment expansion, or a second command.
	names := []string{"space name", "quote'file", "semi;true", "$(false)", "star[ab]file"}
	for _, name := range names {
		pipelineFile(t, sub, name, "safe\n")
	}
	script := `false && echo wrong; true || echo wrong; cd 'sub dir'; find . -type f -print0 | xargs -0 -n 1 cat -- | sort | uniq -c; cd .. | cat; pwd`
	got := pipelineRun(t, wsfspipe.Options{Dir: dir, Script: script})
	lines := strings.Split(strings.TrimSuffix(got.Stdout, "\n"), "\n")
	if got.ExitCode != 0 || got.Stderr != "" || len(lines) != 2 || lines[0] != "      5 safe" || filepath.Clean(lines[1]) != filepath.Clean(sub) {
		t.Fatalf("compound pipeline/cwd: %+v", got)
	}
}

func TestPipelineExtensionServicesAcrossXargs(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	pipelineFile(t, sub, "a b", "payload\n")
	pipelineFile(t, sub, "c d", "payload\n")
	t.Setenv("PIPE_INTEGRATION_SECRET", "fixture-secret")
	var calls int
	ext := func(ctx context.Context, vfs wsfspipe.VFS, in io.Reader, out, errOut io.Writer, budget wsfspipe.Budget, argv, env []string) (int, error) {
		calls++
		wantEnv := []string{"HOME=" + filepath.ToSlash(dir), "PWD=" + filepath.ToSlash(sub), "TMPDIR=" + filepath.ToSlash(sub), "PATH=", "UID=0", "EUID=0", "GID=0", "LANG=C", "LC_ALL=C"}
		wantName := "./a b"
		if calls == 2 {
			wantName = "./c d"
		}
		if ctx.Err() != nil || budget == nil || filepath.Clean(vfs.Dir()) != filepath.Clean(sub) || !reflect.DeepEqual(argv, []string{"inspect", "fixed value", wantName}) || !reflect.DeepEqual(env, wantEnv) {
			return 1, fmt.Errorf("extension services: argv=%q env=%q dir=%q", argv, env, vfs.Dir())
		}
		if data, err := io.ReadAll(in); err != nil || len(data) != 0 {
			return 1, errors.New("xargs must provide closed input")
		}
		f, err := vfs.Open(argv[2])
		if err != nil {
			return 1, err
		}
		defer f.Close()
		if _, err := io.Copy(out, f); err != nil {
			return 1, err
		}
		if _, err := io.WriteString(errOut, "extension-note\n"); err != nil {
			return 1, err
		}
		// Inputs are private copies; mutation must not affect the next batch.
		argv[0], env[0] = "mutated", "HOME=mutated"
		return 0, nil
	}
	got := pipelineRun(t, wsfspipe.Options{Dir: dir, Script: `cd sub; find . -type f -print0 | xargs -0 -n1 inspect 'fixed value' | cat`, Extensions: map[string]wsfspipe.ExtensionBuiltin{"inspect": ext}})
	if got.ExitCode != 0 || got.Stdout != "payload\npayload\n" || got.Stderr != "extension-note\nextension-note\n" || calls != 2 {
		t.Fatalf("extension batches: %+v calls=%d", got, calls)
	}
}

func TestPipelineSharedInputBudget(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	// Each source is below the cap; together the sequential stages exceed it.
	p := pipelineFile(t, dir, "input", "")
	if err := os.Truncate(p, wsfspipe.MaxInput/2+1); err != nil {
		t.Fatal(err)
	}
	var reports []string
	// Per-rune wc work needs the supported maximum budget to reach the shared input cap.
	got := pipelineRun(t, wsfspipe.Options{Dir: dir, Timeout: wsfspipe.MaxTimeout, Script: `wc -c input | cat; wc -c input | cat; true`, Report: func(s string) { reports = append(reports, s) }})
	if got.ExitCode == 0 || !reflect.DeepEqual(reports, []string{"input_limit"}) || got.Truncated {
		t.Fatalf("shared input limit: %+v reports=%v", got, reports)
	}
}

func TestPipelineExtensionLimitsStayFailed(t *testing.T) {
	for _, mode := range []string{"open", "output", "fail"} {
		t.Run(mode, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			pipelineFile(t, dir, "input", "x")
			var reports []string
			ext := func(_ context.Context, vfs wsfspipe.VFS, _ io.Reader, out, errOut io.Writer, budget wsfspipe.Budget, _, _ []string) (int, error) {
				switch mode {
				case "open":
					var handles []io.ReadCloser
					defer func() {
						for _, f := range handles {
							f.Close()
						}
					}()
					for n := 0; n <= wsfspipe.MaxOpen; n++ {
						f, err := vfs.Open("input")
						if err != nil {
							break
						}
						handles = append(handles, f)
					}
				case "output":
					_, _ = io.WriteString(out, strings.Repeat("o", wsfspipe.MaxOutput/2))
					_, _ = io.WriteString(errOut, strings.Repeat("e", wsfspipe.MaxOutput/2+1))
				case "fail":
					budget.Fail("extension_limit")
				}
				return 0, nil // A trusted hook's successful status cannot erase a limit.
			}
			// The last pipeline stage also succeeds after observing upstream EOF.
			last := func(_ context.Context, _ wsfspipe.VFS, in io.Reader, _, _ io.Writer, _ wsfspipe.Budget, _, _ []string) (int, error) {
				_, _ = io.Copy(io.Discard, in)
				return 0, nil
			}
			script := `limit | succeed; true`
			if mode == "output" {
				script = `limit; true`
			}
			got := pipelineRun(t, wsfspipe.Options{Dir: dir, Script: script, Extensions: map[string]wsfspipe.ExtensionBuiltin{"limit": ext, "succeed": last}, Report: func(s string) { reports = append(reports, s) }})
			want := map[string]string{"open": "open_limit", "output": "output_limit", "fail": "extension_limit"}[mode]
			if got.ExitCode == 0 || !reflect.DeepEqual(reports, []string{want}) || len(got.Stdout)+len(got.Stderr) > wsfspipe.MaxOutput || got.Truncated != (mode == "output") {
				t.Fatalf("sticky %s: %+v reports=%v", mode, got, reports)
			}
		})
	}
}

func TestPipelineConcurrentInvocationIsolation(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	const count = 4
	entered := make(chan struct{}, count)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	var joined sync.WaitGroup
	dirs := make([]string, count)
	for n := range dirs {
		dirs[n] = wstestutil.CanonicalTempDir(t)
		pipelineFile(t, dirs[n], "input", fmt.Sprintf("invocation-%d\n", n))
	}
	t.Cleanup(func() { cancel(); unblock(); joined.Wait() })
	results := make([]wsfspipe.Result, count)
	errs := make([]error, count)
	for n := 0; n < count; n++ {
		dir := dirs[n]
		joined.Add(1)
		go func(n int, dir string) {
			defer joined.Done()
			ext := func(ctx context.Context, vfs wsfspipe.VFS, _ io.Reader, out, _ io.Writer, _ wsfspipe.Budget, _, _ []string) (int, error) {
				entered <- struct{}{}
				select {
				case <-release:
				case <-ctx.Done():
					return 1, ctx.Err()
				}
				f, err := vfs.Open("input")
				if err != nil {
					return 1, err
				}
				defer f.Close()
				_, err = io.Copy(out, f)
				return 0, err
			}
			results[n], errs[n] = wsfspipe.Run(ctx, wsfspipe.Options{Dir: dir, Guard: &pipelineGuard{}, Script: `inspect | cat | sort`, Extensions: map[string]wsfspipe.ExtensionBuiltin{"inspect": ext}})
		}(n, dir)
	}
	for n := 0; n < count; n++ {
		wstestutil.WaitSignal(t, "concurrent invocation entered extension", entered)
	}
	unblock()
	done := make(chan struct{})
	go func() { joined.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "all invocations joined", done)
	for n, got := range results {
		if errs[n] != nil {
			t.Fatal(errs[n])
		}
		pipelineWant(t, got, fmt.Sprintf("invocation-%d\n", n))
	}
}

func TestPipelineCancellationVisibleAfterFinalSuccess(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	entered, done := make(chan struct{}), make(chan struct{})
	var got wsfspipe.Result
	var runErr error
	var reports []string
	t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "cancelled run joined", done) })
	go func() {
		defer close(done)
		got, runErr = wsfspipe.Run(ctx, wsfspipe.Options{Dir: dir, Guard: &pipelineGuard{}, Script: `hold | cat; true`, Report: func(s string) { reports = append(reports, s) }, Extensions: map[string]wsfspipe.ExtensionBuiltin{"hold": func(ctx context.Context, _ wsfspipe.VFS, _ io.Reader, _, _ io.Writer, _ wsfspipe.Budget, _, _ []string) (int, error) {
			close(entered)
			<-ctx.Done()
			return 0, nil
		}}})
	}()
	wstestutil.WaitSignal(t, "extension entered before cancellation", entered)
	cancel()
	wstestutil.WaitSignal(t, "Run joined every stage", done)
	if runErr != nil || got.ExitCode == 0 || !reflect.DeepEqual(reports, []string{"cancelled"}) {
		t.Fatalf("cancelled result: %+v err=%v reports=%v", got, runErr, reports)
	}
}
