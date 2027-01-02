package wswhiteboard

import (
	"fmt"
	"html/template"
	"slices"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// TopicEntryBody resolves exactly one panel ID. A missing panel or a panel
// outside topic returns nil rows, without an error. Published rows own their
// generation and can render concurrently, as TopicRangeRows does.
func (b *BoardDB) TopicEntryBody(topic, id string) (*TopicRangeRows, uint64, []int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	gen, held := uint64(b.generation), b.heldIDsLocked()
	if b.closed {
		return nil, gen, held, fmt.Errorf("whiteboard board DB is closed")
	}
	b.observe("entry-body-projection")
	target, ok, err := b.lookupEntryLocked(id)
	if err != nil {
		return nil, gen, held, err
	}
	if !ok || target.Topic != topic || target.Entry.Kind != EntryPanel {
		return nil, gen, held, nil
	}
	summary := b.display.Topics[topic]
	facts, err := b.rangeFactsLocked(summary, []Entry{target.Entry})
	if err != nil {
		return nil, gen, held, err
	}
	meta := boardMetadata(b.state)
	p := newDisplayProjection(meta, nil, b.display.References, b.generationLookupLocked(), slices.Clone(held), 1, b.display.ImagePaths)
	p.priorLookup = b.generationPanelPriorLookupLocked()
	doc := TopicDoc{Name: topic}
	if d := folderDoc(&meta, topic); d != nil {
		doc = *d
	}
	p.topics = []displayTopic{{doc, []Entry{target.Entry}, facts}}
	p.history = &historyContext{observe: b.opts.Observe}
	seq := folderNumber(id, "e")
	return &TopicRangeRows{FirstSeq: &seq, LastSeq: &seq, projection: p, name: topic}, gen, held, nil
}

// RenderEntryBody returns exactly the eager article's .entry-body inner HTML.
// It shares panelHTML (including historical/current diff and frame behavior),
// and never prepares a topic's other panel or document bodies.
func RenderEntryBody(rows *TopicRangeRows, in ViewInput, lang string) (template.HTML, error) {
	return RenderEntryBodyFor(wsdevassets.Current(), rows, in, lang)
}

// RenderEntryBodyFor uses the captured source for every asset in this render.
func RenderEntryBodyFor(snap *wsdevassets.Snapshot, rows *TopicRangeRows, in ViewInput, lang string) (template.HTML, error) {
	if rows == nil || rows.FirstSeq == nil {
		return "", nil
	}
	observeView(in, "render-entry-body")
	if h := rows.projection.history; h != nil && h.observe != nil {
		h.observe("render-entry-body")
	}
	a, err := loadAssetsFor(snap)
	if err != nil {
		return "", err
	}
	// Restrict reference discovery to this body and its comparison predecessor.
	// Board item/panel identities stay in the immutable base reference map.
	bodyRows, projection := *rows, *rows.projection
	projection.board.Items, projection.board.CloseResults = nil, nil
	selected := projection.topics[0]
	selected.Metadata.Body, selected.Metadata.Recap = "", ""
	selected.Facts.Head = nil
	projection.topics = []displayTopic{selected}
	bodyRows.projection = &projection
	bodyInput := in
	bodyInput.Panels = nil
	view, t := bodyRows.rangeView(bodyInput)
	for _, item := range rows.projection.board.Items {
		view.Stored[item.ID] = true
	}
	view.Lang = lang
	p := pageDataBase(view, a)
	for _, page := range append([]EntryPage{t.Stream}, t.Older...) {
		for _, run := range page.Runs {
			e := run.Entry
			if e.ID == rows.projection.topics[0].Entries[0].ID && e.Kind == EntryPanel && e.HasBody() {
				return p.panelHTML(t.Name, e, a), nil
			}
		}
	}
	return "", nil
}

// RenderTopicTailFragmentsReuse renders lazy topic sections, including capped
// closed topics, with the same template and revision rules as live SSR.
func RenderTopicTailFragmentsReuse(view View, names []string, reuse FragmentReuse) ([]TopicFragment, error) {
	return RenderTopicTailFragmentsReuseFor(wsdevassets.Current(), view, names, reuse)
}

// RenderTopicTailFragmentsReuseFor uses the captured source for every asset in this render.
func RenderTopicTailFragmentsReuseFor(snap *wsdevassets.Snapshot, view View, names []string, reuse FragmentReuse) ([]TopicFragment, error) {
	view.LazyHistory = true
	return renderTopicFragmentsReuse(snap, view, names, reuse)
}
