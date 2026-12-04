// Package childenv keeps daemon lifetime permissions out of hosted children.
package childenv

import "strings"

// Scrub copies env without the daemon-only job lifetime opt-in.
// windows selects the platform's case-insensitive environment key semantics.
func Scrub(env []string, windows bool) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if key == "WS_MCP_DAEMON_JOB_LIFETIME" || (windows && strings.EqualFold(key, "WS_MCP_DAEMON_JOB_LIFETIME")) {
			continue
		}
		out = append(out, entry)
	}
	return out
}
