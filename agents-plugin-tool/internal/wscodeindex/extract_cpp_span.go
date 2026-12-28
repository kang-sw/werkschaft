package wscodeindex

import (
	"bytes"

	"github.com/odvcencio/gotreesitter"
)

// cppScanBudgetFactor bounds the bytes cppFunctionClose may read per file, as
// a multiple of the source length: nested broken functions rescan each other.
const cppScanBudgetFactor = 4

// cppMaxRawDelimiter is the longest delimiter C++ allows in a raw string.
const cppMaxRawDelimiter = 16

// cppClampedEnd returns the line of the "}" that closes the function
// definition n, or 0 to keep the parser's span. Error recovery can stretch a
// broken function over the definitions after it, so a function holding an
// error is matched against its braces. Only a certain and strictly shorter end
// counts; a clean function costs nothing.
func (x *extractor) cppClampedEnd(n, tmpl *gotreesitter.Node) int {
	if !n.HasError() {
		return 0
	}
	limit, last := n.EndByte(), lineEnd(n)
	if tmpl != nil {
		limit, last = max(limit, tmpl.EndByte()), max(last, lineEnd(tmpl))
	}
	closeAt, ok := x.cppFunctionClose(n, limit)
	if !ok {
		return 0
	}
	open := x.field(n, "body")
	line := int(open.StartPoint().Row) + bytes.Count(x.src[open.StartByte():closeAt], []byte{'\n'}) + 1
	if line >= last {
		return 0
	}
	return line
}

// cppFunctionClose returns the offset of the "}" that closes the body of the
// function definition n, whose span the parser ends at limit. It refuses when
// the parsed body may not be the function's own: a constructor's member
// initializers or a function-try-block, or an error or a ":" in the header,
// after which recovery may take a brace initializer for the body. It then
// applies cppBodyClose within the file's scan budget.
func (x *extractor) cppFunctionClose(n *gotreesitter.Node, limit uint32) (uint32, bool) {
	decl, body := x.field(n, "declarator"), x.field(n, "body")
	if decl == nil || body == nil || x.typ(body) != "compound_statement" {
		return 0, false
	}
	from, open := decl.StartByte(), body.StartByte()
	for i, count := 0, n.ChildCount(); i < count; i++ {
		c := n.Child(i)
		switch {
		case c == nil:
		case x.typ(c) == "field_initializer_list":
			return 0, false
		case c.StartByte() >= decl.EndByte() && c.StartByte() <= open && c != body &&
			(c.IsError() || c.IsMissing()):
			return 0, false
		}
	}
	if from > open || open >= limit || int(limit) > len(x.src) {
		return 0, false
	}
	// A clamp needs the whole range scanned, so a range over the budget is not
	// started.
	if int(limit-from) > cppScanBudgetFactor*len(x.src)-x.cppScanned {
		return 0, false
	}
	scanned, ok := cppHeaderPlain(x.src[:open], int(from))
	x.cppScanned += scanned - int(from)
	if !ok {
		return 0, false
	}
	closeAt, scanned, ok := cppBodyClose(x.src[:limit], int(open))
	x.cppScanned += scanned - int(open)
	return uint32(closeAt), ok
}

// cppHeaderPlain reports that src from i to its end, a function header up to
// its body, holds no ":" outside "::", comments, and literals. scanned is the
// offset it stopped at.
func cppHeaderPlain(src []byte, i int) (scanned int, ok bool) {
	for i < len(src) {
		if src[i] == ':' {
			if i+1 >= len(src) || src[i+1] != ':' {
				return i, false
			}
			i += 2
			continue
		}
		end, ok := cppSkipToken(src, i)
		if !ok {
			return len(src), false
		}
		i = end
	}
	return i, true
}

// cppBranch is a preprocessor conditional open during cppBodyClose.
type cppBranch struct {
	entry int  // brace depth at the "#if"
	delta int  // net braces of the first branch
	split bool // the first branch has ended
	last  bool // "#else" was seen
}

// cppBodyClose returns the offset of the "}" that matches the "{" at open. src
// ends where the parser ends the function. It refuses unless the match is
// certain:
//   - every branch of a conditional before the match must have the same net
//     braces (a missing "#else" is an empty branch), its directives must pair
//     up, and the match must lie outside any conditional;
//   - from the match to the end of src, counting first branches only, no "}"
//     may be left over: a macro before the match may then hide a "{". This also
//     refuses when src runs past the end of an enclosing class or namespace;
//   - every literal and comment must end.
//
// Two wrong matches stay possible: a surplus "{" after the match that offsets
// the hidden one, and a src that ends before the real "}". scanned is the
// offset it stopped at.
func cppBodyClose(src []byte, open int) (closeAt, scanned int, ok bool) {
	if open >= len(src) || src[open] != '{' {
		return 0, open, false
	}
	var (
		conds   []cppBranch
		depth   int
		skipped int // open conditionals past their first branch, after the match
	)
	closeAt = -1
	lineStart := false
	for i := open; i < len(src); {
		switch c := src[i]; {
		case c == '\n':
			lineStart = true
			i++
			continue
		case isSpaceByte(c):
			i++
			continue
		case c == '#' && lineStart:
			name, end, ok := cppReadDirective(src, i)
			if !ok {
				return 0, len(src), false
			}
			top := len(conds) - 1
			switch name {
			case "if", "ifdef", "ifndef":
				conds = append(conds, cppBranch{entry: depth})
			case "else", "elif", "elifdef", "elifndef", "endif":
				if closeAt >= 0 {
					// Only first branches count; an opener may lie before the body.
					switch {
					case top < 0:
					case name != "endif":
						if !conds[top].split {
							conds[top].split = true
							skipped++
						}
					default:
						if conds[top].split {
							skipped--
						}
						conds = conds[:top]
					}
					break
				}
				if top < 0 {
					return 0, end, false
				}
				b := &conds[top]
				if !b.split {
					b.split, b.delta = true, depth-b.entry
				} else if depth-b.entry != b.delta {
					return 0, end, false
				}
				if name == "endif" {
					if !b.last && b.delta != 0 {
						return 0, end, false
					}
					depth = b.entry + b.delta
					conds = conds[:top]
					break
				}
				if b.last {
					return 0, end, false
				}
				b.last = name == "else"
				depth = b.entry
			}
			i = end
			continue
		case c == '{' && skipped == 0:
			depth++
		case c == '}' && skipped == 0:
			depth--
			if closeAt >= 0 {
				if depth < 0 {
					return 0, i + 1, false
				}
			} else if depth == 0 {
				if len(conds) > 0 {
					return 0, i + 1, false
				}
				closeAt = i
			}
		}
		end, ok := cppSkipToken(src, i)
		if !ok {
			return 0, len(src), false
		}
		// A directive may follow comments on its line, but nothing else.
		lineStart = lineStart && src[i] == '/' && end > i+1
		i = end
	}
	if closeAt < 0 {
		return 0, len(src), false
	}
	return closeAt, len(src), true
}

// cppSkipToken returns the end of the comment, literal, number, or word at i,
// or i+1 for any other byte. ok is false when a comment or literal does not
// end within src.
func cppSkipToken(src []byte, i int) (end int, ok bool) {
	c := src[i]
	switch {
	case c == '/' && i+1 < len(src) && src[i+1] == '/':
		// A backslash continues a line comment as it does a directive.
		return skipDirective(src, i), true
	case c == '/' && i+1 < len(src) && src[i+1] == '*':
		n := bytes.Index(src[i+2:], []byte("*/"))
		if n < 0 {
			return len(src), false
		}
		return i + 2 + n + 2, true
	case c == '"' || c == '\'':
		end := skipQuoted(src, i)
		return min(end, len(src)), cppQuoteEnds(src, i, end)
	case c >= '0' && c <= '9' || c == '.' && i+1 < len(src) && src[i+1] >= '0' && src[i+1] <= '9':
		// A "'" between digits separates them.
		for i++; i < len(src) && (isIdentByte(src[i]) || src[i] == '.' ||
			src[i] == '\'' && i+1 < len(src) && isIdentByte(src[i+1])); i++ {
		}
		return i, true
	case isIdentByte(c):
		j := i
		for j < len(src) && isIdentByte(src[j]) {
			j++
		}
		if j < len(src) && src[j] == '"' {
			switch string(src[i:j]) {
			case "R", "LR", "uR", "UR", "u8R":
				return cppRawStringEnd(src, j)
			}
		}
		return j, true
	}
	return i + 1, true
}

// cppQuoteEnds reports that skipQuoted, which returned end for the literal at
// i, stopped at its closing quote and not at the end of its line.
func cppQuoteEnds(src []byte, i, end int) bool {
	if end > len(src) || end-1 <= i || src[end-1] != src[i] {
		return false
	}
	slashes := 0
	for j := end - 2; j > i && src[j] == '\\'; j-- {
		slashes++
	}
	return slashes%2 == 0
}

// cppRawStringEnd returns the end of the raw string whose opening quote is at
// i.
func cppRawStringEnd(src []byte, i int) (int, bool) {
	head := src[i+1 : min(len(src), i+1+cppMaxRawDelimiter+1)]
	paren := bytes.IndexByte(head, '(')
	if paren < 0 {
		return len(src), false
	}
	term := ")" + string(head[:paren]) + `"`
	body := i + 1 + paren + 1
	n := bytes.Index(src[body:], []byte(term))
	if n < 0 {
		return len(src), false
	}
	return body + n + len(term), true
}

// cppReadDirective returns the name of the preprocessor directive whose "#"
// is at i and the end of its last line, which backslashes, comments, and raw
// strings continue. An unpaired quote is plain text, as in "#error don't". ok
// is false when a comment or raw string does not end, or when the name is
// hidden behind one.
func cppReadDirective(src []byte, i int) (name string, end int, ok bool) {
	end = skipDirective(src, i)
	i++
	for i < end && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	if i < end && (src[i] == '/' || src[i] == '\\') {
		return "", end, false
	}
	at := i
	for i < end && isIdentByte(src[i]) {
		i++
	}
	name = string(src[at:i])
	for i < end {
		c := src[i]
		if c == '\\' && i+1 < end && (src[i+1] == '\'' || src[i+1] == '"' || src[i+1] == '\\') {
			i += 2
			continue
		}
		next, ok := cppSkipToken(src, i)
		if !ok {
			if c != '"' && c != '\'' {
				return "", len(src), false
			}
			next = i + 1
		}
		if i = next; i > end {
			end = skipDirective(src, i)
		}
	}
	return name, end, true
}
