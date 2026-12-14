package wswhiteboard

import (
	"bytes"
	"fmt"
	"html/template"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// aggregateUnitsOracle retains the pre-units-first board template and render
// order, including the private after separators. It must not use RenderUnits.
func aggregateUnitsOracle(t *testing.T, view View) (Regions, *TopicRegions) {
	t.Helper()
	a, err := buildAssets(wsdevassets.Embedded(), func(name string) ([]byte, error) {
		if name == "page-board.tmpl" {
			return []byte(`{{define "board"}}` + legacyBoardTemplate + `{{end}}`), nil
		}
		return embeddedAsset(name)
	}, generatedScripts{view: loadGeneratedViewScript, chart: loadGeneratedChartScript})
	if err != nil {
		t.Fatal(err)
	}
	p := pageDataBase(view, a)
	p.lazyAssets = a
	tmpl := p.tmpl
	var board, panels bytes.Buffer
	if err := tmpl.ExecuteTemplate(&board, "board", p); err != nil {
		t.Fatal(err)
	}
	for _, panel := range view.Panels {
		if err := p.tmpl.ExecuteTemplate(&panels, "panel", p.PanelOf(panel)); err != nil {
			t.Fatal(err)
		}
	}
	regions := Regions{Board: template.HTML(board.String()), Panels: template.HTML(panels.String()),
		Mermaid: p.Mermaid, Math: p.hasMath, CountPolicy: p.CountPolicy, CountAcks: p.CountAcks}
	units := collectTopicRegions(regions.Board, view.Topics, p.topicUnits)
	if units == nil {
		t.Fatal("oracle did not split")
	}
	return regions, units
}

const legacyBoardTemplate = `{{range .Topics}}{{$.TopicHTML .}}{{end}}{{template "closedmore" .}}{{range .DeferredTopics}}<template data-history-topic="{{.Name}}"{{if $.LazyHistory}} data-lazy{{end}}>{{if not $.LazyHistory}}{{$.TopicHTML .}}{{end}}</template>{{end}}{{template "reply" .}}`

func TestRenderUnitsAggregateParity(t *testing.T) {
	s := projectionFixture()
	s.Items[0].Rationale = "Math $x^2$\n\n```mermaid\ngraph TD; A-->B\n```"
	s.Topics[0].Body = "body math $x^2$\n\n```mermaid\ngraph TD; A-->B\n```"
	for i := 0; i < 12; i++ {
		s.Topics = append(s.Topics, TopicDoc{Name: fmt.Sprintf("extra-%d", i), Body: "![picture](image.png)", Recap: "summary"})
	}
	for _, state := range []*State{&s, lazyFixture(t), streamFixture(), {}} {
		for _, lazy := range []bool{false, true} {
			for _, lang := range []string{"en", "ko"} {
				view := BuildView(state, ViewInput{Layout: LayoutFull, ReplyID: "fixture", LazyHistory: lazy, Held: []int{1}})
				view.Lang = lang
				view.Panels = []Panel{{ID: "fixture", Title: "Auxiliary", Icon: "list", Rows: []PanelRow{{Text: "entry", Path: "README.md"}}}}
				want, oldUnits := aggregateUnitsOracle(t, view)
				got, units, err := RenderUnits(view, nil)
				if err != nil {
					t.Fatal(err)
				}
				if got.Board != "" || units.Board != "" {
					t.Fatal("live renderer materialized aggregate")
				}
				if units.Serialize() != want.Board || !reflect.DeepEqual(units.Topics, oldUnits.Topics) || units.Shell != oldUnits.Shell {
					t.Fatalf("lazy=%v lang=%s: unit/shell/aggregate mismatch", lazy, lang)
				}
				got.Board = want.Board
				if got != want {
					t.Fatalf("Regions mismatch: got %+v want %+v", got, want)
				}
				for _, theme := range []string{"", "light", "dark"} {
					var pieces strings.Builder
					for _, unit := range units.Topics {
						pieces.WriteString(string(ThemeFrames(unit.HTML, theme)))
						pieces.WriteString(string(ThemeFrames(unit.After(), theme)))
					}
					pieces.WriteString(string(ThemeFrames(units.Trailing(), theme)))
					if pieces.String() != string(ThemeFrames(want.Board, theme)) {
						t.Fatalf("ThemeFrames does not distribute, theme=%q", theme)
					}
				}
			}
		}
	}
}

func TestRenderUnitsReuse(t *testing.T) {
	view := BuildView(lazyFixture(t), ViewInput{Layout: LayoutFull, ReplyID: "fixture", LazyHistory: true})
	type cached struct {
		revision string
		unit     TopicUnit
	}
	cache := map[string]cached{}
	renders := 0
	reuse := func(id, revision string, render func() (TopicUnit, error)) (TopicUnit, error) {
		if old, ok := cache[id]; ok && old.revision == revision {
			return old.unit, nil
		}
		renders++
		unit, err := render()
		cache[id] = cached{revision, unit}
		return unit, err
	}
	regions, units, err := RenderUnits(view, reuse)
	if err != nil {
		t.Fatal(err)
	}
	before := renders
	next, nextUnits, err := RenderUnits(view, reuse)
	if err != nil {
		t.Fatal(err)
	}
	if next != regions || !reflect.DeepEqual(units, nextUnits) || renders != before {
		t.Fatal("reuse differs")
	}
}
