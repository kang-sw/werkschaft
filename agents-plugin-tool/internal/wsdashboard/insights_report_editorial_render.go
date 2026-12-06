package wsdashboard

import (
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

type insightsEditorialPassageView struct {
	Warning  string
	Text     string
	Cites    []string
	FullOnly bool
}
type insightsEditorialItemView struct {
	Title, Body                      insightsEditorialPassageView
	Figures                          []wsmeta.InsightsReportTile
	Quote, Source, CopyID, CopyLabel string
	HasRuntime                       bool
	Code                             *insightsEditorialPassageView
}
type insightsEditorialSectionView struct {
	ID, Heading             string
	FullOnly                bool
	Summary                 insightsEditorialPassageView
	Items, Underused        []insightsEditorialItemView
	Loop                    []insightsEditorialPassageView
	Glance, Style, Friction bool
}

func insightsPassageView(p insightsPassage, evidence map[string]insightsEvidence, locale ...string) insightsEditorialPassageView {
	v := insightsEditorialPassageView{Text: p.Text, FullOnly: len(insightsQuotedSpans(p.Text)) > 0}
	lang := "en"
	if len(locale) > 0 {
		lang = locale[0]
	}
	if len(p.Warnings) > 0 {
		tokens := []string{}
		for _, w := range p.Warnings {
			tokens = append(tokens, w.Token)
		}
		v.Warning = wsi18n.T(lang, "js.insights.report.unverified_numbers") + ": " + strings.Join(tokens, ", ")
	}
	for _, cite := range p.Cites {
		if ev, ok := evidence[cite]; ok {
			v.Cites = append(v.Cites, ev.Workspace+" · "+ev.Date+" "+ev.Time+" UTC · "+ev.SourceRef)
		} else {
			v.Cites = append(v.Cites, cite)
		}
	}
	return v
}
func insightsEditorialViews(doc insightsReportDocument, hasRuntime bool) []insightsEditorialSectionView {
	if doc.Editorial == nil {
		return nil
	}
	selected := map[string]bool{}
	for _, id := range doc.Sections {
		selected[id] = true
	}
	evidence := map[string]insightsEvidence{}
	for _, ev := range doc.Evidence {
		evidence[ev.ID] = ev
	}
	// Literal ids keep the locale-key inventory statically inspectable.
	headings := []string{
		wsi18n.T(doc.Locale, "js.insights.report.glance"),
		wsi18n.T(doc.Locale, "js.insights.report.domains"),
		wsi18n.T(doc.Locale, "js.insights.report.work"),
		wsi18n.T(doc.Locale, "js.insights.report.highlights"),
		wsi18n.T(doc.Locale, "js.insights.report.incidents"),
		wsi18n.T(doc.Locale, "js.insights.report.prescriptions"),
		wsi18n.T(doc.Locale, "js.insights.report.horizon"),
		wsi18n.T(doc.Locale, "js.insights.report.ending"),
	}
	out := []insightsEditorialSectionView{}
	for _, section := range doc.Editorial.Sections {
		if !selected[section.ID] {
			continue
		}
		s := insightsEditorialSectionView{ID: section.ID, Heading: headings[int(section.ID[1]-'1')], FullOnly: section.ID == "08", Summary: insightsPassageView(section.Summary, evidence, doc.Locale), Glance: section.ID == "01", Style: section.ID == "03", Friction: section.ID == "05"}
		items := func(src []insightsEditorialItem, suffix string) []insightsEditorialItemView {
			result := []insightsEditorialItemView{}
			for j, item := range src {
				v := insightsEditorialItemView{Title: insightsPassageView(item.Title, evidence, doc.Locale), Body: insightsPassageView(item.Body, evidence, doc.Locale), HasRuntime: hasRuntime, CopyLabel: wsi18n.T(doc.Locale, "js.insights.report.copy"), CopyID: fmt.Sprintf("d-ir-copy-%s-%s-%d", section.ID, suffix, j)}
				for _, f := range item.Figures {
					value, _ := insightsReportMetric(doc.Snapshot, f.MetricKey)
					v.Figures = append(v.Figures, wsmeta.InsightsReportTile{MetricKey: f.MetricKey, Label: f.Label, Value: value})
				}
				if item.Quote != nil {
					ev := evidence[item.Quote.EvidenceID]
					v.Quote = item.Quote.Text
					v.Source = strings.Join([]string{ev.Workspace, ev.Date + " " + ev.Time + " UTC", ev.SourceRef}, " · ")
				}
				if item.Code != nil {
					code := insightsPassageView(*item.Code, evidence, doc.Locale)
					v.Code = &code
				}
				result = append(result, v)
			}
			return result
		}
		s.Items = items(section.Items, "item")
		s.Underused = items(section.Underused, "underused")
		for _, p := range section.Loop {
			s.Loop = append(s.Loop, insightsPassageView(p, evidence, doc.Locale))
		}
		out = append(out, s)
	}
	return out
}
