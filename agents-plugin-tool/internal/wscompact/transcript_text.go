package wscompact

import (
	"strings"
	"unicode/utf8"
)

const transcriptTruncation = "… [truncated] …"

// encodedTextBytes matches encoding/json with SetEscapeHTML(false), excluding
// the two quotes. Input is valid UTF-8; normalization precedes every truncation.
func encodedTextBytes(s string) int {
	n := 0
	for _, r := range s {
		n += encodedTextRune(r)
	}
	return n
}

func encodedTextRune(r rune) int {
	switch r {
	case '"', '\\', '\n', '\r', '\t', '\b', '\f':
		return 2
	case '\u2028', '\u2029':
		return 6
	}
	if r < 0x20 {
		return 6
	}
	return utf8.RuneLen(r)
}

func encodedHead(s string, limit int) string {
	used, end := 0, 0
	for i, r := range s {
		if used+encodedTextRune(r) > limit {
			break
		}
		used += encodedTextRune(r)
		end = i + utf8.RuneLen(r)
	}
	return s[:end]
}

func encodedTail(s string, limit int) string {
	used, start := 0, len(s)
	for start > 0 {
		r, size := utf8.DecodeLastRuneInString(s[:start])
		if used+encodedTextRune(r) > limit {
			break
		}
		used += encodedTextRune(r)
		start -= size
	}
	return s[start:]
}

func boundEncodedText(s string, limit int) (string, bool) {
	if encodedTextBytes(s) <= limit {
		return strings.Clone(s), false
	}
	markerBytes := encodedTextBytes(transcriptTruncation)
	if limit < markerBytes {
		return strings.Clone(encodedTail(s, limit)), true
	}
	left := limit - markerBytes
	head := encodedHead(s, left/2)
	tail := encodedTail(s[len(head):], left-encodedTextBytes(head))
	return head + transcriptTruncation + tail, true
}

func transcriptClean(s string, secrets []string) (string, bool) {
	clean := Scrub(s, secrets...)
	redacted := clean != s
	return EscapeFramingCloseTags(strings.ToValidUTF8(clean, "�")), redacted
}

func transcriptField(s string, secrets []string) string {
	clean, _ := transcriptClean(s, secrets)
	clean, _ = boundEncodedText(clean, 128)
	return clean
}

// Media is not useful recovery prose. Recognize data URLs and long base64 runs
// in raw or JSON-wrapped payloads without decoding or allocating their contents.
func transcriptBinary(s string) bool {
	run, classes, same, longest := 0, 0, 0, 0
	var previous byte
	encoded := func() bool { return run >= 1024 && classes&7 == 7 && longest < run/2 }
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ':' && i >= 4 && strings.EqualFold(s[i-4:i], "data") {
			end := min(len(s), i+160)
			header := strings.ToLower(s[i:end])
			if strings.Contains(header, ";base64,") {
				return true
			}
		}
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/' || c == '=' || c == '_' || c == '-' {
			run++
			if c == previous {
				same++
			} else {
				same = 1
			}
			previous, longest = c, max(longest, same)
			switch {
			case c >= 'A' && c <= 'Z':
				classes |= 1
			case c >= 'a' && c <= 'z':
				classes |= 2
			case c >= '0' && c <= '9':
				classes |= 4
			default:
				classes |= 8
			}
		} else {
			if encoded() {
				return true
			}
			run, classes, same, longest = 0, 0, 0, 0
		}
	}
	return encoded()
}
