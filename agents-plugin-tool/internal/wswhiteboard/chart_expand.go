package wswhiteboard

import (
	"fmt"
	"html"
	"sort"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	xhtml "golang.org/x/net/html"
)

// expandChartSources snapshots only authored chart openings in parser-owned views.
// Provenance offsets refer to the original body throughout this pass.
func expandChartSources(env Env, body string, inert []int, prior []int) (string, error) {
	lower := strings.ToLower(body)
	if !strings.Contains(lower, "<v:chart") || !strings.Contains(lower, "src") {
		return body, nil
	}
	src := []byte(body)
	doc := (&pageData{}).panelMarkdown().Parser().Parse(text.NewReader(src))
	var out strings.Builder
	last := 0
	blocked := func(offset int, offsets []int) bool {
		n := sort.SearchInts(offsets, offset)
		return n < len(offsets) && offsets[n] == offset
	}
	err := ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		v, ok := node.(*wsViewBlock)
		if !ok || !entering {
			return ast.WalkContinue, nil
		}
		start := v.Lines().At(0).Start
		end := v.Lines().At(v.Lines().Len() - 1).Stop
		if blocked(start, inert) {
			return ast.WalkSkipChildren, nil
		}
		var stack []string
		codeEnds := chartCodeEnds(body, start, end)
		mathMissing := false
		missingFence := map[byte]int{}
		// A single forward pass consumes chart bodies, comments and malformed tags.
		for i := start; i < end; {
			literal := stackHasLiteral(stack)
			diagram := stackDiagramSource(stack)
			if !literal && !diagram {
				if i == start || body[i-1] == '\n' {
					p := i
					for p < end && (body[p] == ' ' || body[p] == '\t') {
						p++
					}
					if p < end && (body[p] == '`' || body[p] == '~') {
						n := 0
						for p+n < end && body[p+n] == body[p] {
							n++
						}
						if failed := missingFence[body[p]]; n >= 3 && (failed == 0 || n < failed) {
							if next := scanFencedCode(body, i, end); next > 0 {
								i = next
								continue
							}
							// Only a valid fence opener can establish a missing close.
							eol := lineEnd(body, p+n, end)
							if body[p] != '`' || !strings.Contains(body[p+n:eol], "`") {
								missingFence[body[p]] = n
							}
						}
					}
					if isBlankLineStr(body[i:lineEnd(body, i, end)]) {
						mathMissing = false
					}
					if next := scanBlockMath(body, i, end); next > 0 {
						i = next
						continue
					}
				}
				if body[i] == '\\' && i+1 < end {
					i += 2
					continue
				}
				if body[i] == '`' {
					if next := codeEnds[i]; next > 0 {
						i = next
					} else {
						for i < end && body[i] == '`' {
							i++
						}
					}
					continue
				}
				if body[i] == '$' && !mathMissing {
					if next := scanInlineMath(body, i, end); next > 0 {
						i = next
						continue
					}
					if i+1 < end && body[i+1] != '$' && !util.IsSpace(body[i+1]) {
						mathMissing = true
					}
				}
				if _, n := ParseAction(body[i:end]); n > 0 {
					i += n
					continue
				}
				if _, n := ParseReference(body[i:end]); n > 0 {
					i += n
					continue
				}
			}
			if body[i] != '<' || !startsTagLike(body, i, end) {
				i++
				continue
			}
			if strings.HasPrefix(body[i:end], "<!--") {
				n := strings.Index(body[i+4:end], "-->")
				if n < 0 {
					break
				}
				i += n + 7
				continue
			}
			// Bound the tokenizer to one quoted tag, so missing closes never cause
			// repeated tokenization of an ever shorter suffix.
			stop := chartTagEnd(body, i, end)
			if stop == 0 {
				break
			}
			z := xhtml.NewTokenizer(strings.NewReader(body[i:stop]))
			tt := z.Next()
			if tt != xhtml.StartTagToken && tt != xhtml.EndTagToken && tt != xhtml.SelfClosingTagToken {
				i = stop
				continue
			}
			token := z.Token()
			tag := token.Data
			if tt == xhtml.EndTagToken {
				if tag == "ws:view" && !literal && !diagram {
					break
				}
				for j := len(stack) - 1; j >= 0; j-- {
					if stack[j] == tag {
						stack = stack[:j]
						break
					}
				}
				i = stop
				continue
			}
			if tag == "v:chart" && !literal && !diagram {
				active := !blocked(i, inert) && !blocked(i, prior)
				contentEnd, closeEnd := stop, stop
				if tt != xhtml.SelfClosingTagToken {
					contentEnd = stop
					for contentEnd < end {
						if body[contentEnd] == '<' {
							if _, n, ok := matchChartEndTag(body[contentEnd:end]); ok {
								closeEnd = contentEnd + n
								break
							}
							if strings.HasPrefix(lower[contentEnd:end], "</ws:view") {
								break
							}
						}
						contentEnd++
					}
					if closeEnd == stop { // Inline JSON is opaque even when unclosed.
						for _, a := range token.Attr {
							if (a.Key == "src" || a.Key == "data-src") && active {
								return ast.WalkStop, fmt.Errorf("sourced chart requires a closing tag")
							}
						}
						break
					}
				}
				if !active {
					i = closeEnd
					continue
				}
				var path, dataPath *string
				var attrs strings.Builder
				for _, a := range token.Attr {
					switch a.Key {
					case "src":
						if path != nil {
							return ast.WalkStop, fmt.Errorf("duplicate chart src")
						}
						value := a.Val
						path = &value
					case "data-src":
						if dataPath != nil {
							return ast.WalkStop, fmt.Errorf("duplicate chart data-src")
						}
						value := a.Val
						dataPath = &value
					default:
						attrs.WriteString(" " + a.Key + "=\"" + html.EscapeString(a.Val) + "\"")
					}
				}
				if (path != nil || dataPath != nil) && active {
					snapshot, err := chartSnapshotJSON(env, path, dataPath, body[stop:contentEnd])
					if err != nil {
						return ast.WalkStop, err
					}
					replacement := "<v:chart" + attrs.String() + ">\n" + snapshot + "\n</v:chart>"
					if out.Len()+i-last+len(replacement)+len(body)-closeEnd > MaxPanelBytes {
						return ast.WalkStop, fmt.Errorf("chart expansion exceeds panel size limit")
					}
					out.WriteString(body[last:i])
					out.WriteString(replacement)
					last = closeEnd
				}
				i = closeEnd
				continue
			}
			if tt != xhtml.SelfClosingTagToken && !voidTags[tag] {
				stack = append(stack, tag)
			}
			i = stop
		}
		return ast.WalkSkipChildren, nil
	})
	if err != nil {
		return "", err
	}
	if last == 0 {
		return body, nil
	}
	out.WriteString(body[last:])
	return out.String(), nil
}

// chartTagEnd includes the closing > while respecting quoted attribute values.
func chartTagEnd(s string, start, end int) int {
	var quote byte
	for i := start + 1; i < end; i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '>' {
			return i + 1
		}
	}
	return 0
}

// chartCodeEnds indexes the next matching backtick run in each paragraph once.
// Unmatched runs remain ordinary text without repeated suffix scans.
func chartCodeEnds(s string, start, end int) map[int]int {
	ends := make(map[int]int)
	previous := make(map[int]int)
	for i := start; i < end; {
		if i == start || s[i-1] == '\n' {
			eol := lineEnd(s, i, end)
			if isBlankLineStr(s[i:eol]) {
				clear(previous)
				i = eol
				if i < end {
					i++
				}
				continue
			}
		}
		if s[i] != '`' {
			i++
			continue
		}
		begin := i
		for i < end && s[i] == '`' {
			i++
		}
		size := i - begin
		if prev, ok := previous[size]; ok {
			ends[prev] = i
		}
		previous[size] = begin
	}
	return ends
}
