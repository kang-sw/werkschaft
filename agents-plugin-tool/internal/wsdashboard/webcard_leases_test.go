package wsdashboard

import (
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func webCardLease(t *testing.T, g *webRegistry, root, path, instance, host string) (*webEntry, webRegistration) {
	t.Helper()
	reg := webRegistration{CardInstanceID: instance}
	e, _, err := g.registerDirForOwner(root, path, true, webRegistrationContext{instance: instance, viewerHost: host, response: &reg})
	if err != nil {
		t.Fatal(err)
	}
	reg.ID = e.id
	return e, reg
}

func webCardReleased(t *testing.T, g *webRegistry, e *webEntry, port int, origins ...string) {
	t.Helper()
	g.mu.Lock()
	idPresent, keyPresent, listener := g.byID[e.id] != nil, g.byKey[e.key] != nil, e.ln
	g.mu.Unlock()
	if idPresent || keyPresent || listener != nil {
		t.Fatalf("released target retained maps/listener: id=%v key=%v listener=%v", idPresent, keyPresent, listener != nil)
	}
	for _, origin := range origins {
		if g.activeRegistration(e.id, origin) {
			t.Errorf("released pair still active: %s", origin)
		}
	}
	// unregister/sweep returned after closeListener; rebinding its actual address
	// establishes teardown without an elapsed-time or scheduler assumption.
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatalf("released port %d still bound: %v", port, err)
	}
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestWebCardStaticMultitabCloseAndRacingBeats(t *testing.T) {
	for _, outside := range []bool{false, true} {
		t.Run(strconv.FormatBool(outside), func(t *testing.T) {
			home := webCardHome(t)
			root := wstestutil.CanonicalTempDir(t)
			path := "site"
			if outside {
				path = filepath.Join(home, "site")
			}
			dir := path
			if !outside {
				dir = filepath.Join(root, path)
			}
			webWrite(t, dir, "index.html", "<html>site</html>")
			g, _ := newTestWebRegistry(t)
			e, a := webCardLease(t, g, root, path, "tab-a", "127.0.0.1")
			other, b := webCardLease(t, g, root, path, "tab-b", "127.0.0.1")
			port := webPort(g, e.id)
			if e != other || a.Origin != b.Origin {
				t.Fatal("tabs did not share a registration")
			}
			for _, instance := range []string{"", "unknown", "bad/id"} {
				if g.unregisterInstance(e.id, instance, "127.0.0.1") {
					t.Errorf("unregister %q succeeded", instance)
				}
			}
			if g.unregisterInstance(e.id, "tab-a", "localhost") || g.beatInstance(e.id, "tab-a", "localhost") {
				t.Error("another viewer host controlled the instance")
			}
			if _, _, err := g.frameForInstance(e.id, "tab-a", "127.0.0.1"); err != nil {
				t.Fatal(err)
			}
			g.mu.Lock()
			legacy := e.beat
			g.mu.Unlock()
			if !legacy.IsZero() {
				t.Error("modern wrapper manufactured legacy activity")
			}
			// Both contenders cross the same barrier. Whichever gets the lock first,
			// release wins permanently; a late heartbeat cannot resurrect tab-b.
			start := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(2)
			var removed bool
			go func() { defer wg.Done(); <-start; removed = g.unregisterInstance(e.id, "tab-b", "127.0.0.1") }()
			go func() { defer wg.Done(); <-start; g.beatInstance(e.id, "tab-b", "127.0.0.1") }()
			done := make(chan struct{})
			go func() { wg.Wait(); close(done) }()
			close(start)
			wstestutil.WaitSignal(t, "racing beat and release finish", done)
			if !removed || g.beatInstance(e.id, "tab-b", "127.0.0.1") {
				t.Error("released tab was resurrected")
			}
			if !g.activeRegistration(a.ID, a.Origin) || webPort(g, e.id) != port {
				t.Fatal("closing one tab revoked the surviving tab")
			}
			if !g.unregisterInstance(e.id, "tab-a", "127.0.0.1") {
				t.Fatal("last tab did not unregister")
			}
			webCardReleased(t, g, e, port, a.Origin)
			if g.beatInstance(e.id, "tab-a", "127.0.0.1") {
				t.Error("late beat resurrected released entry")
			}
			if frame, _, err := g.frameForInstance(e.id, "tab-a", "127.0.0.1"); frame != nil || err != nil {
				t.Errorf("released frame = %v, %v", frame, err)
			}
		})
	}
}

func TestWebCardStaticLastLeaseExpiryAndStaleUnregister(t *testing.T) {
	webCardHome(t)
	root := wstestutil.CanonicalTempDir(t)
	webWrite(t, root, "site/index.html", "<html>site</html>")
	g, clock := newTestWebRegistry(t)
	e, a := webCardLease(t, g, root, "site", "a", "localhost")
	clock.advance(g.live / 2)
	_, b := webCardLease(t, g, root, "site", "b", "localhost")
	port := webPort(g, e.id)
	clock.advance(g.live / 2)
	// At the precise live boundary a is stale; reading its wrapper cannot
	// refresh it or acquire a legacy lease, and b remains independently live.
	if g.unregisterInstance(e.id, "a", "localhost") || g.beatInstance(e.id, "a", "localhost") {
		t.Error("stale lease accepted")
	}
	if frame, _, _ := g.frameForInstance(e.id, "a", "localhost"); frame != nil {
		t.Error("expired wrapper revived its lease")
	}
	if !g.activeRegistration(b.ID, b.Origin) {
		t.Fatal("live second tab revoked with stale first tab")
	}
	g.sweep()
	if webPort(g, e.id) != port {
		t.Fatal("stale unregister closed surviving listener")
	}
	clock.advance(g.live / 2)
	if g.activeRegistration(a.ID, a.Origin) {
		t.Error("last expired lease still authorizes navigation")
	}
	g.sweep()
	webCardReleased(t, g, e, port, a.Origin)
}

func TestWebCardOnlyGenuineLegacyActivityRetainsStaticListener(t *testing.T) {
	for _, source := range []string{"modern-frame", "legacy-register-only", "legacy-frame", "legacy-beat"} {
		t.Run(source, func(t *testing.T) {
			webCardHome(t)
			root := wstestutil.CanonicalTempDir(t)
			webWrite(t, root, "site/index.html", "<html>site</html>")
			g, clock := newTestWebRegistry(t)
			e, reg := webCardLease(t, g, root, "site", "modern", "localhost")
			port := webPort(g, e.id)
			if source != "modern-frame" {
				webCardLease(t, g, root, "site", "", "localhost")
			}
			clock.advance(g.live / 2)
			switch source {
			case "modern-frame":
				if _, _, err := g.frameForInstance(e.id, "modern", "localhost"); err != nil {
					t.Fatal(err)
				}
			case "legacy-frame":
				if _, _, err := g.frameForInstance(e.id, "", "localhost"); err != nil {
					t.Fatal(err)
				}
			case "legacy-beat":
				if !g.beatInstance(e.id, "", "localhost") {
					t.Fatal("legacy beat refused")
				}
			}
			g.mu.Lock()
			stamp := e.beat
			g.mu.Unlock()
			retain := source == "legacy-frame" || source == "legacy-beat"
			if stamp.IsZero() == retain {
				t.Fatalf("legacy timestamp for %s = %v", source, stamp)
			}
			if !g.unregisterInstance(e.id, "modern", "localhost") {
				t.Fatal("modern close refused")
			}
			if !retain {
				webCardReleased(t, g, e, port, reg.Origin)
				return
			}
			if !g.activeRegistration(reg.ID, reg.Origin) || webPort(g, e.id) != port {
				t.Fatal("genuine legacy activity lost shared listener")
			}
			clock.advance(g.live)
			g.sweep()
			webCardReleased(t, g, e, port, reg.Origin)
		})
	}
}

func TestWebCardModernFrameDoesNotRefreshLease(t *testing.T) {
	webCardHome(t)
	root := wstestutil.CanonicalTempDir(t)
	webWrite(t, root, "site/index.html", "<html>site</html>")
	g, clock := newTestWebRegistry(t)
	e, reg := webCardLease(t, g, root, "site", "tab", "localhost")
	port := webPort(g, e.id)
	clock.advance(g.live - time.Second)
	if _, _, err := g.frameForInstance(e.id, "tab", "localhost"); err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Second)
	g.sweep()
	webCardReleased(t, g, e, port, reg.Origin)
}

func TestWebCardDevLeaseExpirationRetainsRegistration(t *testing.T) {
	g, clock := newTestWebRegistry(t)
	var reg webRegistration
	e, _, err := g.registerURL("http://127.0.0.1:10001/", webRegistrationContext{instance: "dev", viewerHost: "localhost", response: &reg})
	if err != nil {
		t.Fatal(err)
	}
	port := webPort(g, e.id)
	if g.unregisterInstance(e.id, "dev", "localhost") {
		t.Fatal("static unregister released dev proxy")
	}
	clock.advance(g.live)
	if g.activeRegistration(e.id, reg.Origin) {
		t.Error("expired dev origin active")
	}
	g.sweep()
	g.mu.Lock()
	retained := g.byID[e.id] == e && g.byKey[e.key] == e
	listening := e.ln != nil
	g.mu.Unlock()
	if !retained || listening {
		t.Fatalf("expired dev target: retained=%v listening=%v", retained, listening)
	}
	if e2, port2, err := g.frame(e.id); err != nil || e2 != e || port2 == 0 {
		t.Fatalf("legacy dev reopen = %v, %d, %v (old %d)", e2, port2, err, port)
	}
}

func TestWebCardForcedRebindRequiresReregistrationBeforeFrame(t *testing.T) {
	for _, kind := range []string{"inside", "outside", "dev"} {
		t.Run(kind, func(t *testing.T) {
			home := webCardHome(t)
			f := startPageFixture(t)
			path := "site"
			target := map[string]string{"card_instance_id": "tab", "path": path}
			if kind == "outside" {
				path = filepath.Join(home, "site")
				target["path"] = path
			}
			if kind == "dev" {
				target = map[string]string{"url": startWebUpstream(t).URL, "card_instance_id": "tab"}
			} else {
				dir := path
				if kind == "inside" {
					dir = filepath.Join(f.project, path)
				}
				webWrite(t, dir, "index.html", "<html>site</html>")
			}
			reg := registerWebTarget(t, f, webCardBody(target))
			g := f.d.web
			g.mu.Lock()
			e := g.byID[reg.ID]
			oldPort := e.ln.port
			g.closeListener(e.ln)
			blocker, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(oldPort)))
			g.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			defer blocker.Close()
			wrapper := f.base + "/s/livesession/web/" + reg.ID + "?p=/&card_instance_id=tab&origin=" + url.QueryEscape(reg.Origin)
			code, h, body := webGet(t, wrapper, webFrameHeaders)
			if code != 200 || !strings.Contains(body, "wsWeb:'gone'") || strings.Contains(body, "<iframe") || strings.Contains(body, "src=") {
				t.Fatalf("rebind wrapper navigated: %d: %s", code, body)
			}
			if !strings.Contains(body, "nonce=") || !strings.Contains(body, "location.origin") || webCSPDirective(h.Get("Content-Security-Policy"), "frame-src") != "frame-src 'none'" {
				t.Error("gone response lacks confined nonce notification")
			}
			port := webPort(g, reg.ID)
			if port == 0 || port == oldPort {
				t.Fatalf("rebind = %d, old %d", port, oldPort)
			}
			newOrigin := "http://" + net.JoinHostPort(reg.OriginHost, strconv.Itoa(port))
			if g.activeRegistration(reg.ID, reg.Origin) || g.activeRegistration(reg.ID, newOrigin) {
				t.Fatal("rebind admitted an unregistered pair")
			}
			fresh := registerWebTarget(t, f, webCardBody(target))
			if fresh.ID != reg.ID || fresh.Origin != newOrigin || !g.activeRegistration(fresh.ID, fresh.Origin) {
				t.Fatalf("fresh registration = %+v", fresh)
			}
			code, h, body = webGet(t, f.base+"/s/livesession/web/"+fresh.ID+"?p=/&card_instance_id=tab&origin="+url.QueryEscape(fresh.Origin), webFrameHeaders)
			if code != 200 || !strings.Contains(body, `data-instance="tab"`) || !strings.Contains(body, `data-proxy="`+fresh.Origin+`"`) ||
				!strings.Contains(body, `data-beat="/s/livesession/web/`+reg.ID+`/beat"`) || !strings.Contains(body, `src="`+fresh.Origin+`/"`) {
				t.Fatalf("fresh wrapper = %d: %s", code, body)
			}
			if webCSPDirective(h.Get("Content-Security-Policy"), "frame-src") != "frame-src "+fresh.Origin || webCSPDirective(h.Get("Content-Security-Policy"), "connect-src") != "connect-src 'self'" {
				t.Error("wrapper CSP does not pin exact admitted origin")
			}
		})
	}
}

func TestWebCardInstanceRouteBodiesAndLegacyBeat(t *testing.T) {
	webCardHome(t)
	f := startPageFixture(t)
	webWrite(t, f.project, "site/index.html", "<html>site</html>")
	reg := registerWebTarget(t, f, webCardBody(map[string]string{"path": "site", "card_instance_id": "live"}))
	path := f.base + "/s/livesession/web/" + reg.ID
	for _, action := range []string{"/beat", "/unregister"} {
		for _, body := range []string{`{"card_instance_id":null}`, `{"card_instance_id":""}`, `{"card_instance_id":42}`, `{"card_instance_id":"bad/id"}`, `{"card_instance_id":"live"} {}`, `null`, `{`} {
			if code, _, _ := postJSON(t, path+action, f.base, body); code != 400 {
				t.Errorf("%s %s = %d", action, body, code)
			}
		}
		if code, _, _ := postJSON(t, path+action, f.base, `{"card_instance_id":"unknown"}`); code != 404 {
			t.Errorf("%s unknown = %d", action, code)
		}
		if code, _, _ := postJSON(t, path+action, "http://evil.example", `{"card_instance_id":"live"}`); code != 403 {
			t.Errorf("%s foreign origin = %d", action, code)
		}
	}
	for _, body := range []string{"", "{}"} {
		if code, _, _ := postJSON(t, path+"/unregister", f.base, body); code != 400 {
			t.Errorf("idless unregister = %d", code)
		}
	}
	if code, _, _ := postJSON(t, path+"/beat", f.base, `{"card_instance_id":"live"}`); code != 204 {
		t.Fatal(code)
	}
	f.d.web.mu.Lock()
	stamp := f.d.web.byID[reg.ID].beat
	f.d.web.mu.Unlock()
	if !stamp.IsZero() {
		t.Error("ID-aware JSON beat created legacy timestamp")
	}
	if code, _, _ := postJSON(t, path+"/beat", f.base, ""); code != 204 {
		t.Fatal(code)
	}
	f.d.web.mu.Lock()
	stamp = f.d.web.byID[reg.ID].beat
	f.d.web.mu.Unlock()
	if stamp.IsZero() {
		t.Error("real legacy beat was not recorded")
	}
	if code, _, _ := webDo(t, http.MethodGet, path+"/unregister", nil, ""); code != 405 {
		t.Errorf("GET unregister = %d", code)
	}
}

func TestWebCardUnregisterRouteImmediatelyRevokesLastStaticLease(t *testing.T) {
	for _, outside := range []bool{false, true} {
		t.Run(strconv.FormatBool(outside), func(t *testing.T) {
			home := webCardHome(t)
			f := startPageFixture(t)
			path := "site"
			dir := filepath.Join(f.project, path)
			if outside {
				path = filepath.Join(home, "site")
				dir = path
			}
			webWrite(t, dir, "index.html", "<html>site</html>")
			a := registerWebTarget(t, f, webCardBody(map[string]string{"path": path, "card_instance_id": "a"}))
			b := registerWebTarget(t, f, webCardBody(map[string]string{"path": path, "card_instance_id": "b"}))
			port := webPort(f.d.web, a.ID)
			if a.ID != b.ID || a.Origin != b.Origin {
				t.Fatal("tabs did not share static origin")
			}
			wrapper := f.base + "/s/livesession/web/" + a.ID + "?p=/&card_instance_id=a&origin=" + url.QueryEscape(a.Origin)
			if code, _, _ := webGet(t, wrapper, webFrameHeaders); code != 200 {
				t.Fatal(code)
			}
			f.d.web.mu.Lock()
			e := f.d.web.byID[a.ID]
			f.d.web.mu.Unlock()
			endpoint := f.base + "/s/livesession/web/" + a.ID + "/unregister"
			if code, _, _ := postJSON(t, endpoint, f.base, `{"card_instance_id":"a"}`); code != 204 {
				t.Fatal(code)
			}
			webCardLookup(t, f, b.ID, b.Origin, true)
			if !webListening(port) {
				t.Error("surviving tab lost the listener")
			}
			if code, _, _ := postJSON(t, endpoint, f.base, `{"card_instance_id":"b"}`); code != 204 {
				t.Fatal(code)
			}
			webCardLookup(t, f, b.ID, b.Origin, false)
			webCardReleased(t, f.d.web, e, port, a.Origin)
			if code, _, _ := postJSON(t, endpoint, f.base, `{"card_instance_id":"b"}`); code != 404 {
				t.Errorf("duplicate unregister = %d", code)
			}
		})
	}
}

func TestWebCardRegistrationValidatesOpaqueInstanceIDs(t *testing.T) {
	webCardHome(t)
	f := startPageFixture(t)
	webWrite(t, f.project, "site/index.html", "<html>site</html>")
	for _, id := range []string{"", "bad/id", "bad id", "bad.id", strings.Repeat("a", webInstanceIDMax+1)} {
		if code, _, _ := postJSON(t, f.base+"/s/livesession/web", f.base, webCardBody(map[string]string{"path": "site", "card_instance_id": id})); code != 400 {
			t.Errorf("invalid instance %q = %d", id, code)
		}
	}
	for _, id := range []string{"a_B-9", strings.Repeat("a", webInstanceIDMax)} {
		reg := registerWebTarget(t, f, webCardBody(map[string]string{"path": "site", "card_instance_id": id}))
		if reg.CardInstanceID != id {
			t.Error("opaque ID was not echoed")
		}
	}
	for _, origin := range []string{"", "null", "http://evil.example"} {
		for _, target := range []map[string]string{{"path": "site"}, {"url": "http://127.0.0.1:10001/"}} {
			if code, _, _ := postJSON(t, f.base+"/s/livesession/web", origin, webCardBody(target)); code != 403 {
				t.Errorf("register Origin %q = %d", origin, code)
			}
		}
	}
}
