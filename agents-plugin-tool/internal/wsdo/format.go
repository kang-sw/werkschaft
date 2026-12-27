package wsdo

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dop251/goja"

	"github.com/kang-sw/devenv/internal/wsredact"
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
		if result.SplitBaseRefusal != "" {
			// Typed split-base refusal: emit the exact text verbatim, with
			// no header, line diagnostics, or trace.
			return result.SplitBaseRefusal
		}
		return formatError(resultHeaderErr(result), result.SecondaryFinallyErr, result.StaticDiagnostics, result.Trace, result.TotalMS, l, result.sanitize)
	}
	return formatSuccessSpill(result.Value, result.HasValue, result.Trace, result.TotalMS, l, retainTrace(result, trace), spill, result.sanitize)
}

// resultHeaderErr mirrors Run's deferred error header: a static refusal with
// diagnostics leads with their count, the diagnostics following it.
func resultHeaderErr(result Result) error {
	if result.StaticRefused && len(result.StaticDiagnostics) > 0 {
		return fmt.Errorf("static validation failed (%d issue(s))", len(result.StaticDiagnostics))
	}
	return result.Err
}

// formatSuccess normalizes raw limits once for formatSuccessSpill.
func formatSuccess(val any, hasVal bool, trace []TraceEntry, totalMS int64, limits Limits, includeTrace bool) string {
	return formatSuccessSpill(val, hasVal, trace, totalMS, normalizeLimits(limits), includeTrace, nil, nil)
}

func formatSuccessSpill(val any, hasVal bool, trace []TraceEntry, totalMS int64, limits Limits, includeTrace bool, spill Spiller, sanitize func(string) string) string {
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
			return formatError(fmt.Errorf("serialize return value: %w", err), nil, nil, trace, totalMS, limits, sanitize)
		}
		// Custom marshalers may supply whitespace even to Encoder.
		var compact bytes.Buffer
		if err := json.Compact(&compact, b.Bytes()); err != nil {
			return formatError(err, nil, nil, trace, totalMS, limits, sanitize)
		}
		// The threshold measures the inlined body alone, never the trace.
		if spill != nil && compact.Len() > SpillThreshold {
			if nudge, ok := spillReturn(val, compact.Bytes(), spill); ok {
				total, ret := returnBudgets(limits)
				_, full := boundedResponse(nudge, "", trace, totalMS, total, ret, includeTrace, sanitize)
				return full
			}
		}
		result = compact.String()
	}
	total, ret := returnBudgets(limits)
	_, full := boundedResponse(result, returnTruncateHint, trace, totalMS, total, ret, includeTrace, sanitize)
	return full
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
	return formatError(err, secondary, diagnostics, trace, totalMS, normalizeLimits(limits), nil)
}

// sanitizeDisplayText masks secrets and then elides encoded payloads in text
// shown to the model. It must see the original line breaks, so it runs before
// formatOneLine and any truncation. A nil mask falls back to
// wsredact.DoCredentials.
func sanitizeDisplayText(s string, mask func(string) string) string {
	if s == "" {
		return ""
	}
	if mask != nil {
		s = mask(s)
	} else {
		s = wsredact.DoCredentials(s)
	}
	return wsredact.ElideEncodedPayloads(s)
}

// formatError assumes normalized limits. Schema bytes come only from slack
// under both budgets, so enrichment never displaces baseline bytes.
func formatError(err error, secondary error, diagnostics []Diagnostic, trace []TraceEntry, totalMS int64, limits Limits, sanitize func(string) string) string {
	var b strings.Builder
	b.WriteString("error")
	if err != nil {
		b.WriteString(": ")
		b.WriteString(formatOneLine(sanitizeDisplayText(err.Error(), sanitize)))
	}
	if secondary != nil {
		b.WriteString("\ncleanup error: ")
		b.WriteString(formatOneLine(sanitizeDisplayText(secondary.Error(), sanitize)))
	}
	for _, d := range diagnostics {
		fmt.Fprintf(&b, "\nL%d %s", d.Line, formatOneLine(sanitizeDisplayText(d.Message, sanitize)))
	}
	base := b.String()
	total, ret := returnBudgets(limits)
	boundedBase, baseline := boundedResponse(base, "", trace, totalMS, total, ret, true, sanitize)
	schemas := collectInputSchemas(err, secondary, diagnostics)
	if len(schemas) == 0 {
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

// buildInputSchemaAppendix renders a marker plus one "<tool>: <text>" line
// per schema, with a whole omission notice when not all fit. Lengths are
// counted arithmetically (canonical tool/text are single-line by contract),
// stopping past budget, so text is built only for entries that fit.
func buildInputSchemaAppendix(schemas []InputSchema, budget int) (string, bool) {
	if budget <= 0 || len(schemas) == 0 {
		return "", false
	}
	marker := "\n" + InputSchemaMarker
	entryLen := func(s *InputSchema) int {
		n := 1 + len(s.Text) // leading newline
		if s.Tool != "" {
			n += len(s.Tool) + 2 // "<tool>: "
		}
		return n
	}
	notice := func(n int) string { return fmt.Sprintf("\n... %d inputSchema(s) omitted", n) }
	used := len(marker)
	allFit := true
	for i := range schemas {
		used += entryLen(&schemas[i])
		if used > budget {
			allFit = false
			break
		}
	}
	if !allFit && len(marker)+len(notice(len(schemas))) > budget {
		return "", false
	}
	var b strings.Builder
	b.WriteString(marker)
	used = len(marker)
	accepted := 0
	for i := range schemas {
		reserve := 0
		if omitted := len(schemas) - (i + 1); !allFit && omitted > 0 {
			reserve = len(notice(omitted))
		}
		lineLen := entryLen(&schemas[i])
		if used+lineLen+reserve > budget {
			break
		}
		used += lineLen
		b.WriteString("\n")
		if tool := schemas[i].Tool; tool != "" {
			b.WriteString(tool)
			b.WriteString(": ")
		}
		b.WriteString(schemas[i].Text)
		accepted++
	}
	if accepted < len(schemas) {
		b.WriteString(notice(len(schemas) - accepted))
	}
	return b.String(), true
}

// returnBudgets resolves the effective total/return caps from already
// normalized limits: negatives clamp to zero and the return cap never
// exceeds the total.
func returnBudgets(l Limits) (int, int) {
	total := max(l.MaxTotalBytes, 0)
	return total, min(max(l.MaxReturnBytes, 0), total)
}

// boundedResponse truncates result to ret (notice closed with hint), then
// appends the bounded trace if includeTrace. It also returns the bounded
// body so the schema path inserts its appendix without re-truncating. Only
// trace summaries are sanitized here: result is either a success return body
// or an already sanitized error body.
func boundedResponse(result, hint string, trace []TraceEntry, totalMS int64, total, ret int, includeTrace bool, sanitize func(string) string) (string, string) {
	result = formatTruncateHint(result, ret, hint)
	if !includeTrace {
		return result, result
	}
	header := fmt.Sprintf("\n\n--- trace (%d calls, %dms) ---", len(trace), totalMS)
	remaining := total - len(result)
	if len(header) > remaining {
		full := result + formatTruncate(header, remaining)
		return result, full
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
		if summary := formatOneLine(sanitizeDisplayText(entry.Summary, sanitize)); summary != "" {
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
			return result, b.String()
		}
		b.WriteString(line)
		remaining -= len(line)
	}
	return result, b.String()
}

// formatOneLine replaces invalid UTF-8 runs with U+FFFD, collapses each run of
// Unicode space to one ' ' and trims both ends. It returns s itself when s is
// already in that form, since error text can be several megabytes.
func formatOneLine(s string) string {
	var b strings.Builder
	last := 0 // s[:last] is already handled; 0 until something must change.
	for i := 0; i < len(s); {
		if c := s[i]; c > ' ' && c < utf8.RuneSelf {
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		invalid := r == utf8.RuneError && size == 1
		if !invalid && !unicode.IsSpace(r) {
			i += size
			continue
		}
		end := i + size
		for end < len(s) {
			next, n := utf8.DecodeRuneInString(s[end:])
			if invalid && (next != utf8.RuneError || n != 1) || !invalid && !unicode.IsSpace(next) {
				break
			}
			end += n
		}
		// A single ' ' between two words is already normalized.
		if s[i] == ' ' && end == i+1 && i > 0 && end < len(s) {
			i = end
			continue
		}
		if last == 0 {
			b.Grow(len(s))
		}
		b.WriteString(s[last:i])
		if invalid {
			b.WriteRune(utf8.RuneError)
		} else if i > 0 && end < len(s) {
			b.WriteByte(' ')
		}
		i, last = end, end
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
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
