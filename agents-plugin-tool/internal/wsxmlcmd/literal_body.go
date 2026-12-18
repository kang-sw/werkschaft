package wsxmlcmd

import "strings"

// LiteralBodyOpenings returns decoded-body byte offsets of '<' characters
// originating in entities, raw segments or CDATA. Callers can keep these
// inert when storing Markdown. It reuses the original tokenizer and strips
// exactly the same boundary newlines. Only ordered leaf commands have Source.
func LiteralBodyOpenings(c Command) ([]int, bool) {
	return bodyOpenings(c, false)
}

// EntityBodyOpenings returns decoded-body byte offsets of '<' characters
// originating in XML entities only, excluding raw segments and CDATA.
// It uses the same replay as LiteralBodyOpenings and works with leaf commands
// or synthetic commands built from container fields (e.g. wb:new).
func EntityBodyOpenings(c Command) ([]int, bool) {
	return bodyOpenings(c, true)
}

func bodyOpenings(c Command, entityOnly bool) ([]int, bool) {
	if !strings.HasPrefix(c.Source, "<") {
		return nil, false
	}
	var openings []int
	prefix, _, _ := strings.Cut(c.Tag, ":")
	t := tokenizer{
		s:                  c.Source,
		p:                  &Problems{},
		raw:                newRawTags(prefix + ":"),
		literalCode:        true,
		literalOpenings:    &openings,
		entityOpeningsOnly: entityOnly,
	}
	tag, ok := t.readOpen()
	if !ok || tag.name != c.Tag {
		return nil, false
	}
	if tag.selfClosing {
		return nil, c.Body == ""
	}
	body, ok := t.readBody(c.Tag, 0, nil, "")
	return openings, ok && body == c.Body && len(t.p.List) == 0
}

// Decode's entity recognition and byte accounting, with provenance for '<'.
func collectEntityOpenings(s string, offset int, out *[]int) {
	for len(s) > 0 {
		amp := strings.IndexByte(s, '&')
		if amp < 0 {
			return
		}
		offset += amp
		s = s[amp:]
		semi := strings.IndexByte(s, ';')
		if semi < 0 {
			return
		}
		if r, ok := entityRune(s[1:semi]); ok {
			if r == '<' {
				*out = append(*out, offset)
			}
			offset += len(string(r))
			s = s[semi+1:]
		} else {
			offset++
			s = s[1:]
		}
	}
}

// joinBodyWithOpenings strips the body's one newline at each end before decoding, so a
// decoded &#10; is never mistaken for the newline after the opening tag. It
// also strips XML indentation-only boundaries around an edge raw segment. A
// raw segment at either edge keeps its own newlines. It returns the decoded
// body and the same body with no entity decoded; the two are one string
// when decoding changed nothing.
func joinBodyWithOpenings(segs []bodySegment, openings *[]int, entityOnly bool) (string, string) {
	for i := range segs {
		if segs[i].text != "" || segs[i].raw {
			if !segs[i].raw {
				if !segs[i].cdata && i+1 < len(segs) && segs[i+1].raw && isRawBoundaryIndent(segs[i].text) {
					segs[i].text = ""
				}
				segs[i].text = stripLeadingNewline(segs[i].text)
			}
			break
		}
	}
	for i := len(segs) - 1; i >= 0; i-- {
		if segs[i].text != "" || segs[i].raw {
			if !segs[i].raw {
				if !segs[i].cdata && i > 0 && segs[i-1].raw && isRawBoundaryIndent(segs[i].text) {
					segs[i].text = ""
				}
				segs[i].text = stripTrailingNewline(segs[i].text)
			}
			break
		}
	}
	var b, literal strings.Builder
	changed := false
	for _, seg := range segs {
		literal.WriteString(seg.text)
		if !seg.cdata && !seg.raw {
			decoded := Decode(seg.text)
			if openings != nil {
				collectEntityOpenings(seg.text, b.Len(), openings)
			}
			changed = changed || decoded != seg.text
			b.WriteString(decoded)
		} else {
			if openings != nil && !entityOnly {
				for i := range seg.text {
					if seg.text[i] == '<' {
						*openings = append(*openings, b.Len()+i)
					}
				}
			}
			b.WriteString(seg.text)
		}
	}
	if !changed {
		body := b.String()
		return body, body
	}
	return b.String(), literal.String()
}
