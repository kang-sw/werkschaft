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

func TestPipeDiffFormats(t *testing.T) {
	for _, tc := range []struct {
		name, left, right string
		options           []string
		want              string
		status            int
	}{
		{"equal", "a\n", "a\n", nil, "", 0},
		{"equal-empty", "", "", nil, "", 0},
		{"equal-report", "a\n", "a\n", []string{"-s"}, "Files a and b are identical\n", 0},
		{"brief", "a\n", "b\n", []string{"-q"}, "Files a and b differ\n", 1},
		{"normal-change", "a\nb\nc\n", "a\nB\nc\n", nil, "2c2\n< b\n---\n> B\n", 1},
		{"normal-add", "", "b\n", nil, "0a1\n> b\n", 1},
		{"normal-delete", "a\n", "", nil, "1d0\n< a\n", 1},
		{"normal-add-end", "a\n", "a\nb\n", nil, "1a2\n> b\n", 1},
		{"normal-delete-end", "a\nb\n", "a\n", nil, "2d1\n< b\n", 1},
		{"normal-add-middle", "a\nc\n", "a\nb\nc\n", nil, "1a2\n> b\n", 1},
		{"normal-multiple", "a\nb\n", "c\nd\n", nil, "1,2c1,2\n< a\n< b\n---\n> c\n> d\n", 1},
		{"unified-change", "a\nb\nc\n", "a\nB\nc\n", []string{"-u"}, "--- a\n+++ b\n@@ -1,3 +1,3 @@\n a\n-b\n+B\n c\n", 1},
		{"unified-zero-context", "a\nb\nc\n", "a\nB\nc\n", []string{"-U0"}, "--- a\n+++ b\n@@ -2 +2 @@\n-b\n+B\n", 1},
		{"unified-add-empty", "", "b\n", []string{"-u"}, "--- a\n+++ b\n@@ -0,0 +1 @@\n+b\n", 1},
		{"unified-delete-empty", "a\n", "", []string{"-u"}, "--- a\n+++ b\n@@ -1 +0,0 @@\n-a\n", 1},
		{"unified-add-start", "c\n", "b\nc\n", []string{"-U0"}, "--- a\n+++ b\n@@ -0,0 +1 @@\n+b\n", 1},
		{"unified-delete-start", "b\nc\n", "c\n", []string{"-U0"}, "--- a\n+++ b\n@@ -1 +0,0 @@\n-b\n", 1},
		{"unified-add-end", "a\n", "a\nb\n", []string{"-U0"}, "--- a\n+++ b\n@@ -1,0 +2 @@\n+b\n", 1},
		{"unified-delete-end", "a\nb\n", "a\n", []string{"-U0"}, "--- a\n+++ b\n@@ -2 +1,0 @@\n-b\n", 1},
		{"newline-only", "x", "x\n", []string{"-u"}, "--- a\n+++ b\n@@ -1 +1 @@\n-x\n\\ No newline at end of file\n+x\n", 1},
		{"unterminated-context", "a\nb\nc", "a\nB\nc", []string{"-u"}, "--- a\n+++ b\n@@ -1,3 +1,3 @@\n a\n-b\n+B\n c\n\\ No newline at end of file\n", 1},
		{"normal-unterminated", "a", "b", nil, "1c1\n< a\n\\ No newline at end of file\n---\n> b\n\\ No newline at end of file\n", 1},
		{"separated-changes", "a\nb\nc\nd\n", "A\nb\nc\nD\n", []string{"-u"}, "--- a\n+++ b\n@@ -1,4 +1,4 @@\n-a\n-b\n-c\n-d\n+A\n+b\n+c\n+D\n", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vfs := &textTestFS{files: fstest.MapFS{"a": {Data: []byte(tc.left)}, "b": {Data: []byte(tc.right)}}}
			args := append(append([]string{"diff"}, tc.options...), "a", "b")
			var out bytes.Buffer
			status, err := diffBuiltin(context.Background(), vfs, strings.NewReader(""), &out, io.Discard, &textTestBudget{}, args, nil)
			if status != tc.status || err != nil || out.String() != tc.want || vfs.opened != vfs.closed {
				t.Fatalf("status=%d err=%v out=%q handles=%d/%d want %d %q", status, err, out.String(), vfs.opened, vfs.closed, tc.status, tc.want)
			}
		})
	}
}

func TestPipeDiffStdinAndComposition(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "a", "a\nb\n")
	pipeTestFile(t, dir, "b", "a\nB\n")
	for _, tc := range []struct {
		script, want string
		status       int
	}{
		{"cat a | diff -u - b", "--- -\n+++ b\n@@ -1,2 +1,2 @@\n a\n-b\n+B\n", 1},
		{"diff -u a b | grep '^+' | head -n2", "+++ b\n+B\n", 0},
		{"diff a a && echo same", "same\n", 0},
		{"diff a b || echo different", "2c2\n< b\n---\n> B\ndifferent\n", 0},
		{"cat a | diff - -", "", 0},
	} {
		got := pipeShellRun(t, dir, tc.script)
		if got.ExitCode != tc.status || got.Stdout != tc.want || got.Stderr != "" {
			t.Fatalf("%s: got %+v want %d %q", tc.script, got, tc.status, tc.want)
		}
	}
}

func TestPipeDiffErrorsAndLimits(t *testing.T) {
	for _, args := range [][]string{{"diff"}, {"diff", "a"}, {"diff", "a", "b", "c"}, {"diff", "--external", "a", "b"}, {"diff", "-U-1", "a", "b"}, {"diff", "-U999999999999999", "a", "b"}, {"diff", "a", "missing"}} {
		vfs := &textTestFS{files: fstest.MapFS{"a": {}}}
		status, err := diffBuiltin(context.Background(), vfs, strings.NewReader(""), io.Discard, io.Discard, &textTestBudget{}, args, nil)
		if status != 2 || err == nil || vfs.opened != vfs.closed {
			t.Fatalf("%v: status=%d err=%v handles=%d/%d", args, status, err, vfs.opened, vfs.closed)
		}
	}
	for _, tc := range []struct{ data, reason string }{
		{strings.Repeat("\n", textRecordLimit+1), "text_record_limit"},
		{strings.Repeat("x", textLineLimit+1), "text_line_limit"},
	} {
		vfs := &textTestFS{files: fstest.MapFS{"a": {Data: []byte(tc.data)}, "b": {}}}
		budget := &textTestBudget{}
		status, err := diffBuiltin(context.Background(), vfs, strings.NewReader(""), io.Discard, io.Discard, budget, []string{"diff", "a", "b"}, nil)
		if status != 2 || err == nil || len(budget.reasons) != 1 || budget.reasons[0] != tc.reason || vfs.opened != vfs.closed {
			t.Fatalf("status=%d err=%v reasons=%v handles=%d/%d", status, err, budget.reasons, vfs.opened, vfs.closed)
		}
	}
}

func TestPipeDiffCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	in := &textCancelReader{src: strings.NewReader("a\nb"), cancel: cancel}
	status, err := diffBuiltin(ctx, &textTestFS{}, in, io.Discard, io.Discard, &textTestBudget{}, []string{"diff", "-", "-"}, nil)
	if status != 2 || !errors.Is(err, context.Canceled) {
		t.Fatalf("status=%d err=%v", status, err)
	}
}
