package wscompact

import (
	"strconv"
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
	found := false
	scanMediaSpans(s, func(int, int) bool {
		found = true
		return false
	})
	return found
}

// stripTranscriptMedia replaces each media span with a size marker and keeps
// every other byte. It returns s itself when no span qualifies.
func stripTranscriptMedia(s string) string {
	var b strings.Builder
	last, found := 0, false
	scanMediaSpans(s, func(start, end int) bool {
		found = true
		b.WriteString(s[last:start])
		b.WriteString("[binary/media omitted: ~")
		b.WriteString(strconv.Itoa(end - start))
		b.WriteString(" bytes]")
		last = end
		return true
	})
	if !found {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

const (
	mediaRawMin    = 1024 // payload bytes for a bare base64 run
	mediaDataMin   = 256  // payload bytes for a data:...;base64, URL
	mediaWrapMin   = 60   // payload width of a joinable MIME/PEM line
	mediaHeaderMax = 160  // bytes between "data:" and the payload comma
)

var mediaAlphabet = func() (t [256]bool) {
	for _, c := range "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/=_-" {
		t[c] = true
	}
	return t
}()

// scanMediaSpans reports strippable spans in order, in one left-to-right pass,
// until fn returns false. A span is either a data URL from "data:" through
// its payload (>= mediaDataMin payload bytes) or a bare base64 run of at least
// mediaRawMin payload bytes holding upper, lower and digit classes whose
// longest same-byte repeat is under half the payload. Payload bytes are the
// alphabet bytes; a JSON-escaped "\/" is one payload byte ('/'), and line
// breaks and escape backslashes are span bytes but never payload. See
// mediaRun for line joining.
func scanMediaSpans(s string, fn func(start, end int) bool) {
	for i := 0; i < len(s); {
		c := s[i]
		if c == '\\' && (i+1 >= len(s) || s[i+1] != '/') {
			i += 2 // other escapes (\n, \", \\, ...) never start a run
			continue
		}
		if c != '\\' && !mediaAlphabet[c] {
			i++
			continue
		}
		end, payload := mediaRun(s, i)
		if end < len(s) && s[end] == ':' && end-i >= 4 && strings.EqualFold(s[end-4:end], "data") {
			if stop, ok := mediaDataURL(s, end-4); ok {
				if !fn(end-4, stop) {
					return
				}
				i = stop
				continue
			}
		}
		if payload >= mediaRawMin && mediaEncoded(s[i:end], payload) {
			if !fn(i, end) {
				return
			}
		}
		i = end
	}
}

// mediaSegment returns the end of the single-line payload starting at i and
// its payload byte count.
func mediaSegment(s string, i int) (int, int) {
	n := 0
	for i < len(s) {
		switch {
		case mediaAlphabet[s[i]]:
			i++
		case s[i] == '\\' && i+1 < len(s) && s[i+1] == '/':
			i += 2
		default:
			return i, n
		}
		n++
	}
	return i, n
}

// mediaLineBreak returns the byte length of a raw or JSON-escaped LF / CRLF
// at i, or 0.
func mediaLineBreak(s string, i int) int {
	rest := s[i:]
	switch {
	case strings.HasPrefix(rest, "\n"):
		return 1
	case strings.HasPrefix(rest, "\r\n"):
		return 2
	case strings.HasPrefix(rest, `\n`):
		return 2
	case strings.HasPrefix(rest, `\r\n`):
		return 4
	}
	return 0
}

// mediaRun returns the end and payload size of the run starting at i. Lines
// separated by exactly one line break join into one run only under uniform
// MIME/PEM wrapping: every line but the last has the first line's width W >=
// mediaWrapMin, and the last line is non-empty and at most W wide. A line
// wider than W, a shorter line starting with '-' (a PEM "-----END"
// footer), or a shorter line before two full-width lines have joined (so a
// single-line blob never absorbs the next prose line), starts a new run; a
// trailing break is never part of the run.
func mediaRun(s string, i int) (int, int) {
	end, width := mediaSegment(s, i)
	payload := width
	if width < mediaWrapMin {
		return end, payload
	}
	full := 1 // full-width lines joined so far
	for {
		br := mediaLineBreak(s, end)
		if br == 0 {
			return end, payload
		}
		next, n := mediaSegment(s, end+br)
		if n == 0 || n > width || n < width && (full < 2 || s[end+br] == '-') {
			return end, payload
		}
		end, payload = next, payload+n
		if n < width {
			return end, payload
		}
		full++
	}
}

// mediaEncoded applies the class and anti-repetition checks to a run. Repeats
// continue across line breaks, so a wrapped single-byte fill stays prose.
func mediaEncoded(run string, payload int) bool {
	var classes, previous byte
	same, longest := 0, 0
	for i := 0; i < len(run); i++ {
		c := run[i]
		switch {
		case c == '\\':
			i++ // the run holds only \/, \n and \r escapes
			if run[i] != '/' {
				continue
			}
			c = '/'
		case c == '\r' || c == '\n':
			continue
		}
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
		}
	}
	return classes == 7 && longest < payload/2
}

// mediaDataURL matches "data:<mime>;base64,<payload>" at d, tolerating
// JSON-escaped "\/" in the MIME type and payload, and returns the payload end.
func mediaDataURL(s string, d int) (int, bool) {
	j := d + len("data:")
	limit := min(len(s), j+mediaHeaderMax)
	for ; j < limit && s[j] != ','; j++ {
		c := s[j]
		if c == '\\' && j+1 < len(s) && s[j+1] == '/' {
			j++
			continue
		}
		if c <= ' ' || c == '"' || c == '\'' || c == '\\' || c == '<' || c == '>' {
			return 0, false
		}
	}
	if j >= limit || j-len(";base64") < d+len("data:") || !strings.EqualFold(s[j-len(";base64"):j], ";base64") {
		return 0, false
	}
	end, payload := mediaRun(s, j+1)
	return end, payload >= mediaDataMin
}
