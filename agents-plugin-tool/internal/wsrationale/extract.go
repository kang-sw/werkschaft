package wsrationale

import (
	"bytes"
	"strings"
)

// isRunSpace reports the ASCII whitespace that collapse folds. Vertical tab
// and Unicode spaces are kept inside a record and trimmed only at its ends.
func isRunSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r'
}

// collapse folds every run of ASCII whitespace (including newlines) to a
// single space and trims the ends, so a multi-line record becomes one clean
// line for both matching and display. The result never aliases text.
func collapse(text string) string {
	_, out := collapseInto(nil, []string{text})
	return out
}

// collapseInto collapses parts as if they were joined by a space, using dst as
// scratch. It returns the scratch for reuse and a string that owns an
// exact-sized backing, so a record never pins the body it was cut from.
func collapseInto(dst []byte, parts []string) ([]byte, string) {
	dst = dst[:0]
	gap := false
	for _, part := range parts {
		for i := 0; i < len(part); {
			if isRunSpace(part[i]) {
				gap = true
				i++
				continue
			}
			end := i + 1
			for end < len(part) && !isRunSpace(part[end]) {
				end++
			}
			if gap && len(dst) > 0 {
				dst = append(dst, ' ')
			}
			gap = false
			dst = append(dst, part[i:end]...)
			i = end
		}
		gap = true
	}
	return dst, string(bytes.TrimSpace(dst))
}

// headingLine is one Markdown heading of a parsed body: its line index, its
// level, and the trimmed line.
type headingLine struct {
	line  int
	level int
	text  string
}

// parsedLines is a body split into lines once, with its headings indexed, so
// that every section lookup over the body shares one scan. The buffers are
// reused by the next reset, and all strings alias the body.
type parsedLines struct {
	lines    []string
	headings []headingLine
}

func (p *parsedLines) reset(body string) {
	p.lines, p.headings = p.lines[:0], p.headings[:0]
	for {
		line, rest, more := strings.Cut(body, "\n")
		// Only a line that starts with # or trimmable space can be a heading.
		if line != "" && (line[0] == '#' || line[0] <= ' ' || line[0] >= 0x80) {
			trimmed := strings.TrimSpace(line)
			if level := headingLevel(trimmed); level > 0 {
				p.headings = append(p.headings, headingLine{line: len(p.lines), level: level, text: trimmed})
			}
		}
		p.lines = append(p.lines, line)
		if !more {
			return
		}
		body = rest
	}
}

// eachSection calls fn for every section whose heading matches, with the lines
// from just after that heading up to the next heading at level or shallower,
// or the end of the body. match must only accept headings of exactly that
// level. A body may repeat `### Result` once per phase, so every occurrence is
// reported. Sections of different levels may overlap.
func (p *parsedLines) eachSection(match func(trimmed string) bool, level int, fn func(heading string, lines []string)) {
	for i, h := range p.headings {
		if h.level != level || !match(h.text) {
			continue
		}
		end := len(p.lines)
		for _, next := range p.headings[i+1:] {
			if next.level <= level {
				end = next.line
				break
			}
		}
		fn(h.text, p.lines[h.line+1:end])
	}
}

// section pairs the actual heading line with the block of lines under it (up to
// the next heading at the same-or-shallower level, or end of body).
type section struct {
	heading string
	lines   []string
}

// collectSections returns every section of body whose heading line matches
// `match`. See parsedLines.eachSection, which callers that look up several
// headings in one body use directly.
func collectSections(body string, match func(trimmed string) bool, headingPrefix string) []section {
	var p parsedLines
	p.reset(body)
	var out []section
	p.eachSection(match, headingPrefixLevel(headingPrefix), func(heading string, lines []string) {
		out = append(out, section{heading: heading, lines: lines})
	})
	return out
}

// exactOrPrefixHeading matches a heading that equals `heading` or begins with
// `heading` followed by a space, so `## Resolution` also matches the dated
// `## Resolution (2026-03-03)` heading tickets.close writes.
func exactOrPrefixHeading(heading string) func(string) bool {
	return func(trimmed string) bool {
		rest, ok := strings.CutPrefix(trimmed, heading)
		return ok && (rest == "" || rest[0] == ' ')
	}
}

// headingLevel returns the number of leading # of a trimmed heading line, or 0
// if the line is not a heading.
func headingLevel(trimmed string) int {
	level := 0
	for level < len(trimmed) && trimmed[level] == '#' {
		level++
	}
	if level < len(trimmed) && trimmed[level] != ' ' {
		return 0
	}
	return level
}

// headingPrefixLevel maps a heading prefix (`## `, `### `) to its level.
func headingPrefixLevel(prefix string) int {
	return strings.Count(prefix, "#")
}

// splitRecords applies the bullet-or-paragraph rule to a block of lines.
//
// A record starts at a line beginning `- ` or a top-level ordered-list marker
// (at column 0) and continues through every following line up to a blank line
// or the next bullet/ordered-list marker. A block with no top-level bullet or
// ordered-list marker yields one record per blank-line-separated paragraph.
// Once a block has at least one such marker anywhere, every non-blank line
// still lands in a record: a line that directly follows an open bullet
// extends that bullet as a continuation (matching the pure-bullet case
// above), while a non-marker line with nothing currently open — leading
// prose before the first item, or an irregular item whose marker isn't
// recognized, see recordSplitter.each — opens its own paragraph-shaped record
// instead of being merged into an unrelated neighboring item or dropped: a
// block containing bullets must never lose text that the pure paragraph
// fallback would have kept (Phase 3 correctness-review finding on 260915).
func splitRecords(lines []string) []string {
	var s recordSplitter
	var records []string
	s.each(lines, func(text string) { records = append(records, text) })
	return records
}

func blockHasBullet(lines []string) bool {
	for _, line := range lines {
		if bulletMarkerLen(line) > 0 {
			return true
		}
	}
	return false
}

// bulletMarkerLen returns the length of the marker that makes line open a new
// top-level record, or 0: a `- ` bullet, or an ordered-list marker ("1. ",
// "21. ", ...) at column 0. Ticket sections such as `## Cross-Child Decisions`
// use ordered lists with no blank line between items; without this, the whole
// list would become one paragraph and a single oversized record.
func bulletMarkerLen(line string) int {
	if strings.HasPrefix(line, "- ") {
		return 2
	}
	i := 0
	for i < len(line) && '0' <= line[i] && line[i] <= '9' {
		i++
	}
	if i > 0 && i+1 < len(line) && line[i] == '.' && isRunSpace(line[i+1]) {
		return i + 2
	}
	return 0
}

// recordSplitter implements splitRecords with buffers reused across blocks.
type recordSplitter struct {
	parts   []string
	scratch []byte
}

// each calls emit with the text of every record in lines. Texts own their
// backing.
//
// In a block that contains at least one top-level bullet or ordered-list
// marker, it never drops a non-blank line: a line either opens a new bullet
// record, or, when no bullet is currently open, opens a new loose paragraph
// record, and every other non-blank line extends whichever of the two is
// currently open. This matters because a real ticket section can freely mix a
// leading intro paragraph, well-formed list items, and an irregular item whose
// marker this parser doesn't recognize (for example a marker indented by one
// space, which CommonMark still treats as a top-level item): every one of
// those must still surface as a record, never silently disappear into an
// unrelated neighboring item or the floor. A blank line or the next marker
// ends whatever is open.
func (s *recordSplitter) each(lines []string, emit func(text string)) {
	bullets := blockHasBullet(lines)
	s.parts = s.parts[:0]
	flush := func() {
		if len(s.parts) == 0 {
			return
		}
		var text string
		s.scratch, text = collapseInto(s.scratch, s.parts)
		s.parts = s.parts[:0]
		if text != "" {
			emit(text)
		}
	}
	for _, line := range lines {
		if bullets {
			if n := bulletMarkerLen(line); n > 0 {
				flush()
				s.parts = append(s.parts, line[n:])
				continue
			}
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			flush()
			continue
		}
		if bullets {
			line = trimmed
		}
		s.parts = append(s.parts, line)
	}
	flush()
}
