package wsdashboard

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"unicode/utf8"
)

func insightsTruncate(text string, limit int) string {
	r := []rune(text)
	if len(r) > limit {
		return string(r[:limit])
	}
	return text
}

func normalizeInsightsEvidence(src []insightsEvidence) []insightsEvidence {
	out := []insightsEvidence{}
	seen := map[string]bool{}
	for _, ev := range src {
		if ev.ID == "" || utf8.RuneCountInString(ev.ID) > 1024 || seen[ev.ID] {
			continue
		}
		seen[ev.ID] = true
		ev.Quote = insightsTruncate(ev.Quote, 480)
		for _, field := range []*string{&ev.Kind, &ev.SourceRef, &ev.Workspace, &ev.Date, &ev.Time} {
			*field = insightsTruncate(*field, 1024)
		}
		out = append(out, ev)
		if len(out) == 24 {
			break
		}
	}
	return out
}

func normalizeInsightsFigures(src []insightsReportFigure, snapshot InsightsOverview, limit int) []insightsReportFigure {
	out := []insightsReportFigure{}
	for _, f := range src {
		if _, ok := insightsReportMetric(snapshot, f.MetricKey); !ok {
			continue
		}
		// Remove quoted content as well as delimiters: raw evidence belongs only
		// in fields covered by the shareable privacy sanitizer.
		ranges := insightsQuoteRanges(f.Label)
		for i := len(ranges) - 1; i >= 0; i-- {
			r := ranges[i]
			f.Label = f.Label[:r[0]] + f.Label[r[1]:]
		}
		f.Label = insightsTruncate(strings.TrimSpace(f.Label), 160)
		out = append(out, f)
		if len(out) == limit {
			break
		}
	}
	return out
}

// Normalization is deterministic and idempotent, including after redaction.
// Warnings contain fixed diagnostics, never omitted private quotation text.
func normalizeInsightsEditorial(e *insightsEditorial, pack insightsEvidencePack) error {
	evidence := map[string]insightsEvidence{}
	normalizedEvidence := normalizeInsightsEvidence(pack.Evidence)
	evidenceChanged := !reflect.DeepEqual(normalizedEvidence, pack.Evidence) && len(pack.Evidence) > 0
	for _, ev := range normalizedEvidence {
		evidence[ev.ID] = ev
	}
	warn := func(p *insightsPassage) {
		for _, w := range p.Warnings {
			if w.Code == "editorial_normalized" {
				return
			}
		}
		p.Warnings = append([]insightsNumericWarning{{Code: "editorial_normalized", Token: "Unsupported editorial content omitted"}}, p.Warnings...)
	}
	passage := func(p *insightsPassage, limit int) {
		// Preserve only our fixed correction marker; recompute numeric diagnostics.
		corrected := false
		for _, w := range p.Warnings {
			corrected = corrected || w.Code == "editorial_normalized"
		}
		p.Warnings = nil
		if corrected {
			warn(p)
		}
		cites := []string{}
		seen := map[string]bool{}
		for _, c := range p.Cites {
			_, ev := evidence[c]
			_, metric := insightsReportMetric(pack.Snapshot, c)
			if c == "" || seen[c] || (!ev && !metric) || len(cites) == 12 {
				warn(p)
				continue
			}
			seen[c] = true
			cites = append(cites, c)
		}
		p.Cites = cites
		ranges := insightsQuoteRanges(p.Text)
		for i := len(ranges) - 1; i >= 0; i-- {
			r := ranges[i]
			span := p.Text[r[0]:r[1]]
			inner := strings.TrimFunc(span, func(r rune) bool { return strings.ContainsRune("\"'“”„«»‘’「」『』", r) })
			verified := false
			for _, c := range cites {
				if validateInsightsQuote(inner, c, evidence) == nil {
					verified = true
					break
				}
			}
			if !verified {
				p.Text = p.Text[:r[0]] + p.Text[r[1]:]
				warn(p)
			}
		}
		bounded := insightsTruncate(p.Text, limit)
		for _, r := range insightsQuoteRanges(p.Text) {
			if r[0] < len(bounded) && r[1] > len(bounded) {
				bounded = p.Text[:r[0]]
				warn(p)
				break
			}
		}
		if p.Text != bounded {
			warn(p)
		}
		p.Text = bounded
		p.Warnings = append(p.Warnings, insightsPassageNumbers(*p, pack.Snapshot, evidence)...)
	}
	originalIDs := []string{}
	for _, s := range e.Sections {
		originalIDs = append(originalIDs, s.ID)
	}
	sections := map[string]insightsEditorialSection{}
	for _, s := range e.Sections {
		if s.ID < "01" || s.ID > "08" || len(s.ID) != 2 {
			continue
		}
		if _, exists := sections[s.ID]; exists {
			continue
		}
		if evidenceChanged {
			warn(&s.Summary)
		}
		if s.ID != "03" {
			if len(s.Loop) > 0 {
				warn(&s.Summary)
			}
			s.Loop = nil
		}
		if s.ID != "06" {
			if len(s.Underused) > 0 {
				warn(&s.Summary)
			}
			s.Underused = nil
		}
		passage(&s.Summary, 1600)
		if len(s.Loop) > 8 {
			warn(&s.Summary)
			s.Loop = s.Loop[:8]
		}
		loop := s.Loop[:0]
		for _, p := range s.Loop {
			passage(&p, 160)
			if strings.TrimSpace(p.Text) != "" {
				loop = append(loop, p)
			} else {
				warn(&s.Summary)
			}
		}
		s.Loop = loop
		items := func(src []insightsEditorialItem) []insightsEditorialItem {
			if len(src) > 8 {
				warn(&s.Summary)
				src = src[:8]
			}
			for i := range src {
				it := &src[i]
				passage(&it.Title, 160)
				passage(&it.Body, 1600)
				figures := normalizeInsightsFigures(it.Figures, pack.Snapshot, 4)
				if !reflect.DeepEqual(figures, it.Figures) && (len(figures) > 0 || len(it.Figures) > 0) {
					warn(&it.Body)
				}
				it.Figures = figures
				if s.ID != "06" {
					if it.Code != nil {
						warn(&it.Body)
					}
					it.Code = nil
				}
				if it.Code != nil {
					passage(it.Code, 1600)
				}
				if s.ID != "05" && s.ID != "08" {
					if it.Quote != nil {
						warn(&it.Body)
					}
					it.Quote = nil
				}
				if it.Quote != nil && validateInsightsQuote(it.Quote.Text, it.Quote.EvidenceID, evidence) != nil {
					it.Quote = nil
					warn(&it.Body)
				}
			}
			usable := src[:0]
			for _, it := range src {
				if strings.TrimSpace(it.Title.Text) != "" || strings.TrimSpace(it.Body.Text) != "" || len(it.Figures) > 0 || it.Quote != nil || (it.Code != nil && strings.TrimSpace(it.Code.Text) != "") {
					usable = append(usable, it)
				} else {
					warn(&s.Summary)
				}
			}
			return usable
		}
		s.Items = items(s.Items)
		s.Underused = items(s.Underused)
		if strings.TrimSpace(s.Summary.Text) == "" && len(s.Items) == 0 && len(s.Loop) == 0 && len(s.Underused) == 0 {
			continue
		}
		sections[s.ID] = s
	}
	e.Sections = nil
	for i := 1; i <= 8; i++ {
		if s, ok := sections[fmt.Sprintf("%02d", i)]; ok {
			e.Sections = append(e.Sections, s)
		}
	}
	if len(e.Sections) == 0 {
		return fmt.Errorf("editorial has zero usable sections")
	}
	normalizedIDs := []string{}
	for _, s := range e.Sections {
		normalizedIDs = append(normalizedIDs, s.ID)
	}
	if !reflect.DeepEqual(originalIDs, normalizedIDs) {
		warn(&e.Sections[0].Summary)
	}
	return nil
}

// Merge overlapping intervals before editing so outer privacy boundaries survive.
func insightsQuoteRanges(text string) [][2]int {
	ranges := [][2]int{}
	spans := insightsQuotedSpans(text)
	seen := make(map[string]struct{}, len(spans))
	for _, span := range spans {
		if _, ok := seen[span]; ok {
			continue
		}
		seen[span] = struct{}{}
		for offset := 0; offset < len(text); {
			i := strings.Index(text[offset:], span)
			if i < 0 {
				break
			}
			start := offset + i
			ranges = append(ranges, [2]int{start, start + len(span)})
			offset = start + len(span)
		}
	}
	sort.Slice(ranges, func(i, j int) bool { return ranges[i][0] < ranges[j][0] })
	merged := [][2]int{}
	for _, r := range ranges {
		if len(merged) > 0 && r[0] < merged[len(merged)-1][1] {
			if r[1] > merged[len(merged)-1][1] {
				merged[len(merged)-1][1] = r[1]
			}
		} else {
			merged = append(merged, r)
		}
	}
	return merged
}
