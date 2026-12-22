package wsdo

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dop251/goja"
)

// SpillThreshold is the outer return body size above which a hosted ws/do
// run writes the body to a file and returns a one-line nudge (16 KiB).
const SpillThreshold = 16 << 10

// InputSchemaMarker introduces the corrective schema appendix in an outer
// error response. It is shared with the direct MCP refusal path so both
// surfaces teach the same one-retry correction.
const InputSchemaMarker = "Retry with arguments matching this inputSchema:"

// Spiller persists a complete outer return body. ext is "txt" for a JS string
// (written verbatim) or "json" for any other value. It returns the absolute
// path written.
type Spiller func(content []byte, ext string) (path string, err error)

// returnTruncateHint closes the truncation notice of an outer success body:
// the caller can shrink the value itself before returning it.
const returnTruncateHint = "; filter or slice the value in JS before returning"

// FormatSuccess renders the return value followed by a bounded call trace.
func FormatSuccess(val any, hasVal bool, trace []TraceEntry, totalMS int64, limits Limits) string {
	return formatSuccess(val, hasVal, trace, totalMS, limits, true)
}

// FormatResult renders a finished Run like Run does, but spills a successful
// return body larger than SpillThreshold through spill when spill != nil.
// trace is the caller's RunOptions.Trace. Without a spill it returns exactly
// what Run stored in Result.Formatted; a failed spill falls back to that.
func FormatResult(result Result, trace bool, limits Limits, spill Spiller) string {
	l := normalizeLimits(limits)
	if result.Err != nil {
		return FormatError(resultHeaderErr(result), result.SecondaryFinallyErr, result.StaticDiagnostics, result.Trace, result.TotalMS, l)
	}
	return formatSuccessSpill(result.Value, result.HasValue, result.Trace, result.TotalMS, l, retainTrace(result, trace), spill)
}

// resultHeaderErr mirrors Run's deferred error header: a static refusal with
// diagnostics leads with their count, the diagnostics following it.
func resultHeaderErr(result Result) error {
	if result.StaticRefused && len(result.StaticDiagnostics) > 0 {
		return fmt.Errorf("static validation failed (%d issue(s))", len(result.StaticDiagnostics))
	}
	return result.Err
}

func formatSuccess(val any, hasVal bool, trace []TraceEntry, totalMS int64, limits Limits, includeTrace bool) string {
	return formatSuccessSpill(val, hasVal, trace, totalMS, limits, includeTrace, nil)
}

func formatSuccessSpill(val any, hasVal bool, trace []TraceEntry, totalMS int64, limits Limits, includeTrace bool, spill Spiller) string {
	result := "(ok)"
	if v, ok := val.(goja.Value); ok {
		if goja.IsUndefined(v) {
			hasVal = false
		} else {
			val = v.Export()
		}
	}
	if hasVal {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(val); err != nil {
			return FormatError(fmt.Errorf("serialize return value: %w", err), nil, nil, trace, totalMS, limits)
		}
		// Custom marshalers may supply whitespace even to Encoder.
		var compact bytes.Buffer
		if err := json.Compact(&compact, b.Bytes()); err != nil {
			return FormatError(err, nil, nil, trace, totalMS, limits)
		}
		// The threshold measures the inlined body alone, never the trace.
		if spill != nil && compact.Len() > SpillThreshold {
			if nudge, ok := spillReturn(val, compact.Bytes(), spill); ok {
				return formatResponse(nudge, "", trace, totalMS, limits, includeTrace)
			}
		}
		result = compact.String()
	}
	return formatResponse(result, returnTruncateHint, trace, totalMS, limits, includeTrace)
}

// spillReturn writes the complete body and returns the one-line nudge that
// replaces it. A JS string is written as its raw text; any other value as
// valid two-space indented JSON so line-oriented readers can page it.
func spillReturn(val any, compact []byte, spill Spiller) (string, bool) {
	var content []byte
	ext := "json"
	if s, ok := val.(string); ok {
		// The JSON body replaced invalid UTF-8 the same way; valid text is verbatim.
		content, ext = []byte(strings.ToValidUTF8(s, "\ufffd")), "txt"
	} else {
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, compact, "", "  "); err != nil {
			return "", false
		}
		content = pretty.Bytes()
	}
	path, err := spill(content, ext)
	if err != nil || path == "" {
		return "", false
	}
	lines := bytes.Count(content, []byte("\n"))
	if len(content) > 0 && content[len(content)-1] != '\n' {
		lines++
	}
	return fmt.Sprintf("return value (%d bytes, %d lines) written to %s; filter or slice in JS before returning, delegate the path to a subagent, or inspect selectively with fs.grep/paged fs.read (avoid full-reading large raw dumps)", len(content), lines, path), true
}

// FormatError retains the primary error, secondary cleanup failure and static
// diagnostics in the response's leading portion, ahead of the bounded trace.
// Any input schemas carried by the errors (ArgumentError, possibly wrapped or
// joined) or diagnostics follow that leading portion, before the trace.
func FormatError(err error, secondary error, diagnostics []Diagnostic, trace []TraceEntry, totalMS int64, limits Limits) string {
	var b strings.Builder
	b.WriteString("error")
	if err != nil {
		b.WriteString(": ")
		b.WriteString(formatOneLine(err.Error()))
	}
	if secondary != nil {
		b.WriteString("\ncleanup error: ")
		b.WriteString(formatOneLine(secondary.Error()))
	}
	for _, d := range diagnostics {
		fmt.Fprintf(&b, "\nL%d %s", d.Line, formatOneLine(d.Message))
	}
	base := b.String()
	schemas := collectInputSchemas(err, secondary, diagnostics)
	if len(schemas) == 0 {
		return formatResponse(base, "", trace, totalMS, limits, true)
	}
	return formatErrorWithSchemas(base, schemas, trace, totalMS, limits)
}

// formatErrorWithSchemas inserts the schema appendix between the bounded
// base and the bounded trace. The no-schema response is the baseline: schema
// bytes come only from slack under BOTH the return budget (after the bounded
// base) and the total budget (after the whole baseline, trace included), so
// enrichment never displaces base or trace bytes the same response without
// schemas would retain. The trace bytes themselves stay identical.
func formatErrorWithSchemas(base string, schemas []InputSchema, trace []TraceEntry, totalMS int64, limits Limits) string {
	baseline := formatResponse(base, "", trace, totalMS, limits, true)
	total, ret := returnBudgets(limits)
	boundedBase := formatTruncateHint(base, ret, "")
	if !strings.HasPrefix(baseline, boundedBase) {
		return baseline
	}
	budget := min(ret-len(boundedBase), total-len(baseline))
	appendix, ok := buildInputSchemaAppendix(schemas, budget)
	if !ok {
		return baseline
	}
	return boundedBase + appendix + baseline[len(boundedBase):]
}

// collectInputSchemas gathers unique schemas in first-occurrence order:
// primary error, secondary cleanup error, then diagnostics in line order.
// ArgumentErrors are found by walking the unwrap tree (single and multiple
// unwraps, so wrapped and joined errors work without parsing formatted or
// JS-controlled strings); ArgumentError has no As/Unwrap escape, so a walk
// matches errors.As for this concrete type while also surfacing every
// ArgumentError in a joined chain.
func collectInputSchemas(err, secondary error, diagnostics []Diagnostic) []InputSchema {
	seen := make(map[string]bool)
	var out []InputSchema
	add := func(s *InputSchema) {
		if s == nil || strings.TrimSpace(s.Text) == "" {
			return
		}
		key := s.Tool
		if key == "" {
			key = "\x00" + s.Text
		}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, *s)
	}
	var walk func(error)
	walk = func(e error) {
		if e == nil {
			return
		}
		if ae, ok := e.(*ArgumentError); ok && ae != nil {
			add(ae.Schema)
		}
		switch u := e.(type) {
		case interface{ Unwrap() error }:
			walk(u.Unwrap())
		case interface{ Unwrap() []error }:
			for _, child := range u.Unwrap() {
				walk(child)
			}
		}
	}
	walk(err)
	walk(secondary)
	for _, d := range diagnostics {
		add(d.Schema)
	}
	return out
}

// buildInputSchemaAppendix renders one marker line followed by one
// "<tool>: <compact text>" line per schema, plus a whole omission notice
// when not every schema fits. Only whole entries are emitted: later entries
// are admitted only while the omission notice for everything after them is
// already reserved. When even marker+notice exceeds budget it reports false
// and the caller omits the appendix entirely.
func buildInputSchemaAppendix(schemas []InputSchema, budget int) (string, bool) {
	if budget <= 0 || len(schemas) == 0 {
		return "", false
	}
	marker := "\n" + InputSchemaMarker
	lines := make([]string, len(schemas))
	used := len(marker)
	for i := range schemas {
		lines[i] = "\n" + schemaEntryLine(&schemas[i])
		used += len(lines[i])
	}
	if used <= budget {
		return marker + strings.Join(lines, ""), true
	}
	notice := func(n int) string { return fmt.Sprintf("\n... %d inputSchema(s) omitted", n) }
	if len(marker)+len(notice(len(lines))) > budget {
		return "", false
	}
	var b strings.Builder
	b.WriteString(marker)
	used = len(marker)
	accepted := 0
	for i, line := range lines {
		reserve := 0
		if omitted := len(lines) - (i + 1); omitted > 0 {
			reserve = len(notice(omitted))
		}
		if used+len(line)+reserve > budget {
			break
		}
		b.WriteString(line)
		used += len(line)
		accepted++
	}
	b.WriteString(notice(len(lines) - accepted))
	return b.String(), true
}

// schemaEntryLine renders one appendix entry. The tool name is flattened;
// the schema text keeps its spacing (it is compact JSON) with line breaks
// folded so one entry stays on one line.
func schemaEntryLine(s *InputSchema) string {
	text := strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(strings.ToValidUTF8(s.Text, "\ufffd"))
	if tool := formatOneLine(s.Tool); tool != "" {
		return tool + ": " + text
	}
	return text
}

// returnBudgets resolves the effective total/return caps: negatives clamp
// to zero and the return cap never exceeds the total.
func returnBudgets(limits Limits) (total, ret int) {
	l := normalizeLimits(limits)
	total, ret = l.MaxTotalBytes, l.MaxReturnBytes
	if total < 0 {
		total = 0
	}
	if ret < 0 {
		ret = 0
	}
	if ret > total {
		ret = total
	}
	return total, ret
}

// formatResponse truncates result to the return budget, closing its notice
// with hint, then appends the bounded trace when includeTrace is set.
func formatResponse(result, hint string, trace []TraceEntry, totalMS int64, limits Limits, includeTrace bool) string {
	limits = normalizeLimits(limits)
	total, ret := returnBudgets(limits)
	result = formatTruncateHint(result, ret, hint)
	if !includeTrace {
		return result
	}
	header := fmt.Sprintf("\n\n--- trace (%d calls, %dms) ---", len(trace), totalMS)
	remaining := total - len(result)
	if len(header) > remaining {
		return result + formatTruncate(header, remaining)
	}
	var b strings.Builder
	b.WriteString(result)
	b.WriteString(header)
	remaining -= len(header)
	for i, entry := range trace {
		status, cleanup := "error", ""
		if entry.OK {
			status = "ok"
		}
		if entry.Finally {
			cleanup = " [cleanup]"
		}
		line := fmt.Sprintf("\nL%d %s%s %s (%dms)", entry.Line, formatOneLine(entry.Tool), cleanup, status, entry.DurationMS)
		if summary := formatOneLine(entry.Summary); summary != "" {
			line += " " + formatTruncate(summary, 512)
		}
		// Reserve the omission notice before accepting a line, so truncation never
		// silently discards calls and earlier call sites survive tail truncation.
		notice := ""
		if i+1 < len(trace) {
			notice = fmt.Sprintf("\n... %d calls omitted", len(trace)-i-1)
		}
		if len(line)+len(notice) > remaining {
			b.WriteString(formatTruncate(fmt.Sprintf("\n... %d calls omitted", len(trace)-i), remaining))
			return b.String()
		}
		b.WriteString(line)
		remaining -= len(line)
	}
	return b.String()
}

func formatOneLine(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToValidUTF8(s, "\ufffd"), unicode.IsSpace), " ")
}

// formatTruncate includes its notice in the byte budget. Very small budgets
// cannot hold a full byte notice; they receive as much of that notice as fits.
func formatTruncate(s string, budget int) string {
	return formatTruncateHint(s, budget, "")
}

// formatTruncateHint is formatTruncate with hint appended inside the notice's
// brackets; the hint counts against the budget like the rest of the notice.
func formatTruncateHint(s string, budget int, hint string) string {
	if budget <= 0 {
		return ""
	}
	s = strings.ToValidUTF8(s, "\ufffd")
	if len(s) <= budget {
		return s
	}
	keep := budget
	for {
		notice := fmt.Sprintf("... [truncated %d bytes%s]", len(s)-keep, hint)
		next := budget - len(notice)
		if next < 0 {
			return formatUTF8Prefix(notice, budget)
		}
		next = len(formatUTF8Prefix(s, next))
		if next >= keep {
			return s[:keep] + fmt.Sprintf("... [truncated %d bytes%s]", len(s)-keep, hint)
		}
		keep = next
	}
}

func formatUTF8Prefix(s string, budget int) string {
	if budget <= 0 {
		return ""
	}
	if len(s) <= budget {
		return s
	}
	for budget > 0 && !utf8.RuneStart(s[budget]) {
		budget--
	}
	return s[:budget]
}

// retainTrace preserves diagnostics even when a script catches a failed call
// and returns a value. Summaries of successful calls are ordinary output.
func retainTrace(result Result, requested bool) bool {
	if requested || !result.HasValue || result.Err != nil || result.PrimaryErr != nil || result.SecondaryFinallyErr != nil || result.StaticRefused || len(result.StaticDiagnostics) > 0 {
		return true
	}
	for _, entry := range result.Trace {
		if !entry.OK || entry.Finally || entry.HasWarning {
			return true
		}
	}
	return false
}
