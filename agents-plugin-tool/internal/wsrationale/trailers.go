package wsrationale

import (
	"regexp"
	"strings"
)

var trailerLineRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*[ \t]*:`)

// isTrailerLine follows Git's trailer token grammar: horizontal whitespace
// before the separator is optional, as is whitespace after it. Deliberately
// reject a separator immediately followed by // so a bare URL paragraph such
// as https://example.com/x remains rationale instead of becoming a trailer.
func isTrailerLine(line string) bool {
	match := trailerLineRe.FindStringIndex(line)
	return match != nil && !strings.HasPrefix(line[match[1]:], "//")
}

// stripTrailerBlock applies only to commit bodies (%b, without the subject).
// Require the entire final paragraph to be trailers and their continuations:
// a colon in prose or a section's list must not truncate rationale. Ticket
// sections deliberately bypass this boundary because key/value lines are content.
func stripTrailerBlock(body string) string {
	lines := strings.Split(body, "\n")
	end := len(lines)
	for end > 0 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	start := end
	for start > 0 && strings.TrimSpace(lines[start-1]) != "" {
		start--
	}
	seenTrailer := false
	for _, line := range lines[start:end] {
		line = strings.TrimSuffix(line, "\r")
		if isTrailerLine(line) {
			seenTrailer = true
		} else if !seenTrailer || (line[0] != ' ' && line[0] != '\t') {
			return body
		}
	}
	if !seenTrailer {
		return body
	}
	if start == 0 {
		return ""
	}
	return strings.Join(lines[:start], "\n") + "\n"
}
