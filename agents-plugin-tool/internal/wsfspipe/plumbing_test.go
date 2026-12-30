package wsfspipe

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPipePlumbingTestPredicates(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "input", "data")
	for _, script := range []string{
		"[ -f input ]", "[ -d . ]", "test -e input", "test -r input", "test -s input",
		"test ! -w input", "test ! -e missing", "test -n x", "test -z ''",
		"test a = a", "test a != b", "test 10 -gt 2", "test 2 -le 2",
	} {
		t.Run(script, func(t *testing.T) {
			got := pipeShellRun(t, dir, script)
			if got.ExitCode != 0 {
				t.Fatalf("%+v", got)
			}
		})
	}
}

func TestPipePlumbingFormats(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	for _, tc := range []struct{ script, want string }{
		{"printf '%s\\n' one two", "one\ntwo\n"},
		{"printf '%08d %x %o\\n' 12 15 8", "00000012 f 10\n"},
		{"echo -n hello; echo world", "helloworld\n"},
		{"printf '%3s %% %c' x yes", "  x % y"},
	} {
		t.Run(tc.script, func(t *testing.T) {
			got := pipeShellRun(t, dir, tc.script)
			if got.ExitCode != 0 || got.Stdout != tc.want {
				t.Fatalf("got %+v want %q", got, tc.want)
			}
		})
	}
	for _, format := range []string{"%999999999999999999s", "%*s", "%.999999999s", "%b", "%q", "%f", "%", "\\", "\\u", "\\x"} {
		if err := checkFormat(format); err == nil {
			t.Fatalf("accepted format %q", format)
		}
	}
}

func TestPipePlumbingOrdinaryFailure(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	for _, script := range []string{"cat missing", "cd missing", "cat .", "cat -Z", "cat <missing"} {
		got := pipeShellRun(t, dir, script)
		if got.ExitCode == 0 || got.Stderr == "" || len(got.Stderr) > MaxOutput {
			t.Fatalf("%q: %+v", script, got)
		}
	}
}

func TestPipeCatStreamsAndNumbers(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "a", "one\n\n\n")
	pipeTestFile(t, dir, "b", "two\n")
	for _, tc := range []struct{ script, want string }{
		{"cat a b", "one\n\n\ntwo\n"},
		{"cat -n a b", "     1\tone\n     2\t\n     3\t\n     4\ttwo\n"},
		{"cat -bs a b", "     1\tone\n\n     2\ttwo\n"},
		{"printf '%s\\n' stdin | cat - a", "stdin\none\n\n\n"},
		{"cat", ""},
		{"cat -- a", "one\n\n\n"},
	} {
		t.Run(tc.script, func(t *testing.T) {
			got := pipeShellRun(t, dir, tc.script)
			if got.ExitCode != 0 || got.Stdout != tc.want {
				t.Fatalf("got %+v want %q", got, tc.want)
			}
		})
	}
}

func TestPipeCatLongLineAndInputCap(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "long", strings.Repeat("x", 40<<10))
	got := pipeShellRun(t, dir, "cat -n long")
	if got.ExitCode != 0 || got.Stdout != "     1\t"+strings.Repeat("x", 40<<10) {
		t.Fatalf("long line status=%d bytes=%d", got.ExitCode, len(got.Stdout))
	}
	file := pipeTestFile(t, dir, "large", "")
	f, err := os.OpenFile(file, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxInput + 1); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	var reports []string
	i, err := newInvocation(context.Background(), Options{Dir: dir, Guard: &pipeTestGuard{}, Report: func(reason string) { reports = append(reports, reason) }})
	if err != nil {
		t.Fatal(err)
	}
	// The discard sink exercises input rather than the smaller output cap.
	status, readErr := catBuiltin(i.ctx, i.vfs, strings.NewReader(""), discardWriter{}, i.stderr, i, []string{"cat", "large"}, nil)
	result := i.finish(status)
	if readErr == nil || !errors.Is(readErr, errInputLimit) || result.ExitCode == 0 || len(reports) != 1 || reports[0] != reasonInputLimit {
		t.Fatalf("input cap: status=%d err=%v reports=%v", result.ExitCode, readErr, reports)
	}
}

type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }

func TestPipePlumbingStockHasNoHostFallback(t *testing.T) {
	vfs := &stockOnlyVFS{}
	var out strings.Builder
	status, err := runStock(context.Background(), vfs, &out, io.Discard, []string{"echo", "safe"}, nil)
	if err != nil || status != 0 || out.String() != "safe\n" {
		t.Fatalf("stock runner: status=%d out=%q err=%v", status, out.String(), err)
	}
}

type stockOnlyVFS struct{}

func (*stockOnlyVFS) Dir() string {
	if os.PathSeparator == '\\' {
		return "C:/unowned-pipeline-cwd/no-host-lookup"
	}
	return "/unowned-pipeline-cwd/no-host-lookup"
}
func (*stockOnlyVFS) Open(string) (io.ReadCloser, error) { panic("unexpected stock open") }
func (*stockOnlyVFS) Stat(string) (fs.FileInfo, error)   { panic("unexpected stock stat") }
func (*stockOnlyVFS) ReadDir(string) ([]Entry, error)    { panic("unexpected stock readdir") }

func TestPipeCatExactOutputLimit(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "exact", strings.Repeat("x", MaxOutput))
	got := pipeShellRun(t, dir, "cat exact")
	if got.ExitCode != 0 || got.Truncated || len(got.Stdout) != MaxOutput || got.Stderr != "" {
		t.Fatalf("exact output: status=%d trunc=%v out=%d err=%q", got.ExitCode, got.Truncated, len(got.Stdout), got.Stderr)
	}
}

func TestPipePlumbingPrintfCancellation(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	writer := &cancelStockWriter{cancel: cancel}
	args := append([]string{"printf", "%s"}, strings.Fields(strings.Repeat("data ", 1024))...)
	vfs := &guardedVFS{dir: dir}
	status, err := runStock(ctx, vfs, writer, io.Discard, args, nil)
	if status == 0 || err == nil || writer.calls != 1 {
		t.Fatalf("cancelled printf: status=%d err=%v calls=%d", status, err, writer.calls)
	}
}

type cancelStockWriter struct {
	cancel context.CancelFunc
	calls  int
}

func (w *cancelStockWriter) Write(p []byte) (int, error) {
	w.calls++
	w.cancel()
	return len(p), nil
}
