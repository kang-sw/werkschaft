package wswhiteboard

import (
	"slices"
	"strings"
	"time"
)

// BoardIndex is a detached, metadata-only projection of one board for the
// whiteboard.execute response and for session restore (ticket (6134)/(6137)).
// It carries no panel or entry bodies: topics by canonical key and label,
// their current state, the latest version of each panel (pN + cached panel
// name), and open items (ID + class + title). The caller applies the actual
// byte caps and single-line formatting; this store projection only bounds
// the topic count and the nested tails so a returned value stays small.
type BoardIndex struct {
	Topics        []IndexTopic
	OmittedTopics int
}

type IndexTopic struct {
	Topic            string
	Title            string
	State            string
	Panels           []IndexPanel
	OpenItems        []IndexItem
	OmittedPanels    int
	OmittedOpenItems int
}

type IndexPanel struct {
	ID    string
	Title string
}

type IndexItem struct {
	ID    int
	Kind  string
	Title string
}

const (
	// boardIndexTopicLimit is the (6134) topic cap shared by the execute
	// response and restore representations built on this projection.
	boardIndexTopicLimit = 15
	// Nested tails are cut at the store level so a topic with very many
	// panels or open items cannot make the detached projection unbounded;
	// omitted entries are always counted. The caller still applies the
	// actual 4 KiB representation cap on top of these bounds.
	boardIndexMaxPanelsPerTopic    = 48
	boardIndexMaxOpenItemsPerTopic = 48
)

// BoardIndex returns the best boardIndexTopicLimit topics in (6134) order:
// touched topics first (including closed ones), then other open topics.
// Within each group, active implementing/researching topics lead, then
// latest change descending, then canonical topic key ascending. A nil
// touched map selects the restore view: open topics only, same inner order.
// Summaryless and item-only topics participate like any other topic.
//
// The projection reads only the resident metadata and the current
// generation's cached display facts (including summaries read at cold open);
// it never queries entries or panel bodies and never folds history. Panel
// order is computed once per cached summary and shared by warm repeats.
// The result is fully detached: mutating it cannot reach board state.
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
		b.display = buildBoardDisplay(b.state, nil, nil)
	}
	state := b.state

	// Canonicalize touched keys (a label resolves to its stem) once; the
	// caller's map is never retained.
	var touchedSet map[string]bool
	if touched != nil {
		touchedSet = make(map[string]bool, len(touched))
		for name, on := range touched {
			if on {
				touchedSet[state.resolveTopic(name)] = true
			}
		}
	}
	closed := make(map[string]bool, len(state.ClosedTopics))
	for _, name := range state.ClosedTopics {
		closed[name] = true
	}

	// Latest change per topic across items, docs, and cached facts, plus
	// open items grouped by topic in one resident-metadata pass.
	latest := make(map[string]time.Time)
	touch := func(topic, at string) {
		if topic == "" || at == "" {
			return
		}
		if parsed, err := time.Parse(time.RFC3339Nano, at); err == nil && parsed.After(latest[topic]) {
			latest[topic] = parsed
		}
	}
	openItems := make(map[string][]IndexItem)
	for _, item := range state.Items {
		touch(item.Topic, item.ChangedAt)
		if item.Status == StatusOpen {
			openItems[item.Topic] = append(openItems[item.Topic], IndexItem{ID: item.ID, Kind: item.Class, Title: item.Title})
		}
	}
	for _, doc := range state.Topics {
		touch(doc.Name, doc.ChangedAt)
		touch(doc.Name, doc.RecapAt)
	}

	type candidate struct {
		key     string
		summary *topicDisplaySummary
		state   string // current topic state value, "" when absent
		touched bool
		active  bool
		closed  bool
		latest  time.Time
	}
	var candidates []candidate
	for _, key := range folderKeys(state) {
		isTouched := touchedSet[key]
		isClosed := closed[key]
		if !isTouched && isClosed {
			// Untouched closed topics never enter the index; a nil
			// touched map (restore) has no touched group at all.
			continue
		}
		summary := b.display.Topics[key]
		value := ""
		if summary != nil {
			touch(key, summary.Facts.UpdatedAt)
			if summary.Facts.State.State != nil {
				value = summary.Facts.State.State.Value
			}
		}
		candidates = append(candidates, candidate{
			key:     key,
			summary: summary,
			state:   value,
			touched: isTouched,
			active:  !isClosed && (value == StateImplementing || value == StateResearching),
			closed:  isClosed,
			latest:  latest[key],
		})
	}
	slices.SortFunc(candidates, func(a, c candidate) int {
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
	})

	out := BoardIndex{}
	if len(candidates) > boardIndexTopicLimit {
		out.OmittedTopics = len(candidates) - boardIndexTopicLimit
		candidates = candidates[:boardIndexTopicLimit]
	}
	if len(candidates) == 0 {
		return out
	}
	out.Topics = make([]IndexTopic, 0, len(candidates))
	for _, cand := range candidates {
		topic := IndexTopic{
			Topic: cand.key,
			Title: state.TopicLabel(cand.key),
			State: indexTopicState(cand.state, cand.closed),
		}
		panels := indexPanels(cand.summary)
		kept := min(len(panels), boardIndexMaxPanelsPerTopic)
		if kept > 0 {
			topic.Panels = append(topic.Panels, panels[:kept]...)
		}
		topic.OmittedPanels = len(panels) - kept

		items := openItems[cand.key]
		slices.SortFunc(items, func(a, c IndexItem) int { return a.ID - c.ID })
		kept = min(len(items), boardIndexMaxOpenItemsPerTopic)
		if kept > 0 {
			topic.OpenItems = append(topic.OpenItems, items[:kept]...)
		}
		topic.OmittedOpenItems = len(items) - kept

		out.Topics = append(out.Topics, topic)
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

// indexPanels returns the summary's panels in stable order — latest version
// first (by its entry time, then entry ID), panel number as the final
// tie-break — computed once and cached on the immutable summary, so warm
// repeats share it without re-sorting. Callers must copy before publishing.
func indexPanels(summary *topicDisplaySummary) []IndexPanel {
	if summary == nil {
		return nil
	}
	if summary.indexPanels != nil {
		return summary.indexPanels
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
	out := make([]IndexPanel, len(rows))
	for i, row := range rows {
		out[i] = row.panel
	}
	summary.indexPanels = out
	return out
}
