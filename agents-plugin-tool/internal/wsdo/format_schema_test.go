package wsdo

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFormatErrorSchemaAppendixDedupOrder(t *testing.T) {
	if InputSchemaMarker != "Retry with arguments matching this inputSchema:" {
		t.Fatalf("marker = %q", InputSchemaMarker)
	}
	diags := []Diagnostic{
		{Line: 2, Message: "bad b", Schema: &InputSchema{Tool: "tool.b", Text: `{"b":1}`}},
		{Line: 5, Message: "bad a", Schema: &InputSchema{Tool: "tool.a", Text: `{"a":2}`}},
		{Line: 9, Message: "bad b again", Schema: &InputSchema{Tool: "tool.b", Text: `{"b":99}`}},
	}
	trace := []TraceEntry{{Line: 2, Tool: "tool.b", DurationMS: 1, Summary: "refused"}}
	got := FormatError(errors.New("boom"), nil, diags, trace, 3, Limits{})
	want := "error: boom\n" +
		"L2 bad b\nL5 bad a\nL9 bad b again\n" +
		InputSchemaMarker + "\n" +
		"tool.b: {\"b\":1}\n" +
		"tool.a: {\"a\":2}\n" +
		"\n--- trace (1 calls, 3ms) ---\n" +
		"L2 tool.b error (1ms) refused"
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	if n := strings.Count(got, InputSchemaMarker); n != 1 {
		t.Fatalf("marker count %d, want 1", n)
	}
}

func TestFormatErrorSchemaAppendixBudgets(t *testing.T) {
	schemaOne := &InputSchema{Tool: "tool.one", Text: `{"one":1}`}
	schemaTwo := &InputSchema{Tool: "tool.two", Text: `{"two":2,"padding":"xxxxx"}`}
	diags := []Diagnostic{{Line: 1, Message: "also bad", Schema: schemaTwo}}
	trace := []TraceEntry{{Line: 1, Tool: "tool.one", DurationMS: 2, Summary: "refused"}}
	err := &ArgumentError{Problem: "boom", Schema: schemaOne}

	base := "error: boom\nL1 also bad"
	tracePart := "\n\n--- trace (1 calls, 4ms) ---\nL1 tool.one error (2ms) refused"
	baseline := base + tracePart
	// Cross-check the hand-built baseline against the no-schema formatter.
	plainDiags := []Diagnostic{{Line: 1, Message: "also bad"}}
	if got := FormatError(errors.New("boom"), nil, plainDiags, trace, 4, Limits{}); got != baseline {
		t.Fatalf("baseline mismatch:\ngot  %q\nwant %q", got, baseline)
	}

	markerLine := "\n" + InputSchemaMarker
	entry1 := "\ntool.one: {\"one\":1}"
	entry2 := "\ntool.two: {\"two\":2,\"padding\":\"xxxxx\"}"
	notice1 := "\n... 1 inputSchema(s) omitted"

	t.Run("all schemas fit exactly at both caps", func(t *testing.T) {
		budget := len(markerLine + entry1 + entry2)
		limits := Limits{MaxReturnBytes: len(base) + budget, MaxTotalBytes: len(baseline) + budget}
		got := FormatError(err, nil, diags, trace, 4, limits)
		want := base + markerLine + entry1 + entry2 + tracePart
		if got != want {
			t.Fatalf("got %q\nwant %q", got, want)
		}
		if len(got) != limits.MaxTotalBytes {
			t.Fatalf("len %d, want total cap %d", len(got), limits.MaxTotalBytes)
		}
	})

	cases := []struct {
		name   string
		limits func(budget int) Limits
	}{
		{"one schema fits with omission notice, both caps bind", func(budget int) Limits {
			return Limits{MaxReturnBytes: len(base) + budget, MaxTotalBytes: len(baseline) + budget}
		}},
		{"return cap alone binds", func(budget int) Limits {
			return Limits{MaxReturnBytes: len(base) + budget, MaxTotalBytes: len(baseline) + budget + 1000}
		}},
		{"total cap alone binds", func(budget int) Limits {
			return Limits{MaxReturnBytes: len(base) + budget + 1000, MaxTotalBytes: len(baseline) + budget}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			budget := len(markerLine + entry1 + notice1)
			limits := c.limits(budget)
			got := FormatError(err, nil, diags, trace, 4, limits)
			want := base + markerLine + entry1 + notice1 + tracePart
			if got != want {
				t.Fatalf("got %q\nwant %q", got, want)
			}
			if strings.Contains(got, `"two"`) {
				t.Fatalf("omitted schema leaked: %q", got)
			}
			if stripped := strings.Replace(got, markerLine+entry1+notice1, "", 1); stripped != baseline {
				t.Fatalf("retained bytes differ from baseline:\nstripped %q\nbaseline %q", stripped, baseline)
			}
			if len(got) > limits.MaxTotalBytes || !utf8.ValidString(got) {
				t.Fatalf("invalid response len=%d total=%d", len(got), limits.MaxTotalBytes)
			}
		})
	}
}

func TestFormatErrorSchemaAppendixOversizedAndTiny(t *testing.T) {
	schema := &InputSchema{Tool: "tool.x", Text: `{"x":"` + strings.Repeat("y", 80) + `"}`}
	diags := []Diagnostic{{Line: 1, Message: "bad", Schema: schema}}
	plainDiags := []Diagnostic{{Line: 1, Message: "bad"}}
	trace := []TraceEntry{{Line: 1, Tool: "tool.x", DurationMS: 1, Summary: "refused"}}

	assertBaselineOnly := func(t *testing.T, got, baseline string, total int) {
		t.Helper()
		if got != baseline {
			t.Fatalf("schema output displaced baseline bytes:\ngot %q\nwant %q", got, baseline)
		}
		if strings.Contains(got, InputSchemaMarker) {
			t.Fatalf("marker emitted without room: %q", got)
		}
		if len(got) > total || !utf8.ValidString(got) {
			t.Fatalf("invalid response len=%d total=%d", len(got), total)
		}
	}

	t.Run("oversized base leaves no return remainder", func(t *testing.T) {
		big := errors.New(strings.Repeat("x", 500))
		limits := Limits{MaxReturnBytes: 120, MaxTotalBytes: 400}
		got := FormatError(big, nil, diags, trace, 1, limits)
		assertBaselineOnly(t, got, FormatError(big, nil, plainDiags, trace, 1, limits), 400)
	})

	t.Run("tiny remainder cannot hold marker plus notice", func(t *testing.T) {
		base := "error: boom\nL1 bad"
		budget := len("\n"+InputSchemaMarker) + len("\n... 1 inputSchema(s) omitted") - 1
		limits := Limits{MaxReturnBytes: len(base) + budget, MaxTotalBytes: len(base) + budget + 1000}
		got := FormatError(errors.New("boom"), nil, diags, trace, 1, limits)
		assertBaselineOnly(t, got, FormatError(errors.New("boom"), nil, plainDiags, trace, 1, limits), limits.MaxTotalBytes)
	})

	t.Run("zero return remainder", func(t *testing.T) {
		base := "error: boom\nL1 bad"
		limits := Limits{MaxReturnBytes: len(base), MaxTotalBytes: len(base) + 1000}
		got := FormatError(errors.New("boom"), nil, diags, trace, 1, limits)
		assertBaselineOnly(t, got, FormatError(errors.New("boom"), nil, plainDiags, trace, 1, limits), limits.MaxTotalBytes)
	})

	t.Run("total filled by trace leaves no total remainder", func(t *testing.T) {
		longTrace := make([]TraceEntry, 50)
		for i := range longTrace {
			longTrace[i] = TraceEntry{Line: i + 1, Tool: "tool.x", DurationMS: 1, Summary: strings.Repeat("s", 40)}
		}
		limits := Limits{MaxReturnBytes: 300, MaxTotalBytes: 300}
		got := FormatError(errors.New("boom"), nil, diags, longTrace, 1, limits)
		assertBaselineOnly(t, got, FormatError(errors.New("boom"), nil, plainDiags, longTrace, 1, limits), 300)
	})

	t.Run("tiny budgets", func(t *testing.T) {
		limits := Limits{MaxReturnBytes: 5, MaxTotalBytes: 5}
		got := FormatError(errors.New("boom"), nil, diags, trace, 1, limits)
		assertBaselineOnly(t, got, FormatError(errors.New("boom"), nil, plainDiags, trace, 1, limits), 5)
	})
}

func TestFormatErrorSchemaWrappedJoined(t *testing.T) {
	primary := &ArgumentError{
		Problem: "bad primary",
		Message: "ZZcatch-only-primaryZZ",
		Schema:  &InputSchema{Tool: "tool.primary", Text: `{"p":1}`},
	}
	cleanupArg := &ArgumentError{
		Problem: "bad cleanup",
		Message: "ZZcatch-only-cleanupZZ",
		Schema:  &InputSchema{Tool: "tool.cleanup", Text: `{"c":2}`},
	}
	err := fmt.Errorf("dispatch: %w", primary)
	secondary := errors.Join(errors.New("finally failed"), cleanupArg)
	diags := []Diagnostic{
		{Line: 3, Message: "bad diag", Schema: &InputSchema{Tool: "tool.diag", Text: `{"d":3}`}},
		{Line: 4, Message: "bad diag dup", Schema: &InputSchema{Tool: "tool.primary", Text: `{"p":99}`}},
	}
	got := FormatError(err, secondary, diags, nil, 0, Limits{})
	want := "error: dispatch: bad primary\n" +
		"cleanup error: finally failed bad cleanup\n" +
		"L3 bad diag\nL4 bad diag dup\n" +
		InputSchemaMarker + "\n" +
		"tool.primary: {\"p\":1}\n" +
		"tool.cleanup: {\"c\":2}\n" +
		"tool.diag: {\"d\":3}\n" +
		"\n--- trace (0 calls, 0ms) ---"
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	for _, leaked := range []string{"ZZcatch-only-primaryZZ", "ZZcatch-only-cleanupZZ", `{"p":99}`} {
		if strings.Contains(got, leaked) {
			t.Fatalf("outer output leaked %q: %q", leaked, got)
		}
	}

	t.Run("joined primary carries every argument error in order", func(t *testing.T) {
		joined := errors.Join(
			&ArgumentError{Problem: "one", Schema: &InputSchema{Tool: "tool.one", Text: `{"one":1}`}},
			errors.New("middle"),
			&ArgumentError{Problem: "two", Schema: &InputSchema{Tool: "tool.two", Text: `{"two":2}`}},
		)
		got := FormatError(joined, nil, nil, nil, 0, Limits{})
		one := strings.Index(got, "tool.one:")
		two := strings.Index(got, "tool.two:")
		if one < 0 || two < 0 || one > two {
			t.Fatalf("joined schemas missing or out of order: %q", got)
		}
		if !strings.HasPrefix(got, "error: one middle two\n") {
			t.Fatalf("joined header changed: %q", got)
		}
	})
}

func TestFormatResultSchemaParity(t *testing.T) {
	trace := []TraceEntry{{Line: 4, Tool: "tool.x", DurationMS: 2, Summary: "refused"}}
	diags := []Diagnostic{{Line: 4, Message: "diag bad", Schema: &InputSchema{Tool: "tool.y", Text: `{"y":1}`}}}
	result := Result{
		Err: fmt.Errorf("outer: %w", &ArgumentError{
			Problem: "bad arg",
			Message: "ZZcatch-onlyZZ",
			Schema:  &InputSchema{Tool: "tool.x", Text: `{"x":1}`},
		}),
		StaticDiagnostics: diags,
		Trace:             trace,
		TotalMS:           9,
	}
	got := FormatResult(result, true, Limits{}, nil)
	want := FormatError(result.Err, nil, diags, trace, 9, Limits{})
	if got != want {
		t.Fatalf("FormatResult/FormatError parity:\ngot  %q\nwant %q", got, want)
	}
	if !strings.Contains(got, "tool.x:") || !strings.Contains(got, "tool.y:") || strings.Contains(got, "ZZcatch-onlyZZ") {
		t.Fatalf("schema parity content wrong: %q", got)
	}

	t.Run("static refused header keeps diagnostic schema once", func(t *testing.T) {
		staticDiags := []Diagnostic{
			{Line: 1, Message: "first bad", Schema: &InputSchema{Tool: "tool.s", Text: `{"s":1}`}},
			{Line: 2, Message: "second bad", Schema: &InputSchema{Tool: "tool.s", Text: `{"s":9}`}},
		}
		staticResult := Result{
			Err:               errors.New("static validation failed (2 issue(s))"),
			StaticRefused:     true,
			StaticDiagnostics: staticDiags,
			Trace:             trace,
			TotalMS:           9,
		}
		got := FormatResult(staticResult, true, Limits{}, nil)
		want := FormatError(errors.New("static validation failed (2 issue(s))"), nil, staticDiags, trace, 9, Limits{})
		if got != want {
			t.Fatalf("static parity:\ngot  %q\nwant %q", got, want)
		}
		if !strings.HasPrefix(got, "error: static validation failed (2 issue(s))\n") {
			t.Fatalf("static header changed: %q", got)
		}
		if n := strings.Count(got, "tool.s:"); n != 1 || strings.Contains(got, `{"s":9}`) {
			t.Fatalf("static schema not emitted once from first occurrence: %q", got)
		}
	})
}
