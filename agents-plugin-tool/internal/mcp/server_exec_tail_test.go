package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
)

func TestHostedExecTailFromByte(t *testing.T) {
	fx := newHostedExecFixture(t, 10*time.Second)
	data := "first compile error\n" + strings.Repeat("0123456789abcdef", 9000) + "last line\n"
	text, isErr := fx.call("exec.run", map[string]any{"exe": "cat", "stdin": data})
	if isErr || !strings.Contains(text, "status: exited 0") {
		t.Fatalf("launch = %v %s", isErr, text)
	}
	id := lineValue(t, execIDLine, text)
	checkSlice := func(t *testing.T, text string, start, end int) {
		t.Helper()
		header := fmt.Sprintf("========== output [%d, %d) ==========\n", start, end)
		_, got, ok := strings.Cut(text, header)
		want := data[start:end]
		if !strings.HasSuffix(want, "\n") {
			want += "\n"
		}
		if !ok || got != want {
			t.Fatalf("output range [%d, %d): header found %v, got %d bytes, want %d", start, end, ok, len(got), len(want))
		}
	}
	checkSlice(t, text, len(data)-4096, len(data)) // Sync launch keeps its 4 KiB preview.
	for _, tc := range []struct {
		name  string
		args  map[string]any
		start int
		end   int
	}{
		{"omitted", map[string]any{}, len(data) - 4096, len(data)},
		{"zero", map[string]any{"from_byte": 0}, 0, 4096},
		{"next page", map[string]any{"from_byte": 4096}, 4096, 8192},
		{"16 KiB forward", map[string]any{"from_byte": 0, "bytes": 16384}, 0, 16384},
		{"64 KiB forward", map[string]any{"from_byte": 4096, "bytes": 65536}, 4096, 4096 + 65536},
		{"clamped forward", map[string]any{"from_byte": 0, "bytes": 65537}, 0, 65536},
		{"16 KiB tail", map[string]any{"bytes": 16384}, len(data) - 16384, len(data)},
		{"64 KiB tail", map[string]any{"bytes": 65536}, len(data) - 65536, len(data)},
		{"clamped tail", map[string]any{"bytes": 65537}, len(data) - 65536, len(data)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.args["exec_id"] = id
			got, isErr := fx.call("exec.tail", tc.args)
			if isErr {
				t.Fatal(got)
			}
			checkSlice(t, got, tc.start, tc.end)
			if tc.start > 0 && !strings.Contains(got, "from_byte: 0") {
				t.Fatal("missing hint for earlier retained output")
			}
			if tc.end < len(data) && !strings.Contains(got, fmt.Sprintf("from_byte: %d", tc.end)) {
				t.Fatal("missing hint for continuing output")
			}
		})
	}
	for _, from := range []int{len(data), len(data) + 1} {
		got, isErr := fx.call("exec.tail", map[string]any{"exec_id": id, "from_byte": from})
		if isErr || strings.Contains(got, "========== output") || strings.Contains(got, "no output yet") {
			t.Fatalf("read at/past end = %v %s", isErr, got)
		}
	}
	for _, tc := range []struct {
		value any
		want  string
	}{{-1, "from_byte must be >= 0"}, {1.5, "integer"}, {"0", "integer"}, {nil, "integer"}, {true, "integer"}} {
		got, isErr := fx.call("exec.tail", map[string]any{"exec_id": id, "from_byte": tc.value})
		if !isErr || !strings.Contains(got, tc.want) {
			t.Fatalf("from_byte %v = %v %s; want %q", tc.value, isErr, got, tc.want)
		}
		// Also cover dispatch validation directly, without the schema precheck.
		resp := fx.s.callHostedExec(context.Background(), json.RawMessage(`1`), "exec.tail", map[string]any{"exec_id": id, "from_byte": tc.value}, nil)
		raw, err := json.Marshal(resp)
		if err != nil || !strings.Contains(string(raw), `"isError":true`) || !strings.Contains(toolText(t, string(raw)), tc.want) {
			t.Fatalf("direct dispatch from_byte %v = %s, %v", tc.value, raw, err)
		}
	}
}

func TestHostedExecLaunchMaxBytes(t *testing.T) {
	fx := newHostedExecFixture(t, 10*time.Second)
	data := strings.Repeat("0123456789abcdef", 6000)

	checkPreview := func(t *testing.T, got string, want int) {
		t.Helper()
		start := len(data) - want
		header := fmt.Sprintf("========== output [%d, %d) ==========\n", start, len(data))
		_, output, ok := strings.Cut(got, header)
		if !ok || output != data[start:]+"\n" {
			t.Fatalf("preview range: header found %v, got %d bytes, want %d", ok, len(output), len(data)-start+1)
		}
	}

	for _, tc := range []struct {
		name  string
		value any
		want  int
	}{
		{"omitted", nil, 4096},
		{"zero", 0, 4096},
		{"negative", -1, 4096},
		{"invalid", "bad", 4096},
		{"16 KiB", 16384, 16384},
		{"64 KiB", 65536, 65536},
		{"clamped", 65537, 65536},
	} {
		t.Run("exec.run/"+tc.name, func(t *testing.T) {
			args := map[string]any{"exe": "cat", "stdin": data}
			if tc.value != nil {
				args["max_bytes"] = tc.value
			}
			got, isErr := fx.call("exec.run", args)
			if isErr || !strings.Contains(got, "status: exited 0") {
				t.Fatalf("launch = %v %s", isErr, got)
			}
			checkPreview(t, got, tc.want)
		})
	}

	got, isErr := fx.call("exec.shell", map[string]any{
		"cmd":       "cat",
		"stdin":     data,
		"max_bytes": 16384,
	})
	if isErr || !strings.Contains(got, "status: exited 0") {
		t.Fatalf("shell launch = %v %s", isErr, got)
	}
	checkPreview(t, got, 16384)
}

func TestFormatHostedViewReadHints(t *testing.T) {
	v := execjob.HostedView{HostedJobRow: execjob.HostedJobRow{ID: "exec-test", State: execjob.HostedExited, Written: [3]int64{100}}}
	for _, tc := range []struct {
		name          string
		start, end    int64
		evicted       int64
		earlier, more bool
	}{
		{"complete", 0, 100, 0, false, false},
		{"tail", 90, 100, 0, true, false},
		{"head", 0, 10, 0, false, true},
		{"middle", 20, 30, 5, true, true},
		{"retained complete", 90, 100, 90, false, false},
		{"empty at end", 100, 100, 90, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tail := execjob.Slice{Start: tc.start, End: tc.end, Evicted: tc.evicted, Written: 100, Data: []byte(strings.Repeat("x", int(tc.end-tc.start)))}
			got := formatHostedView(v, tail, "header")
			if !strings.HasPrefix(got, "header\nexec_id: exec-test\nstatus: exited\n") || !strings.Contains(got, "output_bytes: 100 (stdout 0, stderr 0)\n") {
				t.Fatalf("existing headers changed: %s", got)
			}
			if tc.evicted > 0 && !strings.Contains(got, fmt.Sprintf("evicted_before: %d\n", tc.evicted)) {
				t.Fatalf("missing eviction header: %s", got)
			}
			if strings.Contains(got, "earlier:") != tc.earlier || strings.Contains(got, "continue:") != tc.more {
				t.Fatalf("wrong read hints: %s", got)
			}
			if tc.earlier && !strings.Contains(got, fmt.Sprintf(`earlier: exec.tail {exec_id: "exec-test", from_byte: %d, bytes: 65536}`, tc.evicted)) {
				t.Fatalf("wrong earlier hint: %s", got)
			}
			if tc.more && !strings.Contains(got, fmt.Sprintf(`continue: exec.tail {exec_id: "exec-test", from_byte: %d, bytes: 65536}`, tc.end)) {
				t.Fatalf("wrong continuation hint: %s", got)
			}
			if n := strings.Count(got, "Read retained output ("); (tc.earlier || tc.more) && n != 1 {
				t.Fatalf("want one hint line, got %d: %s", n, got)
			}
		})
	}
}

func TestExecEmptyOutputWording(t *testing.T) {
	for _, state := range []string{execjob.HostedRunning, execjob.HostedExited, execjob.HostedStopped, execjob.HostedFailed, execjob.HostedLost} {
		t.Run(state, func(t *testing.T) {
			v := execjob.HostedView{HostedJobRow: execjob.HostedJobRow{State: state}}
			got := formatHostedView(v, execjob.Slice{}, "")
			want := "no output.\n"
			if state == execjob.HostedRunning {
				want = "no output yet.\n"
			}
			if !strings.HasSuffix(got, want) {
				t.Fatalf("got %q, want suffix %q", got, want)
			}
		})
	}
}
