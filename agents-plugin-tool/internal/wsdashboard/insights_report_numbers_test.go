package wsdashboard

import (
	"strings"
	"testing"
)

func TestInsightsNumericWarnings(t *testing.T) {
	doc := reportTestDocument()
	doc.Generation = &insightsReportGeneration{Harness: "codex", Model: "model"}
	pack := insightsEvidencePack{Snapshot: doc.Snapshot, Metrics: map[string]string{"metrics.sessions": "12"}, Evidence: []insightsEvidence{{ID: "e001", Quote: "Completed 99 tasks with 27 checks"}}}
	for _, text := range []string{"2가지", "2단계", "2번째", "제2", "2순위", "2차", "2축", "2계층", "2번", "Phase 2", "stage 2", "v0.55.2", "L2", "T0", "F-1", "gemini-4-hydrogen", "gpt-5", "2D", "3D", "sha256", "261205-feat-foo", "deadbeef123abc", "1. First", "  1. First\n  2. Second", "Items: 1. First, 2) Second", "2) Second", "(1) First", "[2] Second", "1st", "2nd", "3rd", "11th", "99 tasks", "27 checks"} {
		p := insightsPassage{Text: text, Cites: []string{"e001"}}
		if got := insightsPassageNumbers(p, doc.Snapshot, map[string]insightsEvidence{"e001": pack.Evidence[0]}); len(got) != 0 {
			t.Errorf("%s: %+v", text, got)
		}
	}
	for _, text := range []string{"2 sessions", "99 tasks", "99건", "99회", "99개", "99분", "99시간", "99%", "3e20 sessions", "-3 sessions"} {
		e := editorialFixture(pack)
		e.Sections[1].Summary = insightsPassage{Text: text}
		decoded, err := decodeInsightsEditorial(editorialJSON(t, e), pack)
		if err != nil {
			t.Fatal(text, err)
		}
		w := decoded.Sections[1].Summary.Warnings
		if len(w) != 1 || w[0].Code != "unverified_number" {
			t.Fatalf("%s: %+v", text, w)
		}
		doc.SchemaVersion = 2
		doc.Editorial = decoded
		doc.Evidence = pack.Evidence
		doc.Sections = []string{"02"}
		raw, _, _, err := renderInsightsReport(doc, insightsReportPrivacy{}, nil)
		if err != nil || !strings.Contains(string(raw), `class="d-ir-number-warning"`) {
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
