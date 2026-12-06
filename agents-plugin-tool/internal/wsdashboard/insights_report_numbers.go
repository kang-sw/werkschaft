package wsdashboard

import (
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var insightsStructure = regexp.MustCompile(`(?im)(?:\b(?:phase|stage|step|layer|tier|part|section|track|wave)\s+[0-9]+\b|[0-9]+(?:st|nd|rd|th)\b|[0-9]+(?:가지|단계|번째|순위|차|축|계층|번)|제[0-9]+|第[0-9]+(?:章|節|节|項|项|部|条|條|版|步|段階|阶段|フェーズ)|(?:^[ \t]*|[;:。!?]\s*|,\s+)(?:[0-9]+[.)]|\([0-9]+\)|\[[0-9]+\])(?:[ \t]|$))`)

func insightsDateIdentifier(token string) bool {
	if len(token) == 6 && token[:2] >= "20" && token[:2] <= "39" {
		_, err := time.Parse("060102", token)
		return err == nil
	}
	for _, layout := range []string{"2006-01-02", "2006/01/02"} {
		if _, err := time.Parse(layout, token); err == nil {
			return true
		}
	}
	return false
}

var insightsTicketIdentifier = regexp.MustCompile(`^[0-9]{6}-[A-Za-z]`)
var insightsHashIdentifier = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)
var insightsAttachedUnit = regexp.MustCompile(`^[0-9]+(?:[.][0-9]+)?(?:ms|us|ns|s|sec|m|min|h|hr|d|w|B|KB|MB|GB|TB|KiB|MiB|GiB|TiB|Hz|kHz|MHz|GHz|bps|kbps|Mbps|Gbps|px|pt|em|rem|fps|x|k|K|M|G|pct)$`)
var insightsIdentifier = regexp.MustCompile(`[A-Za-z0-9_.-]+`)

func insightsNonMetric(text string, start, end int) bool {
	// A date exemption applies only at a complete token boundary. Attached
	// measurement suffixes (including non-ASCII counters) remain numeric claims.
	next, _ := utf8.DecodeRuneInString(text[end:])
	dateBoundary := !unicode.IsLetter(next) && !unicode.IsNumber(next) && next != '_'
	if dateBoundary && insightsDateIdentifier(text[start:end]) {
		return true
	}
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
		// Issue and line references identify structure.
		if span[0] > 0 && text[span[0]-1] == '#' {
			return true
		}
		// Unit suffixes are measurements even when their spelling resembles hex.
		if insightsAttachedUnit.MatchString(token) {
			continue
		}
		// Complete scientific values remain claims, including their exponent.
		if insightsNumber.FindString(token) == token {
			continue
		}
		first := token[0]
		if first >= 'A' && first <= 'Z' || first >= 'a' && first <= 'z' {
			return true
		}
		if token == "2D" || token == "3D" || insightsTicketIdentifier.MatchString(token) {
			return true
		}
		if insightsHashIdentifier.MatchString(token) && strings.ContainsAny(token, "abcdefABCDEF") {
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
