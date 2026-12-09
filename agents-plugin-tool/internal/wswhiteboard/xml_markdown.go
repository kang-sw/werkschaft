package wswhiteboard

import (
	"strings"

	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/util"
)

// documentBlockParsers matches the rendering pipelines: indentation alone
// never opens code, while fences and raw-text HTML retain their boundaries.
func documentBlockParsers() []util.PrioritizedValue {
	var blocks []util.PrioritizedValue
	for _, block := range parser.DefaultBlockParsers() {
		switch block.Priority {
		case 500: // indented code
			continue
		case 900:
			block.Value = indentedRawTextHTMLBlock{rawTextHTMLBlock{parser.NewHTMLBlockParser()}}
		case 1000:
			block.Value = indentedParagraphParser{parser.NewParagraphParser()}
		}
		blocks = append(blocks, block)
	}
	return append(blocks, util.Prioritized(mathBlockParser{}, 750))
}

// commandMarkdownBlockForm distinguishes XML layout from spaces in an inline
// payload. The decoder removes boundary newlines even for a single paragraph,
// so Body alone cannot distinguish those forms.
func commandMarkdownBlockForm(cmd command) bool {
	if strings.Contains(cmd.Body, "\n") {
		return true
	}
	quote := byte(0)
	for i := 1; i < len(cmd.Source); i++ {
		c := cmd.Source[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			continue
		}
		if c == '>' {
			body := strings.TrimLeft(cmd.Source[i+1:], " \t\r")
			return strings.HasPrefix(body, "\n")
		}
	}
	return false
}

// dedentXMLMarkdown removes only a common whitespace prefix. It preserves line
// endings within the body so literal '<' byte offsets can be remapped exactly.
// A column-zero line prevents dedenting; relative code indentation survives.
func dedentXMLMarkdown(body string, openings []int) (string, []int) {
	lines := strings.SplitAfter(body, "\n")
	common := ""
	found := false
	for _, line := range lines {
		if isBlankLineStr(strings.TrimSuffix(line, "\n")) {
			continue
		}
		indent := leadingIndent(line)
		if !found {
			common, found = indent, true
		} else {
			common = sharedPrefix(common, indent)
		}
	}
	if common == "" {
		return body, openings
	}
	var out strings.Builder
	out.Grow(len(body))
	mapped := make([]int, 0, len(openings))
	offset, next := 0, 0
	for _, line := range lines {
		cut := len(sharedPrefix(common, leadingIndent(line)))
		for next < len(openings) && openings[next] < offset+len(line) {
			mapped = append(mapped, out.Len()+openings[next]-offset-cut)
			next++
		}
		if isBlankLineStr(strings.TrimSuffix(line, "\n")) {
			if strings.HasSuffix(line, "\r\n") {
				out.WriteString("\r\n")
			} else if strings.HasSuffix(line, "\n") {
				out.WriteByte('\n')
			}
		} else {
			out.WriteString(line[cut:])
		}
		offset += len(line)
	}
	dedented := out.String()
	trimmed := strings.TrimLeft(dedented, "\r\n")
	removed := len(dedented) - len(trimmed)
	for i := range mapped {
		mapped[i] -= removed
	}
	return strings.TrimRight(trimmed, "\r\n"), mapped
}
