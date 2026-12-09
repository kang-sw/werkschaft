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

// dedentXMLMarkdown removes only a common whitespace prefix. It preserves line
// endings and blank lines so literal '<' byte offsets can be remapped exactly.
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
		out.WriteString(line[cut:])
		offset += len(line)
	}
	return out.String(), mapped
}
