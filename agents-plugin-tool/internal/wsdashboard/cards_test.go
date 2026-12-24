package wsdashboard

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// cardScripts are the page scripts that draw vendored Lucide icons.
var cardScripts = []string{"assets/cards.js", "assets/preview.js", "assets/files.js", "assets/terminal-helpers.js", "assets/terminal.js", "assets/webcard.js", "assets/webcard-native.js", "assets/dashboard.js", "assets/dashboard-layout-answers.js"}

// TestLucideIconsAreVendoredWithTheirLicense pins the vendored icon set:
// the package's license file ships beside the icons, the sprite holds a
// symbol per icon, every icon a script asks for by name is vendored, and
// every vendored icon is drawn somewhere (only the icons used are here).
func TestLucideIconsAreVendoredWithTheirLicense(t *testing.T) {
	names, body, err := lucideIcons()
	if err != nil || len(names) == 0 {
		t.Fatalf("lucideIcons = %v, %v", names, err)
	}
	license, err := lucideLicense.ReadFile("assets/lucide/LICENSE")
	if err != nil || !strings.Contains(string(license), "ISC License") || !strings.Contains(string(license), "Lucide") {
		t.Fatalf("the vendored icons ship no Lucide ISC license: %v", err)
	}
	sprite, err := lucideSprite()
	if err != nil {
		t.Fatal(err)
	}
	var scripts strings.Builder
	for _, name := range cardScripts {
		raw, err := dashboardTestAsset(name)
		if err != nil {
			t.Fatal(err)
		}
		scripts.Write(raw)
	}
	js := scripts.String()
	bandSrc, err := os.ReadFile("pageview_band.go")
	if err != nil {
		t.Fatal(err)
	}
	tmplSrc, err := os.ReadFile("assets/dashboard.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	dockSrc, err := os.ReadFile("../../frontend/src/ext-chat/docking.ts")
	if err != nil {
		t.Fatal(err)
	}
	allUsed := js + "\n" + string(bandSrc)
	for _, name := range names {
		if !strings.Contains(string(sprite), `<symbol id="l-`+name+`" viewBox="0 0 24 24">`+body[name]+`</symbol>`) || body[name] == "" || strings.Contains(body[name], "<svg") {
			t.Errorf("the sprite lacks a clean symbol for %s", name)
		}
		if !strings.Contains(allUsed, `"`+name+`"`) && !strings.Contains(string(tmplSrc), `#l-`+name) && !strings.Contains(string(dockSrc), `dockAdapter(hub, '`+name+`')`) {
			t.Errorf("the vendored icon %s is drawn by no script, template, band renderer, or docked card kind", name)
		}
	}
	vendored := map[string]bool{}
	for _, name := range names {
		vendored[name] = true
	}
	// The extracted command-card renderer owns an injected SVG icon vocabulary;
	// its action aliases are not Lucide names. Direct Lucide calls remain scanned.
	iconFields := js
	for _, name := range []string{"assets/dashboard-composer-ucmd-card.js", "assets/dashboard-composer-ucmd-card-drawer.js"} {
		cardModule, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		iconFields = strings.ReplaceAll(iconFields, string(cardModule), "")
	}
	for _, m := range regexp.MustCompile(`icon: "([a-z0-9-]+)"`).FindAllStringSubmatch(iconFields, -1) {
		if !vendored[m[1]] {
			t.Errorf("a script draws the icon %q, which is not vendored", m[1])
		}
	}
	for _, m := range regexp.MustCompile(`(?:licon\(|luIcon\(|ibtn\("[a-z -]*", |iconBtn\()"([a-z0-9-]+)"`).FindAllStringSubmatch(js, -1) {
		if !vendored[m[1]] {
			t.Errorf("a script draws the icon %q, which is not vendored", m[1])
		}
	}
	f := startPageFixture(t)
	_, page := get(t, f.base+"/s/livesession?frame=1")
	page = frameDependencies(t, page)
	for _, want := range []string{`<symbol id="l-pin" viewBox="0 0 24 24">`, "window.WsCards = {", "window.WsPreview = {"} {
		if !strings.Contains(page, want) {
			t.Errorf("the session page lacks %q", want)
		}
	}
	if _, index := get(t, f.base+"/?frame=1"); strings.Contains(frameDependencies(t, index), "window.WsCards = {") {
		t.Error("the index page, which has no board, carries the card framework")
	}
}

func TestGalleryCloseControls(t *testing.T) {
	gallery, err := dashboardTestAsset("assets/cards-gallery.js")
	if err != nil {
		t.Fatal(err)
	}
	galleryAway, err := dashboardTestAsset("assets/cards-gallery-away.js")
	if err != nil {
		t.Fatal(err)
	}
	gallery = append(gallery, galleryAway...)
	global, err := dashboardTestAsset("assets/cards-gallery-global.js")
	if err != nil {
		t.Fatal(err)
	}
	globalPanels, err := dashboardTestAsset("assets/cards-gallery-global-panels.js")
	if err != nil {
		t.Fatal(err)
	}
	global = append(global, globalPanels...)
	css, err := dashboardTestAsset("assets/dashboard-gallery.css")
	if err != nil {
		t.Fatal(err)
	}
	cssDock, err := dashboardTestAsset("assets/dashboard-gallery-dock.css")
	if err != nil {
		t.Fatal(err)
	}
	css = append(css, cssDock...)
	conversation, err := dashboardTestAsset("assets/cards-convo-strip.js")
	if err != nil {
		t.Fatal(err)
	}
	drag, err := dashboardTestAsset("assets/cards-drag.js")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(gallery), "gal-dot-close") || strings.Contains(string(global), "gal-dot-close") || strings.Contains(string(css), "gal-dot-close") {
		t.Error("the pinned gallery strip must not render or style gal-dot-close")
	}
	if !strings.Contains(string(gallery), `gal-dot-wrap`) {
		t.Error("the pinned gallery must retain its dot wrapper for layout")
	}
	if strings.Contains(string(conversation), "conv-dot-close") || strings.Contains(string(css), ".conv-dot-close") {
		t.Error("the conversation strip must not render or style conv-dot-close")
	}
	if strings.Contains(string(drag), "gal-dot-close") || strings.Contains(string(drag), "conv-dot-close") {
		t.Error("drag guards must not retain removed dot close controls")
	}
	for _, want := range []string{
		`ibtn("bc-close", "x", wsT("js.gal.global.remove"))`,
		`removeGlobalPanel(globalById(panel.id) || panel)`,
		`closeBtn.hidden = !globalWritable`,
		`makeCardMenuButton(head`,
	} {
		if !strings.Contains(string(global), want) {
			t.Errorf("global pinned card source lacks %q", want)
		}
	}
	unit, err := dashboardTestAsset("assets/cards-unit.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(unit), `ibtn("bc-close", "x", wsT("js.card.close"))`) {
		t.Error("regular cards must retain their js.card.close button")
	}
}

func TestTopicStateCannotStartCardDrag(t *testing.T) {
	drag, err := dashboardTestAsset("assets/cards-drag.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(drag)
	guard := `t.closest("button, a, input, textarea, select, summary, label, [role=\"button\"]")`
	if !strings.Contains(src, guard) {
		t.Fatalf("cards-drag interactive guard does not exclude role=button controls: %q", guard)
	}
	if strings.Index(src, guard) > strings.Index(src, "var head = t.closest") {
		t.Fatal("cards-drag resolves the topic header before excluding interactive controls")
	}
}
