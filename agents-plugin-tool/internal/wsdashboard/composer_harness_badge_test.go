package wsdashboard

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

// TestComposerHarnessBadgeUnification pins the Part 1 hotfix: the composer
// trigger emblem, the agent HUD emblems and the compact composer emblems all
// carry the .hb class and render their label from the canonical
// .hb[data-h]::before table in dashboard.css — no duplicate JS maps and no
// duplicate CSS color tables may reappear.
func TestComposerHarnessBadgeUnification(t *testing.T) {
	now := testNow
	harnesses := []string{"agy", "claude", "codex", "werk", "pi-rpc", "pi", "openrouter", "codex_openai", "werk_openai", "mystery-box"}
	for _, h := range harnesses {
		sess := liveSession("self", "/p", now)
		sess.Registration.Harness = h
		sess.Registration.Hosted = true
		view := buildSessionView(pageInputs{Session: sess, Snapshot: liveSnap(now, wslive.Lead{}), Now: now})
		regions, err := renderSessionRegions(view, nil)
		if err != nil {
			t.Fatal(err)
		}
		page, err := renderSessionPage(view, regions, false, "")
		if err != nil {
			t.Fatal(err)
		}
		start := strings.Index(page, `id="composer-harness"`)
		if start < 0 {
			t.Fatalf("%s: composer trigger missing from page", h)
		}
		end := strings.Index(page[start:], "</button>")
		if end < 0 {
			t.Fatalf("%s: composer trigger not closed", h)
		}
		btn := page[start : start+end]
		// The emblem is empty markup keyed by data-h; the label is CSS-only.
		contains(t, h, btn, `class="hud-emblem hb" data-h="`+h+`" aria-hidden="true"></span>`)
		lacks(t, h, btn, `>`+h+`</span>`, `>{{h}}<`)
	}
}

// TestHarnessBadgeCanonicalTable pins the single source of truth: the
// .hb[data-h]::before label table in dashboard.css, and that the duplicate
// .hud-emblem[data-h] color table is gone everywhere.
func TestHarnessBadgeCanonicalTable(t *testing.T) {
	css := mustAsset(t, "dashboard.css")
	contains(t, "canonical table", css,
		`.hb::before { content: "??"; }`,
		`.hb[data-h="claude"] { --hb-fill: #d97757; --hb-ink: #fff; }`,
		`.hb[data-h="claude"]::before { content: "Cl"; }`,
		`.hb[data-h="pi-rpc"]::before { content: "Pi"; }`,
		`.hb[data-h="pi"]::before { content: "π"; }`,
		`.hb[data-h="codex"]::before { content: "Co"; }`,
		`.hb[data-h="agy"]::before { content: "Ag"; }`,
		`.hb[data-h="werk"]::before { content: "Wk"; }`,
		`.hb[data-h="codex_openai"]::before { content: "Co"; }`,
		`.hb[data-h="werk_openai"]::before { content: "Wk"; }`,
		`.hb[data-h="openrouter"]::before { content: "OR"; }`,
	)
	// Drift guard: no module may re-declare a harness table on .hud-emblem or
	// .cc-emblem, and the shared geometry hook must not carry its own
	// background again.
	lacks(t, "drift", css, `hud-emblem[data-h`, `cc-emblem[data-h`)
	composer := mustAsset(t, "dashboard-composer.css") + mustAsset(t, "dashboard-composer-hud.css")
	lacks(t, "drift", composer, `hud-emblem[data-h`)
	base := ".hud-emblem { position: relative;"
	i := strings.Index(composer, base)
	if i < 0 {
		t.Fatalf("the .hud-emblem geometry rule is missing:\n%s", composer)
	}
	j := strings.Index(composer[i:], "}")
	if j < 0 {
		t.Fatalf("the .hud-emblem geometry rule is not closed:\n%s", composer)
	}
	rule := composer[i : i+j]
	lacks(t, "geometry only", rule, "background", "color:")
}
