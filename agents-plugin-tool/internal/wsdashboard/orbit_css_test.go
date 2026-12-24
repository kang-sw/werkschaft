package wsdashboard

import (
	"strings"
	"testing"
)

// TestRailHarnessIcon pins the shared harness badge: one .hb definition keyed
// by data-h, an eight-step working SVG ring (.hbr), blinking permission ring, and failure ring.
func TestRailHarnessIcon(t *testing.T) {
	css := mustAsset(t, "dashboard.css")
	for _, want := range []string{
		`.hb[data-h="claude"]::before { content: "Cl"; }`,
		`.hb[data-h="pi-rpc"]::before { content: "Pi"; }`,
		`.hb[data-h="pi"]::before { content: "π"; }`,
		`.hb[data-h="codex"]::before { content: "Co"; }`,
		`.hb[data-h="agy"]::before { content: "Ag"; }`,
		`.hb::before { content: "??"; }`,
		".hb.sm { width: 19px; height: 12px;",
		".rail .hb.err { outline: 2px solid var(--wb-fail); }",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("dashboard.css lacks %q", want)
		}
	}
	if strings.Contains(css, ".rail .hi ") || strings.Contains(css, ".rail .hi.") {
		t.Error("dashboard.css still carries a retired per-site harness icon rule")
	}
	motion := mustAsset(t, "dashboard-motion.css")
	for _, want := range []string{".hb .hbr { position: absolute; inset: -2px;", ".ws-ring-svg rect", "animation: ws-ring-chase", "steps(8, end) infinite;"} {
		if !strings.Contains(motion, want) {
			t.Errorf("motion CSS lacks %q", want)
		}
	}
	for _, gone := range []string{"@keyframes hbspin", "@keyframes rail-nudge"} {
		if strings.Contains(css+motion, gone) {
			t.Errorf("retired harness rule %q", gone)
		}
	}
	// Masking belongs to the stationary perimeter, never to the rotating host.
	if !strings.Contains(motion, ".ws-ring-mask {") || !strings.Contains(motion, "mask-composite: exclude") {
		t.Error("stationary perimeter mask missing")
	}
	rail := mustAsset(t, "dashboard-rail.css") + mustAsset(t, "dashboard-rail-tree.css")
	var permission, ring string
	for _, rule := range motionCSSRules(stripMotionCSSComments(rail)) {
		if rule.reduced {
			continue
		}
		switch strings.TrimSpace(rule.selector) {
		case ".rail .hb.perm":
			permission = rule.body
		case ".rail .hb.perm::after":
			ring = rule.body
		}
	}
	if !strings.Contains(permission, "outline: none;") || !strings.Contains(permission, "position: relative;") {
		t.Error("the permission badge must anchor its blinking ring without an outline")
	}
	for _, want := range []string{
		`content: "";`, "position: absolute;", "pointer-events: none;",
		"border: 1.75px solid var(--ring-perm);",
		"border-radius: calc(var(--hb-r, 4.5px) + var(--perm-outset));",
		"animation: ws-perm-blink 1.0s steps(1, end) infinite;",
	} {
		if !strings.Contains(ring, want) {
			t.Errorf("permission ring lacks %q", want)
		}
	}
	tmpl := mustAsset(t, "dashboard.tmpl")
	if !strings.Contains(tmpl, `{{define "hbr-svg"}}`) || !strings.Contains(tmpl, `{{if .Approval}} perm{{else if .Working}}{{else if .Failure}} err{{end}}`) ||
		!strings.Contains(tmpl, `{{if and .Working (not .Approval)}}<span class="hbr">{{template "hbr-svg" .Child}}</span>{{end}}`) {
		t.Error("the rail row lacks the spinner ring element or the approval-over-working order")
	}
}

// TestHarnessBadgeFont pins the bundled badge font: the stylesheet declares
// it under a hashed name the page serves, and its OFL text ships beside it.
func TestHarnessBadgeFont(t *testing.T) {
	if len(harnessFontWOFF2) < 100 || string(harnessFontWOFF2[:4]) != "wOF2" {
		t.Fatalf("the embedded badge font is not a woff2 file (%d bytes)", len(harnessFontWOFF2))
	}
	if raw, err := harnessFontLicense.ReadFile("assets/harness-font/OFL.txt"); err != nil || !strings.Contains(string(raw), "SIL OPEN FONT LICENSE Version 1.1") {
		t.Errorf("the badge font's OFL text is missing: %v", err)
	}
	if css := mustAsset(t, "dashboard.css"); !strings.Contains(css, `"`+harnessFontFamily+`"`) {
		t.Errorf("dashboard.css does not name the badge font family %q", harnessFontFamily)
	}
	if !strings.Contains(harnessFontFace(), "/s/"+harnessFontName()) {
		t.Error("the badge font face does not point at the served name")
	}
}

// TestRailUnreadAttentionCSS pins the static unread wash and ring.
func TestRailUnreadAttentionCSS(t *testing.T) {
	css := mustAsset(t, "dashboard-rail.css") + mustAsset(t, "dashboard-rail-tree.css")
	for _, want := range []string{"background: var(--ring-perm);", "opacity: .16;", "box-shadow: 0 0 0 2px var(--ring-perm);"} {
		if !strings.Contains(css, want) {
			t.Errorf("static attention CSS lacks %q", want)
		}
	}
	for _, gone := range []string{"@keyframes attn-breathe", "@keyframes attn-flash"} {
		if strings.Contains(css, gone) {
			t.Errorf("retired attention loop %q", gone)
		}
	}
}

// TestRailSelectedNeonOutlineCSS pins the Variant D tonal fill + left accent bar
// on the currently selected rail session row (.rail .rs.cur, per decision (1709)=a),
// replacing the retired neon box-shadow glow without shifting layout or colliding
// with .attn (::before) or .conv-reveal-pulse (::after) pseudo-element animations.
func TestRailSelectedNeonOutlineCSS(t *testing.T) {
	css := mustAsset(t, "dashboard.css")
	for _, want := range []string{
		".rail .rs.cur {",
		"background: color-mix(in srgb, var(--wb-primary) 13%, transparent);",
		".rail .rs.cur:not(.attn)::before {",
		"width: 2.5px;",
		"background: var(--wb-primary);",
		".rail .rs.conv-reveal-pulse::after {",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("dashboard.css lacks %q", want)
		}
	}
	if strings.Contains(css, ".rail .rs.cur:not(.rdkid)::after") {
		t.Error("dashboard.css must not place .rs.cur left accent bar on ::after where .conv-reveal-pulse::after collides")
	}
}
