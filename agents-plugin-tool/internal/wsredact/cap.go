package wsredact

import "unicode/utf8"

// BodyTrunc records the original byte length and retained head/tail byte counts
// when CapBody truncates a string.
type BodyTrunc struct {
	OriginalBytes int
	HeadBytes     int
	TailBytes     int
}

// EncodedLen is the byte length of s inside a JSON string as encoding/json
// writes it (HTML escaping on), without the surrounding quotes: an invalid
// UTF-8 byte becomes U+FFFD, U+2028, U+2029 and the HTML characters become
// \u escapes, and control characters escape.
func EncodedLen(s string) int {
	n := 0
	for i := 0; i < len(s); {
		w, size := EncodedRuneLen(s[i:])
		n += w
		i += size
	}
	return n
}

// EncodedRuneLen is the JSON-encoded length of the first rune of s and that
// rune's byte size in s.
func EncodedRuneLen(s string) (encoded, size int) {
	b := s[0]
	if b < utf8.RuneSelf {
		switch {
		case b == '"' || b == '\\' || b == '\n' || b == '\r' || b == '\t' || b == '\b' || b == '\f':
			return 2, 1
		case b < 0x20 || b == '<' || b == '>' || b == '&':
			return 6, 1
		default:
			return 1, 1
		}
	}
	r, size := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError && size == 1 {
		return 6, 1
	}
	if r == '\u2028' || r == '\u2029' {
		return 6, size
	}
	return size, size
}

// CapBody keeps body whole when its JSON-encoded length fits capBytes,
// otherwise returns its longest head and tail whose encoded lengths fit each
// half of the cap, cut on rune boundaries.
func CapBody(body string, capBytes int64) (string, *BodyTrunc) {
	if int64(EncodedLen(body)) <= capBytes {
		return body, nil
	}
	headShare := int(capBytes / 2)
	tailShare := int(capBytes) - headShare
	head := 0
	used := 0
	for head < len(body) {
		w, size := EncodedRuneLen(body[head:])
		if used+w > headShare {
			break
		}
		used += w
		head += size
	}
	tail := len(body)
	used = 0
	for tail > head {
		_, size := utf8.DecodeLastRuneInString(body[:tail])
		w, _ := EncodedRuneLen(body[tail-size:])
		if used+w > tailShare {
			break
		}
		used += w
		tail -= size
	}
	for tail < len(body) && EncodedLen(body[tail:]) > tailShare {
		_, size := utf8.DecodeRuneInString(body[tail:])
		tail += size
	}
	return body[:head] + body[tail:], &BodyTrunc{OriginalBytes: len(body), HeadBytes: head, TailBytes: len(body) - tail}
}
