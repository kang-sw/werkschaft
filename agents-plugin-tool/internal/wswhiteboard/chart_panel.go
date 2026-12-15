package wswhiteboard

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsxmlcmd"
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

// Remember old chart openings, rather than view openings: a new chart inserted
// inside an existing view must still be eligible for expansion.
func panelChartOpenings(body string) []int {
	var offsets []int
	for i := 0; i < len(body); i++ {
		if body[i] == '<' && len(body)-i >= len("<v:chart") && strings.EqualFold(body[i:i+len("<v:chart")], "<v:chart") {
			offsets = append(offsets, i)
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
