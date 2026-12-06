package wsdashboard

import (
	"regexp"
	"strings"
)

var insightsStructure = regexp.MustCompile(`(?im)(?:\b(?:phase|stage|step|layer|tier|part|section|track|wave)\s+[0-9]+\b|[0-9]+(?:st|nd|rd|th)\b|[0-9]+(?:가지|단계|번째|순위|차|축|계층|번)|제[0-9]+|(?:^[ \t]*|[;:。!?]\s*|,\s+)(?:[0-9]+[.)]|\([0-9]+\)|\[[0-9]+\])(?:[ \t]|$))`)
var insightsIdentifier = regexp.MustCompile(`[A-Za-z0-9_.-]+`)

func insightsNonMetric(text string, start, end int) bool {
	for _, span := range insightsStructure.FindAllStringIndex(text, -1) {
		if start >= span[0] && end <= span[1] {
			return true
		}
	}
	for _, span := range insightsIdentifier.FindAllStringIndex(text, -1) {
		if start < span[0] || end > span[1] {
			continue
		}
		token := text[span[0]:span[1]]
		// A complete scientific numeric claim is still a number, not an identifier.
		if insightsNumber.FindString(token) == token {
			continue
		}
		if strings.ContainsAny(token, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") {
			return true
		}
	}
	return false
}

func insightsPassageNumbers(p insightsPassage, snapshot InsightsOverview, evidence map[string]insightsEvidence) []insightsNumericWarning {
	allowed := map[string]bool{}
	for _, cite := range p.Cites {
		if ev, ok := evidence[cite]; ok {
			allowed[ev.Date], allowed[ev.Time] = true, true
			for _, n := range insightsNumber.FindAllString(ev.Quote, -1) {
				allowed[n] = true
			}
		} else if value, ok := insightsReportMetric(snapshot, cite); ok {
			allowed[value] = true
		}
	}
	var warnings []insightsNumericWarning
	seen := map[string]bool{}
	for _, span := range insightsNumber.FindAllStringIndex(p.Text, -1) {
		token := p.Text[span[0]:span[1]]
		if !allowed[token] && !seen[token] && !insightsNonMetric(p.Text, span[0], span[1]) {
			warnings = append(warnings, insightsNumericWarning{Code: "unverified_number", Token: token})
			seen[token] = true
		}
	}
	return warnings
}

func (e *insightsEditorial) annotateNumbers(pack insightsEvidencePack) {
	evidence := map[string]insightsEvidence{}
	for _, ev := range pack.Evidence {
		evidence[ev.ID] = ev
	}
	annotate := func(p *insightsPassage) { p.Warnings = insightsPassageNumbers(*p, pack.Snapshot, evidence) }
	items := func(items []insightsEditorialItem) {
		for i := range items {
			annotate(&items[i].Title)
			annotate(&items[i].Body)
			if items[i].Code != nil {
				annotate(items[i].Code)
			}
		}
	}
	for i := range e.Sections {
		s := &e.Sections[i]
		annotate(&s.Summary)
		for j := range s.Loop {
			annotate(&s.Loop[j])
		}
		items(s.Items)
		items(s.Underused)
	}
}
