package wscompact

import (
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsredact"
)

// A preview is its own JSONL record, including when its source is XML.
// Marshal escapes '<' so fragments of renderer-owned tags remain inert.
type foldPreview struct {
	Type         string `json:"type"`
	Head         string `json:"head"`
	OmittedBytes int    `json:"omitted_bytes"`
	Tail         string `json:"tail"`
}

func (p foldPreview) write(out *strings.Builder) {
	data, _ := json.Marshal(p)
	out.Write(data)
}

// maskLive masks the retained part of each live value that a cut through text
// split, byte for byte, so the measured sizes hold. Whole values stay for the
// final prompt's mask, except those in the same hex run as a cut: a split value
// can overlap them, and masking it alone would leave a part of them that no
// longer matches. That run bounds the copy on the retained side. On the omitted
// side, LiveTokenSize-1 bytes complete any split value.
func (p foldPreview) maskLive(text string, live wsredact.LiveLookup) foldPreview {
	if p.OmittedBytes <= 0 || !live.Enabled() {
		return p
	}
	const beyond = wsredact.LiveTokenSize - 1
	head, tail := len(p.Head), len(text)-len(p.Tail)

	from := head
	for from > 0 && isLowerHex(text[from-1]) {
		from--
	}
	if from < head {
		window := []byte(text[from:min(len(text), head+beyond)])
		live.MaskOutput(window, false, false)
		if kept := string(window[:head-from]); kept != text[from:head] {
			p.Head = text[:from] + kept
		}
	}

	to := tail
	for to < len(text) && isLowerHex(text[to]) {
		to++
	}
	if to > tail {
		start := max(0, tail-beyond)
		window := []byte(text[start:to])
		live.MaskOutput(window, false, false)
		if kept := string(window[tail-start:]); kept != text[tail:to] {
			p.Tail = kept + text[to:]
		}
	}
	return p
}

// isLowerHex reports whether b can be part of a live value.
func isLowerHex(b byte) bool {
	return '0' <= b && b <= '9' || 'a' <= b && b <= 'f'
}

// project measures one record before its newline and group wrappers, in
// bytes and in token fifths. A record over either preview threshold becomes
// a preview within both. A negative size means even an explicit two-sided
// preview cannot fit.
func (r foldRecord) project(c foldCaps) (foldGroup, int, int, foldPreview) {
	if len(r.text) <= c.limit && r.fifths <= c.tokLimit {
		return r.group, len(r.text), r.fifths, foldPreview{}
	}

	// Leave space for the newline even when the evidence marker consumes
	// most of the budget. Keep the original byte shares equal to within
	// one rune even when one side needs more escaping. The framing and the
	// omitted count are short ASCII runs between quotes and punctuation, so
	// each of their bytes costs two fifths and no run crosses into a side.
	const framing = len(`{"type":"preview","head":"","omitted_bytes":,"tail":""}`)
	available := min(c.limit, c.capacity-1) - framing
	tokAvailable := min(c.tokLimit, c.tokCapacity-2) - 2*framing
	digits := len(strconv.Itoa(len(r.text)))
	head, tail, used := 0, 0, 0
	var heads, tails tokenScan
	for used < available {
		takeHead := head <= tail
		var ch rune
		var n int
		if takeHead {
			ch, n = utf8.DecodeRuneInString(r.text[head:])
		} else {
			ch, n = utf8.DecodeLastRuneInString(r.text[:len(r.text)-tail])
		}
		cost := encodedTextRune(ch)
		if ch == '<' || ch == '>' || ch == '&' || ch == utf8.RuneError && n == 1 {
			cost = 6 // json.Marshal's HTML escapes and invalid UTF-8 replacement
		}
		nextHead, nextTail := heads, tails
		if takeHead {
			nextHead.addJSONRune(ch, n, false)
		} else {
			nextTail.addJSONRune(ch, n, true)
		}
		tok := nextHead.fifths() + nextTail.fifths()
		if used+cost+digits > available || tok+2*digits > tokAvailable {
			// The smaller omitted count can free one last byte.
			digits = len(strconv.Itoa(len(r.text) - head - tail - n))
			if used+cost+digits > available || tok+2*digits > tokAvailable {
				break
			}
		}
		used += cost
		heads, tails = nextHead, nextTail
		if takeHead {
			head += n
		} else {
			tail += n
		}
	}
	if head == 0 || tail == 0 {
		return foldJSON, -1, 0, foldPreview{}
	}
	omitted := len(r.text) - head - tail
	p := foldPreview{Type: "preview", Head: r.text[:head], OmittedBytes: omitted, Tail: r.text[len(r.text)-tail:]}
	digits = len(strconv.Itoa(omitted))
	return foldJSON, framing + used + digits, 2*(framing+digits) + heads.fifths() + tails.fifths(), p
}

// addJSONRune feeds the bytes json.Marshal emits for one decoded rune
// (HTML escaping on, matching encodedTextRune), in reverse for a tail
// growing backward. Without allocating the encoded preview, the head and
// tail costs match a forward scan of the rendered line.
func (t *tokenScan) addJSONRune(ch rune, n int, reverse bool) {
	const hex = "0123456789abcdef"
	var buf [6]byte
	enc := buf[:0]
	switch {
	case ch == utf8.RuneError && n == 1:
		enc = append(enc, '\\', 'u', 'f', 'f', 'f', 'd')
	case ch == '"' || ch == '\\':
		enc = append(enc, '\\', byte(ch))
	case ch == '\n':
		enc = append(enc, `\n`...)
	case ch == '\r':
		enc = append(enc, `\r`...)
	case ch == '\t':
		enc = append(enc, `\t`...)
	case ch == '\b':
		enc = append(enc, `\b`...)
	case ch == '\f':
		enc = append(enc, `\f`...)
	case ch == '<' || ch == '>' || ch == '&' || ch < 0x20:
		enc = append(enc, '\\', 'u', '0', '0', hex[ch>>4], hex[ch&0xf])
	case ch == '\u2028' || ch == '\u2029':
		enc = append(enc, '\\', 'u', '2', '0', '2', hex[ch&0xf])
	case ch < utf8.RuneSelf:
		enc = append(enc, byte(ch))
	default:
		// Every byte of a multi-byte rune is non-ASCII and costs one token.
		for range n {
			if reverse {
				t.addReverse(utf8.RuneSelf)
			} else {
				t.add(utf8.RuneSelf)
			}
		}
		return
	}
	if reverse {
		for i := len(enc) - 1; i >= 0; i-- {
			t.addReverse(enc[i])
		}
		return
	}
	for _, b := range enc {
		t.add(b)
	}
}
