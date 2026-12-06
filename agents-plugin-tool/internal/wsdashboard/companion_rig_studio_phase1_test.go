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
	if !strings.Contains(body, "js.toast.copied") || !strings.Contains(body, wsi18n.T("en", "js.toast.copied")) {
		t.Fatal("Studio i18n payload must include the localized js.toast.copied value")
	}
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
	for _, id := range []string{"vp", "studioViewportCrosshair", "studioInspectorPane", "studioDrawer", "studioViewportToolbar", "btnCamMenu", "btnPoseMenu", "btnViewMenu", "btnGridToggle", "btnJointDots", "btnPipVisible", "btnInspectorToggle", "segXformMode", "btnXformSpace", "btnPoseReset", "btnPoseMirror", "btnPoseCopy", "btnPosePaste", "btnQuadCapture", "btnQuadCaptureMenu", "studioPopLayer", "packMenu", "popCamera", "popPose", "popView", "studioCaptureMenu", "btnThemeToggle", "studioChatToggle", "vpFocusName", "vpFocusBadge", "drawerV1Body", "drawerCalBody", "drawerSmBody", "inspBody"} {
		if nodes[id] == nil {
			t.Fatalf("missing #%s", id)
		}
	}
	for _, id := range []string{"btnPhase2Tools", "segXformSpace", "segTheme", "studioChatExpand"} {
		if nodes[id] != nil {
			t.Errorf("retired #%s must be absent", id)
		}
	}
	// Popover panels live in the top-level layer so no pane overflow clips them.
	layer := nodes["studioPopLayer"]
	for _, id := range []string{"packMenu", "popCamera", "popPose", "popView", "studioCaptureMenu"} {
		if nodes[id].Parent != layer || !has(nodes[id], "hidden") || !strings.Contains(" "+attr(nodes[id], "class")+" ", " rs-pop ") {
			t.Errorf("#%s must be a hidden .rs-pop inside #studioPopLayer", id)
		}
	}
	if layer.Parent != nodes["studioApp"] {
		t.Error("#studioPopLayer must be a direct child of .rs-app")
	}
	// Timeline drawer header: one row with the only Key/Lock, a speed menu, and a ⋯ menu
	// whose panels share the layer instead of drawer-local popovers.
	for _, id := range []string{"btnSpeed", "speedLabel", "btnAddKey", "btnLockKey", "btnDrawerMore", "drawerTransport"} {
		if nodes[id] == nil {
			t.Fatalf("missing drawer header #%s", id)
		}
	}
	for _, id := range []string{"popSpeed", "popTimelineMore", "v2MetaPop", "v2SourcePop", "popClip"} {
		if nodes[id] == nil || nodes[id].Parent != layer || !has(nodes[id], "hidden") || !strings.Contains(" "+attr(nodes[id], "class")+" ", " rs-pop ") {
			t.Errorf("#%s must be a hidden .rs-pop inside #studioPopLayer", id)
		}
	}
	for id, panel := range map[string]string{"v2ExposeBtn": "popTimelineMore", "v2MetaBtn": "popTimelineMore", "v2SourceBtn": "popTimelineMore", "v2RowsToggle": "popTimelineMore", "btnDrawerExpand": "popTimelineMore", "v2DeleteBtn": "popTimelineMore", "btnMenuConvertV1": "popTimelineMore", "popClipConvert": "popClip", "popClipDelete": "popClip"} {
		if nodes[id] == nil || nodes[id].Parent != nodes[panel] {
			t.Errorf("#%s must live in #%s", id, panel)
		}
	}
	for _, id := range []string{"pSpeed", "vSpeed", "drawerV2Tools", "studioAuthoringTimeline"} {
		if nodes[id] != nil {
			t.Errorf("retired drawer control #%s must be absent", id)
		}
	}
	if attr(nodes["btnLockKey"], "aria-pressed") != "false" || !has(nodes["btnAddKey"], "hidden") || !has(nodes["btnLockKey"], "hidden") {
		t.Error("header Key/Lock start hidden with Lock unpressed until a v2 clip is authorable")
	}
	if nodes["studioViewportToolbar"].Parent != nodes["vp"] {
		t.Error("viewport toolbar must sit at the top of #vp")
	}
	for id, panel := range map[string]string{"btnGridToggle": "popView", "btnJointDots": "popView", "btnPipVisible": "popView", "segModes": "popView", "segProp": "popView", "segSlot": "popView", "btnCamReset": "popCamera", "btnPoseReset": "popPose"} {
		inside := false
		for n := nodes[id]; n != nil; n = n.Parent {
			if n == nodes[panel] {
				inside = true
			}
		}
		if !inside {
			t.Errorf("#%s must live in #%s", id, panel)
		}
	}
	if attr(nodes["btnJointDots"], "role") != "switch" || attr(nodes["btnJointDots"], "aria-checked") != "false" {
		t.Error("joint dots switch must default off")
	}
	if attr(nodes["studioChatToggle"], "aria-controls") != "studioChatPane" {
		t.Error("chat toggle must control the chat pane")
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
	if attr(nodes["btnGridToggle"], "role") != "switch" || attr(nodes["btnGridToggle"], "aria-checked") != "true" {
		t.Fatal("grid initial state differs from stage")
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
