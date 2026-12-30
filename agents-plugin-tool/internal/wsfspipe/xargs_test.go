package wsfspipe

import (
	"bytes"
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPipeXargsQuotingAndOptions(t *testing.T) {
	for _, tc := range []struct {
		args        []string
		input, want string
	}{
		{[]string{"xargs"}, "a b\nc", "a b c\n"},
		{[]string{"xargs", "-n2"}, "a b c", "a b\nc\n"},
		{[]string{"xargs", "-n", "1", "--", "printf", "<%s>\\n"}, `"a b" '' c\ d 'e\f'`, "<a b>\n<>\n<c d>\n<e\\f>\n"},
		{[]string{"xargs", "-0", "-n1", "printf", "<%s>\\n"}, "a b\x00\x00c\\d\n\x00", "<a b>\n<>\n<c\\d\n>\n"},
		{[]string{"xargs", "-r"}, " \n\t", ""},
		{[]string{"xargs"}, "", "\n"},
		{[]string{"xargs", "-n1", "printf", "%s\\n"}, "'$(sh) ; > file'", "$(sh) ; > file\n"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			out, status, err, _ := filesTestCall(t, nil, tc.input, tc.args...)
			if err != nil || status != 0 || out != tc.want {
				t.Fatalf("status=%d err=%v out=%q want=%q", status, err, out, tc.want)
			}
		})
	}
}

func TestPipeXargsMalformedAndTargets(t *testing.T) {
	for _, tc := range []struct {
		args  []string
		input string
	}{
		{[]string{"xargs", "-n", "0"}, ""}, {[]string{"xargs", "-n"}, ""}, {[]string{"xargs", "-n99999999999999"}, ""},
		{[]string{"xargs", "-I", "{}", "echo"}, ""}, {[]string{"xargs", "sh"}, ""}, {[]string{"xargs", "/bin/echo"}, ""},
		{[]string{"xargs", "xargs"}, ""}, {[]string{"xargs", "cd"}, ""}, {[]string{"xargs", "printf"}, "%s"},
		{[]string{"xargs"}, "'open"}, {[]string{"xargs"}, "end\\"}, {[]string{"xargs"}, "a\x00b"},
		{[]string{"xargs", "printf", "%999999s"}, "x"},
	} {
		out, status, err, _ := filesTestCall(t, nil, tc.input, tc.args...)
		if err == nil || status == 0 || out != "" {
			t.Fatalf("%v input=%q accepted: %d %v %q", tc.args, tc.input, status, err, out)
		}
	}
	dir := wstestutil.CanonicalTempDir(t)
	for _, script := range []string{`echo sh | xargs sh`, `xargs xargs`, `xargs "$PWD"`, `xargs printf`, `xargs echo >out`} {
		if _, err := Run(context.Background(), Options{Dir: dir, Guard: &pipeTestGuard{}, Script: script}); err == nil {
			t.Fatalf("admitted %s", script)
		}
	}
}

func TestPipeXargsTrustedExtensionAndClosedInput(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	var calls [][]string
	extension := func(ctx context.Context, vfs VFS, in io.Reader, out, stderr io.Writer, b Budget, args, env []string) (int, error) {
		data, err := io.ReadAll(in)
		if err != nil || len(data) != 0 {
			return 1, errors.New("target did not receive EOF")
		}
		calls = append(calls, append([]string(nil), args...))
		if len(env) == 0 || vfs.Dir() != dir {
			return 1, errors.New("missing invocation services")
		}
		_, err = io.WriteString(out, args[len(args)-1]+"\n")
		return 0, err
	}
	result, err := Run(context.Background(), Options{Dir: dir, Guard: &pipeTestGuard{}, Extensions: map[string]ExtensionBuiltin{"capture": extension}, Script: `printf '%s\n' a b | xargs -n1 capture fixed`})
	if err != nil || result.ExitCode != 0 || result.Stdout != "a\nb\n" || !reflect.DeepEqual(calls, [][]string{{"capture", "fixed", "a"}, {"capture", "fixed", "b"}}) {
		t.Fatalf("dispatch: %+v %v %v", result, err, calls)
	}
	result, err = Run(context.Background(), Options{Dir: dir, Guard: &pipeTestGuard{}, Script: `echo abc | xargs cat`})
	if err != nil || result.ExitCode == 0 {
		t.Fatalf("cat should inspect literal filename: %+v %v", result, err)
	}
	result, err = Run(context.Background(), Options{Dir: dir, Guard: &pipeTestGuard{}, Script: `echo '-' | xargs cat`})
	if err != nil || result.ExitCode != 0 || result.Stdout != "" {
		t.Fatalf("cat consumed xargs input: %+v %v", result, err)
	}
}

func TestPipeXargsBoundsAndRecursion(t *testing.T) {
	_, status, err, _ := filesTestCall(t, nil, strings.Repeat("x", maxWordBytes+1), "xargs")
	if status == 0 || err == nil {
		t.Fatal("oversized input word accepted")
	}
	_, status, err, reasons := filesTestCall(t, nil, strings.Repeat("a ", maxArguments+1), "xargs", "-n1", "true")
	if status == 0 || err == nil || len(reasons) != 1 || reasons[0] != "xargs_invocation_limit" {
		t.Fatalf("invocation limit %d %v %v", status, err, reasons)
	}
	ctx := context.WithValue(context.Background(), commandTableKey{}, commandTable(coreBuiltins))
	ctx = context.WithValue(ctx, literalDispatchKey{}, true)
	var out bytes.Buffer
	status, err = xargsBuiltin(ctx, nil, strings.NewReader("a"), &out, io.Discard, &textTestBudget{}, []string{"xargs"}, nil)
	if status == 0 || err == nil || out.Len() != 0 {
		t.Fatal("nested dispatch accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ctx = context.WithValue(ctx, commandTableKey{}, commandTable(coreBuiltins))
	status, err = xargsBuiltin(ctx, nil, strings.NewReader(""), &out, io.Discard, &textTestBudget{}, []string{"xargs", "-r"}, nil)
	if status == 0 || err == nil {
		t.Fatal("cancellation ignored")
	}
}

func TestPipeXargsBatchBounds(t *testing.T) {
	ctx := context.WithValue(context.Background(), commandTableKey{}, commandTable{"capture": func(_ context.Context, _ VFS, in io.Reader, _, _ io.Writer, _ Budget, args, _ []string) (int, error) {
		if err := checkArgumentBounds(args); err != nil {
			return 1, err
		}
		return 0, nil
	}})
	var out bytes.Buffer
	input := strings.Repeat(strings.Repeat("x", maxWordBytes)+" ", 20)
	status, err := xargsBuiltin(ctx, nil, strings.NewReader(input), &out, io.Discard, &textTestBudget{}, []string{"xargs", "-n4096", "capture"}, nil)
	if status != 0 || err != nil {
		t.Fatalf("byte batching: %d %v", status, err)
	}
}
