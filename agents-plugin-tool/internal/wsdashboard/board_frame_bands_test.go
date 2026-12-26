package wsdashboard

import (
	"regexp"
	"strings"
	"testing"
)

// TestBoardTopicSkipKeepsHeadsAndSheets keeps normal board virtualization on
// body parts only. Overview previews render their entire live content.
func TestBoardTopicSkipKeepsHeadsAndSheets(t *testing.T) {
	css, err := dashboardTestAsset("assets/dashboard.css")
	if err != nil {
		t.Fatal(err)
	}
	s := string(css)
	if strings.Contains(s, "content-visibility: hidden") {
		t.Error("dashboard.css holds content-visibility: hidden")
	}
	rules := regexp.MustCompile(`\}([^{}]+)\{[^{}]*content-visibility: auto[^{}]*\}`).FindAllStringSubmatch(s, -1)
	if len(rules) == 0 {
		t.Fatal("board topic parts take no content-visibility: auto")
	}
	for _, r := range rules {
		for _, sel := range strings.Split(r[1], ",") {
			sel = strings.TrimSpace(sel)
			if !strings.Contains(sel, ":not([data-max])") {
				t.Errorf("%q skips a maximized topic or card", sel)
			}
			// A topic part takes no focus guard: a focused part is relevant to
			// the user and renders anyway, and the guard on the topic flipped
			// every part at once as focus entered it (a suspected Edge renderer crash).
			card := strings.HasSuffix(sel, "> .bc-body")
			if card != strings.Contains(sel, ":not(:focus-within)") {
				t.Errorf("%q: only a card body takes the focus guard", sel)
			}
			if !strings.Contains(sel, ":not(.tophead)") && !strings.HasSuffix(sel, "> .bc-body") {
				t.Errorf("%q may skip a head", sel)
			}
		}
	}
	for _, want := range []string{
		"section.topic[data-topic] > :not(.tophead) { contain-intrinsic-block-size: auto",
		".overview-preview-stage > section.topic[data-topic] > :not(.tophead) { content-visibility: visible !important; contain: none; }",
		".overview-preview-stage > .bcard > .bc-in > .bc-body { flex: 1 1 auto; height: auto !important; min-height: 0; content-visibility: visible !important; }",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("dashboard.css lacks %q", want)
		}
	}
}

// Safari stopped painting .wb-asks inside the virtualized runway once it was
// under content-visibility: auto / contain: paint; no rule may reach it. The
// open-question jump bar (.wb-pg-bar, pill-pager.js) is a sticky sibling of
// .wb-asks: a skipped or contained bar would not stick, so no rule may reach
// it either.
func TestBoardAsksNeverSkippedOrContained(t *testing.T) {
	css, err := dashboardTestAsset("assets/dashboard.css")
	if err != nil {
		t.Fatal(err)
	}
	s := string(css)
	for _, r := range regexp.MustCompile(`(?:^|\})([^{}]+)\{([^{}]*)\}`).FindAllStringSubmatch(s, -1) {
		sel, body := r[1], r[2]
		if !strings.Contains(sel, "section.topic") || !strings.Contains(sel, "> :not(.tophead)") ||
			strings.Contains(sel, "overview-preview-stage") || strings.Contains(sel, ":root[data-overview]") {
			continue
		}
		skips := strings.Contains(body, "content-visibility: auto") || strings.Contains(body, "contain: layout style paint")
		if skips && !strings.Contains(sel, ":not(.wb-asks)") {
			t.Errorf("%q can reach .wb-asks", strings.TrimSpace(sel))
		}
		if skips && !strings.Contains(sel, ":not(.wb-pg-bar)") {
			t.Errorf("%q can reach .wb-pg-bar", strings.TrimSpace(sel))
		}
	}
	for _, part := range []string{".wb-asks", ".wb-pg-bar"} {
		want := "section.topic[data-topic] > " + part + " { content-visibility: visible; contain: none; contain-intrinsic-block-size: none; }"
		if !strings.Contains(s, want) {
			t.Errorf("dashboard.css lacks explicit %s override %q", part, want)
		}
	}
	if strings.Contains(s, ":has(") && strings.Contains(s, "wb-asks:has(") {
		t.Error("wb-asks must not rely on :has(")
	}
}
