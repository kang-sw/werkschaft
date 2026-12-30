package wsfspipe

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func pipeSedRun(t *testing.T, ctx context.Context, dir, script string, guard Guard, report func(string)) Result {
	t.Helper()
	got, err := Run(ctx, Options{Dir: dir, Script: script, Guard: guard, Report: report, Extensions: map[string]ExtensionBuiltin{"sed": sedBuiltin}})
	if err != nil {
		t.Fatalf("sed admission: %v", err)
	}
	return got
}

func TestPipeSedBehavior(t *testing.T) {
	for _, tc := range []struct{ name, input, script, want string }{
		{"identity", "a\nb", `sed '' data`, "a\nb"},
		{"empty", "", `sed -n p data`, ""},
		{"blank", "\n", `sed -n p data`, "\n"},
		{"numeric_range", "a\nb\nc\nd", `sed -n '2,3p' data`, "b\nc\n"},
		{"last_unterminated", "a\nb\nc", `sed -n '$p' data`, "c"},
		{"last_terminated", "a\nb\nc\n", `sed -n '$p' data`, "c\n"},
		{"negation", "a\nb\nc\nd\n", `sed -n '2,3!p' data`, "a\nd\n"},
		{"delete", "a\nb\nc", `sed '2d' data`, "a\nc"},
		{"quit", "a\nb\nc\n", `sed '2q' data`, "a\nb\n"},
		{"quiet_quit", "a\nb\nc\n", `sed -n '1p;2q' data`, "a\n"},
		{"number", "a\nb", `sed -n '=' data`, "1\n2\n"},
		{"repeated_scripts", "a\nb\nc", `sed -n -e 1p -e '$p' data`, "a\nc"},
		{"attached_options", "a\nb\nc", `sed -ne1p -e'$p' data`, "a\nc"},
		{"newlines", "a\nb\nc", "sed -n '1p\n$p' data", "a\nc"},
		{"comments", "a\nb", "sed -n '# header\n1p; # comment\n$p' data", "a\nb"},
		{"replace_first", "aaa\n", `sed 's/a/X/' data`, "Xaa\n"},
		{"global", "aaa\n", `sed 's/a/X/g' data`, "XXX\n"},
		{"occurrence", "aaa\n", `sed 's/a/X/2' data`, "aXa\n"},
		{"occurrence_global", "aaaa\n", `sed 's/a/X/2g' data`, "aXXX\n"},
		{"global_occurrence", "aaaa\n", `sed 's/a/X/g3' data`, "aaXX\n"},
		{"no_occurrence", "aa\n", `sed -n 's/a/X/3p' data`, ""},
		{"fold_print", "aA\nb\n", `sed -n 's/a/X/gip' data`, "XX\n"},
		{"replacement_print", "a\nb\n", `sed 's/a/X/p' data`, "X\nX\nb\n"},
		{"extended", "aaab\n", `sed -En 's/(a+)(b)/[\2:&:\1]/p' data`, "[b:aaab:aaa]\n"},
		{"extended_alias", "aaab\n", `sed -rn 's/(a+)(b)/\2\1/p' data`, "baaa\n"},
		{"basic_capture", "aaab\n", `sed -n 's/\(a\+\)\(b\)/\2\1/p' data`, "baaa\n"},
		{"basic_literal_plus", "a+ aa\n", `sed 's/a+/X/g' data`, "X aa\n"},
		{"delimiter", "a/b\n", `sed 's|a/b|c\|d|' data`, "c|d\n"},
		{"escaped_slash", "a/b\n", `sed 's/a\/b/X/' data`, "X\n"},
		{"dot_delimiter", "a.b axb\n", `sed 's.a\.b.X.g' data`, "X axb\n"},
		{"plus_delimiter_basic", "a+b aab\n", `sed 's+a\+b+X+g' data`, "X aab\n"},
		{"plus_delimiter_extended", "a+b aab\n", `sed -E 's+a\+b+X+g' data`, "X aab\n"},
		{"amp_delimiter", "a\n", `sed 's&a&\&&' data`, "&\n"},
		{"literal_replacement", "a\n", `sed 's/\(a\)/\&\\\1$1/' data`, "&\\a$1\n"},
		{"unicode", "é界é\n", `sed 's/é/[&]/g' data`, "[é]界[é]\n"},
		{"translate", "abcé\n", `sed 'y/abcé/XYZ界/' data`, "XYZ界\n"},
		{"translate_delimiter", "a\n", `sed 'y&a&\&&' data`, "&\n"},
		{"translate_newline", "ab\n", `sed 'y/a/\n/' data`, "\nb\n"},
		{"substitute_newline", "ab\n", `sed 's/a/X\nY/' data`, "X\nYb\n"},
		{"next", "a\nb\nc\nd\n", `sed 'n;s/./X/' data`, "a\nX\nc\nX\n"},
		{"next_quiet", "a\nb\nc\nd", `sed -n 'n;p' data`, "b\nd"},
		{"next_eof", "a", `sed 'n;p' data`, "a"},
		{"next_address", "a\nb\nc\nd\n", `sed -n 'n;2,3p' data`, "b\n"},
		{"next_then_substitute_address", "a\nb\nc\nd\n", `sed -n 'n;s/b/B/;/B/p' data`, "B\n"},
		{"substitute_then_address", "a\nb\n", `sed -n 's/a/z/;/z/p' data`, "z\n"},
		{"address_reuse", "a\nb\na\n", `sed -n '/a/s//X/p' data`, "X\nX\n"},
		{"substitute_reuse", "a\nb\n", `sed -n 's/a/A/;//p' data`, ""},
		{"runtime_reuse", "ab\n", `sed -n '/a/p;99s/b/c/;s//X/p' data`, "ab\nXb\n"},
		{"empty_matches", "bbb\n", `sed 's/a*/X/g' data`, "XbXbXbX\n"},
		{"empty_after_nonempty", "ab\n", `sed 's/a*/X/g' data`, "XbX\n"},
		{"empty_unicode", "é界\n", `sed 's/x*/X/g' data`, "XéX界X\n"},
		{"anchor_begin", "abc\n", `sed 's/^/X/g' data`, "Xabc\n"},
		{"anchor_alternation", "aab\n", `sed -E 's/^a|b/X/g' data`, "XaX\n"},
		{"anchor_end", "abc\n", `sed 's/$/X/g' data`, "abcX\n"},
		{"word_boundary", "ab cd\n", `sed 's/\b/X/g' data`, "XabX XcdX\n"},
		{"longest_alternative", "ab\n", `sed -E 's/a|ab/X/' data`, "X\n"},
		{"longest_capture", "ab\n", `sed -E 's/(a|ab)/[\1]/' data`, "[ab]\n"},
		{"unmatched_capture", "b\n", `sed -E 's/(a)?b/[\1]/' data`, "[]\n"},
		{"invalid_utf8_transport", "\xffa\n", `sed 'y/a/b/' data`, "\ufffdb\n"},
		{"stdin", "unused", `printf 'a\nb' | sed -n '$p' -`, "b"},
		{"redirection", "a\nb", `sed -n '$p' < data`, "b"},
		{"end_options", "a\nb", `sed -n -- '$p' data`, "b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			pipeTestFile(t, dir, "data", tc.input)
			got := pipeSedRun(t, context.Background(), dir, tc.script, &pipeTestGuard{}, nil)
			if got.ExitCode != 0 || got.Stdout != tc.want || got.Stderr != "" {
				t.Fatalf("result=%+v want=%q", got, tc.want)
			}
		})
	}
}

func TestPipeSedRanges(t *testing.T) {
	for _, tc := range []struct{ name, input, script, want string }{
		{"regex_end_later", "a\na\nx\na\nz\n", `sed -n '/a/,/a/p' data`, "a\na\na\nz\n"},
		{"numeric_single_use", "a\na\na\na\n", `sed -n '1,/a/p' data`, "a\na\n"},
		{"reverse_numeric", "a\nb\nc\nd\n", `sed -n '3,1p' data`, "c\n"},
		{"regex_numeric_end", "a\nx\na\nx\na\n", `sed -n '/a/,3p' data`, "a\nx\na\na\n"},
		{"numeric_last", "a\nb\nc", `sed -n '2,$p' data`, "b\nc"},
		{"last_regex", "a\nb\nc", `sed -n '$,/x/p' data`, "c"},
		{"single_negated_regex", "a\nb\na", `sed -n '/a/!p' data`, "b\n"},
		{"negated_range_state", "a\nx\nz\na\nz\ny\n", `sed -n '/a/,/z/!p' data`, "y\n"},
		{"ranges_independent", "a\nb\nc\nd\n", `sed -n -e '1,2p' -e '3,4p' data`, "a\nb\nc\nd\n"},
		{"range_sees_mutation", "a\nx\ny\nz\n", `sed -n 's/y/z/;/a/,/z/p' data`, "a\nx\nz\n"},
		{"range_next_crosses_start", "a\nb\nc\nd\n", `sed -n 'n;1,3p' data`, "b\n"},
		{"range_next_crosses_end", "a\nb\nc\nd\ne\nf\n", `sed -n 'n;1,3p' data`, "b\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			pipeTestFile(t, dir, "data", tc.input)
			got := pipeSedRun(t, context.Background(), dir, tc.script, &pipeTestGuard{}, nil)
			if got.ExitCode != 0 || got.Stdout != tc.want || got.Stderr != "" {
				t.Fatalf("result=%+v want=%q", got, tc.want)
			}
		})
	}
}

func TestPipeSedMultipleInputs(t *testing.T) {
	for _, tc := range []struct{ script, want string }{
		{`sed -n '=' one empty two`, "1\n2\n3\n"},
		{`sed -n '2,$p' one empty two`, "b\nc"},
		{`sed -n '$p' one two empty`, "c"},
		{`sed -n 'n;p' one two`, "b\n"},
		{`printf 's\nt' | sed -n '=' one - two -`, "1\n2\n3\n4\n5\n"},
		{`sed -n p unterminated two`, "ub\nc"},
		{`sed -n '$p' unterminated two`, "c"},
		{`sed -n '$p' unterminated empty`, "u"},
		{`sed -n '$p' empty`, ""},
		{`cd sub; sed -n p data`, "sub"},
	} {
		t.Run(tc.script, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			for name, data := range map[string]string{"one": "a\n", "two": "b\nc", "empty": "", "unterminated": "u"} {
				pipeTestFile(t, dir, name, data)
			}
			if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
				t.Fatal(err)
			}
			pipeTestFile(t, filepath.Join(dir, "sub"), "data", "sub")
			got := pipeSedRun(t, context.Background(), dir, tc.script, &pipeTestGuard{}, nil)
			if got.ExitCode != 0 || got.Stdout != tc.want || got.Stderr != "" {
				t.Fatalf("result=%+v want=%q", got, tc.want)
			}
		})
	}
}

func TestPipeSedDenials(t *testing.T) {
	for _, script := range []string{
		`sed -i p data`, `sed -ip data`, `sed --in-place p data`, `sed -f private-script data`,
		`sed -nfprivate-script data`, `sed --file=private-script data`,
		`sed 'w private-target' data`, `sed 'W private-target' data`,
		`sed 'r private-secret' data`, `sed 'R private-secret' data`, `sed 'e private-command' data`,
		`sed '99r private-secret' data`, `sed '99s/a/b/e' data`,
		`sed 's/a/b/w private-target' data`, `sed 's/a/b/ew private-target' data`,
		`sed 's/a/b/ge' data`, `sed 's/a/b/2w private-target' data`,
		`sed 'p;w private-target' data`, `sed -e p -e 'r private-secret' data`,
		`sed h data`, `sed H data`, `sed g data`, `sed G data`, `sed x data`,
		`sed ':loop;b loop' data`, `sed 'b' data`, `sed t data`, `sed T data`,
		`sed '{p;}' data`, `sed N data`, `sed D data`, `sed P data`, `sed 'a text' data`,
	} {
		t.Run(script, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			pipeTestFile(t, dir, "data", "a\n")
			pipeTestFile(t, dir, "private-secret", "private-host-value")
			pipeTestFile(t, dir, "private-target", "unchanged")
			guard := &pipeTestGuard{path: func(path string) error {
				if filepath.Base(path) == "data" {
					t.Error("invalid script opened input")
				}
				return nil
			}}
			got := pipeSedRun(t, context.Background(), dir, script, guard, nil)
			if got.ExitCode == 0 || got.Stdout != "" || !strings.Contains(got.Stderr, "unsupported read-only") || strings.Contains(got.Stderr, "private") {
				t.Fatalf("unsafe or silent denial: %+v", got)
			}
			data, err := os.ReadFile(filepath.Join(dir, "private-target"))
			if err != nil || string(data) != "unchanged" {
				t.Fatalf("write escaped: %q %v", data, err)
			}
		})
	}
}

func TestPipeSedInvalidScripts(t *testing.T) {
	for _, script := range []string{
		`sed`, `sed -e`, `sed -n '0p' data`, `sed -n '1,' data`, `sed -n '1,,2p' data`,
		`sed -n '1' data`, `sed -n '1,2q' data`, `sed -n '!!p' data`,
		`sed -n 's/a/b' data`, `sed -n 's/[a/b/' data`, `sed -n 's/a/\1/' data`,
		`sed -n 's/a/b/0' data`, `sed -n 's/a/b/2g3' data`, `sed -n 's/a/b/gg' data`,
		`sed -n 's/a/b/999999999999999999999999999999999' data`,
		`sed -n 'y/ab/c/' data`, `sed -n 's/a/\L/' data`,
		`sed -n '//p' data`, `sed -n 's//x/' data`, `sed -n 's//x/i' data`,
		`sed -n 's/\(a\)\1/b/' data`,
	} {
		t.Run(script, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			pipeTestFile(t, dir, "data", "a\n")
			got := pipeSedRun(t, context.Background(), dir, script, &pipeTestGuard{}, nil)
			if got.ExitCode == 0 || got.Stderr == "" || got.Stdout != "" {
				t.Fatalf("malformed script succeeded: %+v", got)
			}
		})
	}
}

func TestPipeSedVFSBypass7(t *testing.T) {
	for _, phase := range []string{"path", "opened"} {
		t.Run(phase, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			pipeTestFile(t, dir, "protected", "private-value")
			checks := 0
			guard := &pipeTestGuard{}
			if phase == "path" {
				guard.path = func(path string) error {
					if filepath.Base(path) == "protected" {
						checks++
						return errors.New("private-path")
					}
					return nil
				}
			} else {
				guard.opened = func(f *os.File, _ fs.FileInfo) (string, error) {
					if filepath.Base(f.Name()) == "protected" {
						checks++
						return "", errors.New("private-opened")
					}
					return f.Name(), nil
				}
			}
			got := pipeSedRun(t, context.Background(), dir, `sed -n p protected; true`, guard, nil)
			if got.ExitCode == 0 || got.Stdout != "" || checks != 1 || strings.Contains(got.Stderr, "private") {
				t.Fatalf("VFS bypass: %+v checks=%d", got, checks)
			}
		})
	}
}

type sedCountingReader struct {
	io.Reader
	segment, reads, bytes, maxRequest int
}

func (r *sedCountingReader) Read(p []byte) (int, error) {
	r.reads++
	r.maxRequest = max(r.maxRequest, len(p))
	if r.segment > 0 && len(p) > r.segment {
		p = p[:r.segment]
	}
	n, err := r.Reader.Read(p)
	r.bytes += n
	return n, err
}

type sedCountingFS struct {
	*textTestFS
	reader *sedCountingReader
}

func (v *sedCountingFS) Open(path string) (io.ReadCloser, error) {
	file, err := v.textTestFS.Open(path)
	if err != nil {
		return nil, err
	}
	v.reader.Reader = file
	return struct {
		io.Reader
		io.Closer
	}{v.reader, file}, nil
}

func TestPipeSedQuitDoesNotConsumeRemainder(t *testing.T) {
	for _, mode := range []string{"stdin", "file"} {
		for _, segment := range []int{2, 32 << 10} {
			for _, tc := range []struct{ script, want string }{
				{"q", "a\n"}, {"1q;$p", "a\n"}, {"n;q", "a\nb\n"},
				{"s/a/A/;q", "A\n"}, {"$!q", "a\n"},
			} {
				t.Run(fmt.Sprintf("%s/%d/%s", mode, segment, tc.script), func(t *testing.T) {
					src := &sedCountingReader{Reader: strings.NewReader("a\nb\nc\n"), segment: segment}
					files := &sedCountingFS{textTestFS: &textTestFS{files: fstest.MapFS{
						"data":   {Data: []byte("a\nb\nc\n")},
						"unused": {Data: []byte("secret")},
					}}, reader: src}
					operand, wantOpens := "-", 0
					if mode == "file" {
						operand, wantOpens = "data", 1
					}
					var out bytes.Buffer
					budget := &textTestBudget{}
					status, err := sedBuiltin(context.Background(), files, src, &out, io.Discard, budget, []string{"sed", tc.script, operand, "unused"}, nil)
					wantReads := 1
					if segment == 2 && (tc.script == "n;q" || tc.script == "$!q") {
						wantReads = 2 // n consumes another record; an evaluated $ probes EOF lazily.
					}
					if status != 0 || err != nil || out.String() != tc.want || src.reads != wantReads || src.maxRequest > 32<<10 || files.opened != wantOpens || files.closed != wantOpens || len(budget.reasons) != 0 {
						t.Fatalf("q read ahead: status=%d err=%v out=%q reads=%d request=%d opens=%d closes=%d reasons=%v", status, err, out.String(), src.reads, src.maxRequest, files.opened, files.closed, budget.reasons)
					}
				})
			}
		}
	}
	// q must neither wait for EOF nor read another byte from an upstream stage.
	dir := wstestutil.CanonicalTempDir(t)
	got, err := Run(context.Background(), Options{Dir: dir, Script: `sedsource | sed q`, Guard: &pipeTestGuard{}, Extensions: map[string]ExtensionBuiltin{
		"sed": sedBuiltin,
		"sedsource": func(ctx context.Context, _ VFS, _ io.Reader, out, _ io.Writer, _ Budget, _, _ []string) (int, error) {
			if err := textWrite(ctx, out, "a\n"); err != nil {
				return 1, err
			}
			return 1, textWrite(ctx, out, "remainder")
		},
	}})
	if err != nil || got.ExitCode != 0 || got.Stdout != "a\n" || got.Stderr != "" {
		t.Fatalf("q pipeline: %+v %v", got, err)
	}
}

func TestPipeSedQuitBufferedReads(t *testing.T) {
	const lines = 65536
	input := strings.Repeat(strings.Repeat("a", 63)+"\n", lines+512)
	for _, mode := range []string{"stdin", "file"} {
		// Exercise both a record within a chunk and the final record in a chunk.
		for _, quit := range []int{lines - 1, lines} {
			t.Run(fmt.Sprintf("%s/%d", mode, quit), func(t *testing.T) {
				src := &sedCountingReader{Reader: strings.NewReader(input)}
				files := &sedCountingFS{textTestFS: &textTestFS{files: fstest.MapFS{
					"data": {Data: []byte(input)}, "unused": {Data: []byte("secret")},
				}}, reader: src}
				operand, wantOpens := "-", 0
				if mode == "file" {
					operand, wantOpens = "data", 1
				}
				var out bytes.Buffer
				budget := &textTestBudget{}
				status, err := sedBuiltin(context.Background(), files, src, &out, io.Discard, budget, []string{"sed", "-n", fmt.Sprintf("%dq", quit), operand, "unused"}, nil)
				wantReads := (quit*64 + (32 << 10) - 1) / (32 << 10)
				if status != 0 || err != nil || out.Len() != 0 || src.reads != wantReads || src.bytes != wantReads*(32<<10) || src.maxRequest > 32<<10 || files.opened != wantOpens || files.closed != wantOpens || len(budget.reasons) != 0 {
					t.Fatalf("buffered q: status=%d err=%v output=%d reads=%d want=%d bytes=%d request=%d opens=%d closes=%d reasons=%v", status, err, out.Len(), src.reads, wantReads, src.bytes, src.maxRequest, files.opened, files.closed, budget.reasons)
				}
			})
		}
	}
	// Cover the admitted VFS's real file handles and the io.Pipe transport too.
	for _, mode := range []string{"file", "pipe"} {
		t.Run("pipeline/"+mode, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			pipeTestFile(t, dir, "data", input)
			script := `sed -n '65536q' data unused`
			if mode == "pipe" {
				script = `cat data | sed -n '65536q' - unused`
			}
			got := pipeSedRun(t, context.Background(), dir, script, &pipeTestGuard{}, nil)
			if got.ExitCode != 0 || got.Stdout != "" || got.Stderr != "" {
				t.Fatalf("buffered q pipeline: %+v", got)
			}
		})
	}
}

func TestPipeSedLineLimit(t *testing.T) {
	for _, mode := range []string{"file", "pipe"} {
		for _, terminated := range []bool{false, true} {
			for _, extra := range []int{0, 1} {
				t.Run(fmt.Sprintf("%s/%t/%d", mode, terminated, extra), func(t *testing.T) {
					dir := wstestutil.CanonicalTempDir(t)
					input := strings.Repeat("a", sedSpaceLimit+extra)
					if terminated {
						input += "\n"
					}
					pipeTestFile(t, dir, "data", input)
					script := `sed -n d data; true`
					if mode == "pipe" {
						script = `sedsource | sed -n d; true`
					}
					var reasons []string
					got, err := Run(context.Background(), Options{Dir: dir, Script: script, Guard: &pipeTestGuard{}, Report: func(code string) { reasons = append(reasons, code) }, Extensions: map[string]ExtensionBuiltin{
						"sed": sedBuiltin,
						"sedsource": func(ctx context.Context, _ VFS, _ io.Reader, out, _ io.Writer, _ Budget, _, _ []string) (int, error) {
							return 0, textWrite(ctx, out, input)
						},
					}})
					if err != nil {
						t.Fatal(err)
					}
					if extra == 0 {
						if got.ExitCode != 0 || got.Stdout != "" || got.Stderr != "" || len(reasons) != 0 {
							t.Fatalf("exact line cap rejected: %+v reasons=%v", got, reasons)
						}
					} else if got.ExitCode == 0 || !reflect.DeepEqual(reasons, []string{"sed_line_limit"}) || !strings.Contains(got.Stderr, "sed_line_limit") {
						t.Fatalf("line cap missing: %+v reasons=%v", got, reasons)
					}
				})
			}
		}
	}
}

func TestPipeSedPatternLimit(t *testing.T) {
	for _, kind := range []string{"substitute", "backreference", "translate", "next"} {
		for _, extra := range []int{0, 1} {
			t.Run(fmt.Sprintf("%s/%d", kind, extra), func(t *testing.T) {
				dir := wstestutil.CanonicalTempDir(t)
				input := strings.Repeat("a", sedSpaceLimit-1+extra)
				script := `sed -n 's/^/X/;d' data; true`
				code := "sed_pattern_limit"
				switch kind {
				case "backreference":
					input = strings.Repeat("a", sedSpaceLimit/2+extra)
					script = `sed -n 's/\(.*\)/\1\1/;d' data; true`
				case "translate":
					input = strings.Repeat("a", sedSpaceLimit/3) + "x"
					if extra > 0 {
						input += "a"
					}
					script = `sed -n 'y/a/界/;d' data; true`
				case "next":
					input = "first\n" + strings.Repeat("a", sedSpaceLimit+extra)
					script = `sed -n 'n;d' data; true`
					code = "sed_line_limit"
				}
				pipeTestFile(t, dir, "data", input)
				var reasons []string
				got := pipeSedRun(t, context.Background(), dir, script, &pipeTestGuard{}, func(code string) { reasons = append(reasons, code) })
				if extra == 0 {
					if got.ExitCode != 0 || got.Stdout != "" || got.Stderr != "" || len(reasons) != 0 {
						t.Fatalf("exact pattern cap rejected: %+v reasons=%v", got, reasons)
					}
				} else if got.ExitCode == 0 || got.Stdout != "" || !reflect.DeepEqual(reasons, []string{code}) || !strings.Contains(got.Stderr, code) {
					t.Fatalf("pattern growth cap missing: %+v reasons=%v", got, reasons)
				}
			})
		}
	}
}

func TestPipeSedInstructionLimit(t *testing.T) {
	for _, kind := range []string{"records", "script", "matches"} {
		for _, extra := range []int{0, 1} {
			t.Run(fmt.Sprintf("%s/%d", kind, extra), func(t *testing.T) {
				dir := wstestutil.CanonicalTempDir(t)
				script := `sed -n d one two; true`
				program := ""
				switch kind {
				case "records":
					pipeTestFile(t, dir, "one", strings.Repeat("a\n", sedInstructionLimit/2))
					pipeTestFile(t, dir, "two", strings.Repeat("b\n", sedInstructionLimit/2+extra))
				case "script":
					program = strings.Repeat("1!p;", sedInstructionLimit+extra)
					script = `sed data; true`
					pipeTestFile(t, dir, "data", "a\n")
				case "matches":
					script = `sed -n 's/a/b/g' data; true`
					pipeTestFile(t, dir, "data", strings.Repeat("a", sedInstructionLimit-1+extra))
				}
				var reasons []string
				got, err := Run(context.Background(), Options{Dir: dir, Script: script, Guard: &pipeTestGuard{}, Report: func(code string) { reasons = append(reasons, code) }, Extensions: map[string]ExtensionBuiltin{
					"sed": func(ctx context.Context, vfs VFS, in io.Reader, out, errOut io.Writer, budget Budget, argv, env []string) (int, error) {
						if program != "" {
							argv = []string{"sed", "-n", program, "data"}
						}
						return sedBuiltin(ctx, vfs, in, out, errOut, budget, argv, env)
					},
				}})
				if err != nil {
					t.Fatal(err)
				}
				if extra == 0 {
					if got.ExitCode != 0 || got.Stdout != "" || got.Stderr != "" || len(reasons) != 0 {
						t.Fatalf("exact instruction cap rejected: %+v reasons=%v", got, reasons)
					}
				} else if got.ExitCode == 0 || !reflect.DeepEqual(reasons, []string{"sed_instruction_limit"}) || !strings.Contains(got.Stderr, "sed_instruction_limit") {
					t.Fatalf("instruction cap missing: %+v reasons=%v", got, reasons)
				}
			})
		}
	}
}

func TestPipeSedRegexLimits(t *testing.T) {
	for _, tc := range []struct{ name, pattern, input string }{
		{"program", strings.Repeat("ab{1000}", 9), "a\n"},
		{"work", strings.Repeat("a?", 64) + "z", strings.Repeat("a", 1<<20)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			pipeTestFile(t, dir, "data", tc.input)
			var reasons []string
			// NFA work on the 1 MiB workload needs the supported maximum budget.
			got, err := Run(context.Background(), Options{Dir: dir, Timeout: MaxTimeout, Script: `sed -En '/` + tc.pattern + `/p' data; true`, Guard: &pipeTestGuard{}, Report: func(code string) { reasons = append(reasons, code) }, Extensions: map[string]ExtensionBuiltin{"sed": sedBuiltin}})
			if err != nil {
				t.Fatal(err)
			}
			if got.ExitCode == 0 || !reflect.DeepEqual(reasons, []string{"sed_instruction_limit"}) {
				t.Fatalf("regex budget escaped: %+v reasons=%v", got, reasons)
			}
		})
	}
}

func TestPipeSedRegexReference(t *testing.T) {
	patterns := []string{`a`, `a|ab`, `(a|ab)(b?)`, `(a*)(a*)`, `(a)?b`, `a*`, `a?`, `a*b*`, `a.*z|b`, `.*`, `^`, `$`, `^a|b`, `\b`, `[^a]+`, `[[:alpha:]]+`, `(ab)*`, `(a|b)*`, `a{0,3}`, `((a)?b)+`, `é|界`, `(é?)(界*)`, `a.*?b`}
	inputs := []string{"", "a", "b", "ab", "aab", "abba", "baaaa", "abz", "bbb", "a b", "é界é", "\xffa", "a\nb"}
	for length := 1; length <= 5; length++ {
		for bits := 0; bits < 1<<length; bits++ {
			var input strings.Builder
			for bit := 0; bit < length; bit++ {
				input.WriteByte("ab"[(bits>>bit)&1])
			}
			inputs = append(inputs, input.String())
		}
	}
	for _, pattern := range patterns {
		t.Run(pattern, func(t *testing.T) {
			for _, input := range inputs {
				parser := sedParser{ctx: context.Background(), budget: &textTestBudget{}, extended: true}
				re, err := parser.compile(pattern, false)
				if err != nil {
					t.Fatal(err)
				}
				run := sedRun{ctx: context.Background(), budget: &textTestBudget{}}
				run.matcher.run = &run
				got, hit, err := run.matcher.find(re, input, 0)
				reference := regexp.MustCompile("(?s)" + pattern)
				reference.Longest()
				want := reference.FindStringSubmatchIndex(input)
				if err != nil || hit != (want != nil) || (hit && !reflect.DeepEqual(got[:len(want)], want)) {
					t.Fatalf("pattern=%q input=%q got=%v hit=%t err=%v want=%v", pattern, input, got[:2*(re.groups+1)], hit, err, want)
				}
				if !strings.Contains(input, "\n") {
					var out bytes.Buffer
					status, err := sedBuiltin(context.Background(), &textTestFS{}, strings.NewReader(input), &out, io.Discard, &textTestBudget{}, []string{"sed", "-E", "s@" + pattern + "@<&>@g"}, nil)
					wantText := reference.ReplaceAllStringFunc(input, func(match string) string { return "<" + match + ">" })
					// An empty input has no sed records, even if its regex matches empty.
					if input == "" {
						wantText = ""
					}
					if status != 0 || err != nil || out.String() != wantText {
						t.Fatalf("global pattern=%q input=%q status=%d err=%v got=%q want=%q", pattern, input, status, err, out.String(), wantText)
					}
				}
			}
		})
	}
}

func TestPipeSedEmptyMatchWork(t *testing.T) {
	parser := sedParser{ctx: context.Background(), budget: &textTestBudget{}, script: `s/x*/X/g`}
	commands, err := parser.commands()
	if err != nil {
		t.Fatal(err)
	}
	run := sedRun{ctx: context.Background(), budget: &textTestBudget{}, body: strings.Repeat("a", 10000)}
	run.matcher.run = &run
	got, changed, err := run.substitute(&commands[0])
	if err != nil || !changed || got != strings.Repeat("Xa", 10000)+"X" || run.work > 100*len(run.body) {
		t.Fatalf("empty-match progress/work: changed=%t err=%v bytes=%d work=%d", changed, err, len(got), run.work)
	}
}

type sedCancelContext struct {
	context.Context
	cancel        context.CancelFunc
	checks, after int
}

func (c *sedCancelContext) Err() error {
	c.checks++
	if c.checks == c.after {
		c.cancel()
	}
	return c.Context.Err()
}

func TestPipeSedCancellation(t *testing.T) {
	for _, phase := range []string{"parse", "input", "instructions", "regex", "translation"} {
		t.Run(phase, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			controlled := &sedCancelContext{Context: ctx, cancel: cancel, after: 8}
			budget := &textTestBudget{}
			var err error
			switch phase {
			case "parse":
				_, err = sedBuiltin(controlled, &textTestFS{}, strings.NewReader("a\n"), io.Discard, io.Discard, budget, []string{"sed", "s/abcdefghijklmnop/x/"}, nil)
			case "input":
				_, err = sedBuiltin(controlled, &textTestFS{}, strings.NewReader(strings.Repeat("a", 1000)), io.Discard, io.Discard, budget, []string{"sed", "-n", "d"}, nil)
			case "instructions":
				parser := sedParser{ctx: context.Background(), budget: budget, script: strings.Repeat("1!p;", 100)}
				commands, parseErr := parser.commands()
				if parseErr != nil {
					t.Fatal(parseErr)
				}
				input := sedInput{ctx: context.Background(), budget: budget, stdin: strings.NewReader("a\n"), paths: []string{"-"}, meter: textReader{ctx: context.Background(), budget: budget}}
				run := sedRun{ctx: controlled, budget: budget, input: &input, stdout: io.Discard, quiet: true, commands: commands}
				err = run.execute()
			case "regex":
				parser := sedParser{ctx: context.Background(), budget: budget, extended: true}
				re, compileErr := parser.compile(`a+z`, false)
				if compileErr != nil {
					t.Fatal(compileErr)
				}
				run := sedRun{ctx: controlled, budget: budget}
				run.matcher.run = &run
				_, _, err = run.matcher.find(re, strings.Repeat("a", 100000), 0)
			case "translation":
				run := sedRun{ctx: controlled, budget: budget, body: strings.Repeat("a", 100000)}
				_, err = run.translate(&sedCommand{translate: map[rune]rune{'a': '界'}})
			}
			if err == nil || !errors.Is(ctx.Err(), context.Canceled) {
				t.Fatalf("cancellation ignored: err=%v ctx=%v checks=%d", err, ctx.Err(), controlled.checks)
			}
		})
	}
	// Cancellation within an admitted extension stays a runtime result, and a
	// later successful shell statement cannot erase its separate diagnostic.
	dir := wstestutil.CanonicalTempDir(t)
	var reasons []string
	got, err := Run(context.Background(), Options{Dir: dir, Script: `sed; true`, Guard: &pipeTestGuard{}, Report: func(code string) { reasons = append(reasons, code) }, Extensions: map[string]ExtensionBuiltin{
		"sed": func(ctx context.Context, vfs VFS, in io.Reader, out, errOut io.Writer, budget Budget, _, env []string) (int, error) {
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			return sedBuiltin(cancelled, vfs, in, out, errOut, budget, []string{"sed", "p"}, env)
		},
	}})
	if err != nil || got.ExitCode == 0 || !reflect.DeepEqual(reasons, []string{reasonCancelled}) {
		t.Fatalf("runtime cancellation transport: %+v %v reasons=%v", got, err, reasons)
	}
}

func TestPipeSedInputErrorsAndClose(t *testing.T) {
	var raw bytes.Buffer
	status, err := sedBuiltin(context.Background(), &textTestFS{}, strings.NewReader("\xffa\n"), &raw, io.Discard, &textTestBudget{}, []string{"sed", "y/a/b/"}, nil)
	if status != 0 || err != nil || raw.String() != "\xffb\n" {
		t.Fatalf("raw input corrupted: status=%d err=%v out=%q", status, err, raw.String())
	}

	status, err = sedBuiltin(context.Background(), &textTestFS{}, strings.NewReader("a\n"), jqTestErrorWriter{}, io.Discard, &textTestBudget{}, []string{"sed", "p"}, nil)
	if status == 0 || err == nil || strings.Contains(err.Error(), "private") {
		t.Fatalf("output error escaped: status=%d err=%v", status, err)
	}
	for _, tc := range []struct {
		name  string
		vfs   VFS
		input io.Reader
		args  []string
	}{
		{"open", &awkErrorFS{}, strings.NewReader(""), []string{"sed", "p", "private-path"}},
		{"read", &textTestFS{}, jqTestErrorReader{}, []string{"sed", "p"}},
		{"no_progress", &textTestFS{}, sedNoProgressReader{}, []string{"sed", "q"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, err := sedBuiltin(context.Background(), tc.vfs, tc.input, io.Discard, io.Discard, &textTestBudget{}, tc.args, nil)
			if status == 0 || err == nil || strings.Contains(err.Error(), "private") {
				t.Fatalf("input error escaped: status=%d err=%v", status, err)
			}
		})
	}
	for _, script := range []string{"q", "n;q", "s/./&&/;d", "//p"} {
		t.Run("close/"+script, func(t *testing.T) {
			files := &textTestFS{files: fstest.MapFS{"data": {Data: []byte("a\nb\n")}}}
			_, _ = sedBuiltin(context.Background(), files, strings.NewReader(""), io.Discard, io.Discard, &textTestBudget{}, []string{"sed", script, "data"}, nil)
			if files.opened != 1 || files.closed != 1 {
				t.Fatalf("handle leaked: opened=%d closed=%d", files.opened, files.closed)
			}
		})
	}
}

type sedNoProgressReader struct{}

func (sedNoProgressReader) Read([]byte) (int, error) { return 0, nil }

func TestPipeSedOutputLimit(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "data", strings.Repeat("a", MaxOutput+1))
	var reasons []string
	got := pipeSedRun(t, context.Background(), dir, `sed p data; true`, &pipeTestGuard{}, func(code string) { reasons = append(reasons, code) })
	if got.ExitCode == 0 || !got.Truncated || len(got.Stdout)+len(got.Stderr) > MaxOutput || !reflect.DeepEqual(reasons, []string{reasonOutputLimit}) {
		t.Fatalf("output cap: %+v reasons=%v", got, reasons)
	}
}

func TestPipeSedInputBudgetAcrossOperands(t *testing.T) {
	for _, extra := range []int{0, 1} {
		t.Run(fmt.Sprint(extra), func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			half := strings.Repeat(strings.Repeat("a", (256<<10)-1)+"\n", 32)
			pipeTestFile(t, dir, "one", half)
			other := half + strings.Repeat("a", extra)
			var reasons []string
			// Two exact-boundary operands need the supported maximum budget to reach the input cap.
			got, err := Run(context.Background(), Options{Dir: dir, Timeout: MaxTimeout, Script: `sedsource | sed -n d one -; true`, Guard: &pipeTestGuard{}, Report: func(code string) { reasons = append(reasons, code) }, Extensions: map[string]ExtensionBuiltin{
				"sed": sedBuiltin,
				"sedsource": func(ctx context.Context, _ VFS, _ io.Reader, out, _ io.Writer, _ Budget, _, _ []string) (int, error) {
					return 0, textWrite(ctx, out, other)
				},
			}})
			if err != nil {
				t.Fatal(err)
			}
			if extra == 0 {
				if got.ExitCode != 0 || got.Stdout != "" || got.Stderr != "" || len(reasons) != 0 {
					t.Fatalf("exact input cap: %+v reasons=%v", got, reasons)
				}
			} else if got.ExitCode == 0 || !reflect.DeepEqual(reasons, []string{"text_input_limit"}) {
				t.Fatalf("input counter reset: %+v reasons=%v", got, reasons)
			}
		})
	}
}
