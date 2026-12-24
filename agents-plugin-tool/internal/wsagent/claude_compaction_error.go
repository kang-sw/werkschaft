package wsagent

import (
	"encoding/json"
	"strings"
	"unicode"
)

// Anthropic's result errors have no stable overflow subtype in older CLI
// versions. Accept only its documented leading phrase, not token counts/400.
func promptTooLong(message string) bool {
	s := strings.ToLower(strings.TrimSpace(message))
	rest, ok := strings.CutPrefix(s, "prompt is too long")
	if !ok {
		return false
	}
	for _, r := range rest {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}
	return true
}

// parseOverflowTokens extracts only numeric counts from the CLI shape
// "~N tokens (limit M)" or the API shape "N tokens > M maximum". It never
// returns or logs any message text.
func parseOverflowTokens(message string) (actual, limit int) {
	f := strings.Fields(strings.ToLower(message))
	num := func(s string) (int, bool) {
		s = strings.TrimPrefix(s, "~")
		if s == "" || len(s) > 12 {
			return 0, false
		}
		n := 0
		for _, c := range s {
			if c < '0' || c > '9' {
				return 0, false
			}
			n = n*10 + int(c-'0')
		}
		return n, true
	}
	for i := 0; i+3 < len(f); i++ {
		a, ok := num(f[i])
		if !ok || f[i+1] != "tokens" {
			continue
		}
		switch {
		case f[i+2] == "(limit":
			if l, ok := num(strings.TrimSuffix(f[i+3], ")")); ok && strings.HasSuffix(f[i+3], ")") {
				return a, l
			}
		case f[i+2] == ">" && i+4 < len(f) && f[i+4] == "maximum":
			if l, ok := num(f[i+3]); ok {
				return a, l
			}
		}
	}
	return 0, 0
}

func claudeResultCause(l claudeLine) error {
	message := claudeResultError(l)
	if message == "" {
		return nil
	}
	e := &backendTurnError{Code: l.Subtype, Message: message, Data: append(json.RawMessage(nil), l.Error...), confirmedOverflow: promptTooLong(message) || anthropicOverflow(l.APIError) || anthropicOverflow(l.Error)}
	if e.confirmedOverflow {
		e.overflowActual, e.overflowLimit = parseOverflowTokens(message)
	}
	return e
}

// Anthropic API failures may be carried as the inner error object or its API
// envelope. A generic invalid_request_error is not sufficient without the
// specific overflow phrase.
func anthropicOverflow(raw json.RawMessage) bool {
	var wire struct {
		Type    string
		Message string
		Error   json.RawMessage
	}
	if json.Unmarshal(raw, &wire) != nil {
		return false
	}
	if overflowWireCode(raw) {
		return true
	}
	if wire.Type == "invalid_request_error" && promptTooLong(wire.Message) {
		return true
	}
	if len(wire.Error) > 0 {
		var inner struct{ Type, Message string }
		if json.Unmarshal(wire.Error, &inner) == nil {
			return overflowCode(inner.Type) || (inner.Type == "invalid_request_error" && promptTooLong(inner.Message))
		}
	}
	return false
}
