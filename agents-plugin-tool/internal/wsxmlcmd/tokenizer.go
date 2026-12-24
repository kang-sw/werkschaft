package wsxmlcmd

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// tokenizer reads a command string; fatal is set once reading cannot go on.
type tokenizer struct {
	s                           string
	i                           int
	p                           *Problems
	fatal                       bool
	ordered                     bool
	literalCode                 bool
	entityOpeningsOnly          bool
	literalOpenings             *[]int
	raw                         rawTags
	literals                    *literalIndex
	linePos                     int
	lineCount                   int
	crossings                   int
	crossingFrom, crossingUntil int
}

func (t *tokenizer) lineAt(i int) int {
	// Normal reading asks about monotonically increasing source positions.
	// Count each intervening byte once, not the entire command prefix per body.
	if i >= t.linePos {
		t.lineCount += strings.Count(t.s[t.linePos:i], "\n")
		t.linePos = i
		return t.lineCount + 1
	}
	return strings.Count(t.s[:i], "\n") + 1
}

// rawTags are a grammar's raw element: its name and its exact opening and
// closing tags.
type rawTags struct{ tag, open, close string }

func newRawTags(prefix string) rawTags {
	tag := prefix + "raw"
	return rawTags{tag: tag, open: "<" + tag + ">", close: "</" + tag + ">"}
}

// verbatimEnd reports whether s[at:] opens a CDATA section or a raw element,
// whose content no tag, entity, or code delimiter affects, and the offset
// just past its close: -1 when it has none.
func (t *tokenizer) verbatimEnd(s string, at int) (int, bool) {
	open, close := "<![CDATA[", "]]>"
	if !strings.HasPrefix(s[at:], open) {
		if t.raw.open == "" || !strings.HasPrefix(s[at:], t.raw.open) {
			return 0, false
		}
		open, close = t.raw.open, t.raw.close
	}
	end := strings.Index(s[at+len(open):], close)
	if end < 0 {
		return -1, true
	}
	return at + len(open) + end + len(close), true
}

func (t *tokenizer) crossingGuidance() string {
	return "; code containing its own closing tag is structural text: wrap the literal example in " + t.raw.open + "..." + t.raw.close
}

func (t *tokenizer) guideProblems(from int) {
	guidance := t.crossingGuidance()
	for i := from; i < len(t.p.List); i++ {
		if !strings.Contains(t.p.List[i], guidance) {
			t.p.List[i] += guidance
		}
	}
}

// Decorate an existing structural problem only within a rejected candidate.
// This never creates a diagnostic or changes fatal/command-local handling.
func (t *tokenizer) problem(at int, format string, args ...any) {
	before := len(t.p.List)
	t.p.Add(format, args...)
	if t.crossingUntil > 0 && at >= t.crossingFrom && at < t.crossingUntil {
		t.guideProblems(before)
	}
}

func (t *tokenizer) fail(i int, format string, args ...any) {
	t.problem(t.i, "line %d: %s", t.lineAt(i), fmt.Sprintf(format, args...))
	t.fatal = true
}

func (t *tokenizer) skipSpace() {
	for t.i < len(t.s) && isSpace(t.s[t.i]) {
		t.i++
	}
}

func isSpace(b byte) bool { return b == ' ' || b == '\t' || b == '\n' || b == '\r' }

func isNameByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == ':' || b == '_' || b == '-' || b == '.'
}

// openTag is a parsed opening tag.
type openTag struct {
	at          int
	name        string
	attrs       []Attr
	selfClosing bool
}

// readOpen reads an opening tag at t.i, which holds '<'.
func (t *tokenizer) readOpen() (openTag, bool) {
	tag := openTag{at: t.i}
	t.i++
	start := t.i
	for t.i < len(t.s) && isNameByte(t.s[t.i]) {
		t.i++
	}
	tag.name = t.s[start:t.i]
	if tag.name == "" {
		t.fail(tag.at, "expected a tag name after '<'")
		return tag, false
	}
	for {
		t.skipSpace()
		if t.i >= len(t.s) {
			t.fail(tag.at, "<%s> is not closed with '>'", tag.name)
			return tag, false
		}
		switch t.s[t.i] {
		case '>':
			t.i++
			return tag, true
		case '/':
			if strings.HasPrefix(t.s[t.i:], "/>") {
				t.i += 2
				tag.selfClosing = true
				return tag, true
			}
			t.fail(t.i, "<%s>: expected '/>'", tag.name)
			return tag, false
		}
		nameStart := t.i
		for t.i < len(t.s) && isNameByte(t.s[t.i]) {
			t.i++
		}
		name := t.s[nameStart:t.i]
		if name == "" {
			r, _ := utf8.DecodeRuneInString(t.s[t.i:])
			t.fail(t.i, "<%s>: unexpected %q in the tag", tag.name, r)
			return tag, false
		}
		t.skipSpace()
		if t.i >= len(t.s) || t.s[t.i] != '=' {
			t.fail(t.i, "<%s>: attribute %s needs =\"value\"", tag.name, name)
			return tag, false
		}
		t.i++
		t.skipSpace()
		if t.i >= len(t.s) || (t.s[t.i] != '"' && t.s[t.i] != '\'') {
			t.fail(t.i, "<%s>: attribute %s takes a value quoted with \" or '", tag.name, name)
			return tag, false
		}
		quote := t.s[t.i]
		end := strings.IndexByte(t.s[t.i+1:], quote)
		if end < 0 {
			t.fail(t.i, "<%s>: attribute %s has no closing %c", tag.name, name, quote)
			return tag, false
		}
		tag.attrs = append(tag.attrs, Attr{Name: name, Value: Decode(t.s[t.i+1 : t.i+1+end])})
		t.i += end + 2
	}
}

// bodySegment is one run of a body: text as written, a CDATA section's
// content, or a raw element's content.
type bodySegment struct {
	text  string
	cdata bool
	raw   bool
}

// readBody reads text up to the exact closing tag of name, passing CDATA
// sections and raw elements through, strips the one newline at each end, and
// decodes the text outside them.
func (t *tokenizer) readBody(name string, from int, fields []string, label string) (string, bool) {
	body, _, ok := t.readContent(name, from, bodyFieldRules{tags: fields, refuseOpenings: len(fields) != 0}, label, nil, nil)
	return body, ok
}

// Field boundaries are grammar metadata even when skipped content suppresses
// sibling-opening diagnostics. Literal lookahead must never lose those tags.
type bodyFieldRules struct {
	tags           []string
	refuseOpenings bool
}

type bodyWrapper struct {
	label          string // explicit diagnostic owner for rejected-group skips
	tag            string
	fields         []string
	children       *[]Command
	refuseOpenings bool
	parent         Command
}

// A rejected group body still needs structural boundaries: unlike a command's
// raw body, a nested group makes its closing tag ambiguous. Quoted attributes,
// comments, CDATA, raw elements and command payloads cannot introduce a
// nested group.
func (t *tokenizer) readBodyContent(name string, from int, fields []string, label string, group *Grammar) (string, bool) {
	body, _, ok := t.readContent(name, from, bodyFieldRules{tags: fields, refuseOpenings: len(fields) != 0}, label, nil, group)
	return body, ok
}

// readContent returns the decoded body and its as-written literal (Field.Literal).
func (t *tokenizer) readContent(name string, from int, fields bodyFieldRules, label string, wrapper *bodyWrapper, group *Grammar) (string, string, bool) {
	bodyStart, lineStart := t.i, t.i
	literalUntil, literalLimit := t.i, len(t.s)
	var wrapperTail literalWrapperTail
	closing := "</" + name + ">"
	before, crossings := len(t.p.List), t.crossings
	defer func() {
		if t.crossings > crossings {
			t.guideProblems(before)
		}
	}()
	// Only inspect newly consumed bytes, never the whole body prefix.
	advance := func(end int) {
		if newline := strings.LastIndexByte(t.s[t.i:end], '\n'); newline >= 0 {
			lineStart = t.i + newline + 1
		}
		t.i = end
	}
	var segs []bodySegment
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			segs = append(segs, bodySegment{text: text.String()})
			text.Reset()
		}
	}
	for {
		if t.i >= len(t.s) {
			t.fail(from, "<%s> has no closing %s", name, closing)
			return "", "", false
		}
		if t.literalCode && t.i >= literalUntil {
			literalUntil = t.codeLiteralEnd(t.i, bodyStart, lineStart, closing, &literalLimit)
			if wrapper != nil && literalUntil > t.i {
				if field, structural := t.literalOperandCrossing(t.i, literalUntil, lineStart, wrapper, closing, &wrapperTail); field != "" {
					owner := wrapper.parent.Label()
					if wrapper.label != "" {
						owner = wrapper.label
					}
					t.problem(t.i, "%s: code span/fence starting at line %d ends inside <%s> of <%s>; wrap a literal wrapper example in %s...%s", owner, t.lineAt(t.i), field, wrapper.tag, t.raw.open, t.raw.close)
					if structural {
						literalUntil = t.i // keep a readable wrapper and its operands structural
					}
				}
			}
			if literalUntil > t.i && !strings.Contains(t.s[t.i:literalUntil], "<![CDATA[") && (t.raw.open == "" || !strings.Contains(t.s[t.i:literalUntil], t.raw.open)) {
				text.WriteString(t.s[t.i:literalUntil])
				advance(literalUntil)
				continue
			}
		}
		if t.s[t.i] != '<' {
			text.WriteByte(t.s[t.i])
			if t.s[t.i] == '\n' {
				lineStart = t.i + 1
			}
			t.i++
			continue
		}
		rest := t.s[t.i:]
		switch {
		// CDATA and raw elements always unwrap, including inside code. Their
		// segments stay undecoded; source offsets are retained for retry trees.
		case strings.HasPrefix(rest, "<![CDATA["):
			end := strings.Index(rest[9:], "]]>")
			if end < 0 {
				t.fail(t.i, "<%s>: a CDATA section has no closing ]]>", name)
				return "", "", false
			}
			flush()
			segs = append(segs, bodySegment{text: rest[9 : 9+end], cdata: true})
			advance(t.i + 9 + end + 3)
		case t.raw.open != "" && strings.HasPrefix(rest, t.raw.open):
			open := len(t.raw.open)
			end := strings.Index(rest[open:], t.raw.close)
			if end < 0 {
				t.fail(t.i, "<%s>: a %s element has no closing %s", name, t.raw.open, t.raw.close)
				return "", "", false
			}
			flush()
			segs = append(segs, bodySegment{text: rest[open : open+end], raw: true})
			advance(t.i + open + end + len(t.raw.close))
		case t.i < literalUntil:
			text.WriteByte('<')
			t.i++
		case strings.HasPrefix(rest, closing):
			t.i += len(closing)
			flush()
			decoded, literal := joinBodyWithOpenings(segs, t.literalOpenings, t.entityOpeningsOnly)
			return decoded, literal, true
		case wrapper != nil && openingTagPrefix(rest, wrapper.tag):
			start := t.i
			tag, ok := t.readOpen()
			if !ok {
				return "", "", false
			}
			child := Command{Pos: wrapper.parent.Pos, Line: t.lineAt(tag.at), Tag: tag.name, Scope: wrapper.parent.Scope}
			childLabel := child.Label()
			if wrapper.label != "" {
				childLabel = wrapper.label + " <" + tag.name + ">"
			}
			checkAttrs(t.p, childLabel, tag.attrs, nil)
			if !tag.selfClosing && !t.readFields(&child, wrapper.fields, wrapper.refuseOpenings, childLabel) {
				return "", "", false
			}
			*wrapper.children = append(*wrapper.children, child)
			end := t.i
			t.i = start
			advance(end)
		default:
			if group != nil {
				end := 1
				var tagName string
				if strings.HasPrefix(rest, "<!--") {
					close := strings.Index(rest[4:], "-->")
					if close < 0 {
						t.fail(t.i, "<%s>: a comment has no closing -->", name)
						return "", "", false
					}
					end = 4 + close + 3
				} else {
					for end < len(rest) && isNameByte(rest[end]) {
						end++
					}
					tagName = rest[1:end]
					if group.isGroup(tagName) {
						t.fail(t.i, "<%s> inside %s; groups do not nest", name, label)
						return "", "", false
					}
					if end > 1 {
						var quote byte
						// A rejected literal candidate established the fallback
						// close. Rejected-group tag probes cannot quote past it.
						probeLimit := min(len(rest), literalLimit-t.i)
						for ; end < probeLimit; end++ {
							c := rest[end]
							if quote != 0 {
								if c == quote {
									quote = 0
								}
							} else if c == '\'' || c == '"' {
								quote = c
							} else if c == '<' {
								t.fail(t.i+end, "<%s>: uncertain tag boundary in rejected group body", name)
								return "", "", false
							} else if c == '>' {
								end++
								break
							}
						}
					}
				}
				text.WriteString(rest[:end])
				advance(t.i + end)
				if strings.HasPrefix(tagName, group.Prefix) && !strings.HasSuffix(rest[:end], "/>") {
					start := t.i
					spec, known := group.lookup(tagName)
					cmd := Command{Tag: tagName, Line: t.lineAt(start - end)}
					skippedLabel := label + " skipped <" + tagName + ">"
					if known && spec.Kind == Container {
						// Preserve raw field boundaries while attributing diagnostics
						// to the rejected group, not a synthetic command position.
						if !t.readFields(&cmd, group.fieldTags(spec), false, skippedLabel) {
							return "", "", false
						}
					} else if known && spec.Wrapper != "" {
						// Wrapped operands have the same boundary authority while
						// skipping a rejected group as in an accepted command.
						wrapped := &bodyWrapper{label: skippedLabel, tag: group.Prefix + spec.Wrapper, fields: group.fieldTags(spec), children: &cmd.Children, parent: cmd}
						if _, _, ok := t.readContent(tagName, start-end, bodyFieldRules{}, skippedLabel, wrapped, nil); !ok {
							return "", "", false
						}
					} else if _, ok := t.readBody(tagName, start-end, nil, ""); !ok {
						// Leaves and unknown commands have CDATA- and raw-aware bodies.
						return "", "", false
					}
					text.WriteString(t.s[start:t.i])
					end := t.i
					t.i = start
					advance(end)
				}
				continue
			}
			if fields.refuseOpenings {
				for _, field := range fields.tags {
					if strings.HasPrefix(rest, "<"+field+">") {
						t.p.Add("%s field <%s> (line %d): body holds an opening <%s> - missing </%s>?", label, name, t.lineAt(t.i), field, name)
						break
					}
				}
			}
			text.WriteByte('<')
			t.i++
		}
	}
}

func openingTagPrefix(s, tag string) bool {
	prefix := "<" + tag
	return strings.HasPrefix(s, prefix) && len(s) > len(prefix) && (isSpace(s[len(prefix)]) || s[len(prefix)] == '>' || s[len(prefix)] == '/')
}

func isRawBoundaryIndent(s string) bool {
	if strings.HasPrefix(s, "\r\n") {
		s = s[2:]
	} else if strings.HasPrefix(s, "\n") {
		s = s[1:]
	} else {
		return false
	}
	return strings.Trim(s, " \t") == ""
}

func stripLeadingNewline(s string) string {
	if strings.HasPrefix(s, "\r\n") {
		return s[2:]
	}
	return strings.TrimPrefix(s, "\n")
}

func stripTrailingNewline(s string) string {
	if strings.HasSuffix(s, "\r\n") {
		return s[:len(s)-2]
	}
	return strings.TrimSuffix(s, "\n")
}

// Decode replaces the five predefined XML entities (&lt; &gt; &amp; &quot;
// &apos;) and numeric character references (&#60; &#x3c;) with the
// characters they name, in one pass, so &amp;lt; becomes &lt;. Any other &
// sequence, and a numeric reference naming no valid character (zero, a
// surrogate, past U+10FFFF), stays as written.
func Decode(s string) string {
	if !strings.Contains(s, "&") {
		return s
	}
	var b strings.Builder
	for {
		amp := strings.IndexByte(s, '&')
		if amp < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:amp])
		s = s[amp:]
		semi := strings.IndexByte(s, ';')
		if semi < 0 {
			b.WriteString(s)
			return b.String()
		}
		if r, ok := entityRune(s[1:semi]); ok {
			b.WriteRune(r)
			s = s[semi+1:]
			continue
		}
		b.WriteByte('&')
		s = s[1:]
	}
}

// entityRune is the character an entity or numeric reference name (the
// text between & and ;) stands for.
func entityRune(name string) (rune, bool) {
	switch name {
	case "lt":
		return '<', true
	case "gt":
		return '>', true
	case "amp":
		return '&', true
	case "quot":
		return '"', true
	case "apos":
		return '\'', true
	}
	digits, ok := strings.CutPrefix(name, "#")
	if !ok {
		return 0, false
	}
	base := 10
	if hex, isHex := strings.CutPrefix(digits, "x"); isHex {
		digits, base = hex, 16
	} else if hex, isHex := strings.CutPrefix(digits, "X"); isHex {
		digits, base = hex, 16
	}
	// ParseUint takes no sign, and its 32-bit bound keeps an absurdly long
	// reference from wrapping into range.
	if digits == "" || digits[0] == '+' || digits[0] == '-' {
		return 0, false
	}
	n, err := strconv.ParseUint(digits, base, 32)
	if err != nil {
		return 0, false
	}
	r := rune(n)
	if n == 0 || n > utf8.MaxRune || r >= 0xD800 && r <= 0xDFFF {
		return 0, false
	}
	return r, true
}

// skipUnknown steps past an unknown tag's content up to its closing tag, so
// reading can continue; without one, reading ends.
func (t *tokenizer) skipUnknown(tag openTag) {
	if tag.selfClosing {
		return
	}
	if t.ordered && tag.name != t.raw.tag {
		// Even rejected commands/fields retain CDATA and raw boundaries.
		// Otherwise a quoted closing tag could expose payload as commands.
		// A refused raw element ends at its first close, like raw content.
		t.readBody(tag.name, tag.at, nil, "")
		return
	}
	closing := "</" + tag.name + ">"
	end := strings.Index(t.s[t.i:], closing)
	if end < 0 {
		t.fail(tag.at, "<%s> has no closing %s", tag.name, closing)
		return
	}
	t.i += end + len(closing)
}

// strayClosing records and steps past a closing tag at t.i that closes
// nothing open; it reports false when t.i holds no closing tag. A closing
// tag with no '>' anywhere after it is fatal, and t.i moves to the end so no
// caller re-reads the same text.
func (t *tokenizer) strayClosing() bool {
	if !strings.HasPrefix(t.s[t.i:], "</") {
		return false
	}
	end := strings.IndexByte(t.s[t.i:], '>')
	if end < 0 {
		t.fail(t.i, "a closing tag is not closed with '>'")
		t.i = len(t.s)
		return true
	}
	t.problem(t.i, "line %d: %s closes nothing open", t.lineAt(t.i), t.s[t.i:t.i+end+1])
	t.i += end + 1
	return true
}

// skipText records stray text and steps to the next '<'.
func (t *tokenizer) skipText(where string) {
	start := t.i
	next := strings.IndexByte(t.s[t.i:], '<')
	if next < 0 {
		t.i = len(t.s)
	} else {
		t.i += next
	}
	t.problem(start, "line %d: text %s: %q", t.lineAt(start), where, excerpt(t.s[start:t.i]))
}

func checkAttrs(p *Problems, label string, attrs []Attr, known []string, hidden ...string) {
	seen := map[string]bool{}
	for _, a := range attrs {
		if seen[a.Name] {
			p.Add("%s: attribute %s given twice", label, a.Name)
			continue
		}
		seen[a.Name] = true
		found := false
		for _, k := range known {
			if k == a.Name {
				found = true
				break
			}
		}
		if !found {
			for _, k := range hidden {
				if k == a.Name {
					found = true
					break
				}
			}
		}
		if !found {
			if len(known) == 0 {
				p.Add("%s: unknown attribute %s (it takes none)", label, a.Name)
			} else {
				p.Add("%s: unknown attribute %s (known: %s)", label, a.Name, strings.Join(known, ", "))
			}
		}
	}
}

// readFields reads a container command's field tags (fields, full tags) up
// to its closing tag. label names the command or the rejected group that
// owns skipped field diagnostics.
func (t *tokenizer) readFields(cmd *Command, fields []string, refuseOpenings bool, label string) bool {
	closing := "</" + cmd.Tag + ">"
	for {
		t.skipSpace()
		if t.i >= len(t.s) {
			t.fail(len(t.s), "<%s> from line %d has no closing %s", cmd.Tag, cmd.Line, closing)
			return false
		}
		if strings.HasPrefix(t.s[t.i:], closing) {
			t.i += len(closing)
			return true
		}
		if t.s[t.i] != '<' {
			t.skipText("inside " + label + " outside its field tags")
			continue
		}
		if t.strayClosing() {
			if t.fatal {
				return false
			}
			continue
		}
		tag, ok := t.readOpen()
		if !ok {
			return false
		}
		known := false
		for _, f := range fields {
			if f == tag.name {
				known = true
				break
			}
		}
		line := t.lineAt(tag.at)
		if !known {
			t.problem(tag.at, "%s: unknown field <%s> (fields: %s)", label, tag.name, strings.Join(fields, ", "))
			t.skipUnknown(tag)
			if t.fatal {
				return false
			}
			continue
		}
		checkAttrs(t.p, fmt.Sprintf("%s field <%s>", label, tag.name), tag.attrs, nil)
		f := Field{Tag: tag.name, Line: line}
		if !tag.selfClosing {
			body, literal, ok := t.readContent(tag.name, tag.at, bodyFieldRules{tags: fields, refuseOpenings: refuseOpenings}, label, nil, nil)
			if !ok {
				return false
			}
			f.Body, f.Literal = body, literal
		}
		f.Source = t.s[tag.at:t.i]
		cmd.Fields = append(cmd.Fields, f)
	}
}
