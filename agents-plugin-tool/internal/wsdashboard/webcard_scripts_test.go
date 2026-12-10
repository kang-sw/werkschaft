package wsdashboard

import (
	"strconv"
	"strings"
	"testing"
)

// TestWebCardScriptRidesOnlyALocalViewersPage pins where the web card kind
// (webcard.js) goes: into the session page of a browser on this machine,
// after the card framework and before the page script that sets it up and
// mounts it, with the icons it draws; a LAN viewer's page carries no web
// card code at all.
func TestWebCardScriptRidesOnlyALocalViewersPage(t *testing.T) {
	f := startPageFixture(t, lanMode)
	port := strconv.Itoa(f.d.Endpoint().Port)
	local := viewer{peer: "127.0.0.1:50000", host: "127.0.0.1:" + port, localCookie: true}
	lan := viewer{peer: "192.168.7.30:50000", host: "192.168.7.20:" + port, cookie: readLANToken(t, f.dir)}
	const kind = "window.WsWeb = {"
	page := frameDependencies(t, serve(f.d, local, "GET", "/s/livesession?frame=1", "").Body.String())
	cardsAt, at := strings.Index(page, "window.WsCards = {"), strings.Index(page, kind)
	scriptAt := strings.Index(page, `<script src="/s/dashboard-`)
	script := mustAsset(t, "dashboard.js")
	setupAt, mountAt := strings.Index(script, "window.WsWeb.setup("), strings.Index(script, "window.WsWeb.mount(")
	if cardsAt < 0 || at < 0 || scriptAt < 0 || setupAt < 0 || mountAt < 0 || !(cardsAt < at && at < scriptAt && setupAt < mountAt) {
		t.Errorf("a local viewer's page lacks the web card kind between the card framework and the page script (framework %d, kind %d, setup %d, mount %d)", cardsAt, at, setupAt, mountAt)
	}
	for _, icon := range []string{"globe", "square-mouse-pointer", "bug"} {
		if !strings.Contains(page, `<symbol id="l-`+icon+`" viewBox="0 0 24 24">`) {
			t.Errorf("the session page lacks the web card's %s icon", icon)
		}
	}
	if page := frameDependencies(t, serve(f.d, lan, "GET", "/s/livesession?frame=1", "").Body.String()); strings.Contains(page, kind) || !strings.Contains(page, "window.WsCards = {") {
		t.Error("a LAN viewer's page carries the web card kind")
	}
}
