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
		if result.SplitBaseRefusal != "" {
			// Typed split-base refusal: emit the exact text verbatim, with
			// no header, line diagnostics, or trace.
			return result.SplitBaseRefusal
		}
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
	return formatResponse(b.String(), "", trace, totalMS, limits, true)
}

// formatResponse truncates result to the return budget, closing its notice
// with hint, then appends the bounded trace when includeTrace is set.
func formatResponse(result, hint string, trace []TraceEntry, totalMS int64, limits Limits, includeTrace bool) string {
	limits = normalizeLimits(limits)
	total, ret := limits.MaxTotalBytes, limits.MaxReturnBytes
	if total < 0 {
		total = 0
	}
	if ret < 0 {
		ret = 0
	}
	if ret > total {
		ret = total
	}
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
