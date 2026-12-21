package wsagent

import (
	"strings"

	"github.com/kang-sw/devenv/internal/wscompact"
)

// foldRepairTelemetry counts Tier 2 escapes. It is reported only after strict
// re-validation succeeds; a failed repair surfaces a diagnostic instead.
type foldRepairTelemetry struct {
	repaired         bool
	unescapedQuote   int
	invalidBackslash int
	rawNewline       int // raw CR, LF and TAB bytes escaped in string values
}

// repairFoldCandidate extracts the single flat object Tier 2 may scan and
// escapes only string-value interiors. Structural bytes are copied verbatim,
// so duplicate, unknown and wrong-type fields reach strict re-validation.
func repairFoldCandidate(raw string) (string, foldRepairTelemetry, error) {
	candidate, err := foldTier2Candidate(raw)
	if err != nil {
		return "", foldRepairTelemetry{}, err
	}
	return scanFoldRepair(candidate)
}

func foldTier2Candidate(raw string) (string, error) {
	candidate := strings.TrimSpace(raw)
	if strings.HasPrefix(candidate, "```") {
		first, rest, ok := strings.Cut(candidate, "\n")
		if !ok {
			return "", rejectFold("extraction_failed", "", 0)
		}
		if fence := strings.TrimSpace(first); fence == "```" || strings.EqualFold(fence, "```json") {
			// Peel the fence only when a matching closing fence is the
			// last line; an unclosed fence fails Tier 2 closed.
			cut := strings.LastIndexByte(rest, '\n')
			if cut < 0 || strings.TrimSpace(rest[cut+1:]) != "```" {
				return "", rejectFold("extraction_failed", "", 0)
			}
			candidate = strings.TrimSpace(rest[:cut])
		}
	}
	if len(candidate) < 2 || candidate[0] != '{' || candidate[len(candidate)-1] != '}' {
		return "", rejectFold("extraction_failed", "", 0)
	}
	return candidate, nil
}

func isFoldJSONSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func foldSkipWS(s string, i int) int {
	for i < len(s) && isFoldJSONSpace(s[i]) {
		i++
	}
	return i
}

func isFoldHex(b byte) bool {
	return ('0' <= b && b <= '9') || ('a' <= b && b <= 'f') || ('A' <= b && b <= 'F')
}

// foldQuotedEnd returns the index just past the closing quote of the quoted
// token starting at start, skipping escaped bytes verbatim. It allocates
// nothing and is reused for keys and for boundary lookahead.
func foldQuotedEnd(s string, start int) (int, bool) {
	for i := start + 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return i + 1, true
		}
	}
	return 0, false
}

type foldBoundary int

const (
	foldBoundaryNone  foldBoundary = iota
	foldBoundaryFinal              // quote, whitespace, final }
	foldBoundaryField              // quote, whitespace, comma, quoted key, colon
	foldBoundaryClose              // quote, whitespace, a non-final }
)

// foldBoundaryAfterQuote classifies what follows the quote at quote. The
// quoted-key lookahead walks the key token in place (whitespace and escapes
// included) so any field-shaped boundary stays structural for strict
// re-validation, whatever the decoded key, its seen status or value type.
func foldBoundaryAfterQuote(s string, quote int) (foldBoundary, int) {
	j := foldSkipWS(s, quote+1)
	if j >= len(s) {
		return foldBoundaryNone, 0
	}
	switch s[j] {
	case '}':
		if j == len(s)-1 {
			return foldBoundaryFinal, j
		}
		return foldBoundaryClose, j
	case ',':
		k := foldSkipWS(s, j+1)
		if k >= len(s) || s[k] != '"' {
			return foldBoundaryNone, 0
		}
		end, ok := foldQuotedEnd(s, k)
		if !ok {
			return foldBoundaryNone, 0
		}
		k = foldSkipWS(s, end)
		if k < len(s) && s[k] == ':' {
			return foldBoundaryField, j
		}
	}
	return foldBoundaryNone, 0
}

// foldKeyField names a key for scanner-originated diagnostics only when its
// raw interior is exactly a canonical key. The interior is a substring (no
// copy), so a bad key cannot force an unbounded allocation; escaped keys
// yield "" here and are diagnosed accurately by strict decoding instead.
func foldKeyField(s string, start, end int) string {
	interior := s[start+1 : end-1]
	for _, f := range wscompact.ProseFields() {
		if f.Key == interior {
			return f.Key
		}
	}
	return ""
}

// scanFoldValueString repairs the string value whose opening quote is at
// start and returns the index just past its terminator. A raw quote is a
// terminator only at a final } or a field-shaped boundary; before a
// non-final } it is content only when a { earlier in this value opened the
// brace pair that } closes. That first such close is remembered: if another
// { opens later in this same value, the pair was really a first object
// followed (after any separator) by a second, so scanning fails closed as
// trailing_data at the remembered close. A snippet with no later { in the
// same value stays content, and the remembered close resets per value so
// independent snippets in different fields stay supported. An escaped
// quote right before a field-shaped boundary is ambiguous (escaped content
// or lone backslash plus terminator) and also fails closed.
func scanFoldValueString(s string, start int, field string, emit func(string), telemetry *foldRepairTelemetry) (int, error) {
	emit("\"")
	braces := 0
	ambiguousClose := -1
	i := start + 1
	for i < len(s) {
		switch c := s[i]; c {
		case '"':
			kind, pos := foldBoundaryAfterQuote(s, i)
			switch {
			case kind == foldBoundaryFinal || kind == foldBoundaryField:
				emit("\"")
				return i + 1, nil
			case kind == foldBoundaryClose && braces == 0:
				return 0, rejectFold("trailing_data", field, int64(pos+1))
			case kind == foldBoundaryClose && ambiguousClose < 0:
				ambiguousClose = pos
			}
			emit(`\"`)
			telemetry.unescapedQuote++
			i++
		case '\\':
			if i+1 >= len(s) {
				return 0, rejectFold("unterminated_string", field, int64(i+1))
			}
			switch n := s[i+1]; {
			case n == '"':
				if kind, _ := foldBoundaryAfterQuote(s, i+1); kind == foldBoundaryField {
					return 0, rejectFold("syntax_error", field, int64(i+2))
				}
				emit(`\"`)
				i += 2
			case n == '\\' || n == '/' || n == 'b' || n == 'f' || n == 'n' || n == 'r' || n == 't':
				emit(s[i : i+2])
				i += 2
			case n == 'u' && i+5 < len(s) && isFoldHex(s[i+2]) && isFoldHex(s[i+3]) && isFoldHex(s[i+4]) && isFoldHex(s[i+5]):
				emit(s[i : i+6])
				i += 6
			default:
				// Invalid or incomplete escape (including a short
				// \u): escape the backslash only, then handle the
				// following byte as content.
				emit(`\\`)
				telemetry.invalidBackslash++
				i++
			}
		case '\r', '\n', '\t':
			escaped := `\r`
			if c == '\n' {
				escaped = `\n`
			} else if c == '\t' {
				escaped = `\t`
			}
			emit(escaped)
			telemetry.rawNewline++
			i++
		default:
			// Any other byte, including other raw controls, is copied
			// verbatim for strict re-validation to judge.
			if c == '{' {
				if ambiguousClose >= 0 {
					return 0, rejectFold("trailing_data", field, int64(ambiguousClose+1))
				}
				braces++
			} else if c == '}' && braces > 0 {
				braces--
			}
			emit(s[i : i+1])
			i++
		}
	}
	return 0, rejectFold("unterminated_string", field, int64(len(s)))
}

// scanFoldRepair is one flat linear pass over the seven-field candidate:
// keys are walked verbatim by index, values are repaired strings or null,
// and anything else is copied verbatim from that point so the strict
// decoder diagnoses wrong types and bad structure with the decoded key.
// Every write goes through emit, the single size check: it latches overflow
// and writes nothing past MaxLeadSummaryBytes on any chunk, trailing bytes
// included, so emitted bytes never exceed the bound (the builder's capacity
// may round up past the emitted length) and a normalized-size shrink cannot
// excuse oversized wire bytes. Success and delegate returns share the latch
// check in delegate; error returns fail closed regardless.
func scanFoldRepair(s string) (string, foldRepairTelemetry, error) {
	var out strings.Builder
	out.Grow(min(len(s), wscompact.MaxLeadSummaryBytes))
	var telemetry foldRepairTelemetry
	field := ""
	overflow := false
	overflowField := ""
	emit := func(chunk string) {
		if overflow {
			return
		}
		if len(chunk) > wscompact.MaxLeadSummaryBytes-out.Len() {
			overflow, overflowField = true, field
			return
		}
		out.WriteString(chunk)
	}
	if len(s) == 0 || s[0] != '{' {
		return "", foldRepairTelemetry{}, rejectFold("syntax_error", "", 0)
	}
	emit("{")
	i := 1
	skipWS := func() {
		ws := foldSkipWS(s, i)
		emit(s[i:ws])
		i = ws
	}
	// delegate hands the remainder to strict re-validation unchanged.
	delegate := func() (string, foldRepairTelemetry, error) {
		if overflow {
			return "", foldRepairTelemetry{}, rejectFold("oversized", overflowField, int64(len(s)))
		}
		telemetry.repaired = true
		return out.String(), telemetry, nil
	}
	delegateRest := func() (string, foldRepairTelemetry, error) {
		emit(s[i:])
		return delegate()
	}
	for {
		skipWS()
		if i >= len(s) {
			return "", foldRepairTelemetry{}, rejectFold("syntax_error", field, int64(len(s)))
		}
		if s[i] == '}' {
			if i != len(s)-1 {
				return "", foldRepairTelemetry{}, rejectFold("trailing_data", field, int64(i+1))
			}
			emit("}")
			i++
			break
		}
		if s[i] != '"' {
			return delegateRest()
		}
		keyStart := i
		keyEnd, ok := foldQuotedEnd(s, i)
		if !ok {
			return "", foldRepairTelemetry{}, rejectFold("unterminated_string", "", int64(len(s)))
		}
		field = foldKeyField(s, keyStart, keyEnd)
		emit(s[keyStart:keyEnd])
		i = keyEnd

		skipWS()
		if i >= len(s) {
			return "", foldRepairTelemetry{}, rejectFold("syntax_error", field, int64(len(s)))
		}
		if s[i] != ':' {
			return delegateRest()
		}
		emit(":")
		i++

		skipWS()
		if i >= len(s) {
			return "", foldRepairTelemetry{}, rejectFold("syntax_error", field, int64(len(s)))
		}
		switch {
		case s[i] == '"':
			next, err := scanFoldValueString(s, i, field, emit, &telemetry)
			if err != nil {
				return "", foldRepairTelemetry{}, err
			}
			i = next
		case strings.HasPrefix(s[i:], "null"):
			emit("null")
			i += 4
		default:
			return delegateRest()
		}

		skipWS()
		if i >= len(s) {
			return "", foldRepairTelemetry{}, rejectFold("syntax_error", field, int64(len(s)))
		}
		switch s[i] {
		case ',':
			emit(",")
			i++
		case '}':
			// Handled as key-or-end at the top of the loop.
		default:
			return delegateRest()
		}
	}
	return delegate()
}
