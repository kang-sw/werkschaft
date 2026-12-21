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
		lines := strings.Split(candidate, "\n")
		first := strings.TrimSpace(lines[0])
		if first == "```" || strings.EqualFold(first, "```json") {
			if len(lines) < 2 {
				return "", rejectFold("extraction_failed", "", 0)
			}
			lines = lines[1:]
			if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "```" {
				lines = lines[:len(lines)-1]
			}
			candidate = strings.TrimSpace(strings.Join(lines, "\n"))
		}
	}
	if len(candidate) < 2 || candidate[0] != '{' || candidate[len(candidate)-1] != '}' {
		return "", rejectFold("extraction_failed", "", 0)
	}
	return candidate, nil
}

// foldQuoteBoundary reports whether the unescaped quote at quote terminates a
// top-level string value: it is followed (past whitespace) by the final } of
// the candidate, or by , "key" : for any quoted key. A quote followed by a
// non-final } is reported separately so a second object cannot be absorbed.
func foldQuoteBoundary(s string, quote int) (terminator bool, nonfinalClose int64) {
	j := quote + 1
	for j < len(s) && isFoldJSONSpace(s[j]) {
		j++
	}
	if j >= len(s) {
		return false, 0
	}
	if s[j] == '}' {
		if j == len(s)-1 {
			return true, 0
		}
		return false, int64(j + 1)
	}
	if s[j] != ',' {
		return false, 0
	}
	k := j + 1
	for k < len(s) && isFoldJSONSpace(s[k]) {
		k++
	}
	if k >= len(s) || s[k] != '"' {
		return false, 0
	}
	k++
	for k < len(s) {
		if s[k] == '\\' {
			if k+1 >= len(s) {
				return false, 0
			}
			k += 2
			continue
		}
		if s[k] == '"' {
			break
		}
		k++
	}
	if k >= len(s) {
		return false, 0
	}
	k++
	for k < len(s) && isFoldJSONSpace(s[k]) {
		k++
	}
	return k < len(s) && s[k] == ':', 0
}

func isFoldJSONSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func isFoldHex(b byte) bool {
	return ('0' <= b && b <= '9') || ('a' <= b && b <= 'f') || ('A' <= b && b <= 'F')
}

const (
	foldScanStart = iota
	foldScanExpectKey
	foldScanExpectColon
	foldScanExpectValue
	foldScanAfterValue
)

// scanFoldRepair is a single linear pass over candidate. Only top-level
// string values (depth 1, after a colon) are repaired; key and nested strings
// are copied verbatim and left for strict re-validation to reject.
func scanFoldRepair(s string) (string, foldRepairTelemetry, error) {
	var out strings.Builder
	out.Grow(len(s))
	var telemetry foldRepairTelemetry
	depth := 0
	state := foldScanStart
	currentField := ""
	var keyBuf []byte
	keyOverflow := false
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == '"':
			isValue := depth == 1 && state == foldScanExpectValue
			isKey := depth == 1 && (state == foldScanExpectKey || state == foldScanExpectColon || state == foldScanAfterValue)
			captureKey := isKey && state == foldScanExpectKey
			if captureKey {
				keyBuf = keyBuf[:0]
				keyOverflow = false
			}
			out.WriteByte('"')
			i++
			closed := false
			for i < len(s) {
				sc := s[i]
				if isValue {
					if sc == '"' {
						terminator, nonfinal := foldQuoteBoundary(s, i)
						if nonfinal > 0 {
							return "", foldRepairTelemetry{}, rejectFold("trailing_data", currentField, nonfinal)
						}
						if terminator {
							out.WriteByte('"')
							i++
							closed = true
							break
						}
						out.WriteString(`\"`)
						telemetry.unescapedQuote++
						i++
						if out.Len() > wscompact.MaxLeadSummaryBytes {
							return "", foldRepairTelemetry{}, rejectFold("oversized", currentField, int64(i))
						}
						continue
					}
					if sc == '\\' {
						if i+1 >= len(s) {
							return "", foldRepairTelemetry{}, rejectFold("unterminated_string", currentField, int64(i+1))
						}
						n := s[i+1]
						switch {
						case n == '"' || n == '\\' || n == '/' || n == 'b' || n == 'f' || n == 'n' || n == 'r' || n == 't':
							out.WriteString(s[i : i+2])
							i += 2
						case n == 'u' && i+5 < len(s) && isFoldHex(s[i+2]) && isFoldHex(s[i+3]) && isFoldHex(s[i+4]) && isFoldHex(s[i+5]):
							out.WriteString(s[i : i+6])
							i += 6
						default:
							// Invalid or incomplete escape (including a
							// short \u): escape the backslash only and let
							// the following byte be handled as content.
							out.WriteString(`\\`)
							telemetry.invalidBackslash++
							i++
							if out.Len() > wscompact.MaxLeadSummaryBytes {
								return "", foldRepairTelemetry{}, rejectFold("oversized", currentField, int64(i))
							}
						}
						continue
					}
					switch sc {
					case '\r':
						out.WriteString(`\r`)
						telemetry.rawNewline++
						i++
						if out.Len() > wscompact.MaxLeadSummaryBytes {
							return "", foldRepairTelemetry{}, rejectFold("oversized", currentField, int64(i))
						}
						continue
					case '\n':
						out.WriteString(`\n`)
						telemetry.rawNewline++
						i++
						if out.Len() > wscompact.MaxLeadSummaryBytes {
							return "", foldRepairTelemetry{}, rejectFold("oversized", currentField, int64(i))
						}
						continue
					case '\t':
						out.WriteString(`\t`)
						telemetry.rawNewline++
						i++
						if out.Len() > wscompact.MaxLeadSummaryBytes {
							return "", foldRepairTelemetry{}, rejectFold("oversized", currentField, int64(i))
						}
						continue
					}
					// Any other byte, including other raw controls, is
					// copied verbatim for strict re-validation to judge.
					out.WriteByte(sc)
					i++
					continue
				}
				// Key and nested strings: verbatim, escapes only locate the
				// closing quote. No key repair.
				if sc == '\\' {
					if captureKey {
						if len(keyBuf) < 32 {
							keyBuf = append(keyBuf, sc)
						} else {
							keyOverflow = true
						}
					}
					out.WriteByte(sc)
					i++
					if i < len(s) {
						if captureKey {
							if len(keyBuf) < 32 {
								keyBuf = append(keyBuf, s[i])
							} else {
								keyOverflow = true
							}
						}
						out.WriteByte(s[i])
						i++
					}
					continue
				}
				if sc == '"' {
					out.WriteByte('"')
					i++
					closed = true
					break
				}
				if captureKey {
					if len(keyBuf) < 32 {
						keyBuf = append(keyBuf, sc)
					} else {
						keyOverflow = true
					}
				}
				out.WriteByte(sc)
				i++
			}
			if !closed {
				field := ""
				if isValue {
					field = currentField
				}
				return "", foldRepairTelemetry{}, rejectFold("unterminated_string", field, int64(len(s)))
			}
			switch {
			case isValue:
				state = foldScanAfterValue
			case isKey:
				if captureKey {
					if keyOverflow {
						currentField = ""
					} else {
						currentField = string(keyBuf)
					}
				}
				state = foldScanExpectColon
			}
		case c == '{' || c == '[':
			out.WriteByte(c)
			i++
			depth++
			if depth == 1 {
				state = foldScanExpectKey
			}
		case c == '}' || c == ']':
			out.WriteByte(c)
			i++
			depth--
			if depth == 0 {
				if i != len(s) {
					return "", foldRepairTelemetry{}, rejectFold("trailing_data", currentField, int64(i))
				}
			} else if depth == 1 {
				state = foldScanAfterValue
			} else if depth < 0 {
				return "", foldRepairTelemetry{}, rejectFold("syntax_error", currentField, int64(i))
			}
		case c == ':':
			out.WriteByte(c)
			i++
			if depth == 1 {
				state = foldScanExpectValue
			}
		case c == ',':
			out.WriteByte(c)
			i++
			if depth == 1 {
				state = foldScanExpectKey
			}
		default:
			out.WriteByte(c)
			i++
		}
	}
	if depth != 0 {
		return "", foldRepairTelemetry{}, rejectFold("syntax_error", currentField, int64(len(s)))
	}
	telemetry.repaired = true
	return out.String(), telemetry, nil
}
