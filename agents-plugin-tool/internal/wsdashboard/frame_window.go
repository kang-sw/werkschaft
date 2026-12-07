package wsdashboard

import (
	"html/template"
	"maps"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// The framed session page (?frame=1) and its swap fragment (fragment_route.go)
// draw a viewport-first window: the newest frameEntryFirst conversation rows,
// and the board's first frameBoardSpan topics (or those within frameBoardNear
// of ?anchor=, boardWindowStart) plus every topic holding an open ask in
// full. Each
// further topic stands as a lazy stub, its open tag and head, which the page
// fills from the shared render (handleBoardTopics); older rows come from the
// history route as the page scrolls up. A windowed region keeps the shared
// render's hash, so the stream's baseline stays the canonical region: the
// stream sends nothing for an unchanged region, an unchanged topic keeps its
// stub (data-th matches), and a changed one arrives in full. Only the page
// response is windowed; the stream, the history route and every other page
// keep their regions as rendered.
const (
	// frameEntryFirst rows paint first; the box's data-trimmed lets the
	// page's nearTop backfill older rows through the history route.
	frameEntryFirst = 12
	// frameBoardNear topics either side of the anchor stay whole: the same
	// band the page's virtualization keeps mounted (WsBoardVirtual.isNear(t,
	// 2)), so a first paint never fills a topic the viewport already shows.
	frameBoardNear = 2
	frameBoardSpan = 2*frameBoardNear + 1
	// frameStubMinBody is the smallest body worth a stub: below it the
	// round trip costs about what the bytes save.
	frameStubMinBody = 1024
)

// frameWindowRegions returns regions with the board and the entries
// windowed, sharing every other region. The shared render is never changed.
// A region whose markup does not split as expected is served whole. anchor
// (the page's ?anchor=, the topic the shell last left the board on) centers
// the board window on that topic; an empty or unknown one keeps the first.
func frameWindowRegions(regions regionSet, entries *keyedRows, board *boardTopics, anchor string) regionSet {
	out := maps.Clone(regions)
	if r, ok := regions[regionEntries]; ok {
		if s, ok := windowEntries(entries, frameEntryFirst); ok {
			out[regionEntries] = renderedRegion{HTML: template.HTML(s), Hash: r.Hash}
		}
	}
	if r, ok := regions[regionBoard]; ok {
		start := boardWindowStart(board, anchor, frameBoardSpan)
		if board != nil && board.gaps != nil {
			out[regionBoard] = renderedRegion{HTML: template.HTML(windowBoardUnits(board, start, frameBoardSpan)), Hash: r.Hash}
		} else if s, ok := windowBoard(string(r.HTML), board, start, frameBoardSpan); ok {
			out[regionBoard] = renderedRegion{HTML: template.HTML(s), Hash: r.Hash}
		}
	}
	return out
}

// windowEntries rebuilds the entries region from its newest n visible rows,
// every shell byte kept. The box takes data-trimmed (the rows left out),
// which the page reads to leave rows older than its oldest to the history
// route.
func windowEntries(rows *keyedRows, n int) (string, bool) {
	if rows == nil || len(rows.shell) != len(rows.order)+1 {
		return "", false
	}
	skip := entryWindowStart(rows, n)
	if skip <= 0 {
		return "", false
	}
	head := rows.shell[0]
	open := strings.LastIndex(head, "<div")
	if open < 0 || !strings.HasSuffix(head, ">") || !strings.Contains(head[open:], "centries") {
		return "", false
	}
	var b strings.Builder
	b.WriteString(head[:len(head)-1])
	b.WriteString(` data-trimmed="` + strconv.Itoa(skip) + `">`)
	for i := skip; i < len(rows.order); i++ {
		if i > skip {
			b.WriteString(rows.shell[i])
		}
		b.WriteString(rows.rows[rows.order[i]].HTML)
	}
	b.WriteString(rows.shell[len(rows.order)])
	return b.String(), true
}

// entryWindowStart is the index of the first row the window keeps: n rows
// from the end, hidden markers (a folded turn's absorbed rows, a suppressed
// mail wake) not counted. A completed turn's summary stands at its first
// row (data-turn-key, the key of the turn's closing row), so a turn whose
// closing row the window keeps keeps its summary too: the window never shows
// a turn's folded rows without the summary holding them.
func entryWindowStart(rows *keyedRows, n int) int {
	start, seen := len(rows.order), 0
	for start > 0 && seen < n {
		start--
		if !strings.HasPrefix(rows.rows[rows.order[start]].HTML, "<span hidden ") {
			seen++
		}
	}
	if start == 0 {
		return 0
	}
	at := make(map[string]int, len(rows.order))
	for i, key := range rows.order {
		at[key] = i
	}
	for i := start - 1; i >= 0; i-- {
		row := rows.rows[rows.order[i]].HTML
		tag, _, _ := strings.Cut(row, ">")
		_, rest, ok := strings.Cut(tag, ` data-turn-key="`)
		if !ok {
			continue
		}
		closing, _, _ := strings.Cut(rest, `"`)
		if j, ok := at[closing]; ok && j >= start {
			start = i
		}
	}
	return start
}

// boardWindowStart is the first topic of the n-topic board window: the one
// that centers anchor's topic, clamped to the board, or 0 when anchor names
// no topic.
func boardWindowStart(board *boardTopics, anchor string, n int) int {
	if board == nil || anchor == "" {
		return 0
	}
	for i, key := range board.order {
		if key == anchor {
			return max(0, min(i-n/2, len(board.order)-n))
		}
	}
	return 0
}

// windowBoard replaces each topic outside [start, start+n) that holds no
// open ask with its stub. Topics are found in order in raw, so a board whose
// topics are not its split units verbatim is served whole.
func windowBoard(raw string, board *boardTopics, start, n int) (string, bool) {
	if board == nil || len(board.order) <= n {
		return "", false
	}
	var b strings.Builder
	at, stubs := 0, 0
	for i, key := range board.order {
		t := board.topics[key].HTML
		j := strings.Index(raw[at:], t)
		if t == "" || j < 0 {
			return "", false
		}
		b.WriteString(raw[at : at+j])
		at += j + len(t)
		stub, ok := "", false
		if i < start || i >= start+n {
			stub, ok = topicStub(t)
		}
		if ok {
			b.WriteString(stub)
			stubs++
		} else {
			b.WriteString(t)
		}
	}
	if stubs == 0 {
		return "", false
	}
	b.WriteString(raw[at:])
	return b.String(), true
}

// frameLazyTree swaps a framed window's agents region (out, which the
// window cloned) for its lazy stub, the canonical hash kept, carrying view's
// own HUD rows (hudOwnJSON). A region lazyTree cannot cut stays whole.
func frameLazyTree(out regionSet, view *SessionView) regionSet {
	r, ok := out[regionTree]
	if !ok {
		return out
	}
	own := ""
	if view != nil {
		own = hudOwnJSON(view.Tree.HUD)
	}
	if s, ok := lazyTree(r, own); ok {
		out[regionTree] = renderedRegion{HTML: template.HTML(s), Hash: r.Hash}
	}
	return out
}

// lazyTree is the agents region's first-paint stub: its .ag-source element
// alone (the HUD data and the compact agents strip, which the island, the
// subagent badge and the companion read at once), marked data-lazy-tree
// and, while a row waits on a permission, data-perm. own (hudOwnJSON) rides
// inside it as .ag-own-data, the own rows' telemetry the HUD otherwise reads
// from the rows this stub leaves out. The heavy agents list (.agp-hd,
// .agp-body) stays on the server until the popover first opens, when the page fetches
// the canonical region (fragment_route.go ?regions=tree). The caller keeps
// the canonical hash. A region whose markup does not open with .ag-source,
// or whose .ag-source does not close, is served whole.
func lazyTree(r renderedRegion, own string) (string, bool) {
	s := string(r.HTML)
	if !strings.HasPrefix(s, `<div class="ag-source"`) {
		return "", false
	}
	z := html.NewTokenizer(strings.NewReader(s))
	offset, depth, openEnd, end := 0, 0, 0, -1
	for end < 0 {
		kind := z.Next()
		n := len(z.Raw())
		switch kind {
		case html.ErrorToken:
			return "", false
		case html.StartTagToken:
			if tag, _ := z.TagName(); string(tag) == "div" {
				if depth == 0 {
					openEnd = offset + n
				}
				depth++
			}
		case html.EndTagToken:
			if tag, _ := z.TagName(); string(tag) == "div" {
				depth--
				if depth == 0 {
					end = offset + n
				}
			}
		}
		offset += n
	}
	rest := s[end:]
	mark := ` data-lazy-tree="1"`
	// A waiting card or lead shows the permission phase pill; a peer's lead
	// also its permission row.
	if strings.Contains(rest, `class="phase permission"`) || strings.Contains(rest, `class="brow live perm"`) {
		mark += ` data-perm="1"`
	}
	var b strings.Builder
	b.WriteString(s[:openEnd-1])
	b.WriteString(mark + ">")
	if own != "" {
		b.WriteString(`<script type="application/json" class="ag-own-data">` + own + `</script>`)
	}
	b.WriteString(s[openEnd:end])
	return b.String(), true
}

// topicStub is a topic section's lazy stub: its open tag, marked
// data-wb-virtual (a collapsed card to the board's virtualization) and
// data-wb-stub (its body is still on the server), and its head, which holds
// the name, the state, the chips and the recap. A topic holding an open ask
// or a body under frameStubMinBody has none.
func topicStub(section string) (string, bool) {
	z := html.NewTokenizer(strings.NewReader(section))
	if z.Next() != html.StartTagToken {
		return "", false
	}
	openEnd := len(z.Raw())
	open := section[:openEnd]
	if !strings.HasPrefix(open, "<section") || strings.Contains(open, ` data-open-asks="true"`) || strings.Contains(open, " data-wb-") {
		return "", false
	}
	offset, depth, headEnd := openEnd, 0, -1
	for headEnd < 0 {
		kind := z.Next()
		n := len(z.Raw())
		switch kind {
		case html.ErrorToken:
			return "", false
		case html.StartTagToken:
			raw := string(z.Raw())
			tag, _ := z.TagName()
			if depth == 0 && (string(tag) != "div" || !strings.Contains(raw, `class="tophead"`)) {
				return "", false
			}
			if !voidBoardTag(string(tag)) {
				depth++
			}
		case html.EndTagToken:
			depth--
			if depth == 0 {
				headEnd = offset + n
			}
			if depth < 0 {
				return "", false
			}
		case html.TextToken:
			if depth == 0 && strings.TrimSpace(string(z.Raw())) != "" {
				return "", false
			}
		}
		offset += n
	}
	if !strings.HasSuffix(section, "</section>") || len(section)-headEnd-len("</section>") < frameStubMinBody {
		return "", false
	}
	return open[:len(open)-1] + ` data-wb-virtual="1" data-wb-stub="1">` + section[openEnd:headEnd] + "</section>", true
}
