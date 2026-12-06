package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestInsightsEditorialSoftNormalization(t *testing.T) {
	pack := insightsEvidencePack{Snapshot: reportTestDocument().Snapshot}
	for i := 0; i < 30; i++ {
		pack.Evidence = append(pack.Evidence, insightsEvidence{ID: strings.Repeat("e", i+1), Quote: "authentic", SourceRef: strings.Repeat("한", 1100)})
	}
	pack.Evidence = append([]insightsEvidence{{}, pack.Evidence[0]}, pack.Evidence...)
	e := editorialFixture(pack)
	s := e.Sections[4]
	s.Summary = insightsPassage{Text: "Keep 'fabricated' observation", Cites: []string{"", "missing", "e", "e"}}
	s.Loop = []insightsPassage{{Text: "misplaced"}}
	s.Underused = s.Items
	it := &s.Items[0]
	it.Title.Text = strings.Repeat("한", 200)
	it.Body.Text = strings.Repeat("글", 1800)
	it.Code = &insightsPassage{Text: "misplaced"}
	it.Quote = &insightsEditorialQuote{Text: "fabricated", EvidenceID: "e"}
	it.Figures = nil
	for i := 0; i < 7; i++ {
		it.Figures = append(it.Figures, insightsReportFigure{MetricKey: "metrics.sessions", Label: "최근 7일 'private quote' 도구 오류율"})
	}
	it.Figures = append([]insightsReportFigure{{MetricKey: "unknown"}}, it.Figures...)
	for i := 0; i < 30; i++ {
		it.Body.Cites = append(it.Body.Cites, strings.Repeat("e", i+1))
	}
	for len(s.Items) < 10 {
		s.Items = append(s.Items, *it)
	}
	e.Sections = []insightsEditorialSection{s, e.Sections[0], s, {ID: "99", Summary: insightsPassage{Text: "invalid"}}}
	raw := editorialJSON(t, e)
	raw = strings.Replace(raw, `"sections":`, `"unknown":true,"sections":`, 1)
	normalized, err := decodeInsightsEditorial("preface\n```json\n"+raw+"\n``` trailing", pack)
	if err != nil {
		t.Fatal(err)
	}
	if len(normalized.Sections) != 2 || normalized.Sections[0].ID != "01" || normalized.Sections[1].ID != "05" {
		t.Fatal(normalized)
	}
	section := normalized.Sections[1]
	item := section.Items[0]
	if len(section.Items) != 8 || len(section.Loop) != 0 || len(section.Underused) != 0 || item.Code != nil || item.Quote != nil || len(item.Figures) != 4 || len(item.Body.Cites) != 12 || utf8.RuneCountInString(item.Title.Text) != 160 || utf8.RuneCountInString(item.Body.Text) != 1600 {
		t.Fatalf("limits: %+v", item)
	}
	if strings.Contains(section.Summary.Text, "fabricated") || len(section.Summary.Warnings) == 0 || strings.Contains(item.Figures[0].Label, "private") || !strings.Contains(item.Figures[0].Label, "7") {
		t.Fatal(section)
	}
	before, _ := json.Marshal(normalized)
	if err := normalized.validate(pack); err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(normalized)
	if string(before) != string(after) {
		t.Fatal("not idempotent")
	}
	doc := reportTestDocument()
	doc.SchemaVersion = 2
	doc.Editorial = normalized
	doc.Evidence = pack.Evidence
	doc.Generation = &insightsReportGeneration{Harness: "codex", Model: "test"}
	doc.Figures = []insightsReportFigure{{MetricKey: "unknown"}, {MetricKey: "metrics.sessions", Label: "최근 7일 오류율"}}
	html, _, _, err := renderInsightsReport(doc, insightsReportPrivacy{}, nil)
	if err != nil || !strings.Contains(string(html), "d-ir-number-warning") || strings.Contains(string(html), "fabricated") {
		t.Fatalf("render: %v", err)
	}
	if len(normalizeInsightsEvidence(pack.Evidence)) != 24 {
		t.Fatal("evidence cap")
	}
}

func TestInsightsEditorialUTF8ReplyBounds(t *testing.T) {
	for _, size := range []int{70000, insightsEditorialReplyBytes} {
		raw := `{"sections":[{"id":"07","summary":{"text":"` + strings.Repeat("한", 22000) + `"}}]}`
		raw += strings.Repeat(" ", size-len(raw))
		if _, err := decodeInsightsEditorial(raw, insightsEvidencePack{}); err != nil {
			t.Fatal(err)
		}
	}
	for _, raw := range []string{"", "{", "null", `{}`, `{"sections":[]}`, `{"sections":[{"id":"99"}]}`, strings.Repeat(" ", insightsEditorialReplyBytes+1)} {
		if _, err := decodeInsightsEditorial(raw, insightsEvidencePack{}); err == nil {
			t.Fatal("accepted invalid reply")
		}
	}
}

func TestInsightsReportFatalGuardsRemain(t *testing.T) {
	if validInsightsReportRuntime([]byte("</ScRiPt>")) {
		t.Fatal("script guard")
	}
	for _, raw := range []string{"<html></html>", `<script data-report-private>{bad}</script>`} {
		if _, err := shareableInsightsReport([]byte(raw)); err == nil {
			t.Fatal("privacy failed open")
		}
	}
	doc := reportTestDocument()
	if _, _, _, err := renderInsightsReport(doc, insightsReportPrivacy{}, []byte(strings.Repeat(" ", insightsReportMaxBytes))); err == nil {
		t.Fatal("HTML cap")
	}
}

func TestInsightsEditorialQuoteCrossingLimit(t *testing.T) {
	pack := insightsEvidencePack{Evidence: []insightsEvidence{{ID: "e", Quote: "private authentic quotation"}}}
	e := insightsEditorial{Sections: []insightsEditorialSection{{ID: "02", Summary: insightsPassage{Text: strings.Repeat("x", 1590) + " 'private authentic quotation'", Cites: []string{"e"}}}}}
	if err := normalizeInsightsEditorial(&e, pack); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(e.Sections[0].Summary.Text, "private") {
		t.Fatal("partial private quotation retained")
	}
	if _, err := decodeInsightsEditorial(`{"sections":[{"id":"01","items":[{}]}]}`, pack); err == nil {
		t.Fatal("empty content accepted")
	}
}

func TestInsightsEditorialOverlappingQuotes(t *testing.T) {
	for _, text := range []string{`'alpha “beta”'`, `“x 'secret” leaked text'`, strings.Repeat("x", 1590) + `'prefix "inner" suffix'`, `'secret' ` + strings.Repeat("x", 1580) + `'secret'`} {
		pack := insightsEvidencePack{Evidence: []insightsEvidence{{ID: "e", Quote: `prefix "inner" suffix secret” leaked text secret`}}}
		e := insightsEditorial{Sections: []insightsEditorialSection{{ID: "02", Summary: insightsPassage{Text: "Keep " + text, Cites: []string{"e"}}}}}
		if err := normalizeInsightsEditorial(&e, pack); err != nil {
			t.Fatal(err)
		}
		before, _ := json.Marshal(e)
		if err := normalizeInsightsEditorial(&e, pack); err != nil {
			t.Fatal(err)
		}
		after, _ := json.Marshal(e)
		if string(before) != string(after) {
			t.Fatal("not idempotent", text)
		}
		p := e.Sections[0].Summary
		if !insightsPassageView(p, nil).FullOnly && (strings.Contains(p.Text, "secret") || strings.Contains(p.Text, "prefix")) {
			t.Fatal("quote leakage", p.Text)
		}
		figures := normalizeInsightsFigures([]insightsReportFigure{{MetricKey: "metrics.sessions", Label: text}}, reportTestDocument().Snapshot, 4)
		if strings.Contains(figures[0].Label, "secret") || strings.Contains(figures[0].Label, "alpha") {
			t.Fatal("figure quotation leakage")
		}
	}
	if _, err := decodeInsightsEditorial(`{"note":"preamble"} {"sections":[{"id":"07","summary":{"text":"usable"}}]}`, insightsEvidencePack{}); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeInsightsEditorial(`{"sections":[{"id":"03","loop":[{}]}]}`, insightsEvidencePack{}); err == nil {
		t.Fatal("empty loop accepted")
	}
}

func TestInsightsQuoteRangesRepeatedQuotePayload(t *testing.T) {
	const repetitions = 4096
	payload := "Keep " + strings.Repeat("'x' ", repetitions)

	var ranges [][2]int
	allocs := testing.AllocsPerRun(3, func() {
		ranges = insightsQuoteRanges(payload)
	})
	if allocs > 20000 {
		t.Fatalf("repeated quotes used %.0f allocations", allocs)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	ranges = insightsQuoteRanges(payload)
	runtime.ReadMemStats(&after)
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 32<<20 {
		t.Fatalf("repeated quotes allocated %d bytes", allocated)
	}
	if len(ranges) != repetitions {
		t.Fatalf("got %d quote ranges, want %d", len(ranges), repetitions)
	}
	for i, r := range ranges {
		start := 5 + i*4
		if r != [2]int{start, start + 3} {
			t.Fatalf("range %d = %v, want [%d %d]", i, r, start, start+3)
		}
	}
	figures := normalizeInsightsFigures([]insightsReportFigure{{MetricKey: "metrics.sessions", Label: payload}}, reportTestDocument().Snapshot, 1)
	if len(figures) != 1 || figures[0].Label != "Keep" {
		t.Fatalf("normalized repeated quote payload = %+v", figures)
	}
}

func TestInsightsEditorialSingleSectionJob(t *testing.T) {
	d, _, _ := seedEditorialHost(t)
	d.director.pool = fakeCompanionPool{exec: func(_ context.Context, _ CompanionEphemeralRequest) (string, error) {
		return `{"sections":[{"id":"08","summary":{"text":"ending only"}}]}`, nil
	}}
	response := reportRequest(t, d, "POST", "/api/insights/jobs", `{"llm":true,"harness":"codex"}`)
	var started map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	job := waitReportJob(t, d, started["job_id"])
	d.closeInsightsReports()
	if job.Status == "failed" || job.ReportID == "" {
		t.Fatalf("job=%+v", job)
	}
	rows := d.insightsReports.list()
	if len(rows) != 1 || rows[0].Persona != "" || rows[0].Teaser != "" {
		t.Fatal(rows)
	}
}

func TestInsightsEditorialCorrectionsAlwaysWarn(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*insightsEditorial, *insightsEvidencePack)
		target string
	}{
		{"summary truncation", func(e *insightsEditorial, p *insightsEvidencePack) {
			e.Sections[0].Summary.Text = strings.Repeat("한", 1601)
		}, "summary"},
		{"title truncation", func(e *insightsEditorial, p *insightsEvidencePack) {
			e.Sections[0].Items[0].Title.Text = strings.Repeat("한", 161)
		}, "title"},
		{"item cap", func(e *insightsEditorial, p *insightsEvidencePack) {
			for len(e.Sections[0].Items) < 9 {
				e.Sections[0].Items = append(e.Sections[0].Items, e.Sections[0].Items[0])
			}
		}, "summary"},
		{"loop cap", func(e *insightsEditorial, p *insightsEvidencePack) {
			e.Sections[0].ID = "03"
			for i := 0; i < 9; i++ {
				e.Sections[0].Loop = append(e.Sections[0].Loop, insightsPassage{Text: "loop"})
			}
		}, "summary"},
		{"loop truncation", func(e *insightsEditorial, p *insightsEvidencePack) {
			e.Sections[0].ID = "03"
			e.Sections[0].Loop = []insightsPassage{{Text: strings.Repeat("한", 161)}}
		}, "loop"},
		{"misplaced loop", func(e *insightsEditorial, p *insightsEvidencePack) {
			e.Sections[0].Loop = []insightsPassage{{Text: "loop"}}
		}, "summary"},
		{"misplaced underused", func(e *insightsEditorial, p *insightsEvidencePack) { e.Sections[0].Underused = e.Sections[0].Items }, "summary"},
		{"misplaced code", func(e *insightsEditorial, p *insightsEvidencePack) {
			e.Sections[0].Items[0].Code = &insightsPassage{Text: "code"}
		}, "body"},
		{"misplaced quote", func(e *insightsEditorial, p *insightsEvidencePack) {
			e.Sections[0].Items[0].Quote = &insightsEditorialQuote{Text: "quote"}
		}, "body"},
		{"figure quote cleanup", func(e *insightsEditorial, p *insightsEvidencePack) {
			e.Sections[0].Items[0].Figures = []insightsReportFigure{{MetricKey: "metrics.sessions", Label: `caption 'private'`}}
		}, "body"},
		{"figure truncation", func(e *insightsEditorial, p *insightsEvidencePack) {
			e.Sections[0].Items[0].Figures = []insightsReportFigure{{MetricKey: "metrics.sessions", Label: strings.Repeat("한", 161)}}
		}, "body"},
		{"quote truncation", func(e *insightsEditorial, p *insightsEvidencePack) {
			p.Evidence = []insightsEvidence{{ID: "e", Quote: strings.Repeat("한", 481)}}
		}, "summary"},
		{"source truncation", func(e *insightsEditorial, p *insightsEvidencePack) {
			p.Evidence = []insightsEvidence{{ID: "e", SourceRef: strings.Repeat("한", 1025)}}
		}, "summary"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := insightsEditorial{Sections: []insightsEditorialSection{{ID: "01", Summary: insightsPassage{Text: "summary"}, Items: []insightsEditorialItem{{Title: insightsPassage{Text: "title"}, Body: insightsPassage{Text: "body"}}}}}}
			pack := insightsEvidencePack{Snapshot: reportTestDocument().Snapshot}
			tc.mutate(&e, &pack)
			if err := normalizeInsightsEditorial(&e, pack); err != nil {
				t.Fatal(err)
			}
			s := e.Sections[0]
			p := s.Summary
			switch tc.target {
			case "title":
				p = s.Items[0].Title
			case "body":
				p = s.Items[0].Body
			case "loop":
				p = s.Loop[0]
			}
			if len(p.Warnings) == 0 || p.Warnings[0].Code != "editorial_normalized" {
				t.Fatal("missing correction warning", p)
			}
		})
	}
}

func TestInsightsEditorialCombinedWarningsIdempotent(t *testing.T) {
	e := insightsEditorial{Sections: []insightsEditorialSection{{ID: "01", Items: []insightsEditorialItem{{Body: insightsPassage{Text: "Observed 999999 sessions"}, Figures: []insightsReportFigure{{MetricKey: "unknown"}}}}}}}
	pack := insightsEvidencePack{}
	if err := normalizeInsightsEditorial(&e, pack); err != nil {
		t.Fatal(err)
	}
	first, _ := json.Marshal(e)
	if err := normalizeInsightsEditorial(&e, pack); err != nil {
		t.Fatal(err)
	}
	second, _ := json.Marshal(e)
	if string(first) != string(second) {
		t.Fatalf("warning order differs: %s / %s", first, second)
	}
	w := e.Sections[0].Items[0].Body.Warnings
	if len(w) != 2 || w[0].Code != "editorial_normalized" || w[1].Code != "unverified_number" {
		t.Fatal(w)
	}
}

func TestInsightsEditorialIsolatedStructuralWarnings(t *testing.T) {
	section := func(id string) insightsEditorialSection {
		return insightsEditorialSection{ID: id, Summary: insightsPassage{Text: "Usable observation"}}
	}
	for _, tc := range []struct {
		name     string
		sections []insightsEditorialSection
		ids      string
	}{
		{"reorder", []insightsEditorialSection{section("02"), section("01")}, "01,02"},
		{"duplicate", []insightsEditorialSection{section("01"), section("01")}, "01"},
		{"invalid", []insightsEditorialSection{section("01"), section("99")}, "01"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := insightsEditorial{Sections: tc.sections}
			if err := normalizeInsightsEditorial(&e, insightsEvidencePack{}); err != nil {
				t.Fatal(err)
			}
			ids := []string{}
			for _, s := range e.Sections {
				ids = append(ids, s.ID)
			}
			if strings.Join(ids, ",") != tc.ids {
				t.Fatal("unexpected sections", ids)
			}
			assertInsightsCorrectionOnly(t, e.Sections[0].Summary)
		})
	}
	t.Run("empty item", func(t *testing.T) {
		s := section("01")
		s.Items = []insightsEditorialItem{{}, {Body: insightsPassage{Text: "Surviving item"}}}
		e := insightsEditorial{Sections: []insightsEditorialSection{s}}
		if err := normalizeInsightsEditorial(&e, insightsEvidencePack{}); err != nil {
			t.Fatal(err)
		}
		got := e.Sections[0]
		if len(got.Items) != 1 || got.Items[0].Body.Text != "Surviving item" {
			t.Fatal(got)
		}
		assertInsightsCorrectionOnly(t, got.Summary)
		if len(got.Items[0].Body.Warnings) != 0 {
			t.Fatal("unrelated warning")
		}
	})
	t.Run("empty loop", func(t *testing.T) {
		s := section("03")
		s.Loop = []insightsPassage{{}, {Text: "Surviving loop"}}
		e := insightsEditorial{Sections: []insightsEditorialSection{s}}
		if err := normalizeInsightsEditorial(&e, insightsEvidencePack{}); err != nil {
			t.Fatal(err)
		}
		got := e.Sections[0]
		if len(got.Loop) != 1 || got.Loop[0].Text != "Surviving loop" {
			t.Fatal(got)
		}
		assertInsightsCorrectionOnly(t, got.Summary)
		if len(got.Loop[0].Warnings) != 0 {
			t.Fatal("unrelated warning")
		}
	})
}

func TestInsightsEditorialIsolatedEvidenceWarnings(t *testing.T) {
	valid := insightsEvidence{ID: "valid", Quote: "Authentic excerpt"}
	excess := []insightsEvidence{}
	for i := 0; i < 25; i++ {
		excess = append(excess, insightsEvidence{ID: fmt.Sprintf("e%02d", i), Quote: "Authentic excerpt"})
	}
	for _, tc := range []struct {
		name     string
		evidence []insightsEvidence
		count    int
		last     string
	}{
		{"invalid", []insightsEvidence{{ID: "", Quote: "Invalid excerpt"}, valid}, 1, "valid"},
		{"duplicate", []insightsEvidence{valid, {ID: "valid", Quote: "Duplicate excerpt"}}, 1, "valid"},
		{"excess", excess, 24, "e23"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pack := insightsEvidencePack{Evidence: tc.evidence}
			e := insightsEditorial{Sections: []insightsEditorialSection{{ID: "01", Summary: insightsPassage{Text: "Usable observation"}}}}
			if err := normalizeInsightsEditorial(&e, pack); err != nil {
				t.Fatal(err)
			}
			got := normalizeInsightsEvidence(pack.Evidence)
			if len(got) != tc.count || got[len(got)-1].ID != tc.last || got[0].Quote != "Authentic excerpt" {
				t.Fatal(got)
			}
			assertInsightsCorrectionOnly(t, e.Sections[0].Summary)
		})
	}
}

func assertInsightsCorrectionOnly(t *testing.T, p insightsPassage) {
	t.Helper()
	if len(p.Warnings) != 1 || p.Warnings[0].Code != "editorial_normalized" || p.Warnings[0].Token != "Unsupported editorial content omitted" {
		t.Fatalf("expected only fixed correction marker: %+v", p.Warnings)
	}
}
