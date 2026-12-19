package mcp

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// The snapshot is the bounded, metadata-only board index carried by a
// board execution result. Titles are single-line labels; panel and item
// bodies never appear. Each representation is at most 4096 bytes: topic
// identities and states are reserved first, then optional titles, then
// nested panel/item metadata in order, dropping whole tails and counting
// every omission explicitly.
const (
	boardIndexMaxTopics = 15
	boardIndexMaxBytes  = 4096
)

type boardIndexSnapshot struct {
	Touched       []boardIndexTopic        `json:"touched"`
	OtherOpen     []boardIndexTopicSummary `json:"other_open,omitempty"`
	OmittedTopics int                      `json:"omitted_topics,omitempty"`
}

type boardIndexTopic struct {
	Topic            string            `json:"topic"`
	Title            string            `json:"title,omitempty"`
	State            string            `json:"state"`
	Panels           []boardIndexPanel `json:"panels,omitempty"`
	OpenItems        []boardIndexItem  `json:"open_items,omitempty"`
	OmittedPanels    int               `json:"omitted_panels,omitempty"`
	OmittedOpenItems int               `json:"omitted_open_items,omitempty"`
}

type boardIndexPanel struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
}

type boardIndexItem struct {
	ID    int    `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
}

type boardIndexTopicSummary struct {
	Topic            string `json:"topic"`
	Title            string `json:"title,omitempty"`
	State            string `json:"state"`
	OpenItemIDs      []int  `json:"open_item_ids,omitempty"`
	OmittedOpenItems int    `json:"omitted_open_items,omitempty"`
}

type idxPanel struct{ id, title string }

type idxItem struct {
	id          int
	kind, title string
}

type idxTopic struct {
	stem, title, state string
	detailed           bool
	panels             []idxPanel
	items              []idxItem
	omittedPanels      int
	omittedItems       int
}

type idxEntry struct {
	topic                 idxTopic
	title                 string
	keptPanels, keptItems int
}

func boardIndexLine(s string) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	return oneLine(s)
}

func boardIndexNormTopics(in []wswhiteboard.IndexTopic) []idxTopic {
	out := make([]idxTopic, 0, len(in))
	for _, t := range in {
		nt := idxTopic{
			stem: boardIndexLine(t.Topic), title: boardIndexLine(t.Title), state: boardIndexLine(t.State),
			detailed: true, omittedPanels: max(t.OmittedPanels, 0), omittedItems: max(t.OmittedOpenItems, 0),
		}
		for _, p := range t.Panels {
			nt.panels = append(nt.panels, idxPanel{boardIndexLine(p.ID), boardIndexLine(p.Title)})
		}
		for _, it := range t.OpenItems {
			nt.items = append(nt.items, idxItem{it.ID, boardIndexLine(it.Kind), boardIndexLine(it.Title)})
		}
		out = append(out, nt)
	}
	return out
}

func boardIndexDigits(n int) int { return len(strconv.Itoa(n)) }

// boardIndexJSONRuneLen is the byte length of one rune in Go's default
// JSON encoding (HTML escaping on), for the sanitized strings used here:
// valid UTF-8 with no control characters.
func boardIndexJSONRuneLen(r rune) int {
	switch r {
	case '"', '\\':
		return 2
	case '<', '>', '&', '\u2028', '\u2029':
		return 6
	}
	if r < 0x20 {
		return 6
	}
	return utf8.RuneLen(r)
}

// boardIndexJSONLen returns the encoded length of s including quotes. It
// stops once the value exceeds the byte budget, which is all callers need.
func boardIndexJSONLen(s string) int {
	n := 2
	for _, r := range s {
		n += boardIndexJSONRuneLen(r)
		if n > boardIndexMaxBytes {
			return n
		}
	}
	return n
}

func boardIndexFitJSON(s string, budget int) string {
	if budget < 2 {
		return ""
	}
	used, end := 2, len(s)
	for i, r := range s {
		c := boardIndexJSONRuneLen(r)
		if used+c > budget {
			end = i
			break
		}
		used += c
	}
	return s[:end]
}

func boardIndexPrefix(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	s = s[:maxBytes]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// boardIndexFit returns the longest prefix of s whose cost fits budget.
// The framing cost upper-bounds the expansion of framing close tags
// (+6 bytes per escaped tag, and every such tag contains "</"), so a
// rendered restore section stays within budget after the caller escapes
// it; segment separators never complete a tag spanning segments.
func boardIndexFit(s string, budget int, framing bool) string {
	s = boardIndexPrefix(s, budget)
	if !framing {
		return s
	}
	for len(s) > 0 && len(s)+6*strings.Count(s, "</") > budget {
		s = boardIndexPrefix(s, len(s)-1)
	}
	return s
}

// executeBoardIndex projects the store index into the wire snapshot:
// touched topics detailed, the rest as open-item summaries. A touched key
// matches a canonical stem first, then a topic label (mirroring topic
// resolution). Touched is always non-nil, even with no writes.
func executeBoardIndex(index wswhiteboard.BoardIndex, touched map[string]bool) *boardIndexSnapshot {
	topics := boardIndexNormTopics(index.Topics)
	stems := make(map[string]bool, len(topics))
	for _, t := range topics {
		stems[t.stem] = true
	}
	isTouched := func(t idxTopic) bool {
		if touched[t.stem] {
			return true
		}
		return t.title != "" && t.title != t.stem && !stems[t.title] && touched[t.title]
	}
	ordered := make([]idxTopic, 0, len(topics))
	for _, t := range topics {
		if isTouched(t) {
			ordered = append(ordered, t)
		}
	}
	for _, t := range topics {
		if !isTouched(t) {
			t.detailed = false
			ordered = append(ordered, t)
		}
	}
	omitted := max(index.OmittedTopics, 0)
	if len(ordered) > boardIndexMaxTopics {
		omitted += len(ordered) - boardIndexMaxTopics
		ordered = ordered[:boardIndexMaxTopics]
	}
	entries := make([]idxEntry, len(ordered))
	otherCount := 0
	for i, t := range ordered {
		entries[i] = idxEntry{topic: t, title: t.title}
		if !t.detailed {
			otherCount++
		}
	}

	// Reserve every topic identity and worst-case omission markers
	// (counts only shrink digits from their totals). A topic whose
	// identity alone exceeds the budget is omitted whole, wherever it
	// sits; remaining overflows drop whole topics from the tail.
	identity := make([]int, len(entries))
	marker := make([]int, len(entries))
	for i, e := range entries {
		identity[i] = len(`{"topic":`) + boardIndexJSONLen(e.topic.stem) +
			len(`,"state":`) + boardIndexJSONLen(e.topic.state) + len(`}`) + 1
		if e.topic.detailed {
			if tot := len(e.topic.panels) + e.topic.omittedPanels; tot > 0 {
				marker[i] += len(`,"omitted_panels":`) + boardIndexDigits(tot)
			}
		}
		if tot := len(e.topic.items) + e.topic.omittedItems; tot > 0 {
			marker[i] += len(`,"omitted_open_items":`) + boardIndexDigits(tot)
		}
	}
	keptEntries := entries[:0]
	keptIdentity := identity[:0]
	keptMarker := marker[:0]
	for i := range entries {
		if identity[i] > boardIndexMaxBytes {
			omitted++
			if !entries[i].topic.detailed {
				otherCount--
			}
			continue
		}
		keptEntries = append(keptEntries, entries[i])
		keptIdentity = append(keptIdentity, identity[i])
		keptMarker = append(keptMarker, marker[i])
	}
	entries, identity, marker = keptEntries, keptIdentity, keptMarker
	used := len(`{"touched":[]}`)
	if otherCount > 0 {
		used += len(`,"other_open":[]`)
	}
	if upper := omitted + len(entries); upper > 0 {
		used += len(`,"omitted_topics":`) + boardIndexDigits(upper)
	}
	for i := range entries {
		used += identity[i] + marker[i]
	}
	dropLast := func() {
		last := len(entries) - 1
		used -= identity[last] + marker[last]
		if !entries[last].topic.detailed {
			otherCount--
			if otherCount == 0 {
				used -= len(`,"other_open":[]`)
			}
		}
		entries, identity, marker = entries[:last], identity[:last], marker[:last]
		omitted++
	}
	for used > boardIndexMaxBytes && len(entries) > 0 {
		dropLast()
	}

	// Optional titles next, truncated to fit; an empty fit omits the field.
	for i := range entries {
		if entries[i].title == "" {
			continue
		}
		avail := boardIndexMaxBytes - used - len(`,"title":`)
		if avail < 2 {
			entries[i].title = ""
			continue
		}
		entries[i].title = boardIndexFitJSON(entries[i].title, avail)
		if entries[i].title != "" {
			used += len(`,"title":`) + boardIndexJSONLen(entries[i].title)
		}
	}

	// Nested metadata last, in entry order: whole elements only, tails
	// dropped and counted against the carried store omissions.
	for i := range entries {
		e := &entries[i]
		if e.topic.detailed {
			for _, p := range e.topic.panels {
				elem := len(`{"id":`) + boardIndexJSONLen(p.id) + len(`}`)
				if p.title != "" {
					elem += len(`,"title":`) + boardIndexJSONLen(p.title)
				}
				cost := elem + 1
				if e.keptPanels == 0 {
					cost += len(`,"panels":[]`)
				}
				if used+cost > boardIndexMaxBytes {
					break
				}
				used += cost
				e.keptPanels++
			}
		}
		for _, it := range e.topic.items {
			cost := 1
			var elem int
			if e.topic.detailed {
				elem = len(`{"id":`) + boardIndexDigits(it.id) + len(`,"kind":`) + boardIndexJSONLen(it.kind) +
					len(`,"title":`) + boardIndexJSONLen(it.title) + len(`}`)
				if e.keptItems == 0 {
					cost += len(`,"open_items":[]`)
				}
			} else {
				elem = boardIndexDigits(it.id)
				if e.keptItems == 0 {
					cost += len(`,"open_item_ids":[]`)
				}
			}
			if used+cost+elem > boardIndexMaxBytes {
				break
			}
			used += cost + elem
			e.keptItems++
		}
	}

	snap := &boardIndexSnapshot{Touched: make([]boardIndexTopic, 0, len(entries)), OmittedTopics: omitted}
	for _, e := range entries {
		if e.topic.detailed {
			t := boardIndexTopic{
				Topic: e.topic.stem, Title: e.title, State: e.topic.state,
				OmittedPanels:    len(e.topic.panels) + e.topic.omittedPanels - e.keptPanels,
				OmittedOpenItems: len(e.topic.items) + e.topic.omittedItems - e.keptItems,
			}
			for _, p := range e.topic.panels[:e.keptPanels] {
				t.Panels = append(t.Panels, boardIndexPanel{ID: p.id, Title: p.title})
			}
			for _, it := range e.topic.items[:e.keptItems] {
				t.OpenItems = append(t.OpenItems, boardIndexItem{ID: it.id, Kind: it.kind, Title: it.title})
			}
			snap.Touched = append(snap.Touched, t)
		} else {
			s := boardIndexTopicSummary{
				Topic: e.topic.stem, Title: e.title, State: e.topic.state,
				OmittedOpenItems: len(e.topic.items) + e.topic.omittedItems - e.keptItems,
			}
			for _, it := range e.topic.items[:e.keptItems] {
				s.OpenItemIDs = append(s.OpenItemIDs, it.id)
			}
			snap.OtherOpen = append(snap.OtherOpen, s)
		}
	}
	return snap
}

func (idx *boardIndexSnapshot) text() string {
	if idx == nil {
		return "\nboard_index:\n"
	}
	topics := make([]idxTopic, 0, len(idx.Touched)+len(idx.OtherOpen))
	for _, t := range idx.Touched {
		nt := idxTopic{
			stem: boardIndexLine(t.Topic), title: boardIndexLine(t.Title), state: boardIndexLine(t.State),
			detailed: true, omittedPanels: max(t.OmittedPanels, 0), omittedItems: max(t.OmittedOpenItems, 0),
		}
		for _, p := range t.Panels {
			nt.panels = append(nt.panels, idxPanel{boardIndexLine(p.ID), boardIndexLine(p.Title)})
		}
		for _, it := range t.OpenItems {
			nt.items = append(nt.items, idxItem{it.ID, boardIndexLine(it.Kind), boardIndexLine(it.Title)})
		}
		topics = append(topics, nt)
	}
	for _, s := range idx.OtherOpen {
		nt := idxTopic{
			stem: boardIndexLine(s.Topic), title: boardIndexLine(s.Title), state: boardIndexLine(s.State),
			omittedItems: max(s.OmittedOpenItems, 0),
		}
		for _, id := range s.OpenItemIDs {
			nt.items = append(nt.items, idxItem{id: id})
		}
		topics = append(topics, nt)
	}
	return boardIndexRender(topics, idx.OmittedTopics, "\nboard_index:\n", func(n int) string {
		if n <= 0 {
			return ""
		}
		return fmt.Sprintf("+%d more topics\n", n)
	}, false)
}

func boardIndexReadTool(readTool string) string {
	switch {
	case readTool == "":
		return "ws/" + whiteboardExploreTool
	case strings.Contains(readTool, "/"):
		return readTool
	default:
		return readTool + "/" + whiteboardExploreTool
	}
}

// renderBoardIndex renders the restore section: every selected topic in
// index order with full nested metadata, one line per topic. An empty
// board renders no section at all.
func renderBoardIndex(index wswhiteboard.BoardIndex, readTool string) string {
	if len(index.Topics) == 0 && index.OmittedTopics <= 0 {
		return ""
	}
	tool := boardIndexReadTool(readTool)
	return boardIndexRender(boardIndexNormTopics(index.Topics), index.OmittedTopics,
		"\n### Whiteboard topics\n", func(n int) string {
			if n <= 0 {
				return ""
			}
			return fmt.Sprintf("+%d more open topics — call %s\n", n, tool)
		}, true)
}

// boardIndexRender fits one-line-per-topic metadata under the byte budget
// using the same reservation order as the JSON snapshot. With framing
// set, costs upper-bound the later framing-escape expansion.
func boardIndexRender(topics []idxTopic, omitted int, heading string, tail func(int) string, framing bool) string {
	cost := func(s string) int {
		if framing {
			return len(s) + 6*strings.Count(s, "</")
		}
		return len(s)
	}
	topics = append([]idxTopic(nil), topics...)
	omitted = max(omitted, 0)
	if len(topics) > boardIndexMaxTopics {
		omitted += len(topics) - boardIndexMaxTopics
		topics = topics[:boardIndexMaxTopics]
	}
	stateSeg := func(t idxTopic) string {
		if t.state == "" {
			return ""
		}
		return " [" + t.state + "]"
	}
	identityStr := func(t idxTopic) string { return "- " + t.stem + stateSeg(t) }
	markerP := func(n int) string { return fmt.Sprintf(" +%d more panels", n) }
	markerI := func(n int) string { return fmt.Sprintf(" +%d more open items", n) }

	identity := make([]int, len(topics))
	reserve := make([]int, len(topics))
	for i, t := range topics {
		identity[i] = cost(identityStr(t) + "\n")
		if t.detailed {
			if tot := len(t.panels) + t.omittedPanels; tot > 0 {
				reserve[i] += cost(markerP(tot))
			}
		}
		if tot := len(t.items) + t.omittedItems; tot > 0 {
			reserve[i] += cost(markerI(tot))
		}
	}
	keptTopics := topics[:0]
	keptIdentity := identity[:0]
	keptReserve := reserve[:0]
	for i := range topics {
		if identity[i] > boardIndexMaxBytes {
			omitted++
			continue
		}
		keptTopics = append(keptTopics, topics[i])
		keptIdentity = append(keptIdentity, identity[i])
		keptReserve = append(keptReserve, reserve[i])
	}
	topics, identity, reserve = keptTopics, keptIdentity, keptReserve
	used := cost(heading)
	if upper := omitted + len(topics); upper > 0 {
		used += cost(tail(upper))
	}
	for i := range topics {
		used += identity[i] + reserve[i]
	}
	dropLast := func() {
		last := len(topics) - 1
		used -= identity[last] + reserve[last]
		topics, identity, reserve = topics[:last], identity[:last], reserve[:last]
		omitted++
	}
	for used > boardIndexMaxBytes && len(topics) > 0 {
		dropLast()
	}

	titleSegs := make([]string, len(topics))
	for i, t := range topics {
		if t.title == "" || t.title == t.stem {
			continue
		}
		avail := boardIndexMaxBytes - used
		if avail <= 1 {
			continue
		}
		fitted := boardIndexFit(t.title, avail-1, framing)
		if fitted == "" {
			continue
		}
		titleSegs[i] = " " + fitted
		used += cost(titleSegs[i])
	}

	panelSegs := make([]string, len(topics))
	itemSegs := make([]string, len(topics))
	keptP := make([]int, len(topics))
	keptI := make([]int, len(topics))
	for i, t := range topics {
		if t.detailed {
			var sb strings.Builder
			for _, p := range t.panels {
				elem := p.id
				if p.title != "" {
					elem += "=" + p.title
				}
				add := cost(elem) + 1
				if keptP[i] == 0 {
					add += cost(" panels=") - 1
				}
				if used+add > boardIndexMaxBytes {
					break
				}
				if keptP[i] == 0 {
					sb.WriteString(" panels=")
				} else {
					sb.WriteString(",")
				}
				sb.WriteString(elem)
				used += add
				keptP[i]++
			}
			panelSegs[i] = sb.String()
		}
		var sb strings.Builder
		for _, it := range t.items {
			elem := ""
			if t.detailed {
				elem = "(" + strconv.Itoa(it.id) + ")" + it.kind
				if it.title != "" {
					elem += ":" + it.title
				}
			} else {
				elem = strconv.Itoa(it.id)
			}
			add := cost(elem) + 1
			if keptI[i] == 0 {
				add += cost(" items=") - 1
			}
			if used+add > boardIndexMaxBytes {
				break
			}
			if keptI[i] == 0 {
				sb.WriteString(" items=")
			} else {
				sb.WriteString(",")
			}
			sb.WriteString(elem)
			used += add
			keptI[i]++
		}
		itemSegs[i] = sb.String()
	}

	var b strings.Builder
	b.WriteString(heading)
	for i, t := range topics {
		b.WriteString(identityStr(t))
		b.WriteString(titleSegs[i])
		b.WriteString(panelSegs[i])
		b.WriteString(itemSegs[i])
		if t.detailed {
			if n := len(t.panels) + t.omittedPanels - keptP[i]; n > 0 {
				b.WriteString(markerP(n))
			}
		}
		if n := len(t.items) + t.omittedItems - keptI[i]; n > 0 {
			b.WriteString(markerI(n))
		}
		b.WriteString("\n")
	}
	b.WriteString(tail(omitted))
	return b.String()
}
