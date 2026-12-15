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
	var offsets []int
	for i := 0; i < len(body); {
		if body[i] != '<' || !startsTagLike(body, i, len(body)) {
			i++
			continue
		}
		if strings.HasPrefix(body[i:], "<!--") {
			n := strings.Index(body[i+4:], "-->")
			if n < 0 {
				break
			}
			i += n + 7
			continue
		}
		// Consume each quoted tag once so attribute text stays opaque and
		// malformed openings cannot trigger repeated suffix scans.
		stop := chartTagEnd(body, i, len(body))
		if stop == 0 {
			break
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
		i = stop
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
