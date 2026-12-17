package wscompact

import (
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"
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

// project measures one record before its newline and group wrappers. A
// negative size means even an explicit two-sided preview cannot fit.
func (r foldRecord) project(limit, capacity int) (foldGroup, int, foldPreview) {
	if len(r.text) <= limit {
		return r.group, len(r.text), foldPreview{}
	}

	// Leave space for the newline even when the evidence marker consumes
	// most of the budget. Keep the original byte shares equal to within
	// one rune even when one side needs more escaping.
	const framing = len(`{"type":"preview","head":"","omitted_bytes":,"tail":""}`)
	available := min(limit, capacity-1) - framing
	digits := len(strconv.Itoa(len(r.text)))
	head, tail, used := 0, 0, 0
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
		if used+cost+digits > available {
			// The smaller omitted count can free one last byte.
			digits = len(strconv.Itoa(len(r.text) - head - tail - n))
			if used+cost+digits > available {
				break
			}
		}
		used += cost
		if takeHead {
			head += n
		} else {
			tail += n
		}
	}
	if head == 0 || tail == 0 {
		return foldJSON, -1, foldPreview{}
	}
	omitted := len(r.text) - head - tail
	p := foldPreview{Type: "preview", Head: r.text[:head], OmittedBytes: omitted, Tail: r.text[len(r.text)-tail:]}
	return foldJSON, framing + used + len(strconv.Itoa(omitted)), p
}
