package wsdashboard

import (
	"strings"
	"testing"
)

func TestInsightsNumericWarnings(t *testing.T) {
	doc := reportTestDocument()
	doc.Generation = &insightsReportGeneration{Harness: "codex", Model: "model"}
	pack := insightsEvidencePack{Snapshot: doc.Snapshot, Metrics: map[string]string{"metrics.sessions": "12"}, Evidence: []insightsEvidence{{ID: "e001", Quote: "Completed 99 tasks with 27 checks"}}}
	for _, text := range []string{"第2章", "第2節", "第3項", "第1段階", "第2步", "第1阶段", "第2节", "第3项", "第2フェーズ", "v0.55.1", "S39-I1", "P1", "df5d87d6f", "http2", "go1.23", "UTF-8", "foo_2", "bar-3", "261206", "261206-feat-demo", "240229", "2026/12/06", "2024-02-29", "2026-12-06", "#123", "#L42", "2가지", "2단계", "2번째", "제2", "2순위", "2차", "2축", "2계층", "2번", "Phase 2", "stage 2", "v0.55.2", "L2", "T0", "F-1", "gemini-4-hydrogen", "gpt-5", "2D", "3D", "sha256", "261205-feat-foo", "deadbeef123abc", "1. First", "  1. First\n  2. Second", "Items: 1. First, 2) Second", "2) Second", "(1) First", "[2] Second", "1st", "2nd", "3rd", "11th", "99 tasks", "27 checks"} {
		p := insightsPassage{Text: text}
		if text == "99 tasks" || text == "27 checks" {
			p.Cites = []string{"e001"}
		}
		if got := insightsPassageNumbers(p, doc.Snapshot, map[string]insightsEvidence{"e001": pack.Evidence[0]}); len(got) != 0 {
			t.Errorf("%s: %+v", text, got)
		}
	}
	for _, tc := range []struct{ text, token string }{
		{"Latency 261206ms", "261206"},
		{"메모리 240229MB", "240229"},
		{"실패 261206건", "261206"},
		{"261206개", "261206"},
		{"261206회", "261206"},
		{"261206초", "261206"},
		{"261206분", "261206"},
		{"261206시간", "261206"},
		{"261206명", "261206"},
		{"261206件", "261206"},
		{"261206回", "261206"},
		{"261206秒", "261206"},
		{"261206GB", "261206"},
		{"261206%", "261206%"},
		{"2026/12/06ms", "2026/12/06"},
		{"Latency 99ms", "99"},
		{"Saved 2h", "2"},
		{"Used 99GB", "99"},
		{"지연 99ms", "99"},
		{"메모리 512MB", "512"},
		{"5件", "5"},
		{"12回", "12"},
		{"3秒", "3"},
		{"第5件", "5"},
		{"99ms", "99"},
		{"99us", "99"},
		{"99ns", "99"},
		{"99s", "99"},
		{"99sec", "99"},
		{"99m", "99"},
		{"99min", "99"},
		{"99hr", "99"},
		{"99d", "99"},
		{"99w", "99"},
		{"99B", "99"},
		{"99KB", "99"},
		{"99TB", "99"},
		{"99KiB", "99"},
		{"99MiB", "99"},
		{"99GiB", "99"},
		{"99TiB", "99"},
		{"99Hz", "99"},
		{"99kHz", "99"},
		{"99MHz", "99"},
		{"99GHz", "99"},
		{"99bps", "99"},
		{"99kbps", "99"},
		{"99Mbps", "99"},
		{"99Gbps", "99"},
		{"99px", "99"},
		{"99pt", "99"},
		{"99em", "99"},
		{"99rem", "99"},
		{"99fps", "99"},
		{"99x", "99"},
		{"99k", "99"},
		{"99K", "99"},
		{"99M", "99"},
		{"99G", "99"},
		{"99pct", "99"},
		{"2 sessions", "2"},
		{"99 tasks", "99"},
		{"99건", "99"},
		{"99회", "99"},
		{"99개", "99"},
		{"99분", "99"},
		{"99시간", "99"},
		{"99%", "99%"},
		{"3e20 sessions", "3e20"},
		{"-3 sessions", "-3"},
		{"Completed 987654 tasks", "987654"},
		{"Used 123456 tokens", "123456"},
		{"260230", "260230"},
		{"2026-02-30", "2026-02-30"},
		{"2026/13/01", "2026/13/01"},
		{"1e5 sessions", "1e5"},
		{"2.5E-3 sessions", "2.5E-3"},
	} {
		e := editorialFixture(pack)
		e.Sections[1].Summary = insightsPassage{Text: tc.text}
		decoded, err := decodeInsightsEditorial(editorialJSON(t, e), pack)
		if err != nil {
			t.Fatal(tc.text, err)
		}
		w := decoded.Sections[1].Summary.Warnings
		if len(w) != 1 || w[0].Code != "unverified_number" || w[0].Token != tc.token {
			t.Fatalf("%s: %+v", tc.text, w)
		}
		doc.SchemaVersion = 2
		doc.Editorial = decoded
		doc.Evidence = pack.Evidence
		doc.Sections = []string{"02"}
		raw, _, _, err := renderInsightsReport(doc, insightsReportPrivacy{}, nil)
		if err != nil || !strings.Contains(string(raw), `class="d-ir-number-warning"`) || !strings.Contains(string(raw), ": "+tc.token+"</small>") {
			t.Fatalf("warning not rendered: %v", err)
		}
	}
	for _, raw := range []string{"{", `{"sections":[]}`} {
		if _, err := decodeInsightsEditorial(raw, pack); err == nil {
			t.Fatal("invalid schema accepted")
		}
	}
	// Warning strings flow through html/template escaping as ordinary text.
	e := editorialFixture(pack)
	e.Sections[1].Summary.Warnings = []insightsNumericWarning{{Code: "unverified_number", Token: "<img src=x onerror=evil()>"}}
	doc.Editorial = &e
	raw, _, _, err := renderInsightsReport(doc, insightsReportPrivacy{}, nil)
	if err != nil || strings.Contains(string(raw), "<img src=x") || !strings.Contains(string(raw), "&lt;img") {
		t.Fatal("warning escaping", err)
	}
}
