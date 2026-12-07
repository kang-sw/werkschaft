package wswhiteboard

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// This scanner removes labels before inspecting link syntax. It deliberately
// recognizes only the parser-confirmed traps; it is not a second grammar.
type mermaidFlowScan struct {
	outside    string
	issue      string
	unbalanced bool
}

func mermaidQuotedEnd(s string, start int) int {
	for i := start + 1; i < len(s); i++ {
		if s[i] == '"' {
			return i + 1
		}
	}
	return len(s)
}

func mermaidMaskQuotes(s string) string {
	b := []byte(s)
	for i := 0; i < len(s); i++ {
		if s[i] == '"' {
			end := mermaidQuotedEnd(s, i)
			for j := i; j < end; j++ {
				b[j] = ' '
			}
			i = end - 1
		}
	}
	return string(b)
}

func mermaidSpaceBefore(s string, i int) bool {
	c, _ := utf8.DecodeLastRuneInString(s[:i])
	return unicode.IsSpace(c)
}

func mermaidLabelIssue(label string) string {
	label = strings.TrimSpace(label)
	if len(label) >= 2 && label[0] == '"' && mermaidQuotedEnd(label, 0) == len(label) && label[len(label)-1] == '"' {
		return ""
	}
	for i, c := range label {
		if strings.ContainsRune("()[]{}", c) {
			return "has brackets inside an unquoted label; wrap the label in double quotes"
		}
		if c == '"' || c == '|' || (c == '@' && i > 0 && !mermaidSpaceBefore(label, i)) {
			return "has a reserved character inside an unquoted label; wrap the label in double quotes"
		}
	}
	return ""
}

func mermaidShape(s string) (open, close string) {
	for _, shape := range [][2]string{
		{"([", "])"}, {"[(", ")]"}, {"[[", "]]"}, {"(((", ")))"}, {"((", "))"},
		{"{{", "}}"}, {"[", "]"}, {"(", ")"}, {"{", "}"}, {">", "]"},
	} {
		if strings.HasPrefix(s, shape[0]) {
			return shape[0], shape[1]
		}
	}
	return "", ""
}

func mermaidNodeByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c >= 128
}

// Nesting is retained only to distinguish the existing unbalanced diagnostic
// from balanced-but-invalid unquoted labels. Slant backslashes are delimiters,
// not Go/JavaScript string escapes.
func mermaidShapeEnd(s string, start int, close string) (int, bool) {
	var nested []byte
	for i := start; i < len(s); i++ {
		if len(nested) == 0 && strings.HasPrefix(s[i:], close) {
			return i, true
		}
		if s[i] == '"' {
			end := mermaidQuotedEnd(s, i)
			if end <= i+1 || s[end-1] != '"' {
				return len(s), false
			}
			i = end - 1
			continue
		}
		switch s[i] {
		case '[', '(', '{':
			nested = append(nested, s[i])
		case ']', ')', '}':
			if len(nested) == 0 {
				return len(s), false
			}
			want := byte('[')
			if s[i] == ')' {
				want = '('
			} else if s[i] == '}' {
				want = '{'
			}
			if nested[len(nested)-1] != want {
				return len(s), false
			}
			nested = nested[:len(nested)-1]
		}
	}
	return len(s), false
}

func scanMermaidFlow(line string) mermaidFlowScan {
	out := []byte(line)
	result := mermaidFlowScan{}
	hide := func(start, end int) {
		for j := start; j < end; j++ {
			out[j] = ' '
		}
	}
	for i := 0; i < len(line); i++ {
		if line[i] == '"' {
			end := mermaidQuotedEnd(line, i)
			if end <= i+1 || line[end-1] != '"' {
				result.unbalanced = true
			}
			hide(i, end)
			i = end - 1
			continue
		}
		// Free link text accepts characters that node and pipe labels reject.
		if (strings.HasPrefix(line[i:], "--") || strings.HasPrefix(line[i:], "==") || strings.HasPrefix(line[i:], "-.")) &&
			!strings.HasPrefix(line[i:], "--o") && !strings.HasPrefix(line[i:], "--x") {
			if span := mermaidTextLink.FindStringIndex(line[i:]); span != nil && span[0] == 0 {
				end := i + span[1]
				hide(i, end)
				copy(out[i:], "-->")
				i = end - 1
				continue
			}
		}
		if line[i] == '|' {
			end := i + 1
			for end < len(line) {
				if line[end] == '"' {
					end = mermaidQuotedEnd(line, end)
					continue
				}
				if line[end] == '|' {
					break
				}
				end++
			}
			if end < len(line) {
				if result.issue == "" {
					result.issue = mermaidLabelIssue(line[i+1 : end])
				}
				// Keep a marker so a trailing edge label still requires a target.
				hide(i, end+1)
				out[i] = '|'
				i = end
			}
			continue
		}
		if line[i] == ']' || line[i] == ')' || line[i] == '}' {
			result.unbalanced = true
		}
		metadata := line[i] == '@' && i+1 < len(line) && line[i+1] == '{'
		start := i
		if metadata {
			i++
		}
		open, close := mermaidShape(line[i:])
		// A greater-than link head is not the asymmetric node shape.
		if open == ">" && (i == 0 || !mermaidNodeByte(line[i-1])) {
			continue
		}
		if open == "" {
			continue
		}
		end, ok := mermaidShapeEnd(line, i+len(open), close)
		if !ok {
			result.unbalanced = true
			break
		}
		if !metadata && result.issue == "" {
			label := line[i+len(open) : end]
			result.issue = mermaidLabelIssue(label)
			if result.issue == "" && open == "[" && len(label) > 0 && (label[0] == '/' || label[0] == '\\') &&
				(label[len(label)-1] != '/' && label[len(label)-1] != '\\') {
				result.issue = "opens a slanted shape without its closing slash; close it with /] or \\]"
			}
		}
		hide(start, end+len(close))
		i = end + len(close) - 1
	}
	result.outside = string(out)
	return result
}

// Split statements without treating semicolons in shapes, metadata or quoted
// edge text as statement separators.
func mermaidFlowStatements(line string) []string {
	var statements []string
	start := 0
	for i, c := range scanMermaidFlow(line).outside {
		if c == ';' {
			statement := strings.TrimSpace(line[start:i])
			statements = append(statements, statement)
			// Accessibility text owns the rest of its physical line, including
			// bracket characters and semicolons in its prose.
			if word := mermaidFirstWord(statement); word == "accTitle" || word == "accDescr" {
				return statements
			}
			start = i + 1
		}
	}
	return append(statements, strings.TrimSpace(line[start:]))
}

func mermaidFlowEdgeIssue(outside string) string {
	s := strings.TrimSpace(outside)
	for i := 0; i < len(s); i++ {
		if strings.HasPrefix(s[i:], "--") && (i == 0 || s[i-1] != '.') {
			// A long link or a -- text --> link consumes all its text, so
			// arrow-like prose there is never interpreted as a link typo.
			j := i
			for j < len(s) && s[j] == '-' {
				j++
			}
			if j < len(s) && strings.ContainsRune(">ox", rune(s[j])) {
				i = j
				continue
			}
			if j-i >= 3 {
				i = j - 1
				continue
			}
			if end := strings.Index(s[j:], "--"); end >= 0 {
				i = j + end - 1
				continue
			}
			return "has an unfinished -- link; use -->, --- or -- text --> with a target"
		}
		if strings.HasPrefix(s[i:], "->") && (i == 0 || s[i-1] != '-' && s[i-1] != '.') {
			return "uses -> as an edge; use -->"
		}
		if strings.HasPrefix(s[i:], "=>") && (i == 0 || s[i-1] != '=') {
			return "uses => as an edge; use ==>"
		}
	}
	if strings.HasSuffix(s, "|") || strings.HasSuffix(s, ">") || strings.HasSuffix(s, "---") || strings.HasSuffix(s, "~~~") || strings.HasSuffix(s, "--o") || strings.HasSuffix(s, "--x") {
		return "ends with an edge without a target; add the target node"
	}
	return ""
}
