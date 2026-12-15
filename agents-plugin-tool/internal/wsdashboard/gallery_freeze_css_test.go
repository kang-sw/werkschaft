package wsdashboard

import (
	"regexp"
	"strings"
	"testing"
)

// TestGalleryFreezeContainmentCSS pins decision (3991): only an inactive
// gallery page's docked bodies, or a body the panel freeze holds off-screen,
// take content-visibility: auto; the active page keeps its transform-only
// offscreen semantics, and a maximized, focused or protection-leased unit is
// never skipped.
func TestGalleryFreezeContainmentCSS(t *testing.T) {
	raw, err := dashboardTestAsset("assets/dashboard.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	rules := regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`).FindAllStringSubmatch(css, -1)
	want := map[string]bool{}
	for _, sel := range []string{
		`.gal-page:not([data-active]) .gal-pane:not([data-wb-protected]) > section.topic:not([data-max]):not([data-has-panel-max]) > .gal-pbody:not(.tophead)`,
		`.gal-pane[data-wb-frozen]:not([data-wb-protected]) > section.topic:not([data-max]):not([data-has-panel-max]) > .gal-pbody:not(.tophead)`,
		`.gal-page:not([data-active]) .gal-pane:not([data-wb-protected]) > .bcard:not([data-max]):not(:focus-within) > .bc-in > .bc-body`,
		`.gal-pane[data-wb-frozen]:not([data-wb-protected]) > .bcard:not([data-max]):not(:focus-within) > .bc-in > .bc-body`,
		`.gal-global-page:not([data-active]):not([data-wb-protected]) > .bcard:not([data-max]):not(:focus-within) > .bc-in > .bc-body`,
	} {
		want[sel] = false
	}
	cvDecl := regexp.MustCompile(`content-visibility:\s*([^;}]+)`)
	for _, m := range rules {
		body := m[2]
		cv := cvDecl.FindStringSubmatch(body)
		if cv == nil || !strings.Contains(m[1], ".gal-") {
			continue
		}
		value := strings.TrimSpace(cv[1])
		for _, sel := range strings.Split(m[1], ",") {
			sel = strings.TrimSpace(sel)
			if !strings.Contains(sel, ".gal-pbody") && !strings.Contains(sel, ".bc-body") {
				continue
			}
			switch value {
			case "visible !important":
				continue
			case "auto !important":
			default:
				t.Errorf("gallery body selector %q takes content-visibility %q; only visible !important or auto !important are allowed", sel, value)
				continue
			}
			if _, ok := want[sel]; ok {
				want[sel] = true
			} else {
				t.Errorf("unexpected content-visibility: auto gallery selector %q", sel)
			}
			if !strings.Contains(sel, ":not([data-max])") {
				t.Errorf("selector %q can skip a maximized unit", sel)
			}
			if !strings.Contains(sel, ":not([data-wb-protected])") {
				t.Errorf("selector %q can skip a protection-leased panel", sel)
			}
			if strings.HasSuffix(sel, "> .bc-body") && !strings.Contains(sel, ":not(:focus-within)") {
				t.Errorf("card selector %q can skip a focused card", sel)
			}
			if !strings.Contains(sel, ":not([data-active])") && !strings.Contains(sel, "[data-wb-frozen]") {
				t.Errorf("selector %q is not limited to an inactive page or a frozen pane", sel)
			}
			if strings.Contains(strings.ReplaceAll(sel, ":not([data-active])", ""), "[data-active]") {
				t.Errorf("selector %q targets the active page", sel)
			}
			if !strings.Contains(body, "contain-intrinsic-block-size: auto ") {
				t.Errorf("rule for %q keeps no last laid-out size (contain-intrinsic-block-size: auto <size>)", sel)
			}
		}
	}
	for sel, seen := range want {
		if !seen {
			t.Errorf("missing content-visibility: auto rule for %q", sel)
		}
	}
	for _, keep := range []string{
		".gal-pane > section.topic > .gal-pbody { content-visibility: visible !important; }",
		".gal-global-page > .bcard > .bc-in > .bc-body { content-visibility: visible !important; }",
		".gal-page[data-active] { transform: none;",
	} {
		if !strings.Contains(css, keep) {
			t.Errorf("dashboard.css lost %q (the active page stays rendered and moves by transform alone)", keep)
		}
	}
}
