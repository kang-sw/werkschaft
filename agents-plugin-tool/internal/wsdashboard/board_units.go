package wsdashboard

import (
	"html/template"
	"sync"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// BoardUnits is a source-owned immutable board and its ordered topic units.
// Theme variants are derived once and shared across non-board page renders.
// A source without units leaves this nil and keeps the HTML-parser fallback.
type BoardUnits struct {
	mu      sync.Mutex
	regions *wswhiteboard.TopicRegions
	themes  map[string]boardUnitRender
}

type boardUnitRender struct {
	region renderedRegion
	topics *boardTopics
}

// NewBoardUnits captures a structured render. The source must not mutate its
// topic slice after handing it off, just as it must not mutate cached HTML.
func NewBoardUnits(regions *wswhiteboard.TopicRegions) *BoardUnits {
	if regions == nil {
		return nil
	}
	return &BoardUnits{regions: regions, themes: map[string]boardUnitRender{}}
}

func (u *BoardUnits) rendered(theme string) boardUnitRender {
	u.mu.Lock()
	defer u.mu.Unlock()
	if theme != "light" && theme != "dark" {
		theme = ""
	}
	if r, ok := u.themes[theme]; ok {
		return r
	}
	b := &boardTopics{order: []string{}, topics: map[string]boardTopic{}, shell: string(wswhiteboard.ThemeFrames(u.regions.Shell, theme)), gaps: make([]string, 1, len(u.regions.Topics)+1)}
	for _, unit := range u.regions.Topics {
		t := boardTopic{Key: unit.ID, Hash: unit.Hash, HTML: string(wswhiteboard.ThemeFrames(unit.HTML, theme))}
		b.order = append(b.order, t.Key)
		b.topics[t.Key] = t
		b.gaps = append(b.gaps, string(unit.After()))
	}
	b.gaps[len(b.gaps)-1] += string(wswhiteboard.ThemeFrames(u.regions.Trailing(), theme))
	r := boardUnitRender{region: renderedRegion{Hash: hashBoard(b), lazy: &lazyRegion{pieces: b}}, topics: b}
	u.themes[theme] = r
	return r
}

// HTML explicitly serializes a compatibility board, memoized per theme.
func (u *BoardUnits) HTML(theme string) template.HTML {
	return u.rendered(theme).region.content()
}

// SerializationCount reports aggregate materializations across theme variants.
// It lets live-path instrumentation distinguish window output from a full board.
func (u *BoardUnits) SerializationCount() uint64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	var n uint64
	for _, r := range u.themes {
		n += r.region.lazy.serializations.Load()
	}
	return n
}
