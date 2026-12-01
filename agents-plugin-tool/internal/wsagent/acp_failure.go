package wsagent

import "regexp"

// Authentication and access failures require user action, never a stall retry
// or quota-driven account rotation. Match provider error text, not arbitrary
// reply prose; in-band callers first require the anchored API error format.
var authFailureText = regexp.MustCompile(`(?i)(\b(?:http(?:/[0-9.]+)?|status|code|error)["\s:=]*(?:401|403)\b|\b(?:forbidden|unauthori[sz]ed|unauthenticated|permission_denied|suspended|revoked)\b|authentication (?:failed|failure)|invalid (?:credentials|access token)|(?:^|\):)\s*(?:401|403)\b)`)

func isAuthFailureText(text string) bool { return authFailureText.MatchString(text) }

func isACPAuthError(msg acpMessage) bool {
	if msg.Error == nil {
		return false
	}
	// HTTP status and gRPC PERMISSION_DENIED / UNAUTHENTICATED codes.
	return msg.Error.Code == 401 || msg.Error.Code == 403 || msg.Error.Code == 7 || msg.Error.Code == 16 ||
		isAuthFailureText(msg.Error.Message) || isAuthFailureText(string(msg.Error.Data))
}
