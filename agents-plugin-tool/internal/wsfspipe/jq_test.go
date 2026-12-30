package wsfspipe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func pipeJQRun(t *testing.T, ctx context.Context, dir, script string, guard Guard, report func(string)) Result {
	t.Helper()
	got, err := Run(ctx, Options{
		Dir: dir, Script: script, Guard: guard, Report: report,
		Extensions: map[string]ExtensionBuiltin{"jq": jqBuiltin, "sed": jqTestConsumer},
	})
	if err != nil {
		t.Fatalf("jq admission failed: %v", err)
	}
	return got
}

// A successful downstream consumer exercises failure latching independently of
// the sed leaf/integration registration. It deliberately returns success even
// when jq's failure closes its input; its own return cannot mask that failure.
func jqTestConsumer(_ context.Context, _ VFS, stdin io.Reader, stdout, _ io.Writer, _ Budget, _, _ []string) (int, error) {
	io.Copy(stdout, stdin)
	return 0, nil
}

func TestPipeJQBehavior(t *testing.T) {
	for _, tc := range []struct{ name, script, want string }{
		{"nested_query", `printf '%s' '{"a":{"items":[{"n":2},{"n":3}]}}' | jq -c '[.a.items[].n + 1]'`, "[3,4]\n"},
		{"stream", `printf '%s' '1 {"n":2} [3] true null "x"' | jq -c .`, "1\n{\"n\":2}\n[3]\ntrue\nnull\n\"x\"\n"},
		{"raw", `printf '%s' '{"s":"a\nb"}' | jq -r '.s, 42, null'`, "a\nb\n42\nnull\n"},
		{"pretty", `printf '%s' '{"a":[1,{"b":true}]}' | jq .`, "{\n  \"a\": [\n    1,\n    {\n      \"b\": true\n    }\n  ]\n}\n"},
		{"null", `printf broken | jq -n '1, null, [2,3]' -`, "1\nnull\n[\n  2,\n  3\n]\n"},
		{"combined_options", `jq -nrc '"raw", {a:1}'`, "raw\n{\"a\":1}\n"},
		{"sorted_small_object", `jq -nc '{z:1,a:{y:2,b:3}}'`, "{\"a\":{\"b\":3,\"y\":2},\"z\":1}\n"},
		{"files", `jq -c . one two`, "{\"n\":1}\n2\n[3]\n"},
		{"stdin_operand", `printf '4 5' | jq -c . one - two -`, "{\"n\":1}\n4\n5\n2\n[3]\n"},
		{"redirection", `jq -c . < one`, "{\"n\":1}\n"},
		{"cwd", `cd sub; jq -c . data`, "6\n"},
		{"large_integer", `printf '%s' '{"n":[123456789012345678901234567890]}' | jq -c '.n[0]+1'`, "123456789012345678901234567891\n"},
		{"nonfinite", `jq -nc '[nan,infinite,-infinite]'`, "[null,1.7976931348623157e+308,-1.7976931348623157e+308]\n"},
		{"empty_stream", `printf '' | jq .`, ""},
		{"filter_empty", `printf '1 2' | jq empty`, ""},
		{"separator", `jq -n -- '-1'`, "-1\n"},
		{"utc", `jq -nr '0 | gmtime | strftime("%Y-%m-%dT%H:%M:%SZ")'`, "1970-01-01T00:00:00Z\n"},
		{"utc_parse", `jq -n '"1970-01-01T00:00:00Z" | fromdateiso8601'`, "0\n"},
		{"early_consumer", `jq -nr 'repeat("value")' | head -n1`, "value\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			pipeTestFile(t, dir, "one", `{"n":1}`)
			pipeTestFile(t, dir, "two", "2 [3]")
			if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
				t.Fatal(err)
			}
			pipeTestFile(t, filepath.Join(dir, "sub"), "data", "6")
			got := pipeJQRun(t, context.Background(), dir, tc.script, &pipeTestGuard{}, nil)
			if got.ExitCode != 0 || got.Stdout != tc.want || got.Stderr != "" {
				t.Fatalf("result: %+v; want stdout %q", got, tc.want)
			}
		})
	}
}

func TestPipeJQNestedSerialization(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	value := map[string]any{
		"one": []any{map[string]any{"two": "a\n\x00\t\"\\<>&\u2028雪🙂"}, true, nil},
		"big": json.Number("123456789012345678901234567890"),
	}
	// Cross a 4096-byte fragment boundary inside a multibyte UTF-8 rune.
	value["long"] = strings.Repeat("a", 4095) + "🙂" + strings.Repeat("é", 3000)
	input, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	pipeTestFile(t, dir, "data", string(input))
	for _, option := range []string{"", "-c"} {
		got := pipeJQRun(t, context.Background(), dir, "jq "+option+" . data", &pipeTestGuard{}, nil)
		if got.ExitCode != 0 || got.Stderr != "" {
			t.Fatalf("serialization failed: %+v", got)
		}
		decoder := json.NewDecoder(strings.NewReader(got.Stdout))
		decoder.UseNumber()
		var decoded any
		if err := decoder.Decode(&decoded); err != nil || !reflect.DeepEqual(decoded, value) {
			t.Fatalf("nested value corrupted: err=%v", err)
		}
	}
}

func TestPipeJQEnvironment(t *testing.T) {
	t.Setenv("JQ_HOST_SECRET", "private-host-value")
	t.Setenv("TZ", "/private-host-zone-path")
	dir := wstestutil.CanonicalTempDir(t)
	got := pipeJQRun(t, context.Background(), dir, `jq -nc '[env,$ENV]'`, &pipeTestGuard{}, nil)
	if got.ExitCode != 0 || got.Stdout != "[{},{}]\n" || got.Stderr != "" {
		t.Fatalf("host environment escaped: %+v", got)
	}
	for _, env := range [][]string{nil, {}, {"JQ_HOST_SECRET=private-caller-value", "TZ=/private-zone"}} {
		var out, errOut bytes.Buffer
		status, err := jqBuiltin(context.Background(), &textTestFS{}, strings.NewReader(""), &out, &errOut, &textTestBudget{},
			[]string{"jq", "-nc", "[env,$ENV]"}, env)
		if status != 0 || err != nil || out.String() != "[{},{}]\n" || errOut.Len() != 0 {
			t.Fatalf("loader unexpectedly enabled: status=%d err=%v out=%q", status, err, &out)
		}
	}
}

func TestPipeJQNoLoaders(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	outside := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, outside, "private-module.jq", `def secret: "private-host-value";`)
	pipeTestFile(t, outside, "private-data.json", `"private-host-value"`)
	module := filepath.ToSlash(filepath.Join(outside, "private-module"))
	data := filepath.ToSlash(filepath.Join(outside, "private-data.json"))
	moduleJSON, _ := json.Marshal(module)
	dataJSON, _ := json.Marshal(data)
	for _, query := range []string{
		`include ` + string(moduleJSON) + `; secret`,
		`import ` + string(moduleJSON) + ` as m; m::secret`,
		`import ` + string(dataJSON) + ` as $data; $data`,
		string(moduleJSON) + ` | modulemeta`,
		`input`, `inputs`,
	} {
		got := pipeJQRun(t, context.Background(), dir, "jq -n '"+query+"'", &pipeTestGuard{}, nil)
		if got.ExitCode == 0 || got.Stdout != "" || got.Stderr == "" || strings.Contains(got.Stderr, "private") || strings.Contains(got.Stderr, outside) {
			t.Fatalf("loader refusal leaked source: %+v", got)
		}
	}
}

func TestPipeJQTimezoneRefusal(t *testing.T) {
	t.Setenv("TZ", "/private-host-zone-path")
	dir := wstestutil.CanonicalTempDir(t)
	for _, query := range []string{
		`0 | localtime`,
		`0 | strflocaltime("%Z")`,
		`[2020,0,1,0,0,0,0,0] | strflocaltime("%Z")`,
		`"2020-01-01 private-zone" | strptime("%Y-%m-%d %Z")`,
		`def indirect: localtime; 0 | indirect`,
	} {
		var reasons []string
		got := pipeJQRun(t, context.Background(), dir, "jq -n '"+query+"'; true", &pipeTestGuard{}, func(code string) { reasons = append(reasons, code) })
		if got.ExitCode == 0 || got.Stdout != "" || strings.Contains(got.Stderr, "private") || !reflect.DeepEqual(reasons, []string{"jq_runtime_error"}) {
			t.Fatalf("timezone path not refused: %+v reasons=%v", got, reasons)
		}
	}
	got := pipeJQRun(t, context.Background(), dir, `jq -nc 'def localtime: [1]; 0 | localtime'`, &pipeTestGuard{}, nil)
	if got.ExitCode != 0 || got.Stdout != "[1]\n" {
		t.Fatalf("ordinary user definitions unavailable: %+v", got)
	}
}

func TestPipeJQInvalidJSON(t *testing.T) {
	for _, input := range []string{`{"private-secret":`, `{"n":1} {`, `[1,`, `"unfinished`, `true x`, `1 2e`, `null [`, `{"x":1,}`} {
		for _, suffix := range []string{"", " | sed", "; true"} {
			t.Run(input+suffix, func(t *testing.T) {
				dir := wstestutil.CanonicalTempDir(t)
				pipeTestFile(t, dir, "data", input)
				var reasons []string
				got := pipeJQRun(t, context.Background(), dir, "jq -c . data"+suffix, &pipeTestGuard{}, func(code string) { reasons = append(reasons, code) })
				if got.ExitCode == 0 || !reflect.DeepEqual(reasons, []string{"jq_invalid_json"}) || strings.Contains(got.Stderr, "private") {
					t.Fatalf("malformed JSON succeeded/leaked: %+v reasons=%v", got, reasons)
				}
			})
		}
	}
}

func TestPipeJQSanitization(t *testing.T) {
	for _, script := range []string{
		`jq`, `jq -f /private-path`, `jq -nc 'private-source['`,
		`jq -nc 'error("private-source")'`, `jq -nc 'halt_error("private-source")'`,
		`jq -nc 'import "/private-path" as x; x::f'`,
		`jq -nc 'include "/private-path";'`,
		`jq -nc 'module {private:"source"};'`,
		`jq . /private-path`,
	} {
		t.Run(script, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			got := pipeJQRun(t, context.Background(), dir, script, &pipeTestGuard{}, nil)
			if got.ExitCode == 0 || got.Stderr == "" || len(got.Stderr) > 256 || strings.Contains(got.Stderr, "private") {
				t.Fatalf("unsafe or missing diagnostic: %+v", got)
			}
		})
	}
}

func TestPipeJQVFSGuards(t *testing.T) {
	for _, phase := range []string{"path", "opened"} {
		t.Run(phase, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			pipeTestFile(t, dir, "protected", `"private-value"`)
			checks := 0
			guard := &pipeTestGuard{}
			if phase == "path" {
				guard.path = func(path string) error {
					if filepath.Base(path) == "protected" {
						checks++
						return errors.New("private-path-error")
					}
					return nil
				}
			} else {
				guard.opened = func(f *os.File, _ fs.FileInfo) (string, error) {
					if filepath.Base(f.Name()) == "protected" {
						checks++
						return "", errors.New("private-opened-error")
					}
					return f.Name(), nil
				}
			}
			got := pipeJQRun(t, context.Background(), dir, `jq -c . protected; true`, guard, nil)
			if got.ExitCode == 0 || got.Stdout != "" || checks != 1 || strings.Contains(got.Stderr, "private") {
				t.Fatalf("guard bypass: %+v checks=%d", got, checks)
			}
		})
	}
}

func TestPipeJQCancellation(t *testing.T) {
	for _, query := range []string{
		`def spin: spin; spin`, // stock tail recursion retains no recursive frames
		`recurse(.) | empty`,
		`while(true; .) | empty`,
	} {
		t.Run(query, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			ctx, cancel := wstestutil.ShortTimeoutContext(t, 50*time.Millisecond)
			defer cancel()
			var reasons []string
			got := pipeJQRun(t, ctx, dir, "jq -n '"+query+"'; true", &pipeTestGuard{}, func(code string) { reasons = append(reasons, code) })
			if got.ExitCode == 0 || got.Stdout != "" || !errors.Is(ctx.Err(), context.DeadlineExceeded) || !reflect.DeepEqual(reasons, []string{reasonTimeout}) {
				t.Fatalf("VM cancellation failed: %+v ctx=%v reasons=%v", got, ctx.Err(), reasons)
			}
		})
	}
}

func TestPipeJQOutputCap(t *testing.T) {
	for _, query := range []string{`repeat("xxxxxxxxxxxxxxxx")`, `"x" * 100000`, `[range(100000)]`, `{x: ("x" * 100000)}`} {
		t.Run(query, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			var reasons []string
			got := pipeJQRun(t, context.Background(), dir, "jq -nc '"+query+"'; true", &pipeTestGuard{}, func(code string) { reasons = append(reasons, code) })
			if got.ExitCode == 0 || !got.Truncated || len(got.Stdout)+len(got.Stderr) > MaxOutput || !reflect.DeepEqual(reasons, []string{reasonOutputLimit}) {
				t.Fatalf("output cap: status=%d truncated=%v bytes=%d reasons=%v", got.ExitCode, got.Truncated, len(got.Stdout)+len(got.Stderr), reasons)
			}
		})
	}
}

func TestPipeJQOutputDepth(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	input := strings.Repeat("[", jqOutputDepthLimit) + "null" + strings.Repeat("]", jqOutputDepthLimit)
	pipeTestFile(t, dir, "data", input)
	got := pipeJQRun(t, context.Background(), dir, `jq -c . data | wc -c`, &pipeTestGuard{}, nil)
	if got.ExitCode != 0 || got.Stdout != "20005\n" || got.Stderr != "" {
		t.Fatalf("valid nesting rejected: %+v", got)
	}
	var reasons []string
	got = pipeJQRun(t, context.Background(), dir, `jq -c '[.]' data | wc -c; true`, &pipeTestGuard{}, func(code string) { reasons = append(reasons, code) })
	if got.ExitCode == 0 || !strings.Contains(got.Stderr, "jq output nesting limit exceeded") || !reflect.DeepEqual(reasons, []string{"jq_output_depth_limit"}) {
		t.Fatalf("serializer nesting guard failed: status=%d stderr=%q reasons=%v", got.ExitCode, got.Stderr, reasons)
	}
}

func TestPipeJQFailuresKeepMessages(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	for _, tc := range []struct{ script, code, message string }{
		{`printf '{' | jq .; true`, "jq_invalid_json", "jq input is not valid JSON"},
		{`jq -n 'error("private")'; true`, "jq_runtime_error", "jq execution failed"},
	} {
		var reasons []string
		got := pipeJQRun(t, context.Background(), dir, tc.script, &pipeTestGuard{}, func(code string) { reasons = append(reasons, code) })
		if got.ExitCode == 0 || !strings.Contains(got.Stderr, tc.message) || !reflect.DeepEqual(reasons, []string{tc.code}) {
			t.Fatalf("fixed error replaced: %+v reasons=%v", got, reasons)
		}
	}
}

func TestPipeJQInputCap(t *testing.T) {
	for _, mode := range []string{"vfs", "pipe"} {
		for _, extra := range []int{0, 1} {
			for _, suffix := range []string{"", " | sed", "; true"} {
				t.Run(mode+string(rune('0'+extra))+suffix, func(t *testing.T) {
					dir := wstestutil.CanonicalTempDir(t)
					// One legitimate minified JSON value, with no line-size limit.
					input := `"` + strings.Repeat("x", MaxInput-2+extra) + `"`
					pipeTestFile(t, dir, "data", input)
					var reasons []string
					inputCommand := "jq length data"
					if mode == "pipe" {
						inputCommand = "jsonsource | jq length"
					}
					got, err := Run(context.Background(), Options{
						Dir: dir, Script: inputCommand + suffix, Guard: &pipeTestGuard{},
						Report: func(code string) { reasons = append(reasons, code) },
						Extensions: map[string]ExtensionBuiltin{
							"jq": jqBuiltin, "sed": jqTestConsumer,
							"jsonsource": func(ctx context.Context, _ VFS, _ io.Reader, out, _ io.Writer, _ Budget, _, _ []string) (int, error) {
								return 0, textWrite(ctx, out, input)
							},
						},
					})
					if err != nil {
						t.Fatal(err)
					}
					if extra == 0 {
						if got.ExitCode != 0 || got.Stdout != "16777214\n" || got.Stderr != "" || len(reasons) != 0 {
							t.Fatalf("exact-boundary EOF rejected: %+v reasons=%v", got, reasons)
						}
					} else {
						code := "jq_input_limit"
						if mode == "vfs" {
							code = reasonInputLimit
						}
						if got.ExitCode == 0 || !reflect.DeepEqual(reasons, []string{code}) {
							t.Fatalf("input cap bypass: %+v reasons=%v", got, reasons)
						}
						if mode == "pipe" && !strings.Contains(got.Stderr, "jq input limit exceeded") {
							t.Fatalf("input limit message replaced: %+v", got)
						}
					}
				})
			}
		}
	}
}

func TestPipeJQInputBudgetAcrossOperands(t *testing.T) {
	for _, extra := range []int{0, 1} {
		t.Run(string(rune('0'+extra)), func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			// The VFS sees only half the total. The jq counter must include both
			// that file and pipe stdin, without resetting when the decoder changes.
			one := `"` + strings.Repeat("x", MaxInput/2-2) + `"`
			two := `"` + strings.Repeat("x", MaxInput/2-2+extra) + `"`
			pipeTestFile(t, dir, "one", one)
			var reasons []string
			got, err := Run(context.Background(), Options{
				Dir: dir, Script: "jsonsource | jq length one -; true", Guard: &pipeTestGuard{},
				Report: func(code string) { reasons = append(reasons, code) },
				Extensions: map[string]ExtensionBuiltin{
					"jq": jqBuiltin,
					"jsonsource": func(ctx context.Context, _ VFS, _ io.Reader, out, _ io.Writer, _ Budget, _, _ []string) (int, error) {
						return 0, textWrite(ctx, out, two)
					},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if extra == 0 {
				if got.ExitCode != 0 || got.Stdout != "8388606\n8388606\n" || got.Stderr != "" || len(reasons) != 0 {
					t.Fatalf("exact shared EOF failed: %+v reasons=%v", got, reasons)
				}
			} else if got.ExitCode == 0 || !reflect.DeepEqual(reasons, []string{"jq_input_limit"}) {
				t.Fatalf("counter reset between streams: %+v reasons=%v", got, reasons)
			}
		})
	}
}

func TestPipeJQErrorsAndClose(t *testing.T) {
	for _, tc := range []struct {
		name string
		vfs  VFS
		in   io.Reader
		out  io.Writer
		args []string
		code string
	}{
		{"open", &awkErrorFS{}, strings.NewReader(""), io.Discard, []string{"jq", ".", "private-path"}, "jq_input_error"},
		{"read", &textTestFS{}, jqTestErrorReader{}, io.Discard, []string{"jq", "."}, "jq_input_error"},
		{"write", &textTestFS{}, strings.NewReader("1"), jqTestErrorWriter{}, []string{"jq", "."}, "jq_output_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			budget := &textTestBudget{}
			status, err := jqBuiltin(context.Background(), tc.vfs, tc.in, tc.out, io.Discard, budget, tc.args, nil)
			if status == 0 || err == nil || strings.Contains(err.Error(), "private") || !reflect.DeepEqual(budget.reasons, []string{tc.code}) {
				t.Fatalf("unsafe error: status=%d err=%v reasons=%v", status, err, budget.reasons)
			}
		})
	}
	files := &textTestFS{files: fstest.MapFS{"data": {Data: []byte(`{`)}}}
	status, err := jqBuiltin(context.Background(), files, strings.NewReader(""), io.Discard, io.Discard, &textTestBudget{}, []string{"jq", ".", "data"}, nil)
	if status == 0 || err == nil || files.opened != 1 || files.closed != 1 {
		t.Fatalf("failed decode leaked handle: status=%d err=%v opened=%d closed=%d", status, err, files.opened, files.closed)
	}
}

type jqTestErrorReader struct{}

func (jqTestErrorReader) Read([]byte) (int, error) {
	return 0, errors.New("private read error")
}

type jqTestErrorWriter struct{}

func (jqTestErrorWriter) Write([]byte) (int, error) {
	return 0, errors.New("private write error")
}

func TestPipeJQHalt(t *testing.T) {
	for _, tc := range []struct{ script, want string }{
		{`jq -n halt; echo done`, "done\n"},
		{`printf "1 2" | jq '., halt'`, "1\n"},
		{`printf "1 2" | jq '., halt, 99'; echo done`, "1\ndone\n"},
		{`jq -n 'halt_error(0)'; echo done`, "done\n"},
	} {
		t.Run(tc.script, func(t *testing.T) {
			var reasons []string
			got := pipeJQRun(t, context.Background(), wstestutil.CanonicalTempDir(t), tc.script, &pipeTestGuard{}, func(code string) { reasons = append(reasons, code) })
			if got.ExitCode != 0 || got.Stdout != tc.want || got.Stderr != "" || len(reasons) != 0 {
				t.Fatalf("successful halt failed: %+v reasons=%v", got, reasons)
			}
		})
	}
}

func TestPipeJQHaltOperandsAndClose(t *testing.T) {
	for _, tc := range []struct {
		query  string
		status int
	}{
		{`., halt, 99`, 0},
		{`., (null | halt_error(7)), 99`, 7},
		{`., ("private-value" | halt_error(0)), 99`, 1},
		{`., ("private-value" | halt_error(255)), 99`, 255},
		{`., (null | halt_error(256)), 99`, 1},
		{`., (null | halt_error(-1)), 99`, 1},
	} {
		t.Run(tc.query, func(t *testing.T) {
			files := &jqHaltTestFS{}
			budget := &textTestBudget{}
			var out bytes.Buffer
			status, err := jqBuiltin(context.Background(), files, jqTestErrorReader{}, &out, io.Discard, budget,
				[]string{"jq", tc.query, "first", "later", "-"}, nil)
			if status != tc.status || out.String() != "1\n" || !reflect.DeepEqual(files.opened, []string{"first"}) || files.reads != 1 || files.closed != 1 {
				t.Fatalf("halt did not stop and close: status=%d err=%v out=%q files=%+v", status, err, &out, files)
			}
			if tc.status == 0 {
				if err != nil || len(budget.reasons) != 0 {
					t.Fatalf("successful halt failed budget: err=%v reasons=%v", err, budget.reasons)
				}
			} else if err == nil || err.Error() != "jq execution failed" || !reflect.DeepEqual(budget.reasons, []string{"jq_runtime_error"}) {
				t.Fatalf("halt error not sanitized: err=%v reasons=%v", err, budget.reasons)
			}
		})
	}
}

func TestPipeJQHaltFailureSticky(t *testing.T) {
	for _, suffix := range []string{"", "; echo done", " | sed"} {
		t.Run(suffix, func(t *testing.T) {
			var reasons []string
			got := pipeJQRun(t, context.Background(), wstestutil.CanonicalTempDir(t), `jq -n '"private-value" | halt_error(7)'`+suffix, &pipeTestGuard{}, func(code string) { reasons = append(reasons, code) })
			if got.ExitCode == 0 || got.Stdout != "" || got.Stderr != "jq: jq execution failed\n" || !reflect.DeepEqual(reasons, []string{"jq_runtime_error"}) {
				t.Fatalf("halt failure lost or leaked: %+v reasons=%v", got, reasons)
			}
		})
	}
}

func TestPipeJQHaltClosePreservesFailures(t *testing.T) {
	for _, mode := range []string{"close_error", "cancel", "budget", "halt_error"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			budget := &textTestBudget{}
			query := "halt"
			want := "jq cancelled"
			wantReasons := []string{reasonCancelled}
			wantStatus := 1
			files := &jqHaltTestFS{onClose: func() error { cancel(); return nil }}
			switch mode {
			case "close_error":
				files.onClose = func() error { return errors.New("private close error") }
				want, wantReasons = "jq input close failed", []string{"jq_input_error"}
			case "budget":
				files.onClose = func() error { budget.Fail(reasonInputLimit); cancel(); return nil }
				wantReasons = []string{reasonInputLimit, reasonCancelled}
			case "halt_error":
				query = `null | halt_error(7)`
				want, wantStatus = "jq execution failed", 7
				wantReasons = []string{"jq_runtime_error", reasonCancelled}
			}
			status, err := jqBuiltin(ctx, files, jqTestErrorReader{}, io.Discard, io.Discard, budget, []string{"jq", query, "first", "later"}, nil)
			if status != wantStatus || err == nil || err.Error() != want || !reflect.DeepEqual(budget.reasons, wantReasons) || !reflect.DeepEqual(files.opened, []string{"first"}) || files.closed != 1 {
				t.Fatalf("halt masked failure: status=%d err=%v reasons=%v files=%+v", status, err, budget.reasons, files)
			}
		})
	}
}

// The first read provides a complete JSON value. Any further read or operand
// open is observable, so halt's outer-loop termination needs no timing checks.
type jqHaltTestFS struct {
	VFS
	opened        []string
	reads, closed int
	onClose       func() error
}

func (v *jqHaltTestFS) Open(path string) (io.ReadCloser, error) {
	v.opened = append(v.opened, path)
	return &jqHaltTestFile{owner: v}, nil
}

type jqHaltTestFile struct{ owner *jqHaltTestFS }

func (f *jqHaltTestFile) Read(p []byte) (int, error) {
	f.owner.reads++
	if f.owner.reads != 1 {
		return 0, errors.New("private unexpected read")
	}
	return copy(p, "1 "), nil
}

func (f *jqHaltTestFile) Close() error {
	f.owner.closed++
	if f.owner.onClose != nil {
		return f.owner.onClose()
	}
	return nil
}
