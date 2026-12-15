package wswhiteboard

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsxmlcmd"
	xhtml "golang.org/x/net/html"
)

// Replay only bodies that could contain entity-originated chart markup.
// Raw and CDATA content are authored markup, not entity examples.
func panelChartEntities(cmd command) ([]int, error) {
	// A replacement may supply only the opening '<' of a tag.
	if !strings.Contains(cmd.Body, "<") || (cmd.Tag != "wb:new" && !chartHasOpening(cmd.Body)) {
		return nil, nil
	}
	if cmd.Source == "" {
		return nil, fmt.Errorf("cannot establish chart source entity provenance")
	}
	if !strings.Contains(cmd.Source, "&") {
		return nil, nil
	}
	offsets, ok := wsxmlcmd.EntityBodyOpenings(cmd)
	if !ok {
		return nil, fmt.Errorf("cannot establish chart source entity provenance")
	}
	return offsets, nil
}

// Remember only sourced chart openings. Unsourced charts remain eligible when
// a patch adds a source, including by renaming another attribute.
func panelChartOpenings(body string) []int {
	// Scan prefixes independently of surrounding Markdown/HTML. In particular,
	// an unmatched quote or comment in code must not hide later stored examples.
	const opening = "<v:chart"
	var candidates []int
	for i := 0; i+len(opening) <= len(body); i++ {
		if body[i] == '<' && chartHasOpening(body[i:i+len(opening)]) {
			candidates = append(candidates, i)
		}
	}
	var offsets []int
	for n, i := range candidates {
		end := len(body)
		if n+1 < len(candidates) {
			end = candidates[n+1]
		}
		// Disjoint bounds keep repeated malformed prefixes linear. If a tag
		// cannot be delimited before the next candidate, preserve it rather
		// than risk activating an ambiguous stored source on a later patch.
		stop := chartTagEnd(body, i, end)
		if stop == 0 {
			offsets = append(offsets, i)
			continue
		}
		z := xhtml.NewTokenizer(strings.NewReader(body[i:stop]))
		tt := z.Next()
		if tt == xhtml.StartTagToken || tt == xhtml.SelfClosingTagToken {
			token := z.Token()
			if token.Data == "v:chart" {
				for _, attr := range token.Attr {
					if attr.Key == "src" || attr.Key == "data-src" {
						offsets = append(offsets, i)
						break
					}
				}
			}
		}
	}
	return offsets
}

// Replacement bytes have new provenance even if their opening occupies the
// exact same offset as a removed opening.
func panelChartSplice(offsets []int, start, removed, inserted int, added []int) []int {
	out := make([]int, 0, len(offsets)+len(added))
	for _, offset := range offsets {
		switch {
		case offset < start:
			out = append(out, offset)
		case offset >= start+removed:
			out = append(out, offset+inserted-removed)
		}
	}
	for _, offset := range added {
		out = append(out, start+offset)
	}
	sort.Ints(out)
	return out
}
