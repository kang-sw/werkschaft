package wsfspipe

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"mvdan.cc/sh/v3/syntax"
)

func pipeShellRun(t *testing.T, dir, script string) Result {
	t.Helper()
	result, err := Run(context.Background(), Options{Dir: dir, Script: script, Guard: &pipeTestGuard{}})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestPipeShellSmoke(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "input", "hello\nworld\n")
	result := pipeShellRun(t, dir, "cat input | cat; false && echo bad; true || echo bad; printf '%s\\n' done")
	if result.ExitCode != 0 || result.Stdout != "hello\nworld\ndone\n" || result.Stderr != "" {
		t.Fatalf("result: %+v", result)
	}
}

func TestPipeShellQuotingVariables(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	t.Setenv("PIPE_HOST_SECRET", "must-not-leak")
	for _, tc := range []struct{ script, want string }{
		{"echo \"$PIPE_HOST_SECRET\" '$HOME' \"\\$HOME\"", " $HOME $HOME\n"},
		{"printf '%s\\n' \"a b\" a\\ b \"\" $UNSET", "a b\na b\n\n"},
		{"printf '%s\\n' pre$UNSET/post", "pre/post\n"},
		{"printf '%s\\n' \"$PWD\"", filepath.ToSlash(dir) + "\n"},
		{"printf '%s\\n' '~someone' '{1..999999999}'", "~someone\n{1..999999999}\n"},
	} {
		t.Run(tc.script, func(t *testing.T) {
			got := pipeShellRun(t, dir, tc.script)
			if got.ExitCode != 0 || got.Stdout != tc.want {
				t.Fatalf("got %+v, want %q", got, tc.want)
			}
		})
	}
}

func TestPipeShellCwdAndRedirect(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	pipeTestFile(t, sub, "input", "data")
	result := pipeShellRun(t, dir, "cd sub; cat <input; pwd; cd .. | cat; pwd")
	wantDir := dir + string(os.PathSeparator) + "sub"
	if result.ExitCode != 0 || result.Stdout != "data"+wantDir+"\n"+wantDir+"\n" {
		t.Fatalf("command-local cwd: %+v", result)
	}
}

func TestPipeShellGuardDenialIsSticky(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "denied", "secret")
	var reports atomic.Int32
	guard := &pipeTestGuard{path: func(path string) error {
		if strings.HasSuffix(path, "denied") {
			return errors.New("denied")
		}
		return nil
	}}
	for _, script := range []string{"cat denied || true; echo bad", "test -e denied || true; echo bad", "cd denied || true; echo bad"} {
		result, err := Run(context.Background(), Options{Dir: dir, Script: script, Guard: guard, Report: func(string) { reports.Add(1) }})
		if err != nil || result.ExitCode == 0 || strings.Contains(result.Stdout, "bad") || result.Stderr == "" {
			t.Fatalf("%q: result=%+v err=%v", script, result, err)
		}
	}
	if reports.Load() != 0 {
		t.Fatalf("guard diagnostic was double-reported: %d", reports.Load())
	}
}

func TestPipeShellGlob(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	for _, name := range []string{"a.txt", "b.txt", "xy", ".hidden.txt", "hidden.txt"} {
		pipeTestFile(t, dir, name, "")
	}
	guard := &pipeTestGuard{hide: func(_, _ string, e os.DirEntry) bool { return e.Name() == "hidden.txt" }}
	result, err := Run(context.Background(), Options{Dir: dir, Guard: guard, Script: "printf '%s\\n' *.txt \"x*\" nomatch*"})
	if err != nil || result.ExitCode != 0 || result.Stdout != "a.txt\nb.txt\nx*\nnomatch*\n" {
		t.Fatalf("glob: %+v %v", result, err)
	}
}

func TestPipeShellGlobLinkDotDot(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	out := wstestutil.CanonicalTempDir(t)
	child := filepath.Join(out, "child")
	if err := os.Mkdir(child, 0o700); err != nil {
		t.Fatal(err)
	}
	pipeTestFile(t, out, "secret", "private")
	pipeTestSymlink(t, child, filepath.Join(dir, "link"))
	var saw bool
	guard := &pipeTestGuard{path: func(path string) error {
		if strings.Contains(filepath.ToSlash(path), "/link/..") {
			saw = true
			return errors.New("denied")
		}
		return nil
	}}
	result, err := Run(context.Background(), Options{Dir: dir, Guard: guard, Script: "echo link/../*"})
	if err != nil || !saw || result.ExitCode == 0 || strings.Contains(result.Stdout, "secret") {
		t.Fatalf("raw link/.. guard: saw=%v result=%+v err=%v", saw, result, err)
	}
}

func TestPipeShellCancellationJoinsStages(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered, left, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var result Result
	var runErr error
	go func() {
		defer close(done)
		result, runErr = Run(ctx, Options{Dir: dir, Guard: &pipeTestGuard{}, Script: "block | cat",
			Extensions: map[string]ExtensionBuiltin{
				"block": func(ctx context.Context, _ VFS, _ io.Reader, out, _ io.Writer, _ Budget, _, _ []string) (int, error) {
					defer close(left)
					close(entered)
					<-ctx.Done()
					_, err := out.Write([]byte("blocked"))
					return 1, err
				},
			}})
	}()
	wstestutil.WaitSignal(t, "producer entered", entered)
	cancel()
	wstestutil.WaitSignal(t, "Run returned", done)
	wstestutil.WaitSignal(t, "producer joined", left)
	if runErr != nil || result.ExitCode == 0 {
		t.Fatalf("cancellation: %+v %v", result, runErr)
	}
}

func TestPipeShellEarlyClose(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "large", strings.Repeat("x", 128<<10))
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		result, err := Run(ctx, Options{Dir: dir, Guard: &pipeTestGuard{}, Script: "cat large | true"})
		if err != nil || result.ExitCode != 0 {
			t.Errorf("early close: %+v %v", result, err)
		}
	}()
	wstestutil.WaitSignal(t, "all pipe stages joined after early close", done)
}

func TestPipeShellTimeoutJoinsStages(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	ctx, cancel := wstestutil.ShortTimeoutContext(t, 10*time.Millisecond)
	defer cancel()
	done := make(chan struct{})
	var result Result
	var runErr error
	go func() {
		defer close(done)
		result, runErr = Run(ctx, Options{Dir: dir, Guard: &pipeTestGuard{}, Script: "block | cat", Extensions: map[string]ExtensionBuiltin{
			"block": func(ctx context.Context, _ VFS, _ io.Reader, _ io.Writer, _ io.Writer, _ Budget, _, _ []string) (int, error) {
				<-ctx.Done()
				return 1, ctx.Err()
			},
		}})
	}()
	wstestutil.WaitSignal(t, "timeout Run returned", done)
	if runErr == nil && result.ExitCode == 0 {
		t.Fatalf("cancelled run succeeded: %+v", result)
	}
}

func TestPipeShellOutputCap(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "large", strings.Repeat("x", MaxOutput+1))
	got := pipeShellRun(t, dir, "cat large | cat")
	if got.ExitCode == 0 || !got.Truncated || len(got.Stdout)+len(got.Stderr) > MaxOutput {
		t.Fatalf("output bound: status=%d trunc=%v bytes=%d", got.ExitCode, got.Truncated, len(got.Stdout)+len(got.Stderr))
	}
}

func TestPipeShellCancelBlockedWriter(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	writing, consuming, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var result Result
	var runErr error
	go func() {
		defer close(done)
		result, runErr = Run(ctx, Options{
			Dir: dir, Guard: &pipeTestGuard{}, Script: "producer | hold",
			Extensions: map[string]ExtensionBuiltin{
				"producer": func(ctx context.Context, _ VFS, _ io.Reader, out, _ io.Writer, _ Budget, _, _ []string) (int, error) {
					close(writing)
					_, err := out.Write([]byte("must unblock"))
					return 1, err
				},
				"hold": func(ctx context.Context, _ VFS, _ io.Reader, _, _ io.Writer, _ Budget, _, _ []string) (int, error) {
					close(consuming)
					<-ctx.Done()
					return 1, ctx.Err()
				},
			},
		})
	}()
	wstestutil.WaitSignal(t, "producer at write boundary", writing)
	wstestutil.WaitSignal(t, "consumer holding input", consuming)
	cancel()
	wstestutil.WaitSignal(t, "writer and cancellation callback joined", done)
	if runErr != nil || result.ExitCode == 0 {
		t.Fatalf("blocked writer cancellation: %+v %v", result, runErr)
	}
}

func TestPipeShellExpandedSplittingAndQuotedGlobs(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	i := pipeTestInvocation(t, dir, &pipeTestGuard{}, nil)
	table, _ := snapshotCommands(nil)
	file, err := admitScript("echo a$VALUE/z \"quoted*\" x\\* y\"?\"*", table)
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"VALUE= b c "}
	argv, err := expandCommand(i.ctx, i.vfs, file.Stmts[0].Cmd.(*syntax.CallExpr), env)
	if err != nil || !reflect.DeepEqual(argv, []string{"echo", "a", "b", "c", "/z", "quoted*", "x*", "y?*"}) {
		t.Fatalf("expanded fields: %q %v", argv, err)
	}
}
