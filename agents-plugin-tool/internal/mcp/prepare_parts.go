package mcp

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsrsrc"
)

// preparePartMarkerPrefix opens an in-band line naming the manual part that
// follows it. The NUL keeps it apart from any shipped or override text.
const preparePartMarkerPrefix = "\x00ws-part:"

// tierRoutingPartID names the user's tier routing block, which the manual
// inserts into its tier section only when configured.
const tierRoutingPartID = "tier-routing"

// preparePartCollector marks where each workflow manual part starts while the
// manual renders. Markers travel in the body, so every later pass (variables,
// overrides, block selection, knob variants, section inserts) applies to a
// part exactly as it does to the manual. A nil collector adds nothing, which
// keeps ordinary renders byte-identical; removing the marker lines from a
// collected body gives that same text.
type preparePartCollector struct{}

func (c *preparePartCollector) mark(id string) string {
	if c == nil {
		return ""
	}
	return preparePartMarkerPrefix + id + "\n"
}

// append adds section to body as its own paragraph and part.
func (c *preparePartCollector) append(body, id, section string) string {
	return strings.TrimRight(body, "\n") + "\n\n" + c.mark(id) + section
}

// transform wraps base (nil for none) to mark each non-empty include. An
// empty one gets no marker: a later trailing-newline trim would damage it.
func (c *preparePartCollector) transform(base wsrsrc.PartTransform) wsrsrc.PartTransform {
	if c == nil {
		return base
	}
	return func(part, body string) (string, error) {
		if base != nil {
			var err error
			if body, err = base(part, body); err != nil {
				return "", err
			}
		}
		if strings.TrimSpace(body) == "" {
			return body, nil
		}
		return c.mark(part) + strings.TrimSpace(body), nil
	}
}

func isPreparePartMarker(line string) bool {
	return strings.HasPrefix(line, preparePartMarkerPrefix)
}

// injectPartAtSectionEnd is injectAtSectionEnd for a block that may open with
// its own part marker. The marker stays only when the block lands at the end
// of a part; inside one it would claim the text that follows.
func injectPartAtSectionEnd(body, heading, block string) string {
	out := injectAtSectionEnd(body, heading, block)
	if !isPreparePartMarker(block) {
		return out
	}
	marker, unmarked, _ := strings.Cut(block, "\n")
	_, rest, _ := strings.Cut(out, marker+"\n")
	rest = strings.TrimLeft(strings.TrimPrefix(rest, strings.TrimRight(unmarked, "\n")), "\n")
	if rest == "" || isPreparePartMarker(rest) {
		return out
	}
	return injectAtSectionEnd(body, heading, unmarked)
}

// preparePartText is one rendered part before chunking.
type preparePartText struct{ id, text string }

// splitCollectedParts splits a collected body at its markers. Text ahead of
// the first marker is the part named first. Trailing newlines between parts
// are dropped and parts that rendered empty are omitted.
func splitCollectedParts(first, body string) []preparePartText {
	var out []preparePartText
	id, start := first, 0
	flush := func(end int) {
		if text := strings.Trim(body[start:end], "\n"); strings.TrimSpace(text) != "" {
			out = append(out, preparePartText{id: id, text: text})
		}
	}
	for offset := 0; offset < len(body); {
		end := len(body)
		if i := strings.IndexByte(body[offset:], '\n'); i >= 0 {
			end = offset + i + 1
		}
		if line := body[offset:end]; isPreparePartMarker(line) {
			flush(offset)
			id = strings.TrimSuffix(strings.TrimPrefix(line, preparePartMarkerPrefix), "\n")
			start = end
		}
		offset = end
	}
	flush(len(body))
	return out
}

// splitPlaybookSections splits a rendered playbook at its headings (levels 1
// to 3, outside code fences) into parts named <playbook>#<section-slug>.
func splitPlaybookSections(playbook, body string) []preparePartText {
	var out []preparePartText
	used := map[string]int{}
	slug, start, offset := "preamble", 0, 0
	flush := func(end int) {
		text := strings.Trim(body[start:end], "\n")
		if strings.TrimSpace(text) == "" {
			return
		}
		used[slug]++
		id := playbook + "#" + slug
		if n := used[slug]; n > 1 {
			id += "-" + strconv.Itoa(n)
		}
		out = append(out, preparePartText{id: id, text: text})
	}
	var fence markdownFence
	for _, line := range strings.SplitAfter(body, "\n") {
		if !fence.contains(line) && isSectionHeading(line) {
			flush(offset)
			start, slug = offset, prepareSlug(line)
		}
		offset += len(line)
	}
	flush(len(body))
	return out
}

func isSectionHeading(line string) bool {
	level := len(line) - len(strings.TrimLeft(line, "#"))
	return level >= 1 && level <= 3 && strings.HasPrefix(line[level:], " ")
}

// prepareSlug lowers a heading to ASCII words joined by hyphens.
func prepareSlug(heading string) string {
	words := strings.FieldsFunc(strings.ToLower(heading), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	})
	if len(words) == 0 {
		return "section"
	}
	return strings.Join(words, "-")
}

// chunkPrepareText splits text into ordered pieces of at most limit bytes
// whose concatenation is text. Each cut prefers a paragraph break, then a
// list item, then any line, as long as the piece stays at least half full;
// otherwise it takes the last line break, or a rune boundary in an overlong
// line.
func chunkPrepareText(text string, limit int) []string {
	var chunks []string
	for len(text) > limit {
		cut := prepareChunkCut(text, limit)
		chunks = append(chunks, text[:cut])
		text = text[cut:]
	}
	return append(chunks, text)
}

func prepareChunkCut(text string, limit int) int {
	window := text[:limit]
	if i := strings.LastIndex(window, "\n\n"); i >= 0 && i+2 >= limit/2 {
		return i + 2
	}
	if i := max(strings.LastIndex(window, "\n- "), strings.LastIndex(window, "\n* ")); i+1 >= limit/2 {
		return i + 1
	}
	if i := strings.LastIndexByte(window, '\n'); i > 0 {
		return i + 1
	}
	for cut := limit; cut > limit-utf8.UTFMax && cut > 0; cut-- {
		if utf8.RuneStart(text[cut]) {
			return cut
		}
	}
	return limit
}

// addPart stores one rendered part, chunked when it exceeds
// PreparePartChunkByteCap. The first part under an ID wins.
func (p *PreparePalette) addPart(id, text string) {
	if p.hasRule(id) {
		return
	}
	store := func(id, parent, text string) {
		p.Parts[id] = PreparePart{ID: id, ParentID: parent, Text: text, Hash: prepareContentHash(text), ByteLen: len(text)}
		p.PartOrder = append(p.PartOrder, id)
	}
	chunks := chunkPrepareText(text, PreparePartChunkByteCap)
	if len(chunks) == 1 {
		store(id, "", text)
		return
	}
	for i, chunk := range chunks {
		chunkID := id + "." + strconv.Itoa(i+1)
		store(chunkID, id, chunk)
		p.ParentChunks[id] = append(p.ParentChunks[id], chunkID)
	}
}

// hasRule reports whether id names a rendered part, a chunk, or the parent of
// chunks in this palette.
func (p *PreparePalette) hasRule(id string) bool {
	if p == nil {
		return false
	}
	if _, ok := p.Parts[id]; ok {
		return true
	}
	return len(p.ParentChunks[id]) > 0
}
