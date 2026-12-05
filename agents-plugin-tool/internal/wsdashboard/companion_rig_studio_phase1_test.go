package wsdashboard

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"golang.org/x/net/html"
)

func TestCompanionRigStudioPhase1LayoutAndToolbar(t *testing.T) {
	d := authFixture(t)
	req := authRequest(http.MethodGet, companionRigStudioRoute+"?pack=nonexistent_pack", "")
	req.AddCookie(authCookie(t, d))
	rec := authServe(d, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	body := rec.Body.String()
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	nodes := map[string]*html.Node{}
	attr := func(n *html.Node, key string) string {
		for _, a := range n.Attr {
			if a.Key == key {
				return a.Val
			}
		}
		return ""
	}
	has := func(n *html.Node, key string) bool {
		for _, a := range n.Attr {
			if a.Key == key {
				return true
			}
		}
		return false
	}
	var row *html.Node
	cameras := map[string]bool{}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if id := attr(n, "id"); id != "" {
			nodes[id] = n
		}
		if strings.Contains(" "+attr(n, "class")+" ", " rs-vp-row ") {
			row = n
		}
		if preset := attr(n, "data-cam-preset"); preset != "" {
			cameras[preset] = n.Data == "button"
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(doc)
	for _, id := range []string{"vp", "studioViewportCrosshair", "studioInspectorPane", "studioDrawer", "btnGridToggle", "btnPhase2Tools", "btnInspectorToggle", "segXformMode", "segXformSpace", "btnPoseReset", "btnPoseMirror", "btnPoseCopy", "btnPosePaste", "btnQuadCapture", "drawerV1Body", "drawerCalBody", "drawerSmBody", "inspBody"} {
		if nodes[id] == nil {
			t.Fatalf("missing #%s", id)
		}
	}
	vp, pane, drawer := nodes["vp"], nodes["studioInspectorPane"], nodes["studioDrawer"]
	crosshair := nodes["studioViewportCrosshair"]
	if crosshair.Parent != vp || crosshair.Data != "svg" || attr(crosshair, "aria-hidden") != "true" || attr(crosshair, "viewBox") != "0 0 16 16" {
		t.Fatal("crosshair must be a compact decorative DOM SVG inside #vp")
	}
	if row == nil || vp.Parent != row || pane.Parent != row || drawer.Parent != row.Parent {
		t.Fatal("Inspector must share only the viewport row; drawer must remain its full-width sibling")
	}
	if attr(pane, "data-collapsed") != "true" || !has(pane, "hidden") {
		t.Fatal("Inspector must start collapsed")
	}
	if attr(nodes["btnInspectorToggle"], "aria-expanded") != "false" || attr(nodes["btnInspectorToggle"], "aria-controls") != "studioInspectorPane" {
		t.Fatal("Inspector ARIA defaults")
	}
	for _, preset := range []string{"full", "upper", "face", "lhand", "rhand"} {
		if !cameras[preset] {
			t.Errorf("missing framing button %s", preset)
		}
	}
	if len(cameras) != 5 {
		t.Errorf("camera presets: %v", cameras)
	}
	if attr(nodes["btnGridToggle"], "aria-pressed") != "true" {
		t.Fatal("grid initial state differs from stage")
	}
	if !has(nodes["btnPhase2Tools"], "disabled") || attr(nodes["btnPhase2Tools"], "title") == "" {
		t.Fatal("Phase 2 slot must be disabled with a tooltip")
	}
	if strings.Contains(body, "Lock &amp; Continue with AI") || strings.Contains(body, "Lock & Continue with AI") || nodes["handoff"] != nil {
		t.Fatal("compound AI action must be absent")
	}
	tmpl, err := readCompanionRigStudioAsset("companion-rig-studio.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	for _, match := range regexp.MustCompile(`js\.companion\.rig_studio\.toolbar\.[a-z0-9_]+`).FindAllString(string(tmpl), -1) {
		for _, lang := range wsi18n.Languages() {
			if got := wsi18n.Table(lang.Code)[match]; got == match || got == "" {
				t.Errorf("missing %s in %s", match, lang.Code)
			}
		}
	}
}
