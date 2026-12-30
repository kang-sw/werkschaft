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
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func pipeAwkRun(t *testing.T, ctx context.Context, dir, script string, guard Guard, report func(string)) Result {
	t.Helper()
	got, err := Run(ctx, Options{
		Dir: dir, Script: script, Guard: guard, Report: report,
		Extensions: map[string]ExtensionBuiltin{"awk": awkBuiltin},
	})
	if err != nil {
		t.Fatalf("AWK admission failed: %v", err)
	}
	return got
}

func TestPipeAwkBehavior(t *testing.T) {
	for _, tc := range []struct{ name, script, want string }{
		{"aggregate", `printf 'a 2\nb 5\na 3\n' | awk '$1 ~ /^a$/ {sum += $2} END {print sum}'`, "5\n"},
		{"fields", `printf 'a,2\nb,3\n' | awk -F, -v offset=4 '{print $1, $2+offset}'`, "a 6\nb 7\n"},
		{"escapes", `printf 'a\tb\n' | awk -F '\t' -v 'sep=\t' '{print $1 sep $2}'`, "a\tb\n"},
		{"files", `awk '{print FILENAME, FNR, $1}' data data`, "data 1 first\ndata 1 first\n"},
		{"argv", `awk 'BEGIN {print ARGV[0], ARGC; ARGV[1]="data"} {print $1}' missing`, "awk 2\nfirst\n"},
		{"arg_assignment", `awk 'BEGIN {print "[" x "]"} {print x, $1}' x=late data`, "[]\nlate first\n"},
		{"stdin_arg", `printf 'first\n' | awk '{print FILENAME, $0}' -`, "- first\n"},
		{"getline", `awk 'BEGIN {r=getline x < "data"; print r,x; print (getline x < "data"); close("data"); print (getline x < "data")}'`, "1 first second\n0\n1\n"},
		{"stdin_getline", `printf 'value\n' | awk 'BEGIN {print (getline x),x}'`, "1 value\n"},
		{"missing_getline", `awk 'BEGIN {print (getline x < "missing")}'`, "-1\n"},
		{"cwd", `cd sub; awk '{print $0}' data`, "child\n"},
		{"crlf_input", `printf 'a\r\nb\n' | awk '{print length($0),$0}'`, "1 a\n1 b\n"},
		{"raw_output", `awk 'BEGIN {printf "a\r\nb\n"}'`, "a\r\nb\n"},
		{"separator", `awk -- 'BEGIN {print 1}'`, "1\n"},
		{"early_consumer", `awk 'BEGIN {while(1) print "value"}' | head -n1`, "value\n"},
		{"exit", `awk 'BEGIN {exit 7}'`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			pipeTestFile(t, dir, "data", "first second\n")
			if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
				t.Fatal(err)
			}
			pipeTestFile(t, filepath.Join(dir, "sub"), "data", "child\n")
			got := pipeAwkRun(t, context.Background(), dir, tc.script, &pipeTestGuard{}, nil)
			status := 0
			if tc.name == "exit" {
				status = 7
			}
			if got.ExitCode != status || got.Stdout != tc.want || got.Stderr != "" {
				t.Fatalf("result: %+v; want stdout %q, status %d", got, tc.want, status)
			}
		})
	}
}

func TestPipeAwkEnvironment(t *testing.T) {
	t.Setenv("AWK_HOST_SECRET", "private-host-value")
	dir := wstestutil.CanonicalTempDir(t)
	got := pipeAwkRun(t, context.Background(), dir, `awk 'BEGIN {for(k in ENVIRON) n++; print n; print ENVIRON["PWD"]; print "[" ENVIRON["PATH"] "]"; print "[" ENVIRON["AWK_HOST_SECRET"] "]"}'`, &pipeTestGuard{}, nil)
	want := "9\n" + filepath.ToSlash(dir) + "\n[]\n[]\n"
	if got.ExitCode != 0 || got.Stdout != want || got.Stderr != "" {
		t.Fatalf("sanitized environment pairs: %+v want %q", got, want)
	}
	for _, env := range [][]string{nil, {}, {"SAFE=one=two"}} {
		var out, errOut bytes.Buffer
		budget := &textTestBudget{}
		status, err := awkBuiltin(context.Background(), &textTestFS{}, strings.NewReader(""), &out, &errOut, budget,
			[]string{"awk", `BEGIN {for(k in ENVIRON) n++; print n+0; print "[" ENVIRON["AWK_HOST_SECRET"] "]"; print ENVIRON["SAFE"]}`}, env)
		want := "0\n[]\n\n"
		if len(env) != 0 {
			want = "1\n[]\none=two\n"
		}
		if status != 0 || err != nil || out.String() != want || errOut.Len() != 0 {
			t.Fatalf("private env %q: status=%d out=%q err=%v stderr=%q", env, status, &out, err, &errOut)
		}
	}
}

func TestPipeAwkNoExecAndNoFileWrites(t *testing.T) {
	for _, tc := range []struct{ name, program, code, marker string }{
		{"system", `BEGIN {print system("private-command")}`, "awk_noexec", "NoExec"},
		{"input_pipe", `BEGIN {print ("private-command" | getline x)}`, "awk_noexec", "NoExec"},
		{"output_pipe", `BEGIN {print "x" | "private-command"}`, "awk_noexec", "NoExec"},
		{"write", `BEGIN {print "x" > "private-path"}`, "awk_no_file_writes", "NoFileWrites"},
		{"append", `BEGIN {print "x" >> "private-path"}`, "awk_no_file_writes", "NoFileWrites"},
		{"stderr_write", `BEGIN {print "x" > "/dev/stderr"}`, "awk_no_file_writes", "NoFileWrites"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			var reasons []string
			got := pipeAwkRun(t, context.Background(), dir, "awk '"+tc.program+"'; echo later", &pipeTestGuard{}, func(code string) { reasons = append(reasons, code) })
			if got.ExitCode == 0 || got.Stdout != "" || !strings.Contains(got.Stderr, tc.marker) || strings.Contains(got.Stderr, "private-") || !reflect.DeepEqual(reasons, []string{tc.code}) {
				t.Fatalf("stock policy error: %+v reasons=%v", got, reasons)
			}
			if _, err := os.Stat(filepath.Join(dir, "private-path")); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("AWK wrote a file: %v", err)
			}
		})
	}
}

func TestPipeAwkSanitization(t *testing.T) {
	for _, script := range []string{
		`awk 'BEGIN {private_source /secret-path'`,
		`awk 'BEGIN {FS="[private-path"}'`,
		`awk '{print}' /private-path`,
		`awk 'BEGIN {fflush("/private-path")}'`,
		`awk -v 'bad-private=/private-path' 'BEGIN {}'`,
		`awk -f /private-path`,
		`awk`,
	} {
		t.Run(script, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			got := pipeAwkRun(t, context.Background(), dir, script, &pipeTestGuard{}, nil)
			if got.ExitCode == 0 || got.Stderr == "" || len(got.Stderr) > 256 || strings.Contains(got.Stderr, "private") || strings.Contains(got.Stderr, "secret") {
				t.Fatalf("unsafe or missing error: %+v", got)
			}
		})
	}
}

func TestPipeAwkGuardGetline(t *testing.T) {
	for _, phase := range []string{"path", "opened"} {
		t.Run(phase, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			pipeTestFile(t, dir, "protected", "must not escape\n")
			calls := 0
			guard := &pipeTestGuard{}
			if phase == "path" {
				guard.path = func(path string) error {
					if filepath.Base(path) == "protected" {
						calls++
						return errors.New("private guard detail /protected")
					}
					return nil
				}
			} else {
				guard.opened = func(f *os.File, _ fs.FileInfo) (string, error) {
					if filepath.Base(f.Name()) == "protected" {
						calls++
						return "", errors.New("private handle detail /protected")
					}
					return f.Name(), nil
				}
			}
			var reasons []string
			got := pipeAwkRun(t, context.Background(), dir, `awk 'BEGIN {for(i=0;i<1000;i++) n+=(getline x < "protected"); print n; print "after"; exit 0}'; echo later`, guard, func(code string) { reasons = append(reasons, code) })
			if got.ExitCode == 0 || got.Stdout != "-1000\nafter\n" || calls != 1 || len(reasons) != 0 || got.Stderr != "awk: file access refused (occurrences: 1000)\n" {
				t.Fatalf("getline refusal: %+v checks=%d reasons=%v", got, calls, reasons)
			}
		})
	}
}

type awkRedactionGuard struct {
	pipeTestGuard
	redacted, provided bool
	seen               *[]bool
}

func (g *awkRedactionGuard) RedactedGuard() Guard {
	g.provided = true
	local := *g
	local.redacted = true
	return &local
}

func (g *awkRedactionGuard) CheckPath(path string) error {
	*g.seen = append(*g.seen, g.redacted)
	return g.pipeTestGuard.CheckPath(path)
}

func TestPipeAwkCommandLocalGuard(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "data", "hello\n")
	var seen []bool
	guard := &awkRedactionGuard{seen: &seen}
	got := pipeAwkRun(t, context.Background(), dir, `awk '{print}' data; cat data`, guard, nil)
	if got.ExitCode != 0 || got.Stdout != "hello\nhello\n" || !guard.provided || guard.redacted || !reflect.DeepEqual(seen, []bool{false, true, false}) {
		t.Fatalf("command-local guard: %+v seen=%v provider=%v original=%v", got, seen, guard.provided, guard.redacted)
	}
}

func TestPipeAwkStockFSName(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	outside := wstestutil.CanonicalTempDir(t)
	if err := os.Mkdir(filepath.Join(outside, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	pipeTestFile(t, dir, "data", "lexical\n")
	pipeTestFile(t, outside, "data", "physical\n")
	pipeTestSymlink(t, filepath.Join(outside, "sub"), filepath.Join(dir, "link"))
	for _, script := range []string{`awk '{print}' link/../data`, `awk 'BEGIN {getline x < "link/../data"; print x}'`} {
		var paths []string
		guard := &pipeTestGuard{path: func(path string) error { paths = append(paths, path); return nil }}
		got := pipeAwkRun(t, context.Background(), dir, script, guard, nil)
		if got.ExitCode != 0 || got.Stdout != "lexical\n" || !reflect.DeepEqual(paths, []string{dir, filepath.Join(dir, "data")}) {
			t.Fatalf("stock cleaning/open mismatch: %+v paths=%q", got, paths)
		}
	}
}

func TestPipeAwkDenialCacheBound(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	guard := &pipeTestGuard{}
	i := pipeTestInvocation(t, dir, guard, nil)
	checks := 0
	guard.path = func(string) error { checks++; return fs.ErrPermission }
	files := newAwkFS(i.ctx, i.vfs, i)
	long := strings.Repeat("secret", 10000)
	for n := 0; n < 2*awkDeniedCacheSize; n++ {
		name := fmt.Sprint(long, n)
		for repeat := 0; repeat < 2; repeat++ {
			if _, err := files.Open(name); err == nil {
				t.Fatal("opened denied path")
			}
		}
	}
	if len(files.denied) != awkDeniedCacheSize || checks != 2*awkDeniedCacheSize || files.denials != 4*awkDeniedCacheSize || i.ctx.Err() != nil {
		t.Fatalf("unbounded/uncached denial: cache=%d checks=%d count=%d ctx=%v", len(files.denied), checks, files.denials, i.ctx.Err())
	}
	files.denials = awkDeniedCountMax
	files.countDenial()
	if files.denials != awkDeniedCountMax || files.countSuffix() != "+" {
		t.Fatal("denial count overflow")
	}
}

func TestPipeAwkCancellation(t *testing.T) {
	for _, program := range []string{
		`BEGIN {while(1) n++}`,
		`BEGIN {while(1) getline x < "protected"}`,
	} {
		t.Run(program, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			guard := &pipeTestGuard{path: func(path string) error {
				if filepath.Base(path) == "protected" {
					return fs.ErrPermission
				}
				return nil
			}}
			ctx, cancel := wstestutil.ShortTimeoutContext(t, 50*time.Millisecond)
			defer cancel()
			var reasons []string
			got := pipeAwkRun(t, ctx, dir, "awk '"+program+"'; echo later", guard, func(code string) { reasons = append(reasons, code) })
			if got.ExitCode == 0 || got.Stdout != "" || !errors.Is(ctx.Err(), context.DeadlineExceeded) || !reflect.DeepEqual(reasons, []string{"timeout"}) {
				t.Fatalf("cancelled VM: %+v ctx=%v reasons=%v", got, ctx.Err(), reasons)
			}
		})
	}
}

func TestPipeAwkStockStderrBound(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	var reasons []string
	got := pipeAwkRun(t, context.Background(), dir, `awk 'BEGIN {while(1) fflush("/private-path")}'`, &pipeTestGuard{}, func(code string) { reasons = append(reasons, code) })
	if got.ExitCode == 0 || got.Stdout != "" || strings.Contains(got.Stderr, "private") || len(got.Stderr) > 256 || !reflect.DeepEqual(reasons, []string{"awk_stderr_limit"}) {
		t.Fatalf("unbounded stock stderr: %+v reasons=%v", got, reasons)
	}
}

func TestPipeAwkBudgetLimits(t *testing.T) {
	t.Run("output", func(t *testing.T) {
		dir := wstestutil.CanonicalTempDir(t)
		var reasons []string
		got := pipeAwkRun(t, context.Background(), dir, `awk 'BEGIN {while(1) print "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"}'`, &pipeTestGuard{}, func(code string) { reasons = append(reasons, code) })
		if got.ExitCode == 0 || !got.Truncated || len(got.Stdout)+len(got.Stderr) > MaxOutput || !reflect.DeepEqual(reasons, []string{reasonOutputLimit}) {
			t.Fatalf("output cap: status=%d bytes=%d reasons=%v", got.ExitCode, len(got.Stdout)+len(got.Stderr), reasons)
		}
	})
	t.Run("open", func(t *testing.T) {
		dir := wstestutil.CanonicalTempDir(t)
		for n := 1; n <= MaxOpen+1; n++ {
			pipeTestFile(t, dir, fmt.Sprint("f", n), "value\n")
		}
		var reasons []string
		got := pipeAwkRun(t, context.Background(), dir, `awk 'BEGIN {for(i=1;i<=65;i++) getline x < ("f" i); print "later"}'`, &pipeTestGuard{}, func(code string) { reasons = append(reasons, code) })
		if got.ExitCode == 0 || got.Stdout != "" || !reflect.DeepEqual(reasons, []string{reasonOpenLimit}) {
			t.Fatalf("open cap deferred: %+v reasons=%v", got, reasons)
		}
	})
	t.Run("input", func(t *testing.T) {
		dir := wstestutil.CanonicalTempDir(t)
		pipeTestFile(t, dir, "large", strings.Repeat("x\n", MaxInput/2+1))
		var reasons []string
		got := pipeAwkRun(t, context.Background(), dir, `awk 'END {print NR}' large`, &pipeTestGuard{}, func(code string) { reasons = append(reasons, code) })
		if got.ExitCode == 0 || !reflect.DeepEqual(reasons, []string{reasonInputLimit}) {
			t.Fatalf("input cap: %+v reasons=%v", got, reasons)
		}
	})
}

func TestPipeAwkFileAdapterSanitizesHostErrors(t *testing.T) {
	files := newAwkFS(context.Background(), &awkErrorFS{}, &textTestBudget{})
	_, err := files.Open("private-path")
	if err == nil || strings.Contains(err.Error(), "private") {
		t.Fatalf("host error escaped: %v", err)
	}
}

type awkErrorFS struct{ textTestFS }

func (*awkErrorFS) Open(string) (io.ReadCloser, error) {
	return nil, errors.New("private host error /private-path")
}
