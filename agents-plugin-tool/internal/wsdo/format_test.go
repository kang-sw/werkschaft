package wsdo

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/dop251/goja"
)

func TestFormatSuccessValues(t *testing.T) {
	cases := []struct {
		name  string
		value any
		has   bool
		want  string
	}{
		{"no return", 42, false, "(ok)"},
		{"undefined", goja.Undefined(), true, "(ok)"},
		{"null", nil, true, "null"},
		{"JS null", goja.Null(), true, "null"},
		{"object", map[string]any{"b": true, "a": []any{1, nil, "<>&"}}, true, `{"a":[1,null,"<>&"],"b":true}`},
		{"array", []int{1, 2}, true, `[1,2]`},
		{"string", "한글\n<>&", true, `"한글\n<>&"`},
		{"number", 1.25, true, "1.25"},
		{"false", false, true, "false"},
		{"raw", json.RawMessage("{ \"a\" : 1 }"), true, `{"a":1}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := FormatSuccess(c.value, c.has, nil, 7, Limits{})
			want := c.want + "\n\n--- trace (0 calls, 7ms) ---"
			if got != want {
				t.Fatalf("got %q; want %q", got, want)
			}
		})
	}
}

func TestFormatTrace(t *testing.T) {
	trace := []TraceEntry{
		{Step: 99, Line: 2, Tool: "git.status", OK: true, DurationMS: 3, Summary: "  first\r\nsecond\t third\u2028fourth "},
		{Line: 8, Tool: "worktree.release", Finally: true, DurationMS: 4, Summary: "failed"},
	}
	want := "(ok)\n\n--- trace (2 calls, 9ms) ---\nL2 git.status ok (3ms) first second third fourth\nL8 worktree.release [cleanup] error (4ms) failed"
	if got := FormatSuccess(nil, false, trace, 9, Limits{}); got != want {
		t.Fatalf("got %q; want %q", got, want)
	}
	if got := FormatSuccess(nil, false, []TraceEntry{{Line: 1, Tool: "x", OK: true, Finally: true}}, 0, Limits{}); !strings.HasSuffix(got, "L1 x [cleanup] ok (0ms)") {
		t.Fatal(got)
	}
}

func TestFormatErrorDetails(t *testing.T) {
	got := FormatError(errors.New("L2 primary\nfailed"), errors.New("secondary\tfailed"), []Diagnostic{{Line: 4, Message: "bad\nargument"}}, nil, 12, Limits{})
	want := "error: L2 primary failed\ncleanup error: secondary failed\nL4 bad argument\n\n--- trace (0 calls, 12ms) ---"
	if got != want {
		t.Fatalf("got %q; want %q", got, want)
	}
	if got := FormatError(nil, nil, nil, nil, 0, Limits{}); got != "error\n\n--- trace (0 calls, 0ms) ---" {
		t.Fatal(got)
	}
	for _, v := range []any{make(chan int), math.NaN(), math.Inf(1)} {
		got := FormatSuccess(v, true, nil, 0, Limits{})
		if !strings.HasPrefix(got, "error: serialize return value:") {
			t.Fatal(got)
		}
	}
	cyc := map[string]any{}
	cyc["self"] = cyc
	if got := FormatSuccess(cyc, true, nil, 0, Limits{}); !strings.HasPrefix(got, "error: serialize return value:") {
		t.Fatal(got)
	}
}

func TestFormatDefaultCapsPreserveReturn(t *testing.T) {
	trace := make([]TraceEntry, 1000)
	for i := range trace {
		trace[i] = TraceEntry{Line: i + 1, Tool: "tool", OK: true, Summary: strings.Repeat("界", 1000)}
	}
	for _, value := range []string{"small", strings.Repeat("界", 30000)} {
		got := FormatSuccess(value, true, trace, 20, Limits{})
		if len(got) > 65536 || !utf8.ValidString(got) {
			t.Fatalf("invalid response of %d bytes", len(got))
		}
		ret := strings.SplitN(got, "\n\n", 2)[0]
		if len(ret) > 49152 {
			t.Fatalf("return %d", len(ret))
		}
		if value == "small" && ret != `"small"` {
			t.Fatal(ret)
		}
		if value != "small" && !strings.Contains(ret, "truncated ") {
			t.Fatal("missing return notice")
		}
		if !strings.Contains(got, "calls omitted") || !strings.Contains(got, "L1 tool ok") {
			t.Fatal("missing trace/omission")
		}
	}
	got := FormatError(errors.New(strings.Repeat("界", 30000)), errors.New("cleanup"), nil, trace, 0, Limits{})
	if len(got) > 65536 || !utf8.ValidString(got) || !strings.Contains(got, "truncated ") || !strings.Contains(got, "calls omitted") {
		t.Fatalf("error cap failed: %d bytes", len(got))
	}
}

func TestFormatCustomCaps(t *testing.T) {
	trace := []TraceEntry{{Line: 1, Tool: "tool", Summary: strings.Repeat("界", 1000)}}
	for total := 1; total <= 250; total++ {
		for ret := 1; ret <= 260; ret += 7 {
			limits := Limits{MaxTotalBytes: total, MaxReturnBytes: ret}
			outputs := []string{
				FormatSuccess(strings.Repeat("界", 200), true, trace, 1, limits),
				FormatError(errors.New(strings.Repeat("界", 200)), errors.New("cleanup"), []Diagnostic{{Line: 1, Message: "bad"}}, trace, 1, limits),
			}
			for _, got := range outputs {
				if len(got) > total || !utf8.ValidString(got) {
					t.Fatalf("total=%d ret=%d got %d valid=%v", total, ret, len(got), utf8.ValidString(got))
				}
			}
		}
	}
	for _, l := range []Limits{{MaxTotalBytes: -1}, {MaxReturnBytes: -1}, {MaxTotalBytes: -1, MaxReturnBytes: -1}} {
		got := FormatSuccess(nil, true, trace, 0, l)
		if !utf8.ValidString(got) {
			t.Fatal("invalid UTF8")
		}
		if l.MaxTotalBytes < 0 && got != "" {
			t.Fatal(got)
		}
	}
}

func TestFormatTruncationAccounting(t *testing.T) {
	for _, s := range []string{strings.Repeat("a", 1200), strings.Repeat("界", 400), strings.Repeat("🙂", 300)} {
		for cap := 32; cap < 1200; cap++ {
			got := formatTruncate(s, cap)
			if len(got) > cap || !utf8.ValidString(got) {
				t.Fatalf("cap %d: %q", cap, got)
			}
			before, notice, ok := strings.Cut(got, "... [truncated ")
			if !ok {
				t.Fatalf("missing notice cap=%d", cap)
			}
			want := fmt.Sprintf("%d bytes]", len(s)-len(before))
			if notice != want {
				t.Fatalf("notice=%q want=%q", notice, want)
			}
		}
	}
	for _, s := range []string{"", "hello", "界"} {
		if got := formatTruncate(s, len(s)); got != s {
			t.Fatalf("exact boundary %q", got)
		}
	}
}

func TestFormatInvalidUTF8AndHugeTool(t *testing.T) {
	got := FormatError(errors.New("bad\xff"), nil, []Diagnostic{{Line: 1, Message: "bad\xff"}}, []TraceEntry{{Tool: strings.Repeat("x", 100000), Summary: "bad\xff"}}, 0, Limits{})
	if !utf8.ValidString(got) || len(got) > 65536 || !strings.Contains(got, "calls omitted") {
		t.Fatal("invalid or unbounded output")
	}
}

func TestRetainTraceDiagnostics(t *testing.T) {
	for _, result := range []Result{
		{HasValue: true, Trace: []TraceEntry{{OK: true, Finally: true}}},
		{HasValue: true, Trace: []TraceEntry{{OK: true, HasWarning: true}}},
		{HasValue: true, Trace: []TraceEntry{{OK: false}}},
		{HasValue: true, PrimaryErr: errors.New("primary")},
		{HasValue: true, SecondaryFinallyErr: errors.New("cleanup")},
		{HasValue: true, StaticRefused: true},
		{HasValue: true, StaticDiagnostics: []Diagnostic{{Line: 1, Message: "diagnostic"}}},
	} {
		if !retainTrace(result, false) {
			t.Fatalf("diagnostics omitted: %+v", result)
		}
	}
	clean := Result{HasValue: true, Trace: []TraceEntry{{OK: true, Summary: "ordinary output"}}}
	if retainTrace(clean, false) || !retainTrace(clean, true) {
		t.Fatal("clean success policy")
	}
}

func TestFormatSuccessWithoutTraceCaps(t *testing.T) {
	for _, limits := range []Limits{{}, {MaxReturnBytes: 32}, {MaxTotalBytes: 16}, {MaxReturnBytes: -1}, {MaxTotalBytes: -1}} {
		got := formatSuccess(strings.Repeat("界", 30000), true, nil, 0, limits, false)
		normalized := normalizeLimits(limits)
		if len(got) > max(0, min(normalized.MaxReturnBytes, normalized.MaxTotalBytes)) || !utf8.ValidString(got) || strings.Contains(got, "--- trace") {
			t.Fatalf("limits=%+v bytes=%d", limits, len(got))
		}
	}
}
