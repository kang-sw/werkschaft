package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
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

func TestHostedExecTailPatternSearch(t *testing.T) {
	fx := newHostedExecFixture(t, 10*time.Second)
	data := "l1\nl2\nneedle a\nl4\nl5\nl6\nneedle b\nl8\n"
	text, isErr := fx.call("exec.run", map[string]any{"exe": "cat", "stdin": data})
	if isErr || !strings.Contains(text, "status: exited 0") {
		t.Fatalf("launch = %v %s", isErr, text)
	}
	id := lineValue(t, execIDLine, text)

	t.Run("match", func(t *testing.T) {
		got, isErr := fx.call("exec.tail", map[string]any{"exec_id": id, "pattern": "needle"})
		if isErr {
			t.Fatal(got)
		}
		for _, want := range []string{
			"filter_pattern: needle\n",
			"matches: 2 of 2\n",
			fmt.Sprintf("========== matches [0, %d) ==========\n", len(data)),
			"3: needle a\n",
			"7: needle b\n",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing %q in:\n%s", want, got)
			}
		}
		if strings.Contains(got, "context_lines:") {
			t.Fatalf("unexpected context_lines line:\n%s", got)
		}
	})

	t.Run("miss", func(t *testing.T) {
		got, isErr := fx.call("exec.tail", map[string]any{"exec_id": id, "pattern": "zzz-no-such"})
		if isErr {
			t.Fatal(got)
		}
		if !strings.Contains(got, "matches: 0\n") || !strings.Contains(got, "(no matches)\n") {
			t.Fatalf("miss reply =\n%s", got)
		}
	})

	t.Run("context hunks and gap", func(t *testing.T) {
		got, isErr := fx.call("exec.tail", map[string]any{"exec_id": id, "pattern": "needle", "context_lines": 1})
		if isErr {
			t.Fatal(got)
		}
		for _, want := range []string{
			"context_lines: 1\n",
			"2- l2\n",
			"3: needle a\n",
			"4- l4\n",
			"--\n",
			"6- l6\n",
			"7: needle b\n",
			"8- l8\n",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing %q in:\n%s", want, got)
			}
		}
		for _, unwanted := range []string{"1- l1\n", "5- l5\n"} {
			if strings.Contains(got, unwanted) {
				t.Fatalf("unexpected %q in:\n%s", unwanted, got)
			}
		}
	})

	t.Run("context hunks merge", func(t *testing.T) {
		mergeData := "x\nneedle a\nneedle b\ny\n"
		text, isErr := fx.call("exec.run", map[string]any{"exe": "cat", "stdin": mergeData})
		if isErr || !strings.Contains(text, "status: exited 0") {
			t.Fatalf("launch = %v %s", isErr, text)
		}
		mergeID := lineValue(t, execIDLine, text)
		got, isErr := fx.call("exec.tail", map[string]any{"exec_id": mergeID, "pattern": "needle", "context_lines": 1})
		if isErr {
			t.Fatal(got)
		}
		for _, want := range []string{"1- x\n", "2: needle a\n", "3: needle b\n", "4- y\n"} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing %q in:\n%s", want, got)
			}
		}
		if strings.Contains(got, "--\n") {
			t.Fatalf("overlapping hunks must merge without a separator:\n%s", got)
		}
	})

	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"invalid regex", map[string]any{"pattern": "["}, "bad pattern"},
		{"context without pattern", map[string]any{"context_lines": 1}, "context_lines requires pattern"},
		{"zero context without pattern", map[string]any{"context_lines": 0}, "context_lines requires pattern"},
		{"negative context", map[string]any{"pattern": "needle", "context_lines": -1}, "context_lines must be 0..20"},
		{"context over cap", map[string]any{"pattern": "needle", "context_lines": 21}, "context_lines must be 0..20"},
		{"non-integer context", map[string]any{"pattern": "needle", "context_lines": "1"}, "context_lines must be an integer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.args["exec_id"] = id
			got, isErr := fx.call("exec.tail", tc.args)
			if !isErr || !strings.Contains(got, tc.want) {
				t.Fatalf("%v %s; want %q", isErr, got, tc.want)
			}
			// Also cover dispatch validation directly, without the schema precheck.
			resp := fx.s.callHostedExec(context.Background(), json.RawMessage(`1`), "exec.tail", tc.args, nil)
			raw, err := json.Marshal(resp)
			if err != nil || !strings.Contains(string(raw), `"isError":true`) || !strings.Contains(toolText(t, string(raw)), tc.want) {
				t.Fatalf("direct dispatch %v = %s, %v", tc.args, raw, err)
			}
		})
	}

	t.Run("legacy paths unchanged", func(t *testing.T) {
		// Only an omitted pattern stays on the legacy tail path; an explicit
		// zero context without one is refused, not silently legacy.
		got, isErr := fx.call("exec.tail", map[string]any{"exec_id": id})
		if isErr || !strings.Contains(got, "========== output [") {
			t.Fatalf("omitted pattern = %v %s", isErr, got)
		}
		got, isErr = fx.call("exec.tail", map[string]any{"exec_id": id, "context_lines": 0})
		if !isErr || !strings.Contains(got, "context_lines requires pattern") {
			t.Fatalf("context_lines 0 without pattern = %v %s", isErr, got)
		}
		// Direct dispatch sees the same argument presence.
		resp := fx.s.callHostedExec(context.Background(), json.RawMessage(`1`), "exec.tail", map[string]any{"exec_id": id, "context_lines": 0}, nil)
		raw, err := json.Marshal(resp)
		if err != nil || !strings.Contains(string(raw), `"isError":true`) || !strings.Contains(toolText(t, string(raw)), "context_lines requires pattern") {
			t.Fatalf("direct dispatch = %s, %v", raw, err)
		}
	})

	t.Run("explicit empty pattern searches", func(t *testing.T) {
		// pattern "" is present, so the RE2 search path runs and matches every
		// line instead of falling back to the raw tail.
		got, isErr := fx.call("exec.tail", map[string]any{"exec_id": id, "pattern": ""})
		if isErr {
			t.Fatal(got)
		}
		if strings.Contains(got, "========== output [") {
			t.Fatalf("empty pattern must not take the legacy tail path:\n%s", got)
		}
		for _, want := range []string{"matches: 8 of 8\n", "1: l1\n", "3: needle a\n", "8: l8\n"} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing %q in:\n%s", want, got)
			}
		}
		got, isErr = fx.call("exec.tail", map[string]any{"exec_id": id, "pattern": "", "context_lines": 0})
		if isErr || !strings.Contains(got, "matches: 8 of 8\n") {
			t.Fatalf("empty pattern with zero context = %v %s", isErr, got)
		}
		// An explicit empty pattern satisfies context_lines requires pattern.
		got, isErr = fx.call("exec.tail", map[string]any{"exec_id": id, "pattern": "", "context_lines": 2})
		if isErr || !strings.Contains(got, "context_lines: 2\n") || !strings.Contains(got, "matches: 8 of 8\n") {
			t.Fatalf("empty pattern with context = %v %s", isErr, got)
		}
		// Direct dispatch preserves the explicit empty pattern.
		resp := fx.s.callHostedExec(context.Background(), json.RawMessage(`1`), "exec.tail", map[string]any{"exec_id": id, "pattern": ""}, nil)
		raw, err := json.Marshal(resp)
		if err != nil || strings.Contains(string(raw), `"isError":true`) || !strings.Contains(toolText(t, string(raw)), "matches: 8 of 8") {
			t.Fatalf("direct dispatch = %s, %v", raw, err)
		}
		// And so does the ws/do bridge.
		resp = runDo(t, fx.s, fx.key, `return await ws.exec.tail({exec_id: "`+id+`", pattern: "", context_lines: 0});`)
		if responseIsError(resp) {
			t.Fatal(doResponseText(resp))
		}
		if text := doResponseText(resp); !strings.Contains(text, "matches: 8 of 8") || !strings.Contains(text, "8: l8") {
			t.Fatalf("do result missing empty-pattern search:\n%s", text)
		}
		// A zero context_lines without a pattern is refused through ws/do too.
		resp = runDo(t, fx.s, fx.key, `return await ws.exec.tail({exec_id: "`+id+`", context_lines: 0});`)
		if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "context_lines requires pattern") {
			t.Fatalf("do context_lines 0 = %v", doResponseText(resp))
		}
	})

	t.Run("pagination", func(t *testing.T) {
		var sb strings.Builder
		for i := 1; i <= 50; i++ {
			fmt.Fprintf(&sb, "needle %02d\n", i)
		}
		pdata := sb.String()
		text, isErr := fx.call("exec.run", map[string]any{"exe": "cat", "stdin": pdata})
		if isErr || !strings.Contains(text, "status: exited 0") {
			t.Fatalf("launch = %v %s", isErr, text)
		}
		pid := lineValue(t, execIDLine, text)
		nextRe := regexp.MustCompile(`from_byte: (\d+)`)
		lineRe := regexp.MustCompile(`(?m)^(\d+): (needle \d+)$`)
		seen := map[int]bool{}
		from, pages := 0, 0
		for {
			got, isErr := fx.call("exec.tail", map[string]any{"exec_id": pid, "pattern": "needle", "from_byte": from, "bytes": 60})
			if isErr {
				t.Fatal(got)
			}
			for _, lm := range lineRe.FindAllStringSubmatch(got, -1) {
				n, _ := strconv.Atoi(lm[1])
				if seen[n] {
					t.Fatalf("line %d emitted twice (page %d, from %d)", n, pages, from)
				}
				seen[n] = true
			}
			pages++
			hint := nextRe.FindStringSubmatch(got)
			if hint == nil {
				break
			}
			next, err := strconv.Atoi(hint[1])
			if err != nil {
				t.Fatal(err)
			}
			if next <= from {
				t.Fatalf("no progress: from %d to %d (page %d)", from, next, pages)
			}
			from = next
			if pages > 100 {
				t.Fatal("runaway pagination")
			}
		}
		if len(seen) != 50 {
			t.Fatalf("walked %d of 50 matches in %d pages", len(seen), pages)
		}
		if pages < 2 {
			t.Fatalf("expected truncation across pages, got %d page(s)", pages)
		}
	})

	t.Run("do end to end", func(t *testing.T) {
		resp := runDo(t, fx.s, fx.key, `return await ws.exec.tail({exec_id: "`+id+`", pattern: "needle"});`)
		if responseIsError(resp) {
			t.Fatal(doResponseText(resp))
		}
		text := doResponseText(resp)
		if !strings.Contains(text, "needle a") || !strings.Contains(text, "matches: 2 of 2") {
			t.Fatalf("do result missing search output:\n%s", text)
		}
		if len(text) >= 49152 {
			t.Fatalf("do result too large: %d bytes", len(text))
		}
	})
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
	t.Parallel()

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
	t.Parallel()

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

func TestHostedExecSearchContinueContextBraces(t *testing.T) {
	t.Parallel()

	for _, contextLines := range []int{0, 2} {
		got := formatHostedSearch(execjob.HostedView{HostedJobRow: execjob.HostedJobRow{ID: "exec-test"}}, execjob.SearchResult{Truncated: true, NextFromByte: 123}, "needle", contextLines)
		want := `continue: exec.tail {exec_id: "exec-test", from_byte: 123, pattern: "needle"`
		if contextLines > 0 {
			want += ", context_lines: 2"
		}
		want += "}\n"
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %s", want, got)
		}
	}
}

func TestHostedExecSearchContextOnlyPage(t *testing.T) {
	t.Parallel()

	res := execjob.SearchResult{Lines: []execjob.SearchLine{{Line: 3, Text: "trailing"}}, Truncated: true, NextFromByte: 42}
	got := formatHostedSearch(execjob.HostedView{}, res, "needle", 3)
	for _, want := range []string{"matches: 0\n", "========== matches", "3- trailing\n", "from_byte: 42"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, "(no matches)") {
		t.Fatal(got)
	}
}
