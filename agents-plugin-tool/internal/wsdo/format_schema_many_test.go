package wsdo

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestFormatSchemaManyToolsOmitWholeWithoutDisplacingBaseline complements
// format_schema_test.go (two tools, tiny caps, oversized single schema) with
// the many-tools verification-2 case: 40 failing tools whose schemas exceed
// the appendix budget. Retained entries are whole JSON only, an exact-count
// omission notice closes the appendix, and stripping the appendix reproduces
// the schema-free response byte-for-byte (fixed totalMS/trace durations).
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

	if len(got) > limits.MaxTotalBytes || len(baseline) >= len(got) {
		t.Fatalf("len(got)=%d baseline=%d total cap=%d", len(got), len(baseline), limits.MaxTotalBytes)
	}
	if c := strings.Count(got, InputSchemaMarker); c != 1 {
		t.Fatalf("marker count=%d, want 1", c)
	}

	// Every retained appendix line is one whole canonical entry; no retained
	// line may be a prefix/truncation of an omitted schema.
	start := strings.Index(got, "\n"+InputSchemaMarker+"\n")
	traceAt := strings.Index(got, "\n\n--- trace (")
	if start < 0 || traceAt < 0 || traceAt <= start {
		t.Fatalf("appendix placement wrong:\n%s", got)
	}
	lines := strings.Split(got[start+len("\n"+InputSchemaMarker+"\n"):traceAt], "\n")
	notice := lines[len(lines)-1]
	entries := lines[:len(lines)-1]
	retained := map[string]bool{}
	for _, line := range entries {
		tool, text, ok := strings.Cut(line, ": ")
		if !ok || !retainedIndex(tool) {
			t.Fatalf("malformed retained entry %q", line)
		}
		var parsed any
		if err := json.Unmarshal([]byte(text), &parsed); err != nil {
			t.Fatalf("retained entry for %s is not whole JSON: %v\n%s", tool, err, line)
		}
		idx, _ := strconv.Atoi(tool[len("tool."):])
		if text != schemas[idx].Text {
			t.Fatalf("retained entry for %s differs from its schema", tool)
		}
		retained[tool] = true
	}
	if len(retained) == 0 || len(retained) >= n {
		t.Fatalf("retained=%d, want a proper nonempty subset of %d", len(retained), n)
	}
	wantNotice := fmt.Sprintf("... %d inputSchema(s) omitted", n-len(retained))
	if notice != wantNotice {
		t.Fatalf("notice=%q, want %q", notice, wantNotice)
	}
	for i := range n {
		tool := fmt.Sprintf("tool.%02d", i)
		if !retained[tool] && strings.Contains(got, tool+":") {
			t.Fatalf("omitted %s leaked into appendix", tool)
		}
	}

	// Schema enrichment must not displace a single retained base/trace byte.
	stripped := got[:start] + got[traceAt:]
	if stripped != baseline {
		t.Fatalf("stripped differs from schema-free baseline:\ngot  %q\nwant %q", stripped, baseline)
	}
}

var formatSchemaOmittedRe = regexp.MustCompile(`\.\.\. (\d+) inputSchema\(s\) omitted`)

// TestFormatSchemaManyTinyBudgetOmitsAppendixWhole checks the zero-room end
// of the many-tools case: when even marker plus the (two-digit-count) notice
// cannot fit, the appendix is omitted entirely and the response is exactly
// the schema-free baseline.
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
	tracePart := "\n\n--- trace (0 calls, 7ms) ---"
	baseline := base.String() + tracePart
	if got := FormatError(errors.New("boom"), nil, plainDiags, nil, 7, Limits{}); got != baseline {
		t.Fatalf("baseline construction mismatch:\ngot  %q\nwant %q", got, baseline)
	}
	notice := fmt.Sprintf("\n... %d inputSchema(s) omitted", n)
	budget := len("\n"+InputSchemaMarker) + len(notice) - 1
	limits := Limits{MaxReturnBytes: len(base.String()) + budget, MaxTotalBytes: len(baseline) + budget}
	got := FormatError(errors.New("boom"), nil, diags, nil, 7, limits)
	if got != baseline {
		t.Fatalf("tiny-budget appendix displaced baseline:\ngot  %q\nwant %q", got, baseline)
	}
	if formatSchemaOmittedRe.FindString(got) != "" || strings.Contains(got, InputSchemaMarker) {
		t.Fatalf("appendix emitted without room: %q", got)
	}
}

func retainedIndex(tool string) bool {
	if !strings.HasPrefix(tool, "tool.") {
		return false
	}
	i, err := strconv.Atoi(tool[len("tool."):])
	return err == nil && i >= 0 && i < 40
}
