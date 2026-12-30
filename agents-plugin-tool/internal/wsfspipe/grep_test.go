package wsfspipe

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPipeGrepBehavior(t *testing.T) {
	for _, tc := range []struct {
		args        []string
		input, want string
		status      int
	}{
		{[]string{"grep", "foo"}, "foo\nbar\nfood", "foo\nfood", 0},
		{[]string{"grep", "-Ein", "^(foo|bar)$"}, "FOO\nxx\nbar\n", "1:FOO\n3:bar\n", 0},
		{[]string{"grep", "a+"}, "aa\na+\n", "a+\n", 0},
		{[]string{"grep", "a\\+"}, "aa\na+\n", "aa\na+\n", 0},
		{[]string{"grep", "-F", "a.b"}, "a.b\naxb\n", "a.b\n", 0},
		{[]string{"grep", "-Fi", "É"}, "é\nx\n", "é\n", 0},
		{[]string{"grep", "-v", "foo"}, "foo\nbar", "bar", 0},
		{[]string{"grep", "-c", "x"}, "x\nx\ny\n", "2\n", 0},
		{[]string{"grep", "-c", "x"}, "", "0\n", 1},
		{[]string{"grep", "-e", "foo", "-e", "bar"}, "bar\nFOO\nfoo\n", "bar\nfoo\n", 0},
		{[]string{"grep", "-e", "foo\nbar"}, "bar\nfoo\n", "bar\nfoo\n", 0},
		{[]string{"grep", "-x", "foo"}, "food\nfoo\n", "foo\n", 0},
		{[]string{"grep", "-w", "foo"}, "food\nx foo!\n", "x foo!\n", 0},
		{[]string{"grep", "-w", "-"}, "a-b\n - \n", " - \n", 0},
		{[]string{"grep", "-q", "foo"}, "foo\n", "", 0},
		{[]string{"grep", "-m1", "x"}, "x\nx\n", "x\n", 0},
		{[]string{"grep", "-cm0", "x"}, "x\n", "0\n", 1},
		{[]string{"grep", ""}, "a\n\n", "a\n\n", 0},
		{[]string{"grep", "x"}, "", "", 1},
		{[]string{"grep", "-v", ""}, "a\n\n", "", 1},
		{[]string{"grep", "-E", "[[:digit:]]+"}, "a1\nx", "a1\n", 0},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			var out, stderr bytes.Buffer
			status, err := grepBuiltin(context.Background(), &textTestFS{}, strings.NewReader(tc.input), &out, &stderr, &textTestBudget{}, tc.args, nil)
			if status != tc.status || err != nil || out.String() != tc.want || stderr.Len() != 0 {
				t.Fatalf("status=%d err=%v out=%q stderr=%q want status=%d out=%q", status, err, out.String(), stderr.String(), tc.status, tc.want)
			}
		})
	}
}

func TestGrepWholeLineOverridesWord(t *testing.T) {
	for _, mode := range []struct {
		name, flag string
	}{
		{"basic", ""},
		{"extended", "-E"},
		{"fixed", "-F"},
	} {
		t.Run(mode.name, func(t *testing.T) {
			for _, tc := range []struct {
				name, flags, input, want string
				status                   int
			}{
				{"exact", "", "foo\n", "foo\n", 0},
				{"padded", "", " foo \n", "", 1},
				{"embedded", "", "food\nxfoo\nxfooy\n", "", 1},
				{"mixed", "", "foo\n foo \nfood\nxfoo\n", "foo\n", 0},
				{"inverted", "-v", "foo\n foo \nfood\nxfoo\n", " foo \nfood\nxfoo\n", 0},
				{"inverted_exact", "-v", "foo\n", "", 1},
				{"inverted_padded", "-v", " foo \n", " foo \n", 0},
				{"quiet_exact", "-q", "foo\n", "", 0},
				{"quiet_nonmatch", "-q", " foo \nfood\nxfoo\n", "", 1},
				{"count", "-c", "foo\n foo \nfood\nxfoo\n", "1\n", 0},
				{"count_nonmatch", "-c", " foo \nfood\nxfoo\n", "0\n", 1},
				{"inverted_count", "-vc", "foo\n foo \nfood\nxfoo\n", "3\n", 0},
				{"inverted_quiet_exact", "-vq", "foo\n", "", 1},
				{"inverted_quiet_padded", "-vq", " foo \n", "", 0},
			} {
				t.Run(tc.name, func(t *testing.T) {
					args := []string{"grep"}
					if mode.flag != "" {
						args = append(args, mode.flag)
					}
					args = append(args, "-wx")
					if tc.flags != "" {
						args = append(args, tc.flags)
					}
					args = append(args, "foo")
					var out, stderr bytes.Buffer
					status, err := grepBuiltin(context.Background(), &textTestFS{}, strings.NewReader(tc.input), &out, &stderr, &textTestBudget{}, args, nil)
					if status != tc.status || err != nil || out.String() != tc.want || stderr.Len() != 0 {
						t.Fatalf("status=%d err=%v out=%q stderr=%q want status=%d out=%q", status, err, out.String(), stderr.String(), tc.status, tc.want)
					}
				})
			}
		})
	}
}

func TestPipeGrepFiles(t *testing.T) {
	for _, tc := range []struct {
		args   []string
		want   string
		status int
	}{
		{[]string{"grep", "-n", "x", "a", "b"}, "a:1:x\nb:2:x\n", 0},
		{[]string{"grep", "-H", "x", "a"}, "a:x\n", 0},
		{[]string{"grep", "-h", "x", "a", "b"}, "x\nx\n", 0},
		{[]string{"grep", "-lc", "x", "a", "b"}, "a\nb\n", 0},
		{[]string{"grep", "-f", "patterns", "a", "b"}, "a:x\nb:y\nb:x\n", 0},
		{[]string{"grep", "-f", "empty", "a"}, "", 1},
		{[]string{"grep", "-H", "x", "-"}, "(standard input):x", 0},
		{[]string{"grep", "-l", "x", "-"}, "(standard input)\n", 0},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			vfs := &textTestFS{files: fstest.MapFS{"a": {Data: []byte("x\n")}, "b": {Data: []byte("y\nx\n")}, "patterns": {Data: []byte("x\ny")}, "empty": {}}}
			var out, stderr bytes.Buffer
			status, err := grepBuiltin(context.Background(), vfs, strings.NewReader("x"), &out, &stderr, &textTestBudget{}, tc.args, nil)
			if status != tc.status || err != nil || out.String() != tc.want || stderr.Len() != 0 || vfs.opened != vfs.closed {
				t.Fatalf("status=%d err=%v out=%q stderr=%q handles=%d/%d want %q", status, err, out.String(), stderr.String(), vfs.opened, vfs.closed, tc.want)
			}
		})
	}
}

func TestPipeGrepErrorsAndLimits(t *testing.T) {
	for _, args := range [][]string{{"grep"}, {"grep", "-e"}, {"grep", "-f"}, {"grep", "-o", "a"}, {"grep", "["}, {"grep", "-m-1", "a"}, {"grep", "-E", "(a)\\1"}, {"grep", "-E", "(ab){1000}(cd){1000}(ef){1000}(gh){1000}"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var out bytes.Buffer
			status, err := grepBuiltin(context.Background(), &textTestFS{}, strings.NewReader("a"), &out, io.Discard, &textTestBudget{}, args, nil)
			if status != 2 || err == nil || out.Len() != 0 {
				t.Fatalf("status=%d err=%v out=%q", status, err, out.String())
			}
		})
	}
	for _, tc := range []struct {
		args          []string
		input, reason string
	}{
		{[]string{"grep", "x"}, strings.Repeat("x", textLineLimit+1), "text_line_limit"},
		{[]string{"grep", strings.Repeat("x", 4097)}, "", "grep_pattern_limit"},
		{[]string{"grep", "-e", strings.Repeat("a\n", 129)}, "", "grep_pattern_limit"},
		{[]string{"grep", "-e", "a", "-e", "b", "-e", "c", "-e", "d", "-e", "e", "-e", "f"}, strings.Repeat(strings.Repeat("x", 1<<20)+"\n", 12), "grep_work_limit"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			budget := &textTestBudget{}
			status, err := grepBuiltin(context.Background(), &textTestFS{}, strings.NewReader(tc.input), io.Discard, io.Discard, budget, tc.args, nil)
			if status == 0 || err == nil || len(budget.reasons) != 1 || budget.reasons[0] != tc.reason {
				t.Fatalf("status=%d err=%v reasons=%v", status, err, budget.reasons)
			}
		})
	}
	for _, args := range [][]string{{"grep", "x", "missing"}, {"grep", "-s", "x", "missing"}} {
		var stderr bytes.Buffer
		status, err := grepBuiltin(context.Background(), &textTestFS{}, strings.NewReader(""), io.Discard, &stderr, &textTestBudget{}, args, nil)
		if status != 2 || err != nil || (stderr.Len() == 0) != (args[1] == "-s") {
			t.Fatalf("%v: status=%d err=%v stderr=%q", args, status, err, stderr.String())
		}
	}
}

func TestPipeGrepCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reader := &textCancelReader{src: strings.NewReader("a\nb"), cancel: cancel}
	status, err := grepBuiltin(ctx, &textTestFS{}, reader, io.Discard, io.Discard, &textTestBudget{}, []string{"grep", "a"}, nil)
	if status != 2 || !errors.Is(err, context.Canceled) {
		t.Fatalf("status=%d err=%v", status, err)
	}
}

func TestPipeGrepCompositionAndStatuses(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "input", "alpha\nBeta\nalpha\nnone")
	for _, tc := range []struct {
		script, want string
		status       int
	}{
		{"grep -Ei 'alpha|beta' input | sort | uniq -c", "      1 Beta\n      2 alpha\n", 0},
		{"grep z input", "", 1},
		{"grep '[' input", "", 2},
		{"cat input | grep -q Beta; echo matched", "matched\n", 0},
	} {
		got := pipeShellRun(t, dir, tc.script)
		if got.ExitCode != tc.status || got.Stdout != tc.want || (tc.status != 2 && got.Stderr != "") {
			t.Fatalf("%s: %+v want %d %q", tc.script, got, tc.status, tc.want)
		}
	}
}
