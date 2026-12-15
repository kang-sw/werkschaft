package wsmailbox

import "strings"

// TrimRelationLine removes one known delivery header. Quoted headers and
// unfamiliar relations remain part of the original message.
func TrimRelationLine(body string) string {
	if !strings.HasPrefix(body, "[relation: ") {
		return body
	}
	line, rest, ok := strings.Cut(body, "\n")
	if ok {
		switch line {
		case "[relation: parent]", "[relation: child]", "[relation: peer]",
			"[relation: remote]", "[relation: remote-owner]", "[relation: remote-room]":
			return rest
		}
	}
	return body
}

// StripMailAmbient removes only the trailing block appendAmbient emits.
// Keep the original wake text for diagnostics.
func StripMailAmbient(body string) string {
	if strings.HasSuffix(body, "</ws-ambient>") {
		if at := strings.LastIndex(body, "\n\n<ws-ambient>"); at >= 0 {
			return body[:at]
		}
	}
	return body
}
