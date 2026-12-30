package mcp

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Bounded metadata-only board index (4096 bytes per representation).
// allocateIdx makes the shared priority decisions for every
// representation — cap topics, reserve identities and omission
// markers, fit titles, then whole nested elements — while a codec
// only measures each piece as it will actually be encoded: JSON via
// json.Marshal of the wire structs, text via the rendered segment
// (its EscapeFramingCloseTags expansion for the restore section).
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
	RubberStamp      bool              `json:"rubber_stamp,omitempty"`
	Panels           []boardIndexPanel `json:"panels,omitempty"`
	OpenItems        []boardIndexItem  `json:"open_items,omitempty"`
	Agents           []boardIndexAgent `json:"agents,omitempty"`
	OmittedPanels    int               `json:"omitted_panels,omitempty"`
	OmittedAgents    int               `json:"omitted_agents,omitempty"`
	OmittedOpenItems int               `json:"omitted_open_items,omitempty"`
}
type boardIndexAgent struct {
	ID   string `json:"id"`
	Role string `json:"role,omitempty"`
}
type boardIndexPanel struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
}
type boardIndexItem struct {
	ID    int    `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Held  bool   `json:"held,omitempty"`
}

// boardIndexTopicSummary's HeldItemIDs is the user-held subset of the kept
// OpenItemIDs.
type boardIndexTopicSummary struct {
	Topic            string `json:"topic"`
	Title            string `json:"title,omitempty"`
	State            string `json:"state"`
	RubberStamp      bool   `json:"rubber_stamp,omitempty"`
	OpenItemIDs      []int  `json:"open_item_ids,omitempty"`
	HeldItemIDs      []int  `json:"held_item_ids,omitempty"`
	OmittedOpenItems int    `json:"omitted_open_items,omitempty"`
}
type idxPanel struct{ id, title string }
type idxItem struct {
	id          int
	kind, title string
	held        bool
}

// idxTopic is the normalized topic both codecs allocate from; omit*
// are store-carried omissions, budget drops are added per representation.
type idxTopic struct {
	stem, title, state string
	stamped            bool
	detailed           bool
	panels             []idxPanel
	items              []idxItem
	agents             []boardIndexAgent
	omitAgents         int
	omitPanels         int
	omitItems          int
}

func (t idxTopic) totalAgents() int { return len(t.agents) + t.omitAgents }
func (t idxTopic) totalPanels() int { return len(t.panels) + t.omitPanels }
func (t idxTopic) totalItems() int  { return len(t.items) + t.omitItems }

// idxLine replaces invalid UTF-8 and line breaks (with spaces) only;
// repeated spaces in a legacy topic key or label stay verbatim so raw
// identities and touched aliases keep matching.
func idxLine(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(strings.ToValidUTF8(s, "\uFFFD"))
}
func idxTopics(in []wswhiteboard.IndexTopic) []idxTopic {
	out := make([]idxTopic, 0, len(in))
	for _, t := range in {
		nt := idxTopic{
			stem: idxLine(t.Topic), title: idxLine(t.Title), state: idxLine(t.State), stamped: t.RubberStamp,
			detailed: true, omitPanels: max(t.OmittedPanels, 0), omitItems: max(t.OmittedOpenItems, 0),
			omitAgents: max(t.OmittedAgents, 0),
		}
		for _, p := range t.Panels {
			nt.panels = append(nt.panels, idxPanel{idxLine(p.ID), idxLine(p.Title)})
		}
		for _, it := range t.OpenItems {
			nt.items = append(nt.items, idxItem{it.ID, idxLine(it.Kind), idxLine(it.Title), it.Held})
		}
		for _, a := range t.Agents {
			nt.agents = append(nt.agents, boardIndexAgent{ID: "id:" + idxLine(a.ReplyID), Role: idxLine(a.Role)})
		}
		out = append(out, nt)
	}
	return out
}

// idxPlan is one representation's verdict: surviving topics, fitted
// titles, and kept panel/item/agent counts (omissions are totals minus kept).
type idxPlan struct {
	topics    []idxTopic
	omitted   int
	titles    []string
	keptPanel []int
	keptItem  []int
	keptAgent []int
}

// idxCodec measures one representation. overhead is the fixed frame
// including the omitted-topics marker at its worst-case upper count;
// markerCost reserves each topic's markers at total counts (actuals
// only shrink); identity/panel/item/agent costs include their separator byte.
// itemCost also charges a held item's own marker or held-ID list entry,
// with firstHeld adding that list's frame once per topic.
type idxCodec struct {
	overhead     func(topics []idxTopic, omittedUpper int) int
	identityCost func(t idxTopic) int
	markerCost   func(t idxTopic) int
	fitTitle     func(t idxTopic, avail int) string
	titleCost    func(fitted string) int
	panelCost    func(p idxPanel, first bool) int
	agentCost    func(a boardIndexAgent, first bool) int
	itemCost     func(it idxItem, first, firstHeld, detailed bool) int
}

// allocateIdx drops over-budget identities wherever they sit, then tail
// topics while reserved identities/markers overflow, fits titles in
// order, then whole nested elements in order (stopping each list at its
// first element that does not fit).
func allocateIdx(topics []idxTopic, omitted int, c idxCodec) idxPlan {
	omitted = max(omitted, 0)
	if len(topics) > boardIndexMaxTopics {
		omitted += len(topics) - boardIndexMaxTopics
		topics = topics[:boardIndexMaxTopics]
	}
	identity := make([]int, len(topics))
	marker := make([]int, len(topics))
	kept := topics[:0]
	keptIdentity, keptMarker := identity[:0], marker[:0]
	for i, t := range topics {
		identity[i], marker[i] = c.identityCost(t), c.markerCost(t)
		if identity[i] > boardIndexMaxBytes {
			omitted++
			continue
		}
		kept = append(kept, t)
		keptIdentity, keptMarker = append(keptIdentity, identity[i]), append(keptMarker, marker[i])
	}
	topics, identity, marker = kept, keptIdentity, keptMarker
	used := func() int {
		u := c.overhead(topics, omitted+len(topics))
		for i := range topics {
			u += identity[i] + marker[i]
		}
		return u
	}
	for len(topics) > 0 && used() > boardIndexMaxBytes {
		topics, identity, marker = topics[:len(topics)-1], identity[:len(identity)-1], marker[:len(marker)-1]
		omitted++
	}
	remaining, plan := used(), idxPlan{
		topics: topics, omitted: omitted, titles: make([]string, len(topics)),
		keptPanel: make([]int, len(topics)), keptItem: make([]int, len(topics)),
		keptAgent: make([]int, len(topics)),
	}
	for i, t := range topics {
		plan.titles[i] = c.fitTitle(t, boardIndexMaxBytes-remaining)
		remaining += c.titleCost(plan.titles[i])
	}
	for i, t := range topics {
		keptHeld := 0
		if t.detailed {
			for _, p := range t.panels {
				cost := c.panelCost(p, plan.keptPanel[i] == 0)
				if remaining+cost > boardIndexMaxBytes {
					break
				}
				remaining, plan.keptPanel[i] = remaining+cost, plan.keptPanel[i]+1
			}
		}
		for _, it := range t.items {
			cost := c.itemCost(it, plan.keptItem[i] == 0, keptHeld == 0, t.detailed)
			if remaining+cost > boardIndexMaxBytes {
				break
			}
			remaining, plan.keptItem[i] = remaining+cost, plan.keptItem[i]+1
			if it.held {
				keptHeld++
			}
		}
		if t.detailed {
			for _, a := range t.agents {
				cost := c.agentCost(a, plan.keptAgent[i] == 0)
				if remaining+cost > boardIndexMaxBytes {
					break
				}
				remaining, plan.keptAgent[i] = remaining+cost, plan.keptAgent[i]+1
			}
		}
	}
	return plan
}

// fitPrefix returns the longest rune-boundary prefix of s satisfying
// the monotonic fits predicate. Callers cap the search at the byte
// budget (each rune costs at least one encoded byte), so probes only
// marshal bounded chunks, never an oversized title whole.
func fitPrefix(s string, budget int, fits func(string) bool) string {
	trunc := func(n int) string {
		p := s[:n]
		for len(p) > 0 && !utf8.ValidString(p) {
			p = p[:len(p)-1]
		}
		return p
	}
	lo, hi := 0, min(len(s), budget)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if fits(trunc(mid)) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return trunc(lo)
}
func idxJSONLen(v any) int {
	raw, _ := json.Marshal(v)
	return len(raw)
}
func jsonIdxCodec() idxCodec {
	frag := func(format string, n int) int {
		if n == 0 {
			return 0
		}
		return len(fmt.Sprintf(format, n))
	}
	elem := func(v any, frame string, first bool) int {
		n := idxJSONLen(v) + 1
		if first {
			n += len(frame)
		}
		return n
	}
	return idxCodec{
		overhead: func(topics []idxTopic, upper int) int {
			u := len(`{"touched":[]}`)
			for _, t := range topics {
				if !t.detailed {
					u += len(`,"other_open":[]`)
					break
				}
			}
			return u + frag(`,"omitted_topics":%d`, upper)
		},
		identityCost: func(t idxTopic) int {
			if t.detailed {
				return elem(boardIndexTopic{Topic: t.stem, State: t.state, RubberStamp: t.stamped}, "", false)
			}
			return elem(boardIndexTopicSummary{Topic: t.stem, State: t.state, RubberStamp: t.stamped}, "", false)
		},
		markerCost: func(t idxTopic) int {
			n := frag(`,"omitted_open_items":%d`, t.totalItems())
			if t.detailed {
				n += frag(`,"omitted_panels":%d`, t.totalPanels())
				n += frag(`,"omitted_agents":%d`, t.totalAgents())
			}
			return n
		},
		fitTitle: func(t idxTopic, avail int) string {
			budget := avail - len(`,"title":`)
			if t.title == "" || budget < 2 {
				return ""
			}
			return fitPrefix(t.title, budget, func(p string) bool { return idxJSONLen(p) <= budget })
		},
		titleCost: func(fitted string) int {
			if fitted == "" {
				return 0
			}
			return len(`,"title":`) + idxJSONLen(fitted)
		},
		panelCost: func(p idxPanel, first bool) int {
			return elem(boardIndexPanel{ID: p.id, Title: p.title}, `,"panels":[]`, first)
		},
		agentCost: func(a boardIndexAgent, first bool) int {
			return elem(a, `,"agents":[]`, first)
		},
		itemCost: func(it idxItem, first, firstHeld, detailed bool) int {
			if detailed {
				return elem(boardIndexItem{ID: it.id, Kind: it.kind, Title: it.title, Held: it.held}, `,"open_items":[]`, first)
			}
			n := elem(it.id, `,"open_item_ids":[]`, first)
			if it.held {
				n += elem(it.id, `,"held_item_ids":[]`, firstHeld)
			}
			return n
		},
	}
}

// executeBoardIndex projects the store index into the wire snapshot:
// touched topics detailed, the rest as open-item summaries. A touched
// key matches a canonical stem first, then a topic label (mirroring
// topic resolution). Touched is always non-nil, even with no writes.
func executeBoardIndex(index wswhiteboard.BoardIndex, touched map[string]bool) *boardIndexSnapshot {
	topics := idxTopics(index.Topics)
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
	var touchedList, otherList []idxTopic
	for _, t := range topics {
		if isTouched(t) {
			touchedList = append(touchedList, t)
		} else {
			t.detailed = false
			otherList = append(otherList, t)
		}
	}
	ordered := append(touchedList, otherList...)
	plan := allocateIdx(ordered, index.OmittedTopics, jsonIdxCodec())
	snap := &boardIndexSnapshot{Touched: make([]boardIndexTopic, 0, len(plan.topics)), OmittedTopics: plan.omitted}
	for i, t := range plan.topics {
		if t.detailed {
			topic := boardIndexTopic{
				Topic: t.stem, Title: plan.titles[i], State: t.state, RubberStamp: t.stamped,
				Agents:           t.agents[:plan.keptAgent[i]],
				OmittedAgents:    t.totalAgents() - plan.keptAgent[i],
				OmittedPanels:    t.totalPanels() - plan.keptPanel[i],
				OmittedOpenItems: t.totalItems() - plan.keptItem[i],
			}
			for _, p := range t.panels[:plan.keptPanel[i]] {
				topic.Panels = append(topic.Panels, boardIndexPanel{ID: p.id, Title: p.title})
			}
			for _, it := range t.items[:plan.keptItem[i]] {
				topic.OpenItems = append(topic.OpenItems, boardIndexItem{ID: it.id, Kind: it.kind, Title: it.title, Held: it.held})
			}
			snap.Touched = append(snap.Touched, topic)
		} else {
			summary := boardIndexTopicSummary{
				Topic: t.stem, Title: plan.titles[i], State: t.state, RubberStamp: t.stamped,
				OmittedOpenItems: t.totalItems() - plan.keptItem[i],
			}
			for _, it := range t.items[:plan.keptItem[i]] {
				summary.OpenItemIDs = append(summary.OpenItemIDs, it.id)
				if it.held {
					summary.HeldItemIDs = append(summary.HeldItemIDs, it.id)
				}
			}
			snap.OtherOpen = append(snap.OtherOpen, summary)
		}
	}
	return snap
}

// renderIdxText renders one line per topic. With framing set, segment
// costs measure the EscapeFramingCloseTags expansion (segment
// separators never complete a spanning tag, so segment costs sum to
// the escaped section). markGroups tags execute-text lines only.
func renderIdxText(topics []idxTopic, omitted int, heading string, tail func(int) string, framing, markGroups bool) string {
	cost := func(s string) int {
		if framing {
			return len(wscompact.EscapeFramingCloseTags(s))
		}
		return len(s)
	}
	identity := func(t idxTopic) string {
		s := "- " + t.stem
		if t.state != "" {
			s += " [" + t.state + "]"
		}
		if t.stamped {
			s += " [rubber-stamp]"
		}
		if markGroups {
			if t.detailed {
				s += " (touched)"
			} else {
				s += " (other)"
			}
		}
		return s
	}
	labeled := func(id, label string) string {
		if label != "" {
			return id + "=" + label
		}
		return id
	}
	itemElem := func(it idxItem, detailed bool) string {
		s := wswhiteboard.FormatID(it.id)
		if it.held {
			s += "[held]"
		}
		if !detailed {
			return s
		}
		s += it.kind
		if it.title != "" {
			s += ":" + it.title
		}
		return s
	}
	seg := func(prefix string, elem string, first bool) int {
		if first {
			return cost(prefix + elem)
		}
		return cost("," + elem)
	}
	codec := idxCodec{
		overhead: func(_ []idxTopic, upper int) int {
			u := cost(heading)
			if upper > 0 {
				u += cost(tail(upper))
			}
			return u
		},
		identityCost: func(t idxTopic) int { return cost(identity(t) + "\n") },
		markerCost: func(t idxTopic) int {
			n := 0
			if t.detailed && t.totalPanels() > 0 {
				n += cost(fmt.Sprintf(" +%d more panels", t.totalPanels()))
			}
			if t.detailed && t.totalAgents() > 0 {
				n += cost(fmt.Sprintf(" +%d more agents", t.totalAgents()))
			}
			if t.totalItems() > 0 {
				n += cost(fmt.Sprintf(" +%d more open items", t.totalItems()))
			}
			return n
		},
		fitTitle: func(t idxTopic, avail int) string {
			if t.title == "" || t.title == t.stem || avail < 1 {
				return ""
			}
			return fitPrefix(t.title, avail, func(p string) bool { return cost(" "+p) <= avail })
		},
		titleCost: func(fitted string) int {
			if fitted == "" {
				return 0
			}
			return cost(" " + fitted)
		},
		panelCost: func(p idxPanel, first bool) int { return seg(" panels=", labeled(p.id, p.title), first) },
		agentCost: func(a boardIndexAgent, first bool) int { return seg(" agents=", labeled(a.ID, a.Role), first) },
		itemCost: func(it idxItem, first, _, detailed bool) int {
			return seg(" items=", itemElem(it, detailed), first)
		},
	}
	plan := allocateIdx(topics, omitted, codec)
	var b strings.Builder
	b.WriteString(heading)
	writeList := func(label string, count int, elem func(j int) string) {
		if count == 0 {
			return
		}
		b.WriteString(label)
		for j := 0; j < count; j++ {
			if j > 0 {
				b.WriteString(",")
			}
			b.WriteString(elem(j))
		}
	}
	for i, t := range plan.topics {
		b.WriteString(identity(t))
		if plan.titles[i] != "" {
			b.WriteString(" " + plan.titles[i])
		}
		writeList(" panels=", plan.keptPanel[i], func(j int) string { return labeled(t.panels[j].id, t.panels[j].title) })
		writeList(" items=", plan.keptItem[i], func(j int) string { return itemElem(t.items[j], t.detailed) })
		writeList(" agents=", plan.keptAgent[i], func(j int) string { return labeled(t.agents[j].ID, t.agents[j].Role) })
		if t.detailed {
			if n := t.totalPanels() - plan.keptPanel[i]; n > 0 {
				fmt.Fprintf(&b, " +%d more panels", n)
			}
		}
		if n := t.totalItems() - plan.keptItem[i]; n > 0 {
			fmt.Fprintf(&b, " +%d more open items", n)
		}
		if n := t.totalAgents() - plan.keptAgent[i]; t.detailed && n > 0 {
			fmt.Fprintf(&b, " +%d more agents", n)
		}
		b.WriteString("\n")
	}
	b.WriteString(tail(plan.omitted))
	return b.String()
}
func (idx *boardIndexSnapshot) text() string {
	if idx == nil {
		return "\nboard_index:\n"
	}
	topics := make([]idxTopic, 0, len(idx.Touched)+len(idx.OtherOpen))
	for _, t := range idx.Touched {
		nt := idxTopic{
			stem: idxLine(t.Topic), title: idxLine(t.Title), state: idxLine(t.State), stamped: t.RubberStamp,
			detailed: true, omitPanels: max(t.OmittedPanels, 0), omitItems: max(t.OmittedOpenItems, 0),
			omitAgents: max(t.OmittedAgents, 0),
		}
		for _, p := range t.Panels {
			nt.panels = append(nt.panels, idxPanel{idxLine(p.ID), idxLine(p.Title)})
		}
		for _, it := range t.OpenItems {
			nt.items = append(nt.items, idxItem{it.ID, idxLine(it.Kind), idxLine(it.Title), it.Held})
		}
		for _, a := range t.Agents {
			nt.agents = append(nt.agents, boardIndexAgent{ID: idxLine(a.ID), Role: idxLine(a.Role)})
		}
		topics = append(topics, nt)
	}
	for _, s := range idx.OtherOpen {
		nt := idxTopic{
			stem: idxLine(s.Topic), title: idxLine(s.Title), state: idxLine(s.State), stamped: s.RubberStamp,
			omitItems: max(s.OmittedOpenItems, 0),
		}
		for _, id := range s.OpenItemIDs {
			nt.items = append(nt.items, idxItem{id: id, held: slices.Contains(s.HeldItemIDs, id)})
		}
		topics = append(topics, nt)
	}
	return renderIdxText(topics, idx.OmittedTopics, "\nboard_index:\n", func(n int) string {
		if n <= 0 {
			return ""
		}
		return fmt.Sprintf("+%d more topics\n", n)
	}, false, true)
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
	return renderIdxText(idxTopics(index.Topics), index.OmittedTopics, "\n### Whiteboard topics\n", func(n int) string {
		if n <= 0 {
			return ""
		}
		return fmt.Sprintf("+%d more open topics — call %s\n", n, tool)
	}, true, false)
}
