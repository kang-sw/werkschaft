package wsfspipe

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type textTestBudget struct{ reasons []string }

func (b *textTestBudget) Fail(reason string) { b.reasons = append(b.reasons, reason) }

type textTestFS struct {
	files          fstest.MapFS
	opened, closed int
}
type textTestFile struct {
	fs.File
	owner *textTestFS
}

func (f *textTestFile) Close() error { f.owner.closed++; return f.File.Close() }
func (v *textTestFS) Dir() string    { return "." }
func (v *textTestFS) Open(path string) (io.ReadCloser, error) {
	f, err := v.files.Open(path)
	if err != nil {
		return nil, err
	}
	v.opened++
	return &textTestFile{File: f, owner: v}, nil
}
func (v *textTestFS) Stat(path string) (fs.FileInfo, error) { return fs.Stat(v.files, path) }
func (v *textTestFS) ReadDir(string) ([]Entry, error) {
	return nil, errors.New("unexpected directory read")
}

func TestPipeTextFilters(t *testing.T) {
	for _, tc := range []struct {
		args        []string
		input, want string
	}{
		{[]string{"head"}, "a\nb", "a\nb"},
		{[]string{"head", "-n1"}, "a\nb", "a\n"},
		{[]string{"head", "-n", "0"}, "a\n", ""},
		{[]string{"head", "-c2"}, "abc\n", "ab"},
		{[]string{"tail", "-n1"}, "a\nb", "b"},
		{[]string{"tail", "-n2"}, "a\nb\nc\n", "b\nc\n"},
		{[]string{"tail", "-c3"}, "abcdef", "def"},
		{[]string{"tail", "-c0"}, "abcdef", ""},
		{[]string{"tail", "-c7"}, "abc", "abc"},
		{[]string{"tail", "-n+2"}, "a\nb\nc", "b\nc"},
		{[]string{"tail", "-c+3"}, "abcdef", "cdef"},
		{[]string{"wc"}, "a b\nc", "1 3 5\n"},
		{[]string{"wc", "-clmw"}, "é 界\nx", "1 3 5 8\n"},
		{[]string{"wc", "-m"}, "\xffx", "2\n"},
		{[]string{"sort"}, "b\na\nb", "a\nb\nb\n"},
		{[]string{"sort", "-ru"}, "b\na\nb", "b\na\n"},
		{[]string{"sort", "-n"}, "10\n2\n-3\n.12\n.12001\n.012\n", "-3\n.012\n.12\n.12001\n2\n10\n"},
		{[]string{"sort", "-nu"}, "02\n2\n-0\n0.0\n", "-0\n02\n"},
		{[]string{"sort", "-n"}, "99999999999999999999\n100000000000000000000\n", "99999999999999999999\n100000000000000000000\n"},
		{[]string{"uniq"}, "a\na\nb", "a\nb\n"},
		{[]string{"uniq", "-c"}, "a\na\nb", "      2 a\n      1 b\n"},
		{[]string{"uniq", "-d"}, "a\na\nb", "a\n"},
		{[]string{"uniq", "-u"}, "a\na\nb", "b\n"},
		{[]string{"uniq", "-ud"}, "a\na\nb", ""},
		{[]string{"cut", "-d:", "-f2,1,2"}, "a:b:c\nx:y", "a:b\nx:y"},
		{[]string{"cut", "-f2-"}, "a\tb\tc\nalone", "b\tc\nalone"},
		{[]string{"cut", "-s", "-d:", "-f1"}, "no\nx:y\n", "x\n"},
		{[]string{"cut", "-c2-3,1"}, "é界z\n", "é界z\n"},
		{[]string{"cut", "-b2-3"}, "abcd", "bc"},
		{[]string{"cut", "-c-2,4-"}, "abcdef\n", "abdef\n"},
		{[]string{"tr", "a-z", "A-Z"}, "hello\n", "HELLO\n"},
		{[]string{"tr", "[:lower:]", "[:upper:]"}, "héllo\n", "HéLLO\n"},
		{[]string{"tr", "-d", "0-9"}, "a12b3", "ab"},
		{[]string{"tr", "-s", "[:space:]"}, "a  \t\tb\n\n", "a \tb\n"},
		{[]string{"tr", "-ds", "0-9", "a"}, "aa1aaa", "a"},
		{[]string{"tr", "ab", "x"}, "abc", "xxc"},
		{[]string{"tr", "-cd", "a-z"}, "a1B2c\n", "ac"},
		{[]string{"tr", "\\000-\\002", "x"}, "\x00\x01\x02\x03", "xxx\x03"},
		{[]string{"head"}, "", ""},
		{[]string{"tail"}, "", ""},
		{[]string{"wc"}, "", "0 0 0\n"},
		{[]string{"sort"}, "", ""},
		{[]string{"uniq"}, "\n\n", "\n"},
		{[]string{"cut", "-c1"}, "\n", "\n"},
		{[]string{"tr", "a", "b"}, "", ""},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			var out, stderr bytes.Buffer
			budget := &textTestBudget{}
			status, err := coreBuiltins[tc.args[0]](context.Background(), &textTestFS{}, strings.NewReader(tc.input), &out, &stderr, budget, tc.args, nil)
			if err != nil || status != 0 || out.String() != tc.want || stderr.Len() != 0 || len(budget.reasons) != 0 {
				t.Fatalf("status=%d err=%v out=%q stderr=%q reasons=%v; want %q", status, err, out.String(), stderr.String(), budget.reasons, tc.want)
			}
		})
	}
}

func TestPipeTextFileInputs(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"head", "-n1", "a", "-", "b"}, "==> a <==\na\n\n==> standard input <==\ns\n==> b <==\nb"},
		{[]string{"tail", "-qn1", "a", "-", "b"}, "end\nsb"},
		{[]string{"wc", "-c", "a", "-", "b"}, "6 a\n1 -\n1 b\n8 total\n"},
		{[]string{"sort", "a", "-", "b"}, "a\nb\nend\ns\n"},
		{[]string{"uniq", "a"}, "a\nend\n"},
		{[]string{"cut", "-c1", "a", "-", "b"}, "a\ne\nsb"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			vfs := &textTestFS{files: fstest.MapFS{"a": {Data: []byte("a\nend\n")}, "b": {Data: []byte("b")}}}
			var out bytes.Buffer
			status, err := coreBuiltins[tc.args[0]](context.Background(), vfs, strings.NewReader("s"), &out, io.Discard, &textTestBudget{}, tc.args, nil)
			if status != 0 || err != nil || out.String() != tc.want || vfs.opened != vfs.closed {
				t.Fatalf("status=%d err=%v output=%q handles=%d/%d want %q", status, err, out.String(), vfs.opened, vfs.closed, tc.want)
			}
		})
	}
}

func TestPipeTextMalformed(t *testing.T) {
	for _, args := range [][]string{
		{"head", "-n"}, {"head", "-c-1"}, {"head", "-n999999999999999999999"},
		{"tail", "-c", "NaN"}, {"head", "--bytes=1"}, {"wc", "-z"},
		{"sort", "-o", "file"}, {"sort", "--random-sort"}, {"uniq", "input", "output"},
		{"cut", "-f0"}, {"cut", "-c3-1"}, {"cut", "-c-"}, {"cut", "-f1,,2"},
		{"cut", "-d::", "-f1"}, {"cut", "-c1", "-f2"}, {"cut", "-d:", "-c1"}, {"cut"},
		{"cut", "-f999999999999999999999999"},
		{"tr"}, {"tr", "a"}, {"tr", "a", ""}, {"tr", "z-a", "x"},
		{"tr", "[:nope:]", "x"}, {"tr", "a\\", "x"}, {"tr", "a", "b", "output"}, {"tr", "-d", "a", "b"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var out bytes.Buffer
			status, err := coreBuiltins[args[0]](context.Background(), &textTestFS{}, strings.NewReader("input"), &out, io.Discard, &textTestBudget{}, args, nil)
			if status == 0 || err == nil || out.Len() != 0 {
				t.Fatalf("status=%d err=%v output=%q", status, err, out.String())
			}
		})
	}
}

func TestPipeTextComposition(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "input", "b:two\na:one\nb:two\nc:three")
	for _, tc := range []struct{ script, want string }{
		{"cat input | cut -d: -f1 | sort | uniq -c | head -n2", "      1 a\n      2 b\n"},
		{"cat input | tr a-z A-Z | grep -F TWO | wc -l", "2\n"},
		{"sort -r input | tail -n1", "a:one\n"},
		{"head -n2 input | tail -c6", "a:one\n"},
		{"cut -d: -f1 input | sort -ru | grep -v c", "b\na\n"},
	} {
		t.Run(tc.script, func(t *testing.T) {
			got := pipeShellRun(t, dir, tc.script)
			if got.ExitCode != 0 || got.Stdout != tc.want || got.Stderr != "" {
				t.Fatalf("got %+v want %q", got, tc.want)
			}
		})
	}
}

func TestPipeTextEarlyReaderClose(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "large", strings.Repeat("a\n", 100000))
	pipeTestFile(t, dir, "small", strings.Repeat("a\n", 1000))
	for _, tc := range []struct{ script, want string }{
		{"cat large | head -n1", "a\n"},
		{"tr a b <large | head -n1", "b\n"},
		{"sort small | head -n0", ""},
	} {
		got := pipeShellRun(t, dir, tc.script)
		if got.ExitCode != 0 || got.Stdout != tc.want || got.Stderr != "" {
			t.Fatalf("%s: %+v", tc.script, got)
		}
	}
}

type textCancelReader struct {
	src    io.Reader
	cancel context.CancelFunc
}

func (r *textCancelReader) Read(p []byte) (int, error) {
	n, err := r.src.Read(p)
	r.cancel()
	return n, err
}
func TestPipeTextCancellation(t *testing.T) {
	for _, args := range [][]string{{"head", "-n2"}, {"tail", "-n1"}, {"wc"}, {"sort"}, {"uniq"}, {"cut", "-c1"}, {"tr", "a", "b"}} {
		t.Run(args[0], func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			in := &textCancelReader{src: strings.NewReader("a\nb\n"), cancel: cancel}
			status, err := coreBuiltins[args[0]](ctx, &textTestFS{}, in, io.Discard, io.Discard, &textTestBudget{}, args, nil)
			if status == 0 || !errors.Is(err, context.Canceled) {
				t.Fatalf("status=%d err=%v", status, err)
			}
		})
	}
}

func TestPipeTextLimits(t *testing.T) {
	for _, tc := range []struct {
		args        []string
		input, code string
	}{
		{[]string{"sort"}, strings.Repeat("\n", textRecordLimit+1), "text_record_limit"},
		{[]string{"sort"}, strings.Repeat("x", textLineLimit+1), "text_line_limit"},
		{[]string{"tail", "-n65537"}, "", "text_record_limit"},
		{[]string{"uniq"}, strings.Repeat("x", textLineLimit+1), "text_line_limit"},
		{[]string{"cut", "-c1"}, strings.Repeat("x", textLineLimit+1), "text_line_limit"},
		{[]string{"tr", "a", "b"}, strings.Repeat("a", MaxInput+1), "text_input_limit"},
	} {
		t.Run(tc.args[0]+tc.code, func(t *testing.T) {
			budget := &textTestBudget{}
			status, err := coreBuiltins[tc.args[0]](context.Background(), &textTestFS{}, strings.NewReader(tc.input), io.Discard, io.Discard, budget, tc.args, nil)
			if status == 0 || err == nil || len(budget.reasons) != 1 || budget.reasons[0] != tc.code {
				t.Fatalf("status=%d err=%v reasons=%v", status, err, budget.reasons)
			}
		})
	}
	input := strings.Repeat("x", textLineLimit+1)
	for _, args := range [][]string{{"head", "-n1"}, {"tail", "-c1"}, {"wc", "-c"}} {
		budget := &textTestBudget{}
		status, err := coreBuiltins[args[0]](context.Background(), &textTestFS{}, strings.NewReader(input), io.Discard, io.Discard, budget, args, nil)
		if status != 0 || err != nil || len(budget.reasons) != 0 {
			t.Fatalf("%v: status=%d err=%v reasons=%v", args, status, err, budget.reasons)
		}
	}
}

func TestPipeTextStickyLimitAndGuard(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "many", strings.Repeat("\n", textRecordLimit+1))
	var reasons []string
	result, err := Run(context.Background(), Options{Dir: dir, Guard: &pipeTestGuard{}, Script: "sort many || true; echo forbidden", Report: func(code string) { reasons = append(reasons, code) }})
	if err != nil || result.ExitCode == 0 || strings.Contains(result.Stdout, "forbidden") || len(reasons) != 1 || reasons[0] != "text_record_limit" {
		t.Fatalf("result=%+v err=%v reasons=%v", result, err, reasons)
	}
	pipeTestFile(t, dir, "denied", "secret")
	for _, script := range []string{"head denied", "tail denied", "wc denied", "sort denied", "uniq denied", "cut -c1 denied", "grep s denied", "diff denied many"} {
		guard := &pipeTestGuard{path: func(path string) error {
			if strings.HasSuffix(path, "denied") {
				return errors.New("denied")
			}
			return nil
		}}
		result, err := Run(context.Background(), Options{Dir: dir, Guard: guard, Script: script + " || true; echo forbidden"})
		if err != nil || result.ExitCode == 0 || strings.Contains(result.Stdout, "secret") || strings.Contains(result.Stdout, "forbidden") {
			t.Fatalf("%s: result=%+v err=%v", script, result, err)
		}
	}
}

type textErrorReader struct{ sent bool }

func (r *textErrorReader) Read(p []byte) (int, error) {
	if r.sent {
		return 0, io.EOF
	}
	r.sent = true
	return copy(p, "partial"), io.ErrUnexpectedEOF
}
func TestPipeTextReadErrors(t *testing.T) {
	for _, args := range [][]string{{"head"}, {"tail"}, {"wc"}, {"sort"}, {"uniq"}, {"cut", "-c1"}, {"tr", "a", "b"}} {
		status, err := coreBuiltins[args[0]](context.Background(), &textTestFS{}, &textErrorReader{}, io.Discard, io.Discard, &textTestBudget{}, args, nil)
		if status == 0 || !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("%v: status=%d err=%v", args, status, err)
		}
	}
}

type textChunkReader struct {
	src   io.Reader
	chunk int
}

func (r *textChunkReader) Read(p []byte) (int, error) { return r.src.Read(p[:min(len(p), r.chunk)]) }

func TestPipeTextTailByteRing(t *testing.T) {
	for _, tc := range []struct {
		input string
		count int
	}{
		{"", MaxInput}, {"abc", MaxInput}, {"abc", 0}, {"abcdefgh", 1}, {"abcdefgh", 3}, {"abcdefgh", 5},
		{strings.Repeat("abcdefgh", 10000), 32769},
	} {
		for _, chunk := range []int{1, 3, 32768} {
			var out bytes.Buffer
			err := headtailBytes(context.Background(), &textChunkReader{src: strings.NewReader(tc.input), chunk: chunk}, &out, tc.count)
			want := tc.input[max(0, len(tc.input)-tc.count):]
			if err != nil || out.String() != want {
				t.Fatalf("count=%d chunk=%d err=%v output bytes=%d want bytes=%d", tc.count, chunk, err, out.Len(), len(want))
			}
		}
	}
}

type textCountReader struct {
	src  io.Reader
	read int
}

func (r *textCountReader) Read(p []byte) (int, error) {
	n, err := r.src.Read(p)
	r.read += n
	return n, err
}

func TestPipeTextEarlyProducerStops(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	input := strings.Repeat("a\n", 100000)
	reader := &textCountReader{src: strings.NewReader(input)}
	result, err := Run(context.Background(), Options{
		Dir: dir, Guard: &pipeTestGuard{}, Script: "produce | head -c1",
		Extensions: map[string]ExtensionBuiltin{"produce": func(ctx context.Context, _ VFS, _ io.Reader, out, _ io.Writer, _ Budget, _, _ []string) (int, error) {
			err := copyPipe(ctx, out, reader)
			return 7, err
		}},
	})
	if err != nil || result.ExitCode != 0 || result.Stdout != "a" || result.Stderr != "" || reader.read >= len(input) {
		t.Fatalf("result=%+v err=%v bytes read=%d/%d", result, err, reader.read, len(input))
	}
}

func TestPipeTextPipeErrorDisposition(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	for _, tc := range []struct {
		script     string
		failBudget bool
		wantStatus int
		wantStderr bool
	}{
		{"broken", false, 7, true},
		{"broken | head -c1", false, 0, false},
		{"broken | head -c1", true, 1, true},
	} {
		got, err := Run(context.Background(), Options{Dir: dir, Guard: &pipeTestGuard{}, Script: tc.script,
			Extensions: map[string]ExtensionBuiltin{"broken": func(_ context.Context, _ VFS, _ io.Reader, _, _ io.Writer, budget Budget, _, _ []string) (int, error) {
				if tc.failBudget {
					budget.Fail("text_input_limit")
				}
				return 7, io.ErrClosedPipe
			}},
		})
		if err != nil || got.ExitCode != tc.wantStatus || (got.Stderr != "") != tc.wantStderr {
			t.Fatalf("%s budget=%v: result=%+v err=%v", tc.script, tc.failBudget, got, err)
		}
	}
}
