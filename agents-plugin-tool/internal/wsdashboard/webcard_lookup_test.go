package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func webCardLookup(t *testing.T, f *pageFixture, id, origin string, want bool) {
	t.Helper()
	code, h, body := webDo(t, "POST", f.base+webCardLookupPath, map[string]string{"Authorization": "Bearer " + f.d.Endpoint().Token, "Content-Type": "application/json"}, webCardBody(map[string]string{"id": id, "origin": origin}))
	if code != 200 {
		t.Fatalf("lookup = %d: %s", code, body)
	}
	var result map[string]bool
	if err := json.Unmarshal([]byte(body), &result); err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 || result["active"] != want {
		t.Errorf("lookup (%s,%s) = %s, want active=%v", id, origin, body, want)
	}
	if h.Get("Cache-Control") != "no-store" {
		t.Error("lookup response is cacheable")
	}
}

func TestWebCardLookupAllKindsAndViewerHosts(t *testing.T) {
	for _, kind := range []string{"inside", "outside", "dev"} {
		for _, host := range []string{"localhost", "127.0.0.1", "::1"} {
			t.Run(kind+"/"+host, func(t *testing.T) {
				home := webCardHome(t)
				f := startPageFixture(t)
				path := "site"
				target := map[string]string{"path": path, "card_instance_id": "tab"}
				if kind == "outside" {
					path = filepath.Join(home, "site")
					target["path"] = path
				}
				if kind == "dev" {
					target = map[string]string{"url": startWebUpstream(t).URL + "/page?x=1", "card_instance_id": "tab"}
				} else {
					dir := path
					if kind == "inside" {
						dir = filepath.Join(f.project, path)
					}
					webWrite(t, dir, "index.html", "<html>site</html>")
				}
				dashboardHost := net.JoinHostPort(host, strconv.Itoa(f.d.Endpoint().Port))
				code, _, body := webDo(t, "POST", f.base+"/s/livesession/web", map[string]string{"Host": dashboardHost, "Origin": "http://" + dashboardHost, "Content-Type": "application/json"}, webCardBody(target))
				if code != 200 {
					t.Fatalf("register = %d: %s", code, body)
				}
				var reg webRegistration
				if err := json.Unmarshal([]byte(body), &reg); err != nil {
					t.Fatal(err)
				}
				wantHost := host
				if kind == "outside" {
					wantHost = reg.ID + ".localhost"
				}
				if reg.OriginHost != wantHost || reg.Origin != "http://"+net.JoinHostPort(wantHost, strconv.Itoa(webPort(f.d.web, reg.ID))) || reg.CardInstanceID != "tab" {
					t.Fatalf("registration = %+v", reg)
				}
				if (reg.Kind == "dev") != (kind == "dev") {
					t.Errorf("kind = %s", reg.Kind)
				}
				webCardLookup(t, f, reg.ID, reg.Origin, true)
				webCardLookup(t, f, "unknown", reg.Origin, false)
				port := webPort(f.d.web, reg.ID)
				physical := "http://127.0.0.1:" + strconv.Itoa(port) + "/"
				proxyHost := net.JoinHostPort(reg.OriginHost, strconv.Itoa(port))
				for _, probe := range []struct {
					host, origin string
					want         int
				}{
					{proxyHost, reg.Origin, 200},
					{proxyHost, "http://evil.example", 403},
					{proxyHost, "http://" + net.JoinHostPort(reg.OriginHost, strconv.Itoa(port+1)), 403},
					{"evil.example:" + strconv.Itoa(port), reg.Origin, 403},
				} {
					if code, _, raw := webGet(t, physical, map[string]string{"Host": probe.host, "Origin": probe.origin}); code != probe.want {
						t.Errorf("proxy host=%s origin=%s = %d want %d: %s", probe.host, probe.origin, code, probe.want, raw)
					}
				}
				for _, other := range []string{
					"http://" + net.JoinHostPort(wantHost, strconv.Itoa(port+1)),
					"https://" + net.JoinHostPort(wantHost, strconv.Itoa(port)),
					reg.Origin + "/", reg.Origin + "/page", reg.Origin + "?q=1", "", "http://evil.example:" + strconv.Itoa(port),
				} {
					webCardLookup(t, f, reg.ID, other, false)
				}
				for _, otherHost := range []string{"localhost", "127.0.0.1", "::1", strings.Repeat("a", 24) + ".localhost"} {
					if otherHost != wantHost {
						webCardLookup(t, f, reg.ID, "http://"+net.JoinHostPort(otherHost, strconv.Itoa(port)), false)
					}
				}
				wrapper := f.base + "/s/livesession/web/" + reg.ID + "?p=/&card_instance_id=tab&origin=" + url.QueryEscape(reg.Origin)
				code, _, body = webGet(t, wrapper, map[string]string{"Host": dashboardHost, "Sec-Fetch-Site": "same-origin", "Sec-Fetch-Dest": "iframe"})
				if code != 200 || !strings.Contains(body, `data-proxy="`+reg.Origin+`"`) {
					t.Fatalf("wrapper host %s = %d: %s", host, code, body)
				}
				f.d.web.mu.Lock()
				e := f.d.web.byID[reg.ID]
				f.d.web.closeListener(e.ln)
				f.d.web.mu.Unlock()
				webCardLookup(t, f, reg.ID, reg.Origin, false)
			})
		}
	}
}

func TestWebCardLookupRequiresBearerWithoutBrowserOrigin(t *testing.T) {
	webCardHome(t)
	f := startPageFixture(t, lanMode)
	body := webCardBody(map[string]string{"id": "unknown", "origin": "http://localhost:10001"})
	for _, c := range []struct {
		name, auth string
		origin     *string
		want       int
	}{
		{"cookie-only", "", nil, 401},
		{"wrong-bearer", "Bearer invalid", nil, 401},
		{"wrong-scheme", "Basic invalid", nil, 401},
		{"bearer", "Bearer " + f.d.Endpoint().Token, nil, 200},
		{"same-origin", "Bearer " + f.d.Endpoint().Token, &f.base, 403},
		{"empty-origin", "Bearer " + f.d.Endpoint().Token, new(string), 403},
	} {
		t.Run(c.name, func(t *testing.T) {
			headers := map[string]string{"Authorization": c.auth, "Content-Type": "application/json"}
			if c.origin != nil {
				headers["Origin"] = *c.origin
			}
			if code, _, raw := webDo(t, "POST", f.base+webCardLookupPath, headers, body); code != c.want {
				t.Errorf("lookup = %d, want %d: %s", code, c.want, raw)
			}
		})
	}
	for _, malformed := range []string{"", "{", "null {}", body + " {}", `{"id":5}`} {
		if code, _, raw := webDo(t, "POST", f.base+webCardLookupPath, map[string]string{"Authorization": "Bearer " + f.d.Endpoint().Token}, malformed); code != 400 {
			t.Errorf("malformed lookup %q = %d: %s", malformed, code, raw)
		}
	}
	if code, _, _ := webDo(t, "GET", f.base+webCardLookupPath, map[string]string{"Authorization": "Bearer " + f.d.Endpoint().Token}, ""); code != 405 {
		t.Errorf("GET lookup = %d", code)
	}
	for _, c := range []struct{ host, peer string }{
		{"192.168.7.20", "192.168.7.30:50000"},
		{"192.168.7.20", "127.0.0.1:50000"},
		{"localhost", "192.168.7.30:50000"},
	} {
		req := httptest.NewRequest("POST", webCardLookupPath, strings.NewReader(body))
		req.Host = net.JoinHostPort(c.host, strconv.Itoa(f.d.Endpoint().Port))
		req.RemoteAddr = c.peer
		req.Header.Set("Authorization", "Bearer "+f.d.Endpoint().Token)
		req.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: readLANToken(t, f.dir)})
		rec := httptest.NewRecorder()
		localhostTestHandler(t, f.d).ServeHTTP(rec, req)
		if rec.Code != 404 {
			t.Errorf("lookup host=%s peer=%s = %d", c.host, c.peer, rec.Code)
		}
	}
	// Machine-only means a localhost cookie is unnecessary, not sufficient.
	req := httptest.NewRequest("POST", webCardLookupPath, strings.NewReader(body))
	req.Host = net.JoinHostPort("localhost", strconv.Itoa(f.d.Endpoint().Port))
	req.RemoteAddr = "[::1]:50000"
	req.Header.Set("Authorization", "Bearer "+f.d.Endpoint().Token)
	rec := httptest.NewRecorder()
	f.d.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Errorf("IPv6 loopback bearer without cookie = %d: %s", rec.Code, rec.Body.String())
	}
	if !isDaemonCurlForbiddenPath(webCardLookupPath) {
		t.Error("lookup reachable through daemon.curl policy")
	}
	for _, method := range []string{"GET", "POST", "HEAD"} {
		_, err := f.d.DaemonCurl(context.Background(), DaemonCurlRequest{Method: method, Path: webCardLookupPath})
		var control *DaemonControlError
		if !errors.As(err, &control) || control.Code != "forbidden_path" {
			t.Errorf("daemon.curl %s lookup = %v", method, err)
		}
	}
}

func TestWebCardOwnerTargetsRefuseAgentScreenshotAndLAN(t *testing.T) {
	home := webCardHome(t)
	f := startPageFixture(t, lanMode)
	outside := filepath.Join(home, "site")
	webWrite(t, outside, "index.html", "<html>outside</html>")
	webWrite(t, f.project, "site/index.html", "<html>inside</html>")
	// Owner IDs must not become a capability for a restricted local caller.
	for _, path := range []string{outside, "site"} {
		reg := registerWebTarget(t, f, webCardBody(map[string]string{"path": path, "card_instance_id": "owner"}))
		for _, caller := range []string{"agent", "screenshot-header", "screenshot-cookie", "lan-peer", "lan-host"} {
			t.Run(filepath.Base(path)+"/"+caller, func(t *testing.T) {
				base := "/s/livesession/web"
				for _, c := range []struct {
					method, path, body string
					want               int
				}{
					{"POST", base, webCardBody(map[string]string{"path": outside, "card_instance_id": "attacker"}), 400},
					{"GET", base + "/" + reg.ID + "?p=/&card_instance_id=owner&origin=" + url.QueryEscape(reg.Origin), "", 404},
					{"POST", base + "/" + reg.ID + "/beat", `{"card_instance_id":"owner"}`, 404},
					{"POST", base + "/" + reg.ID + "/unregister", `{"card_instance_id":"owner"}`, 404},
				} {
					req := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
					req.Host = net.JoinHostPort("127.0.0.1", strconv.Itoa(f.d.Endpoint().Port))
					req.RemoteAddr = "127.0.0.1:50000"
					req.Header.Set("Origin", "http://"+req.Host)
					for k, v := range webFrameHeaders {
						req.Header.Set(k, v)
					}
					want := c.want
					switch caller {
					case "agent":
						req = agentCurl(req)
						addLocalhostTestCookie(t, f.d, req)
					case "screenshot-header":
						req.Header.Set(screenshotRenderHeader, "1")
						addLocalhostTestCookie(t, f.d, req)
					case "screenshot-cookie":
						token, release, err := f.d.screenshotAuth.mint(daemonScreenshotTokenTTL)
						if err != nil {
							t.Fatal(err)
						}
						defer release()
						req.AddCookie(&http.Cookie{Name: daemonScreenshotCookieName, Value: token})
						if c.method == "POST" {
							want = 401
						}
					case "lan-peer", "lan-host":
						req.Host = net.JoinHostPort("192.168.7.20", strconv.Itoa(f.d.Endpoint().Port))
						req.Header.Set("Origin", "http://"+req.Host)
						if caller == "lan-peer" {
							req.RemoteAddr = "192.168.7.30:50000"
						}
						req.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: readLANToken(t, f.dir)})
						want = 404
					}
					rec := httptest.NewRecorder()
					f.d.Handler().ServeHTTP(rec, req)
					if rec.Code != want {
						t.Errorf("%s %s = %d want %d: %s", c.method, c.path, rec.Code, want, rec.Body.String())
					}
					if strings.Contains(rec.Body.String(), outside) {
						t.Error("refusal disclosed absolute mount path")
					}
				}
				if !f.d.web.activeRegistration(reg.ID, reg.Origin) {
					t.Error("refused caller changed owner registration")
				}
			})
		}
	}
}

func TestWebCardHostAnchorRemainsURLOnly(t *testing.T) {
	home := webCardHome(t)
	f := startPageFixture(t)
	dir := filepath.Join(home, "site")
	webWrite(t, dir, "index.html", "<html>site</html>")
	webWrite(t, f.project, "site/index.html", "<html>site</html>")
	base := f.base + "/s/" + LocalBrowseAnchor + "/web"
	for _, path := range []string{dir, "site"} {
		if code, _, _ := postJSON(t, base, f.base, webCardBody(map[string]string{"path": path, "card_instance_id": "host"})); code != 400 {
			t.Errorf("host static registration = %d", code)
		}
	}
	reg := registerWebTarget(t, f, webCardBody(map[string]string{"path": "site", "card_instance_id": "session"}))
	for _, c := range []struct{ method, path, body string }{
		{"GET", base + "/" + reg.ID + "?p=/", ""},
		{"POST", base + "/" + reg.ID + "/beat", `{"card_instance_id":"session"}`},
		{"POST", base + "/" + reg.ID + "/unregister", `{"card_instance_id":"session"}`},
	} {
		headers := map[string]string{"Origin": f.base, "Sec-Fetch-Site": "same-origin", "Sec-Fetch-Dest": "iframe"}
		if code, _, _ := webDo(t, c.method, c.path, headers, c.body); code != 404 {
			t.Errorf("host static action = %d", code)
		}
	}
	u := startWebUpstream(t)
	code, _, body := postJSON(t, base, f.base, webCardBody(map[string]string{"url": u.URL, "card_instance_id": "host"}))
	var dev webRegistration
	if err := json.Unmarshal([]byte(body), &dev); code != 200 || err != nil || dev.Kind != "dev" {
		t.Fatalf("host dev registration = %d %s", code, body)
	}
	if code, _, body := webGet(t, base+"/"+dev.ID+"?p=/&card_instance_id=host&origin="+url.QueryEscape(dev.Origin), webFrameHeaders); code != 200 || !strings.Contains(body, "<iframe") {
		t.Errorf("host dev wrapper = %d: %s", code, body)
	}
	if code, _, _ := postJSON(t, base+"/"+dev.ID+"/beat", f.base, `{"card_instance_id":"host"}`); code != 204 {
		t.Errorf("host dev beat = %d", code)
	}
	if code, _, _ := postJSON(t, base+"/"+dev.ID+"/unregister", f.base, `{"card_instance_id":"host"}`); code != 404 {
		t.Errorf("host dev unregister = %d", code)
	}
}

func TestWebCardLookupLegacyOriginsExpireAndNeverInventHosts(t *testing.T) {
	webCardHome(t)
	root := wstestutil.CanonicalTempDir(t)
	webWrite(t, root, "site/index.html", "<html>site</html>")
	g, clock := newTestWebRegistry(t)
	e, reg := webCardLease(t, g, root, "site", "", "localhost")
	port := webPort(g, e.id)
	if !g.activeRegistration(reg.ID, reg.Origin) {
		t.Fatal("legacy registered pair inactive")
	}
	unregistered := "http://127.0.0.1:" + strconv.Itoa(port)
	if _, _, err := g.frameForInstance(e.id, "", "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if !g.beatInstance(e.id, "", "127.0.0.1") {
		t.Fatal("legacy beat refused")
	}
	if g.activeRegistration(e.id, unregistered) {
		t.Error("legacy load/beat invented an unregistered viewer host")
	}
	clock.advance(g.live)
	if g.activeRegistration(reg.ID, reg.Origin) {
		t.Error("expired legacy registration active")
	}
	// Liveness alone is insufficient; an expired registration needs a new
	// registration before a subsequent genuine legacy heartbeat can admit it.
	if !g.beatInstance(e.id, "", "localhost") {
		t.Fatal("legacy beat refused")
	}
	if g.activeRegistration(reg.ID, reg.Origin) {
		t.Error("heartbeat reauthorized an expired origin")
	}
	_, fresh := webCardLease(t, g, root, "site", "", "localhost")
	if !g.activeRegistration(fresh.ID, fresh.Origin) {
		t.Error("fresh legacy registration inactive")
	}
	g.close()
	if g.activeRegistration(fresh.ID, fresh.Origin) {
		t.Error("closed registry authorizes origin")
	}
}

func TestWebCardLookupOverIPv6Loopback(t *testing.T) {
	webCardHome(t)
	f := startPageFixture(t)
	webWrite(t, f.project, "site/index.html", "<html>site</html>")
	reg := registerWebTarget(t, f, webCardBody(map[string]string{"path": "site", "card_instance_id": "ipv6"}))
	ln, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	server := httptest.NewUnstartedServer(f.d.Handler())
	if err := server.Listener.Close(); err != nil {
		ln.Close()
		t.Fatal(err)
	}
	server.Listener = ln
	server.Start()
	defer server.Close()
	// This client has no fixture cookie injector: only the fixture endpoint
	// bearer crosses the real IPv6 loopback connection.
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	defer client.CloseIdleConnections()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", server.URL+webCardLookupPath, strings.NewReader(webCardBody(map[string]string{"id": reg.ID, "origin": reg.Origin})))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+f.d.Endpoint().Token)
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var result map[string]bool
	if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 || !result["active"] {
		t.Fatalf("IPv6 lookup = %d %v", res.StatusCode, result)
	}
}
