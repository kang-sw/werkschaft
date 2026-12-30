package wsfspipe

import (
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPipeExtensionServices(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "input", "contents")
	t.Setenv("PIPE_HOST_SECRET", "not-exported")
	var calls int
	result, err := Run(context.Background(), Options{Dir: dir, Guard: &pipeTestGuard{}, Script: "inspect \"a b\" | cat",
		Extensions: map[string]ExtensionBuiltin{"inspect": func(ctx context.Context, vfs VFS, stdin io.Reader, stdout, stderr io.Writer, budget Budget, argv, env []string) (int, error) {
			calls++
			if !reflect.DeepEqual(argv, []string{"inspect", "a b"}) || vfs.Dir() != dir || budget == nil || ctx.Err() != nil {
				return 1, errors.New("extension service contract")
			}
			for _, value := range env {
				if strings.HasPrefix(value, "PIPE_HOST_SECRET=") {
					return 1, errors.New("host environment leak")
				}
			}
			file, err := vfs.Open("input")
			if err != nil {
				return 1, err
			}
			defer file.Close()
			return 0, copyPipe(ctx, stdout, file)
		}}})
	if err != nil || result.ExitCode != 0 || result.Stdout != "contents" || calls != 1 {
		t.Fatalf("extension: %+v %v calls=%d", result, err, calls)
	}
}

func TestPipeExtensionReservations(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	fn := func(context.Context, VFS, io.Reader, io.Writer, io.Writer, Budget, []string, []string) (int, error) {
		return 0, nil
	}
	for _, name := range []string{"cat", "head", "tail", "wc", "sort", "uniq", "cut", "tr", "grep", "find", "ls", "stat", "basename", "dirname", "diff", "xargs", "echo", "printf", "pwd", "cd", "test", "[", "source", "eval", "read", "command", "bad/name"} {
		_, err := Run(context.Background(), Options{Dir: dir, Guard: &pipeTestGuard{}, Script: "true", Extensions: map[string]ExtensionBuiltin{name: fn}})
		if err == nil {
			t.Fatalf("accepted reserved extension %q", name)
		}
	}
}

func TestPipeExtensionLiteralDispatch(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	result, err := Run(context.Background(), Options{Dir: dir, Guard: &pipeTestGuard{}, Script: "forward",
		Extensions: map[string]ExtensionBuiltin{"forward": func(ctx context.Context, vfs VFS, in io.Reader, out, errOut io.Writer, b Budget, _, env []string) (int, error) {
			return dispatchLiteral(ctx, vfs, in, out, errOut, b, []string{"printf", "%s\n", "literal"}, env)
		}}})
	if err != nil || result.ExitCode != 0 || result.Stdout != "literal\n" {
		t.Fatalf("dispatch: %+v %v", result, err)
	}
	ctx := context.WithValue(context.Background(), commandTableKey{}, commandTable{"forward": nil})
	for _, args := range [][]string{{"xargs"}, {"sh"}, {"unknown"}} {
		if _, err := dispatchLiteral(ctx, nil, nil, io.Discard, io.Discard, nil, args, nil); err == nil {
			t.Fatalf("accepted target %v", args)
		}
	}
}

func TestPipeExtensionXargsOptions(t *testing.T) {
	for _, tc := range []struct {
		args        []string
		zero, noRun bool
		count       int
		target      string
	}{
		{[]string{"xargs"}, false, false, 256, "echo"},
		{[]string{"xargs", "-0", "-r", "-n", "3", "cat"}, true, true, 3, "cat"},
		{[]string{"xargs", "-n2", "--", "cat"}, false, false, 2, "cat"},
	} {
		opts, err := parseXargs(tc.args)
		if err != nil || opts.Zero != tc.zero || opts.NoRunIfEmpty != tc.noRun || opts.MaxArgs != tc.count || opts.Args[0] != tc.target {
			t.Fatalf("%v: %+v %v", tc.args, opts, err)
		}
	}
	for _, args := range [][]string{{"xargs", "-n0"}, {"xargs", "-n"}, {"xargs", "-n999999999999999999"}, {"xargs", "-I{}"}, {"xargs", "-P2"}} {
		if _, err := parseXargs(args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}
