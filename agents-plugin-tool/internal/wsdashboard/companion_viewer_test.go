package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

const (
	lanViewerPeer = "192.0.2.2:1234"
	lanViewerHost = "192.0.2.1:43210"
)

// lanSignalRequest builds a remote-viewer POST. mutate adjusts it (cookie,
// origin, headers).
func lanSignalRequest(route, body string, mutate func(*http.Request)) *http.Request {
	r := authRequest("POST", route, body)
	r.Host, r.RemoteAddr = lanViewerHost, lanViewerPeer
	if mutate != nil {
		mutate(r)
	}
	return r
}

// TestCompanionSignalRoutesLANViewer: focus, Messenger presence and knock admit
// a remote viewer only in LAN mode with the LAN token and the daemon's own
// Origin; loopback behaves as before.
func TestCompanionSignalRoutesLANViewer(t *testing.T) {
	d := authFixture(t)
	d.lan = true
	token, err := d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	lanCookie := func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: token})
		r.Header.Set("Origin", "http://"+r.Host)
	}
	stream := d.director.openStream()
	focusBody := `{"token":"` + stream + `","sessionId":"sessionone","pack":"default"}`
	routes := []struct {
		name, route, body string
		okCode            int
	}{
		{"focus", companionFocusRoute, focusBody, http.StatusNoContent},
		{"presence", companionMessengerPresenceRoute, `{"open":true,"client":"phone"}`, http.StatusOK},
		{"knock", companionKnockRoute, `{"kind":"knock_startle","count":1}`, http.StatusOK},
	}
	for _, rt := range routes {
		t.Run(rt.name, func(t *testing.T) {
			cases := []struct {
				name   string
				mutate func(*http.Request)
				want   int
			}{
				{"authenticated cookie", lanCookie, rt.okCode},
				{"authenticated query token", func(r *http.Request) {
					r.URL.RawQuery = lanTokenParam + "=" + token
					r.Header.Set("Origin", "http://"+r.Host)
				}, rt.okCode},
				{"no token", func(r *http.Request) { r.Header.Set("Origin", "http://"+r.Host) }, http.StatusUnauthorized},
				{"wrong token", func(r *http.Request) {
					r.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: "nope"})
					r.Header.Set("Origin", "http://"+r.Host)
				}, http.StatusUnauthorized},
				{"cross origin", func(r *http.Request) {
					lanCookie(r)
					r.Header.Set("Origin", "http://evil.test")
				}, http.StatusForbidden},
				{"missing origin", func(r *http.Request) {
					r.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: token})
				}, http.StatusForbidden},
				{"cross-site fetch", func(r *http.Request) {
					lanCookie(r)
					r.Header.Set("Sec-Fetch-Site", "cross-site")
				}, http.StatusNotFound},
				{"same-site fetch", func(r *http.Request) {
					lanCookie(r)
					r.Header.Set("Sec-Fetch-Site", "same-site")
				}, http.StatusNotFound},
				{"null origin", func(r *http.Request) {
					lanCookie(r)
					r.Header.Set("Origin", "null")
				}, http.StatusForbidden},
			}
			for _, tc := range cases {
				if code := authServe(d, lanSignalRequest(rt.route, rt.body, tc.mutate)).Code; code != tc.want {
					t.Errorf("%s: %d, want %d", tc.name, code, tc.want)
				}
			}
		})
	}
	// A loopback peer with a non-loopback Host (DNS rebinding) is no LAN viewer
	// even with the LAN token, and the handler itself refuses it.
	for _, rt := range routes {
		r := lanSignalRequest(rt.route, rt.body, lanCookie)
		r.RemoteAddr = "127.0.0.1:5555"
		w := httptest.NewRecorder()
		mux := http.NewServeMux()
		d.registerCompanionPhoneRoutes(mux)
		d.registerCompanionKnockRoute(mux)
		mux.HandleFunc(companionFocusRoute, d.handleCompanionFocus)
		mux.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s rebinding: %d, want 404", rt.name, w.Code)
		}
	}
	// Handler-level (access guard bypassed): an unauthenticated remote viewer
	// is a 404, and LAN mode off refuses even a valid token.
	handlerOnly := func(route, body string, mutate func(*http.Request)) int {
		mux := http.NewServeMux()
		d.registerCompanionPhoneRoutes(mux)
		d.registerCompanionKnockRoute(mux)
		mux.HandleFunc(companionFocusRoute, d.handleCompanionFocus)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, lanSignalRequest(route, body, mutate))
		return w.Code
	}
	for _, rt := range routes {
		if code := handlerOnly(rt.route, rt.body, func(r *http.Request) { r.Header.Set("Origin", "http://"+r.Host) }); code != http.StatusNotFound {
			t.Errorf("%s unauthenticated handler: %d, want 404", rt.name, code)
		}
	}
	d.lan = false
	for _, rt := range routes {
		if code := handlerOnly(rt.route, rt.body, lanCookie); code != http.StatusNotFound {
			t.Errorf("%s LAN off handler: %d, want 404", rt.name, code)
		}
	}
	d.lan = true

	// Loopback unchanged.
	cookie := authCookie(t, d)
	for _, rt := range routes {
		r := authRequest("POST", rt.route, rt.body)
		r.AddCookie(cookie)
		r.Header.Set("Origin", companionTestOrigin)
		if code := authServe(d, r).Code; code != rt.okCode {
			t.Errorf("%s loopback: %d, want %d", rt.name, code, rt.okCode)
		}
	}
}

// TestCompanionLANViewerAwayAccounting: an authenticated LAN stream reports
// focus and away through the route, and the gate follows the invariant of
// reawayLocked: away only when every live stream reported away.
func TestCompanionLANViewerAwayAccounting(t *testing.T) {
	d := authFixture(t)
	d.lan = true
	token, err := d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	desktop, phone := d.director.openStream(), d.director.openStream()
	report := func(stream, session string, away bool, lan bool) int {
		body := `{"token":"` + stream + `","sessionId":"` + session + `","pack":"default","away":` + map[bool]string{true: "true", false: "false"}[away] + `}`
		if !lan {
			r := authRequest("POST", companionFocusRoute, body)
			r.AddCookie(authCookie(t, d))
			r.Header.Set("Origin", companionTestOrigin)
			return authServe(d, r).Code
		}
		return authServe(d, lanSignalRequest(companionFocusRoute, body, func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: token})
			r.Header.Set("Origin", "http://"+r.Host)
		})).Code
	}
	state := func() (string, bool) {
		d.director.mu.Lock()
		defer d.director.mu.Unlock()
		return d.director.focusLocked().sessionID, d.director.userAway
	}
	// Invariant: a stream that never reported counts as active, so the desktop
	// alone going away does not set userAway while the phone is unreported.
	if report(desktop, "sessionone", true, false) != http.StatusNoContent {
		t.Fatal("desktop away report refused")
	}
	if _, away := state(); away {
		t.Fatal("an unreported stream must keep the gate open")
	}
	// The phone reports away over LAN: every live stream is away.
	if report(phone, "sessiontwo", true, true) != http.StatusNoContent {
		t.Fatal("LAN away report refused")
	}
	if _, away := state(); !away {
		t.Fatal("all streams away must set userAway")
	}
	// The phone becoming active over LAN focuses its session and wakes the gate.
	if report(phone, "sessiontwo", false, true) != http.StatusNoContent {
		t.Fatal("LAN active report refused")
	}
	if focus, away := state(); away || focus != "sessiontwo" {
		t.Fatalf("after LAN active report: focus=%q away=%v", focus, away)
	}
	// A refused (unauthenticated) report changes nothing.
	bad := lanSignalRequest(companionFocusRoute, `{"token":"`+phone+`","sessionId":"","away":true}`, nil)
	if code := authServe(d, bad).Code; code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated LAN report: %d", code)
	}
	if focus, away := state(); away || focus != "sessiontwo" {
		t.Fatalf("refused report changed state: focus=%q away=%v", focus, away)
	}
	// Closing the phone's stream leaves the desktop's away report deciding.
	d.director.closeStream(phone)
	if _, away := state(); !away {
		t.Fatal("remaining all-away stream must set userAway")
	}
}

// TestCompanionLANViewerPresenceAndKnock: the accepted LAN requests have their
// effect, not only a 2xx.
func TestCompanionLANViewerPresenceAndKnock(t *testing.T) {
	d := authFixture(t)
	d.lan = true
	token, err := d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	lan := func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: token})
		r.Header.Set("Origin", "http://"+r.Host)
	}
	if code := authServe(d, lanSignalRequest(companionMessengerPresenceRoute, `{"open":true,"client":"phone"}`, lan)).Code; code != http.StatusOK {
		t.Fatalf("LAN presence: %d", code)
	}
	if !d.CompanionMessengerOpen() {
		t.Fatal("LAN presence did not record the open Messenger")
	}
	if code := authServe(d, lanSignalRequest(companionMessengerPresenceRoute, `{"open":false,"client":"phone"}`, lan)).Code; code != http.StatusOK {
		t.Fatalf("LAN presence close: %d", code)
	}
	if d.CompanionMessengerOpen() {
		t.Fatal("LAN presence close did not clear")
	}
	// navigator.sendBeacon posts text/plain; the body is still decoded as JSON.
	beacon := func(r *http.Request) {
		lan(r)
		r.Header.Set("Content-Type", "text/plain;charset=UTF-8")
	}
	if code := authServe(d, lanSignalRequest(companionMessengerPresenceRoute, `{"open":true,"client":"phone"}`, beacon)).Code; code != http.StatusOK || !d.CompanionMessengerOpen() {
		t.Fatalf("LAN sendBeacon presence: %d open=%v", code, d.CompanionMessengerOpen())
	}
}

// TestCompanionLANViewerKnock: an authenticated LAN knock has the loopback
// effect (the Puppeteer backoff resets), and the method and refusal contract
// holds.
func TestCompanionLANViewerKnock(t *testing.T) {
	d := authFixture(t)
	d.lan = true
	token, err := d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	lan := func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: token})
		r.Header.Set("Origin", "http://"+r.Host)
	}
	steps := func() int {
		d.director.mu.Lock()
		defer d.director.mu.Unlock()
		return d.director.backoffSteps
	}
	d.director.mu.Lock()
	d.director.backoffSteps = 3
	d.director.mu.Unlock()
	w := authServe(d, lanSignalRequest(companionKnockRoute, `{"kind":"wakeup_jolt","count":2}`, lan))
	if w.Code != http.StatusOK {
		t.Fatalf("LAN knock: %d %s", w.Code, w.Body.String())
	}
	var res struct {
		OK    bool                `json:"ok"`
		Event CompanionKnockEvent `json:"event"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if !res.OK || res.Event.Kind != "wakeup_jolt" || res.Event.Count != 2 {
		t.Fatalf("LAN knock event: %+v", res)
	}
	if steps() != 0 {
		t.Fatalf("LAN knock kept the backoff: %d", steps())
	}
	// GET: 405 with Allow POST for an authenticated viewer; 401 without a token.
	get := lanSignalRequest(companionKnockRoute, "", lan)
	get.Method = http.MethodGet
	if w := authServe(d, get); w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "POST" {
		t.Fatalf("LAN GET knock: %d allow=%q", w.Code, w.Header().Get("Allow"))
	}
	bare := lanSignalRequest(companionKnockRoute, "", nil)
	bare.Method = http.MethodGet
	if w := authServe(d, bare); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated LAN GET knock: %d", w.Code)
	}
	// Handler-level (guard bypassed): GET without a token or with LAN off is 404.
	handler := func() int {
		mux := http.NewServeMux()
		d.registerCompanionKnockRoute(mux)
		g := lanSignalRequest(companionKnockRoute, "", nil)
		g.Method = http.MethodGet
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, g)
		return rec.Code
	}
	if code := handler(); code != http.StatusNotFound {
		t.Fatalf("unauthenticated handler GET knock: %d", code)
	}
	d.lan = false
	g := lanSignalRequest(companionKnockRoute, "", lan)
	g.Method = http.MethodGet
	mux := http.NewServeMux()
	d.registerCompanionKnockRoute(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, g)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("LAN-off handler GET knock: %d", rec.Code)
	}
}
