package wsdo

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// TestFormatSchemaManyToolsOmitWholeWithoutDisplacingBaseline: 40 failing
// tools over the appendix budget. Retained entries are whole schemas in
// order, the omission notice carries the exact remainder, and removing the
// appendix reproduces the schema-free baseline byte-for-byte.
func TestFormatSchemaManyToolsOmitWholeWithoutDisplacingBaseline(t *testing.T) {
	const n = 40
	schemas := make([]*InputSchema, n)
	diags := make([]Diagnostic, n)
	plainDiags := make([]Diagnostic, n)
	for i := range n {
		tool := fmt.Sprintf("tool.%02d", i)
		text := fmt.Sprintf(`{"i":%d,"pad":"%s"}`, i, strings.Repeat(fmt.Sprintf("%02d", i), 800))
		schemas[i] = &InputSchema{Tool: tool, Text: text}
		diags[i] = Diagnostic{Line: i + 1, Message: fmt.Sprintf("bad %d", i), Schema: schemas[i]}
		plainDiags[i] = Diagnostic{Line: i + 1, Message: fmt.Sprintf("bad %d", i)}
	}
	trace := []TraceEntry{
		{Line: 1, Tool: "tool.00", DurationMS: 3, Summary: "prior ok"},
		{Line: 2, Tool: "tool.01", DurationMS: 4, Summary: "refused"},
	}
	defaults := DefaultLimits()
	limits := Limits{MaxReturnBytes: defaults.MaxReturnBytes, MaxTotalBytes: defaults.MaxTotalBytes}
	baseline := FormatError(errors.New("boom"), nil, plainDiags, trace, 7, limits)
	got := FormatError(errors.New("boom"), nil, diags, trace, 7, limits)

	if len(got) > limits.MaxReturnBytes || len(got) > limits.MaxTotalBytes || len(baseline) >= len(got) {
		t.Fatalf("len(got)=%d baseline=%d return cap=%d total cap=%d",
			len(got), len(baseline), limits.MaxReturnBytes, limits.MaxTotalBytes)
	}
	if c := strings.Count(got, InputSchemaMarker); c != 1 {
		t.Fatalf("marker count=%d, want 1", c)
	}

	start := strings.Index(got, "\n"+InputSchemaMarker+"\n")
	traceAt := strings.Index(got, "\n\n--- trace (")
	if start < 0 || traceAt < 0 || traceAt <= start {
		t.Fatalf("appendix placement wrong:\n%s", got)
	}
	lines := strings.Split(got[start+len("\n"+InputSchemaMarker+"\n"):traceAt], "\n")
	notice, entries := lines[len(lines)-1], lines[:len(lines)-1]
	if len(entries) == 0 || len(entries) >= n {
		t.Fatalf("retained=%d, want a proper nonempty subset of %d", len(entries), n)
	}
	for i, line := range entries {
		want := fmt.Sprintf("tool.%02d: %s", i, schemas[i].Text)
		_, text, ok := strings.Cut(line, ": ")
		if !ok || line != want || !json.Valid([]byte(text)) {
			t.Fatalf("retained[%d] = %q, want whole schema line %q", i, line, want)
		}
	}
	if wantNotice := fmt.Sprintf("... %d inputSchema(s) omitted", n-len(entries)); notice != wantNotice {
		t.Fatalf("notice=%q, want %q", notice, wantNotice)
	}
	if stripped := got[:start] + got[traceAt:]; stripped != baseline {
		t.Fatalf("stripped differs from schema-free baseline:\ngot  %q\nwant %q", stripped, baseline)
	}
}

// TestFormatSchemaManyTinyBudgetOmitsAppendixWhole: when marker plus notice
// cannot fit, no appendix is emitted and the response is the baseline.
func TestFormatSchemaManyTinyBudgetOmitsAppendixWhole(t *testing.T) {
	const n = 40
	diags := make([]Diagnostic, n)
	plainDiags := make([]Diagnostic, n)
	var base strings.Builder
	base.WriteString("error: boom")
	for i := range n {
		tool := fmt.Sprintf("tool.%02d", i)
		diags[i] = Diagnostic{Line: i + 1, Message: fmt.Sprintf("bad %d", i),
			Schema: &InputSchema{Tool: tool, Text: `{"pad":"` + strings.Repeat("x", 100) + `"}`}}
		plainDiags[i] = Diagnostic{Line: i + 1, Message: fmt.Sprintf("bad %d", i)}
		fmt.Fprintf(&base, "\nL%d bad %d", i+1, i)
	}
	baseline := base.String() + "\n\n--- trace (0 calls, 7ms) ---"
	if got := FormatError(errors.New("boom"), nil, plainDiags, nil, 7, Limits{}); got != baseline {
		t.Fatalf("baseline construction mismatch:\ngot  %q\nwant %q", got, baseline)
	}
	notice := fmt.Sprintf("\n... %d inputSchema(s) omitted", n)
	budget := len("\n"+InputSchemaMarker) + len(notice) - 1
	limits := Limits{MaxReturnBytes: len(base.String()) + budget, MaxTotalBytes: len(baseline) + budget}
	if got := FormatError(errors.New("boom"), nil, diags, nil, 7, limits); got != baseline {
		t.Fatalf("tiny-budget appendix displaced baseline:\ngot  %q\nwant %q", got, baseline)
	}
}
