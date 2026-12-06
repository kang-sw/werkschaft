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

// FormatSuccess renders the return value followed by a bounded call trace.
func FormatSuccess(val any, hasVal bool, trace []TraceEntry, totalMS int64, limits Limits) string {
	return formatSuccess(val, hasVal, trace, totalMS, limits, true)
}

func formatSuccess(val any, hasVal bool, trace []TraceEntry, totalMS int64, limits Limits, includeTrace bool) string {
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
		result = compact.String()
	}
	return formatResponse(result, trace, totalMS, limits, includeTrace)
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
	return formatResponse(b.String(), trace, totalMS, limits, true)
}

func formatResponse(result string, trace []TraceEntry, totalMS int64, limits Limits, includeTrace bool) string {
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
	result = formatTruncate(result, ret)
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
	if budget <= 0 {
		return ""
	}
	s = strings.ToValidUTF8(s, "\ufffd")
	if len(s) <= budget {
		return s
	}
	keep := budget
	for {
		notice := fmt.Sprintf("... [truncated %d bytes]", len(s)-keep)
		next := budget - len(notice)
		if next < 0 {
			return formatUTF8Prefix(notice, budget)
		}
		next = len(formatUTF8Prefix(s, next))
		if next >= keep {
			return s[:keep] + fmt.Sprintf("... [truncated %d bytes]", len(s)-keep)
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
