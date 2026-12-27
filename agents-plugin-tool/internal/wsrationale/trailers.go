package wsrationale

import "strings"

// isTrailerLine follows Git's trailer token grammar: horizontal whitespace
// before the separator is optional, as is whitespace after it. Deliberately
// reject a separator immediately followed by // so a bare URL paragraph such
// as https://example.com/x remains rationale instead of becoming a trailer.
func isTrailerLine(line string) bool {
	i := 0
	for i < len(line) && (isASCIIAlnum(line[i]) || (i > 0 && line[i] == '-')) {
		i++
	}
	if i == 0 {
		return false
	}
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	return i < len(line) && line[i] == ':' && !strings.HasPrefix(line[i+1:], "//")
}

func isASCIIAlnum(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// stripTrailerBlock applies only to commit bodies (%b, without the subject).
// Require the entire final paragraph to be trailers and their continuations:
// a colon in prose or a section's list must not truncate rationale. Ticket
// sections deliberately bypass this boundary because key/value lines are content.
// The result is always a prefix of body.
func stripTrailerBlock(body string) string {
	// Walk back over trailing blank lines to the last line with content.
	end, start := len(body), 0
	for {
		start = strings.LastIndexByte(body[:end], '\n') + 1
		if strings.TrimSpace(body[start:end]) != "" {
			break
		}
		if start == 0 {
			return body
		}
		end = start - 1
	}
	// Extend back to the first line of that paragraph.
	for start > 0 {
		prev := strings.LastIndexByte(body[:start-1], '\n') + 1
		if strings.TrimSpace(body[prev:start-1]) == "" {
			break
		}
		start = prev
	}
	seenTrailer := false
	for rest, more := body[start:end], true; more; {
		var line string
		line, rest, more = strings.Cut(rest, "\n")
		line = strings.TrimSuffix(line, "\r")
		if isTrailerLine(line) {
			seenTrailer = true
		} else if !seenTrailer || (line[0] != ' ' && line[0] != '\t') {
			return body
		}
	}
	return body[:start]
}
