package wsdo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

const spillNudgeTail = "; filter or slice in JS before returning, delegate the path to a subagent, or inspect selectively with fs.grep/paged fs.read (avoid full-reading large raw dumps)"

type recordingSpiller struct {
	calls   int
	content []byte
	ext     string
	err     error
}

func (r *recordingSpiller) spill(content []byte, ext string) (string, error) {
	r.calls++
	r.content, r.ext = append([]byte(nil), content...), ext
	if r.err != nil {
		return "", r.err
	}
	return "/abs/scratch/do-out/x." + ext, nil
}

func runSpillScript(t *testing.T, code string, trace bool) Result {
	t.Helper()
	return Run(context.Background(), RunOptions{Code: code, Trace: trace, Invoke: func(context.Context, CallRequest) CallResult {
		return CallResult{Value: map[string]any{"ok": true}}
	}, ToolPaths: []string{"t"}})
}

func wantNudge(content []byte, path string) string {
	lines := strings.Count(string(content), "\n")
	if len(content) > 0 && content[len(content)-1] != '\n' {
		lines++
	}
	return fmt.Sprintf("return value (%d bytes, %d lines) written to %s%s", len(content), lines, path, spillNudgeTail)
}

func TestFormatResultInlineAtThreshold(t *testing.T) {
	// The JSON-quoted string body is exactly SpillThreshold bytes.
	result := runSpillScript(t, fmt.Sprintf("return %q;", strings.Repeat("a", SpillThreshold-2)), false)
	rec := &recordingSpiller{}
	got := FormatResult(result, false, Limits{}, rec.spill)
	if rec.calls != 0 || got != result.Formatted || len(got) != SpillThreshold {
		t.Fatalf("calls=%d len=%d same=%v", rec.calls, len(got), got == result.Formatted)
	}
}

func TestFormatResultSpillsStringVerbatim(t *testing.T) {
	value := strings.Repeat("line \"quoted\" 界\n", 2000) + "tail"
	result := runSpillScript(t, "return "+mustJSON(t, "line \"quoted\" 界\n")+".repeat(2000) + 'tail';", false)
	rec := &recordingSpiller{}
	got := FormatResult(result, false, Limits{}, rec.spill)
	if rec.calls != 1 || rec.ext != "txt" || string(rec.content) != value {
		t.Fatalf("calls=%d ext=%q verbatim=%v", rec.calls, rec.ext, string(rec.content) == value)
	}
	if want := wantNudge(rec.content, "/abs/scratch/do-out/x.txt"); got != want {
		t.Fatalf("nudge\n got %q\nwant %q", got, want)
	}
	if strings.Contains(got, "\n") || !strings.Contains(got, ", 2001 lines)") {
		t.Fatalf("nudge not one line with 2001 lines: %q", got)
	}
}

func TestFormatResultSpillsObjectAsPrettyJSON(t *testing.T) {
	result := runSpillScript(t, `const rows = []; for (let i = 0; i < 2000; i++) rows.push({i, name: "row-" + i, tags: ["a<b>", "c"]}); return {rows, n: null};`, false)
	rec := &recordingSpiller{}
	got := FormatResult(result, false, Limits{}, rec.spill)
	if rec.calls != 1 || rec.ext != "json" || got != wantNudge(rec.content, "/abs/scratch/do-out/x.json") {
		t.Fatalf("calls=%d ext=%q got %q", rec.calls, rec.ext, got)
	}
	if !strings.HasPrefix(string(rec.content), "{\n  \"n\": null,\n  \"rows\": [\n    {\n      \"i\": 0,") {
		t.Fatalf("not 2-space pretty JSON: %.80q", rec.content)
	}
	var fromFile, fromValue any
	if err := json.Unmarshal(rec.content, &fromFile); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(result.Value)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &fromValue); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fromFile, fromValue) {
		t.Fatal("spilled JSON does not round-trip to the returned value")
	}
}

func TestFormatResultSpillKeepsRequestedTrace(t *testing.T) {
	result := runSpillScript(t, `ws.t({}); return "x".repeat(20000);`, true)
	rec := &recordingSpiller{}
	got := FormatResult(result, true, Limits{}, rec.spill)
	nudge, footer, ok := strings.Cut(got, "\n\n--- trace (1 calls, ")
	if rec.calls != 1 || !ok || nudge != wantNudge(rec.content, "/abs/scratch/do-out/x.txt") || !strings.Contains(footer, "\nL1 t ok") {
		t.Fatalf("calls=%d got %q", rec.calls, got)
	}
	if untraced := FormatResult(result, false, Limits{}, rec.spill); untraced != wantNudge(rec.content, "/abs/scratch/do-out/x.txt") {
		t.Fatalf("untraced spill = %q", untraced)
	}
}

func TestFormatResultFallbackTruncatesWithHint(t *testing.T) {
	result := runSpillScript(t, `return "y".repeat(100000);`, false)
	hint := "; filter or slice the value in JS before returning]"
	for name, spill := range map[string]Spiller{"nil": nil, "error": (&recordingSpiller{err: errors.New("disk /secret/path full")}).spill} {
		got := FormatResult(result, false, Limits{}, spill)
		if got != result.Formatted || len(got) > 49152 || !strings.HasSuffix(got, hint) || strings.Contains(got, "/secret/path") {
			t.Fatalf("%s: len=%d same=%v tail=%q", name, len(got), got == result.Formatted, got[max(0, len(got)-80):])
		}
		if !strings.Contains(got, "... [truncated ") || len(got) < 49152-8 {
			t.Fatalf("%s: truncation budget not used: %d", name, len(got))
		}
	}
	// Run's own unhosted Formatted carries the same hint.
	if !strings.HasSuffix(result.Formatted, hint) {
		t.Fatalf("Run formatted tail = %q", result.Formatted[len(result.Formatted)-80:])
	}
}

func TestFormatResultHintRespectsCustomBudgets(t *testing.T) {
	result := runSpillScript(t, `return "界".repeat(400);`, false)
	for ret := 1; ret <= 300; ret++ {
		got := FormatResult(result, false, Limits{MaxReturnBytes: ret, MaxTotalBytes: 400}, nil)
		if len(got) > ret {
			t.Fatalf("ret=%d got %d bytes", ret, len(got))
		}
	}
}

func TestFormatResultErrorsNeverSpill(t *testing.T) {
	for name, code := range map[string]string{
		"thrown": `throw new Error("e".repeat(100000));`,
		"static": "ws.nope({});",
	} {
		result := runSpillScript(t, code, false)
		rec := &recordingSpiller{}
		got := FormatResult(result, false, Limits{}, rec.spill)
		if result.Err == nil || rec.calls != 0 || got != result.Formatted {
			t.Fatalf("%s: err=%v calls=%d same=%v", name, result.Err, rec.calls, got == result.Formatted)
		}
		if strings.Contains(got, "filter or slice") {
			t.Fatalf("%s: error body carries the return hint", name)
		}
	}
}

func TestFormatResultThresholdExcludesTrace(t *testing.T) {
	result := runSpillScript(t, `for (let i = 0; i < 30; i++) ws.t({}); return "small";`, true)
	// A footer over SpillThreshold needs more entries than one script may call.
	result.Trace = append(append([]TraceEntry(nil), result.Trace...), result.Trace...)
	for i := range result.Trace {
		result.Trace[i].Summary = strings.Repeat("s", 600)
	}
	rec := &recordingSpiller{}
	got := FormatResult(result, true, Limits{}, rec.spill)
	if rec.calls != 0 || len(got) <= SpillThreshold || !strings.HasPrefix(got, `"small"`+"\n\n--- trace (60 calls") {
		t.Fatalf("calls=%d len=%d head=%.40q", rec.calls, len(got), got)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
