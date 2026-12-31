package wswhiteboard

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// BoardIndex is a detached, metadata-only projection of one board: topics
// by canonical key and label, current state, the latest version of each
// panel (ID + cached name), and open items (ID + class + title).
// Touched topics and all restore topics also carry explicit agent links. It carries
// no panel or entry bodies. Open items on user hold carry Held, and topics
// the user put on rubber-stamp carry RubberStamp, never its quote.
type BoardIndex struct {
	Topics        []IndexTopic
	OmittedTopics int
}

type IndexTopic struct {
	Topic            string
	Title            string
	State            string
	RubberStamp      bool
	Panels           []IndexPanel
	OpenItems        []IndexItem
	Agents           []IndexAgent
	OmittedPanels    int
	OmittedOpenItems int
	OmittedAgents    int
}

// IndexAgent keeps the bare reply ID used in resident relation facts.
type IndexAgent = TopicAgentLink

type IndexPanel struct {
	ID    string
	Title string
}

type IndexItem struct {
	ID    int
	Kind  string
	Title string
	Held  bool
}

const (
	boardIndexTopicLimit = 15
	// boardIndexByteBudget bounds the compact rendering cost of the
	// returned projection (field lengths plus separators; see the cost
	// helpers). Topic headers are always kept; panel/item/agent tails are cut
	// in deterministic order once the budget is spent, and every cut is
	// counted in the per-topic omitted fields. A byte budget instead of
	// a fixed per-topic count avoids dropping short metadata that fits.
	boardIndexByteBudget = 4096
)

func indexTopicCost(t IndexTopic) int {
	n := len(t.Topic) + len(t.Title) + len(t.State) + 3
	if t.RubberStamp {
		n += len("rubber-stamp") + 1
	}
	return n
}

func indexPanelCost(p IndexPanel) int { return len(p.ID) + len(p.Title) + 2 }

func indexAgentCost(a IndexAgent) int {
	return len("id:") + len(a.ReplyID) + len(a.Role) + 2
}

func indexItemCost(i IndexItem) int {
	n := len(strconv.Itoa(i.ID)) + len(i.Kind) + len(i.Title) + 3
	if i.Held {
		n += len("held") + 1
	}
	return n
}

// BoardIndexRevisions identifies the resident metadata used by BoardIndex.
// Holds and rubber stamps can change without advancing Revision. Callers
// also compare Instance so reopening a board cannot reuse an old projection.
func (b *BoardDB) BoardIndexRevisions() (revision, holds, rubberStamps uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return uint64(b.generation), b.holdRev, b.rubberStampRev
}

// BoardIndex returns the best boardIndexTopicLimit topics: touched topics
// first (including closed ones), then other open topics. Within each group,
// active implementing/researching topics lead, then latest change
// descending, then canonical topic key ascending. A touched set that is
// nil or resolves to no topics selects the restore view: open topics only,
// same inner order. Summaryless and item-only topics participate like any
// other topic.
//
// The projection reads only resident metadata and the current generation's
// cached display facts; it never queries entries or panel bodies and never
// folds history. Results are memoized on the current display cache, which
// every mutation or archive replacement supersedes, so unchanged repeats
// clone the memo instead of rescanning the board. The result is fully
// detached: mutating it cannot reach board state or later reads.
func (b *BoardDB) BoardIndex(touched map[string]bool) BoardIndex {
	if b == nil {
		return BoardIndex{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.state == nil {
		return BoardIndex{}
	}
	if b.display == nil {
		// Same lazy cold initialization as the display projection, but
		// in-memory only: BoardIndex never writes persistent state.
		b.display = b.buildBoardDisplayLocked()
	}
	display := b.display
	if display.indexHoldRev != b.holdRev || display.indexRubberStampRev != b.rubberStampRev {
		// Hold and rubber-stamp writes leave the display cache in place;
		// drop memos built under an older held or stamped set.
		display.indexBase, display.indexTouchedKey, display.indexTouched = nil, nil, nil
		display.indexHoldRev, display.indexRubberStampRev = b.holdRev, b.rubberStampRev
	}

	// Canonicalize touched keys (a label resolves to its stem) once; the
	// caller's map is never retained.
	var touchedSet map[string]bool
	var touchedKey []string
	if len(touched) > 0 {
		touchedSet = make(map[string]bool, len(touched))
		touchedKey = make([]string, 0, len(touched))
		for name, on := range touched {
			if !on {
				continue
			}
			key := b.state.resolveTopic(name)
			if !touchedSet[key] {
				touchedSet[key] = true
				touchedKey = append(touchedKey, key)
			}
		}
		slices.Sort(touchedKey)
	}

	if len(touchedKey) == 0 {
		if display.indexBase == nil {
			master := b.buildBoardIndexLocked(nil)
			display.indexBase = &master
		}
		return cloneBoardIndex(display.indexBase)
	}
	if display.indexTouched == nil || !slices.Equal(display.indexTouchedKey, touchedKey) {
		master := b.buildBoardIndexLocked(touchedSet)
		display.indexTouchedKey = touchedKey
		display.indexTouched = &master
	}
	return cloneBoardIndex(display.indexTouched)
}

// cloneBoardIndex deep-copies the memo master so callers can never reach
// the memoized slices.
func cloneBoardIndex(src *BoardIndex) BoardIndex {
	if src == nil {
		return BoardIndex{}
	}
	out := BoardIndex{OmittedTopics: src.OmittedTopics}
	if src.Topics == nil {
		return out
	}
	out.Topics = make([]IndexTopic, len(src.Topics))
	for i, topic := range src.Topics {
		out.Topics[i] = topic
		out.Topics[i].Agents = slices.Clone(topic.Agents)
		if topic.Panels != nil {
			out.Topics[i].Panels = slices.Clone(topic.Panels)
		}
		if topic.OpenItems != nil {
			out.Topics[i].OpenItems = slices.Clone(topic.OpenItems)
		}
	}
	return out
}

type indexCandidate struct {
	key     string
	summary *topicDisplaySummary
	state   string // current topic state value, "" when absent
	touched bool
	active  bool
	closed  bool
	latest  time.Time
}

// compareIndexCandidates is the total topic order: touched first, then
// active, then latest change descending, then canonical key ascending.
func compareIndexCandidates(a, c indexCandidate) int {
	if a.touched != c.touched {
		if a.touched {
			return -1
		}
		return 1
	}
	if a.active != c.active {
		if a.active {
			return -1
		}
		return 1
	}
	if !a.latest.Equal(c.latest) {
		if a.latest.After(c.latest) {
			return -1
		}
		return 1
	}
	return strings.Compare(a.key, c.key)
}

// buildBoardIndexLocked computes one selection. The caller holds b.mu and
// has ensured b.display. It streams candidates into a bounded top-K list
// instead of sorting every topic, and collects open items only for the
// selected topics.
func (b *BoardDB) buildBoardIndexLocked(touchedSet map[string]bool) BoardIndex {
	state := b.state

	closed := make(map[string]bool, len(state.ClosedTopics))
	for _, name := range state.ClosedTopics {
		closed[name] = true
	}

	// Latest change per topic across items, docs, and cached facts.
	latest := make(map[string]time.Time)
	touch := func(topic, at string) {
		if topic == "" || at == "" {
			return
		}
		if parsed, err := time.Parse(time.RFC3339Nano, at); err == nil && parsed.After(latest[topic]) {
			latest[topic] = parsed
		}
	}
	for _, item := range state.Items {
		touch(item.Topic, item.ChangedAt)
	}
	for _, doc := range state.Topics {
		touch(doc.Name, doc.ChangedAt)
		touch(doc.Name, doc.RecapAt)
	}

	eligible := 0
	kept := make([]indexCandidate, 0, boardIndexTopicLimit)
	for _, key := range folderKeys(state) {
		isTouched := touchedSet[key]
		isClosed := closed[key]
		if !isTouched && isClosed {
			// Untouched closed topics never enter the index; the
			// restore view has no touched group at all.
			continue
		}
		eligible++
		summary := b.display.Topics[key]
		value := ""
		if summary != nil {
			touch(key, summary.Facts.UpdatedAt)
			if summary.Facts.State.State != nil {
				value = summary.Facts.State.State.Value
			}
		}
		cand := indexCandidate{
			key:     key,
			summary: summary,
			state:   value,
			touched: isTouched,
			active:  !isClosed && (value == StateImplementing || value == StateResearching),
			closed:  isClosed,
			latest:  latest[key],
		}
		pos, _ := slices.BinarySearchFunc(kept, cand, compareIndexCandidates)
		if pos >= boardIndexTopicLimit && len(kept) >= boardIndexTopicLimit {
			continue
		}
		kept = slices.Insert(kept, pos, cand)
		if len(kept) > boardIndexTopicLimit {
			kept = kept[:boardIndexTopicLimit]
		}
	}

	out := BoardIndex{OmittedTopics: eligible - len(kept)}
	if len(kept) == 0 {
		return out
	}

	// Open items only for selected topics, in one resident-metadata pass.
	selected := make(map[string]bool, len(kept))
	for _, cand := range kept {
		selected[cand.key] = true
	}
	held := b.heldIDsLocked()
	openItems := make(map[string][]IndexItem, len(kept))
	for _, item := range state.Items {
		if item.Status == StatusOpen && selected[item.Topic] {
			_, isHeld := slices.BinarySearch(held, item.ID)
			openItems[item.Topic] = append(openItems[item.Topic], IndexItem{ID: item.ID, Kind: item.Class, Title: item.Title, Held: isHeld})
		}
	}

	// Touched topics sort first. An unmatched set also selects the restore view.
	restore := !kept[0].touched

	// Topic headers are always kept and charged first; nested tails then
	// spend the remaining budget in topic order, panels before items and agents last.
	out.Topics = make([]IndexTopic, 0, len(kept))
	cost := 0
	for _, cand := range kept {
		topic := IndexTopic{
			Topic:       cand.key,
			Title:       state.TopicLabel(cand.key),
			State:       indexTopicState(cand.state, cand.closed),
			RubberStamp: !cand.closed && b.rubberStampQuoteLocked(cand.key) != "",
		}
		cost += indexTopicCost(topic)
		out.Topics = append(out.Topics, topic)
	}
	for i, cand := range kept {
		topic := &out.Topics[i]

		panels, panelTotal := indexPanelPrefix(cand.summary)
		for _, panel := range panels {
			panelCost := indexPanelCost(panel)
			if cost+panelCost > boardIndexByteBudget {
				break
			}
			cost += panelCost
			topic.Panels = append(topic.Panels, panel)
		}
		topic.OmittedPanels = panelTotal - len(topic.Panels)

		items := openItems[cand.key]
		slices.SortFunc(items, func(a, c IndexItem) int { return a.ID - c.ID })
		for _, item := range items {
			itemCost := indexItemCost(item)
			if cost+itemCost > boardIndexByteBudget {
				break
			}
			cost += itemCost
			topic.OpenItems = append(topic.OpenItems, item)
		}
		topic.OmittedOpenItems = len(items) - len(topic.OpenItems)

		// These are the resident links. TopicAgentRelations would re-enter b.mu.
		if cand.summary == nil || (!cand.touched && !restore) || len(cand.summary.Facts.Agents) == 0 {
			continue
		}
		links := cand.summary.Facts.Agents
		for _, id := range slices.Sorted(maps.Keys(links)) {
			agent := IndexAgent{ReplyID: id, Role: links[id]}
			agentCost := indexAgentCost(agent)
			if cost+agentCost > boardIndexByteBudget {
				break
			}
			cost += agentCost
			topic.Agents = append(topic.Agents, agent)
		}
		topic.OmittedAgents = len(links) - len(topic.Agents)
	}
	return out
}

// indexTopicState renders the explicit state: "closed" wins, then the
// current folded topic state, then "open" when no state record exists.
func indexTopicState(value string, closed bool) string {
	switch {
	case closed:
		return "closed"
	case value != "":
		return value
	default:
		return "open"
	}
}

// indexPanelPrefix returns a summary's panels in stable order — latest
// version first (by entry time, then entry ID, then panel number) — plus
// the total distinct panel count. Only the prefix whose compact cost fits
// the byte budget is cached on the immutable summary, so storage stays
// bounded no matter how many panels a topic has; the total lets callers
// count every omission. Warm repeats share the prefix without re-sorting.
func indexPanelPrefix(summary *topicDisplaySummary) ([]IndexPanel, int) {
	if summary == nil {
		return nil, 0
	}
	if summary.indexPanelsReady {
		return summary.indexPanels, summary.indexPanelTotal
	}
	type ranked struct {
		panel IndexPanel
		at    time.Time
		entry int
		num   int
	}
	rows := make([]ranked, 0, len(summary.Facts.Stream.Panels))
	for id, fact := range summary.Facts.Stream.Panels {
		if id == "" {
			continue
		}
		at, _ := time.Parse(time.RFC3339Nano, fact.Latest.At)
		rows = append(rows, ranked{
			panel: IndexPanel{ID: id, Title: fact.Name},
			at:    at,
			entry: folderNumber(fact.Latest.ID, "e"),
			num:   folderNumber(id, "p"),
		})
	}
	slices.SortFunc(rows, func(a, c ranked) int {
		if !a.at.Equal(c.at) {
			if a.at.After(c.at) {
				return -1
			}
			return 1
		}
		if a.entry != c.entry {
			return c.entry - a.entry
		}
		if a.num != c.num {
			return a.num - c.num
		}
		return strings.Compare(a.panel.ID, c.panel.ID)
	})
	total := len(rows)
	var prefix []IndexPanel
	cost := 0
	for _, row := range rows {
		panelCost := indexPanelCost(row.panel)
		if cost+panelCost > boardIndexByteBudget {
			break
		}
		cost += panelCost
		prefix = append(prefix, row.panel)
	}
	summary.indexPanels = prefix
	summary.indexPanelTotal = total
	summary.indexPanelsReady = true
	return prefix, total
}
