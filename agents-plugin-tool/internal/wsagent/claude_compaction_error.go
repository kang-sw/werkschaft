package wsagent

import (
	"encoding/json"
	"strings"
)

// Anthropic's result errors have no stable overflow subtype in older CLI
// versions. Accept only its documented leading phrase, not token counts/400.
func promptTooLong(message string) bool {
	s := strings.ToLower(strings.TrimSpace(message))
	return s == "prompt is too long" || strings.HasPrefix(s, "prompt is too long:")
}

func claudeResultCause(l claudeLine) error {
	message := claudeResultError(l)
	if message == "" {
		return nil
	}
	return &backendTurnError{Code: l.Subtype, Message: message, Data: append(json.RawMessage(nil), l.Error...), confirmedOverflow: promptTooLong(message) || anthropicOverflow(l.APIError) || anthropicOverflow(l.Error)}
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
