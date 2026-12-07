package wswhiteboard

import (
	"fmt"
	"html/template"
	"io"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// After returns the separator following this section in the board template.
// It belongs to the shell, never to a topic delta's single-element HTML.
func (u TopicUnit) After() template.HTML { return u.after }

// Trailing returns the shell bytes after the ordered topic run.
func (r *TopicRegions) Trailing() template.HTML {
	n := 0
	for _, unit := range r.Topics {
		n += len(unit.after)
	}
	return r.Shell[n:]
}

// Serialize assembles a compatibility board from its ordered pieces. Live
// rendering, hashing and windowing consume the pieces without calling it.
func (r *TopicRegions) Serialize() template.HTML {
	var out strings.Builder
	for _, unit := range r.Topics {
		out.WriteString(string(unit.HTML))
		out.WriteString(string(unit.after))
	}
	out.WriteString(string(r.Trailing()))
	return template.HTML(out.String())
}

// RenderUnits renders topics and trailing controls directly. Board is empty in
// both results; every other Regions field matches RenderRegionsWithTopics.
func RenderUnits(view View, reuse TopicReuse) (Regions, *TopicRegions, error) {
	return RenderUnitsFor(wsdevassets.Current(), view, reuse)
}

// RenderUnitsFor uses the captured source for every asset in this render.
func RenderUnitsFor(snap *wsdevassets.Snapshot, view View, reuse TopicReuse) (Regions, *TopicRegions, error) {
	a, err := loadAssetsFor(snap)
	if err != nil {
		return Regions{}, nil, fmt.Errorf("whiteboard page assets: %w", err)
	}
	view.Layout = LayoutFull
	data := pageDataBase(view, a)
	data.topicReuse, data.lazyAssets = reuse, a
	units := &TopicRegions{Topics: make([]TopicUnit, 0, len(view.Topics))}
	var shell, panels strings.Builder
	for _, topic := range view.Topics {
		unit, err := data.topicUnit(topic)
		if err != nil {
			return Regions{}, nil, fmt.Errorf("whiteboard board: %w", err)
		}
		units.Topics = append(units.Topics, unit)
		shell.WriteString(string(unit.after))
	}
	if err := data.tmpl.ExecuteTemplate(&shell, "board-shell", data); err != nil {
		return Regions{}, nil, fmt.Errorf("whiteboard board: %w", err)
	}
	for _, panel := range view.Panels {
		if err := data.tmpl.ExecuteTemplate(&panels, "panel", data.PanelOf(panel)); err != nil {
			return Regions{}, nil, fmt.Errorf("whiteboard panel %s: %w", panel.ID, err)
		}
	}
	units.Shell = template.HTML(shell.String())
	return Regions{Panels: template.HTML(panels.String()), Mermaid: data.Mermaid,
		Math: data.hasMath, CountPolicy: data.CountPolicy, CountAcks: data.CountAcks}, units, nil
}

func (p *pageData) topicUnit(t TopicView) (TopicUnit, error) {
	render := func() (TopicUnit, error) {
		previous, prevMath := p.Mermaid, p.hasMath
		p.Mermaid, p.hasMath = false, false
		p.prepareTopic(t, p.lazyAssets)
		html, err := p.renderTopicHTML(t)
		mermaid, math := p.Mermaid, p.hasMath
		p.Mermaid, p.hasMath = previous || mermaid, prevMath || math
		if err != nil {
			return TopicUnit{}, err
		}
		// The topic template ends with whitespace after </section>.
		// Keep it in the region, not in the single-element delta unit.
		section := strings.TrimRight(string(html), " \t\r\n\f")
		if !strings.HasSuffix(section, "</section>") {
			return TopicUnit{}, fmt.Errorf("topic %s: section is not the final element", t.Name)
		}
		return TopicUnit{ID: t.Name, Hash: topicHTMLHash(html), HTML: template.HTML(section), after: html[len(section):], Mermaid: mermaid, Math: math}, nil
	}
	var unit TopicUnit
	var err error
	if p.topicReuse == nil {
		unit, err = render()
	} else {
		unit, err = p.topicReuse(t.Name, p.topicRevision(t), render)
	}
	p.Mermaid = p.Mermaid || unit.Mermaid
	p.hasMath = p.hasMath || unit.Math
	return unit, err
}

// VisitLinkTargets runs the served rendering rules without retaining board
// HTML. closed preserves the closed-page preparation order (all bodies before
// section fields), including repeated links that the recorder must observe.
func VisitLinkTargets(view View, closed bool) error {
	return VisitLinkTargetsFor(wsdevassets.Current(), view, closed)
}

// VisitLinkTargetsFor uses the captured source for every asset in this render.
func VisitLinkTargetsFor(snap *wsdevassets.Snapshot, view View, closed bool) error {
	a, err := loadAssetsFor(snap)
	if err != nil {
		return fmt.Errorf("whiteboard page assets: %w", err)
	}
	view.Layout = LayoutFull
	p := pageDataBase(view, a)
	if closed {
		for _, topic := range view.Topics {
			p.prepareTopic(topic, a)
			// Only target discovery matters here. The later section pass
			// reads these finished strings without discovering more links.
			clear(p.docs)
			clear(p.entries)
		}
	} else {
		p.lazyAssets = a
	}
	for _, topic := range view.Topics {
		if _, err := p.TopicHTML(topic); err != nil {
			return err
		}
		clear(p.topicUnits)
		clear(p.docs)
		clear(p.entries)
	}
	if closed {
		return p.tmpl.ExecuteTemplate(io.Discard, "closedmore", p)
	}
	for _, topic := range view.DeferredTopics {
		if _, err := p.TopicHTML(topic); err != nil {
			return err
		}
		clear(p.topicUnits)
		clear(p.docs)
		clear(p.entries)
	}
	// The deferred run has already been visited one topic at a time.
	p.DeferredTopics = nil
	if err := p.tmpl.ExecuteTemplate(io.Discard, "board-shell", p); err != nil {
		return err
	}
	for _, panel := range view.Panels {
		if err := p.tmpl.ExecuteTemplate(io.Discard, "panel", p.PanelOf(panel)); err != nil {
			return err
		}
	}
	return nil
}
