package wsdashboard

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestDevBuildKind(t *testing.T) {
	for _, tc := range []struct{ version, want string }{
		{"0.55.4-dev", "dev"}, {"0.55.4-dev+local.1", "dev"},
		{"0.55.4-dev.1", "release"}, {"0.55.4-rc1", "release"},
		{"0.55.4", "release"}, {"", "release"}, {"garbage-dev", "release"},
		{"01.55.4-dev", "release"}, {"v0.55.4-dev", "release"},
	} {
		if got := devBuildKind(tc.version); got != tc.want {
			t.Errorf("devBuildKind(%q) = %q, want %q", tc.version, got, tc.want)
		}
	}
}

func assertDevHeaders(t *testing.T, h http.Header, referrer string) {
	t.Helper()
	for key, want := range map[string]string{
		"Cache-Control": "no-store", "X-Content-Type-Options": "nosniff",
		"X-Frame-Options": "DENY", "Referrer-Policy": referrer,
	} {
		if got := h.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	if csp := h.Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("literal page CSP = %q", csp)
	}
}

func TestDevRecoveryRoutes(t *testing.T) {
	f := startPageFixture(t, func(o *DaemonOptions) { o.LAN = true; o.Version = "0.55.4-dev" })
	dash, _ := devSource(t)
	if err := writeLiveAsset(t, dash("dashboard.tmpl"), []byte("{{if}}"), 0o644); err != nil {
		t.Fatal(err)
	}
	local := viewer{peer: "127.0.0.1:55000", host: "localhost:29417", localCookie: true}
	lan := viewer{peer: "192.168.7.30:55000", host: "dev.example:29417", cookie: readLANToken(t, f.dir)}
	for _, path := range []string{"/dev/ems", "/dev/ems/revert", "/api/dev/live-source"} {
		if w := serve(f.d, lan, http.MethodGet, path, ""); w.Code != 404 {
			t.Errorf("LAN %s = %d", path, w.Code)
		}
	}
	if w := serve(f.d, local, http.MethodGet, "/dev/ems/revert", ""); w.Code != 405 {
		t.Errorf("GET revert = %d", w.Code)
	}
	for _, origin := range []string{"", "null"} {
		r := httptest.NewRequest(http.MethodPost, "http://localhost:29417/dev/ems/revert", nil)
		r.RemoteAddr = local.peer
		r.AddCookie(localhostTestCookie(t, f.d))
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		f.d.Handler().ServeHTTP(w, r)
		if w.Code != 403 {
			t.Errorf("Origin %q revert = %d", origin, w.Code)
		}
	}
	w := serve(f.d, local, http.MethodGet, "/dev/ems", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), wsdevassets.Current().Root.Dir()) || !strings.Contains(w.Body.String(), `<form method="POST" action="/dev/ems/revert">`) {
		t.Fatalf("EMS with broken template: %d %s", w.Code, w.Body.String())
	}
	assertDevHeaders(t, w.Header(), "same-origin")
	w = serve(f.d, local, http.MethodGet, "/api/dev/live-source", "")
	var status map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || status["active"] != true || status["build"] != "dev" || status["swap_allowed"] != true || status["swap_refusal"] != "" || status["ems_url"] != "/dev/ems" || status["generation"] != float64(wsdevassets.Current().Gen) {
		t.Fatalf("status = %d %s", w.Code, w.Body.String())
	}
	for _, method := range []string{http.MethodPost, http.MethodPut} {
		if w := serve(f.d, local, method, "/api/dev/live-source", ""); w.Code != 405 {
			t.Errorf("status %s = %d", method, w.Code)
		}
	}
	w = serve(f.d, local, http.MethodPost, "/dev/ems/revert", "")
	if w.Code != 303 || w.Header().Get("Location") != "/dev/ems?reverted=1" || wsdevassets.Current().Root != nil {
		t.Fatalf("revert = %d %s", w.Code, w.Body.String())
	}
	if w := serve(f.d, local, http.MethodGet, "/dev/ems?reverted=1", ""); !strings.Contains(w.Body.String(), "Reverted to embedded assets.") {
		t.Fatal("missing confirmation")
	}
	before := wsdevassets.Current()
	if w := serve(f.d, local, http.MethodPost, "/dev/ems/revert", ""); w.Code != 303 || wsdevassets.Current() != before {
		t.Fatal("inactive revert was not idempotent")
	}
}

func TestDevLiveAssetErrors(t *testing.T) {
	f := startPageFixture(t, func(o *DaemonOptions) { o.LAN = true })
	local := viewer{peer: "127.0.0.1:55000", host: "localhost:29417", localCookie: true}
	lan := viewer{peer: "192.168.7.30:55000", host: "dev.example:29417", cookie: readLANToken(t, f.dir)}
	for _, board := range []bool{false, true} {
		dash, wb := devSource(t)
		path := dash("dashboard.tmpl")
		if board {
			path = wb("page.tmpl")
		}
		good, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeLiveAsset(t, path, []byte("{{if}}"), 0o644); err != nil {
			t.Fatal(err)
		}
		snap := wsdevassets.Current()
		_, buildErr := loadDashboardAssetsFor(snap)
		if buildErr == nil {
			t.Fatal("broken template built successfully")
		}
		for _, route := range []string{"/", "/?frame=1", "/s/livesession?frame=1"} {
			w := serve(f.d, local, http.MethodGet, route, "")
			if w.Code != 500 || !strings.Contains(w.Body.String(), html.EscapeString(buildErr.Error())) || !strings.Contains(w.Body.String(), "/dev/ems") {
				t.Errorf("broken %s at %s: %d %s", path, route, w.Code, w.Body.String())
			}
			assertDevHeaders(t, w.Header(), "no-referrer")
			w = serve(f.d, lan, http.MethodGet, route, "")
			if w.Code != 500 || strings.Contains(w.Body.String(), "/dev/ems") || strings.Contains(w.Body.String(), "template:") || strings.Contains(w.Body.String(), snap.Root.Dir()) {
				t.Errorf("LAN leaked error: %d %s", w.Code, w.Body.String())
			}
		}
		for _, route := range []string{"/s/livesession/fragment", "/s/livesession/history"} {
			w := serve(f.d, local, http.MethodGet, route, "")
			if w.Code != 500 || !strings.Contains(w.Body.String(), buildErr.Error()) || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") || strings.Contains(w.Body.String(), "/dev/ems") {
				t.Errorf("fragment error at %s: %d %s", route, w.Code, w.Body.String())
			}
		}
		if wsdevassets.Current() != snap {
			t.Fatal("live failure auto-reverted")
		}
		if err := writeLiveAsset(t, path, good, 0o644); err != nil {
			t.Fatal(err)
		}
		if w := serve(f.d, local, http.MethodGet, "/s/livesession?frame=1", ""); w.Code != 200 {
			t.Fatalf("fixed template = %d %s", w.Code, w.Body.String())
		}
	}
	// An embedded-carried module is mandatory in a live tree.
	if _, err := generatedFS.ReadFile("assets/generated/" + voiceChunkerModule); err == nil {
		dash, _ := devSource(t)
		if err := removeLiveAsset(t, dash("generated/"+voiceChunkerModule)); err != nil {
			t.Fatal(err)
		}
		w := serve(f.d, local, http.MethodGet, "/", "")
		if w.Code != 500 || !strings.Contains(w.Body.String(), voiceChunkerModule) {
			t.Fatalf("missing module = %d %s", w.Code, w.Body.String())
		}
	}
}

// The framed Insights page builds its own shell (insights.tmpl, the insights
// module) apart from the dashboard assets, so its live failures need the same
// literal recovery page and status record as the dashboard routes.
func TestDevLiveInsightsErrors(t *testing.T) {
	f := startPageFixture(t)
	dash, _ := devSource(t)
	local := viewer{peer: "127.0.0.1:55000", host: "localhost:29417", localCookie: true}
	path := dash("insights.tmpl")
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeLiveAsset(t, path, []byte("{{if}}"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap := wsdevassets.Current()
	_, _, buildErr := renderInsightsPageFor(snap, "en", "")
	if buildErr == nil {
		t.Fatal("broken insights template rendered")
	}
	w := serve(f.d, local, http.MethodGet, insightsPageRoute+"?frame=1", "")
	if w.Code != 500 || !strings.Contains(w.Body.String(), html.EscapeString(buildErr.Error())) || !strings.Contains(w.Body.String(), "/dev/ems") {
		t.Fatalf("broken insights template = %d %s", w.Code, w.Body.String())
	}
	assertDevHeaders(t, w.Header(), "no-referrer")
	if last := lastLiveBuildError(); last == nil || last.Generation != snap.Gen || last.Message != buildErr.Error() {
		t.Fatalf("insights failure was not recorded: %#v", last)
	}
	if wsdevassets.Current() != snap {
		t.Fatal("live insights failure auto-reverted")
	}
	if err := writeLiveAsset(t, path, good, 0o644); err != nil {
		t.Fatal(err)
	}
	if w := serve(f.d, local, http.MethodGet, insightsPageRoute+"?frame=1", ""); w.Code != 200 {
		t.Fatalf("fixed insights template = %d %s", w.Code, w.Body.String())
	}
	// An embedded-carried insights module is mandatory in a live tree. The
	// shell is cached per revision with same-root last-good fallback, so a
	// fresh root (no last-good shell) observes the cold build failure.
	if _, err := generatedFS.ReadFile("assets/generated/" + insightsPageModule); err == nil {
		dash, _ = devSource(t)
		if err := removeLiveAsset(t, dash("generated/"+insightsPageModule)); err != nil {
			t.Fatal(err)
		}
		w = serve(f.d, local, http.MethodGet, insightsPageRoute+"?frame=1", "")
		if w.Code != 500 || !strings.Contains(w.Body.String(), insightsPageModule) || !strings.Contains(w.Body.String(), "/dev/ems") {
			t.Fatalf("missing insights module = %d %s", w.Code, w.Body.String())
		}
		assertDevHeaders(t, w.Header(), "no-referrer")
		if last := lastLiveBuildError(); last == nil || !strings.Contains(last.Message, insightsPageModule) {
			t.Fatalf("missing module was not recorded: %#v", last)
		}
	}
}

func TestDevLiveErrorRecordAndLiteralEscaping(t *testing.T) {
	wsdevassets.Revert()
	t.Cleanup(func() { wsdevassets.Revert() })
	liveBuilds.mu.Lock()
	previous := liveBuilds.lastError
	liveBuilds.lastError = nil
	liveBuilds.mu.Unlock()
	t.Cleanup(func() { liveBuilds.mu.Lock(); liveBuilds.lastError = previous; liveBuilds.mu.Unlock() })
	d := &Daemon{log: io.Discard}
	r := httptest.NewRequest(http.MethodGet, "http://localhost/api/dev/live-source", nil)
	r.RemoteAddr = "127.0.0.1:10000"
	w := httptest.NewRecorder()
	d.handleDevLiveSource(w, r)
	var state map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	// The absence of any live error is explicitly JSON null.
	if value, present := state["last_error"]; !present || value != nil {
		t.Fatalf("last_error = %#v", state)
	}
	newer := &wsdevassets.Snapshot{Root: new(wsdevassets.Root), Gen: 20}
	older := &wsdevassets.Snapshot{Root: newer.Root, Gen: 19}
	recordLiveBuildError(newer, fmt.Errorf("<script>new & broken</script>"))
	recordLiveBuildError(older, fmt.Errorf("old"))
	if got := lastLiveBuildError(); got.Generation != 20 || got.Message == "old" {
		t.Fatalf("last error = %#v", got)
	}
	w = httptest.NewRecorder()
	writeLiveAssetError(w, r, newer, fmt.Errorf("<script>new & broken</script>"), true)
	if strings.Contains(w.Body.String(), "<script>") || !strings.Contains(w.Body.String(), "&lt;script&gt;new &amp; broken&lt;/script&gt;") {
		t.Fatal(w.Body.String())
	}
	assertDevHeaders(t, w.Header(), "no-referrer")
}

func TestDevLiveSourceStatusZeroEpochAndRetiring(t *testing.T) {
	liveBuilds.mu.Lock()
	previous := liveBuilds.lastError
	liveBuilds.lastError = nil
	liveBuilds.mu.Unlock()
	t.Cleanup(func() { liveBuilds.mu.Lock(); liveBuilds.lastError = previous; liveBuilds.mu.Unlock() })

	d := &Daemon{log: io.Discard}
	status := wsdevassets.PublicationStatus{Snapshot: &wsdevassets.Snapshot{}, Epoch: 0, Retiring: 0}
	raw, err := json.Marshal(d.devLiveSourceStatus(status, false, "refused"))
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]any
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	// Additive keys are always present as JSON numbers, zero included.
	if state["epoch"] != float64(0) || state["retiring"] != float64(0) {
		t.Fatalf("zero epoch/retiring = %s", raw)
	}
	if value, present := state["last_error"]; !present || value != nil {
		t.Fatalf("last_error = %#v", state)
	}
}

func TestDevEMSAndLiveSourceExposeEpochRetiring(t *testing.T) {
	wsdevassets.Revert()
	t.Cleanup(func() { wsdevassets.Revert() })
	d := &Daemon{log: io.Discard}

	r := httptest.NewRequest(http.MethodGet, "http://localhost/dev/ems", nil)
	r.RemoteAddr = "127.0.0.1:10000"
	w := httptest.NewRecorder()
	d.handleDevEMS(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("EMS = %d %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	wantEpoch := fmt.Sprintf("<dt>Epoch</dt><dd>%d</dd>", wsdevassets.CurrentStatus().Epoch)
	if !strings.Contains(body, wantEpoch) {
		t.Fatalf("EMS missing %q: %s", wantEpoch, body)
	}
	// Retiring drains asynchronously, so only its numeric presence is stable.
	const retiringRow = "<dt>Retiring</dt><dd>"
	idx := strings.Index(body, retiringRow)
	if idx < 0 {
		t.Fatalf("EMS missing retiring row: %s", body)
	}
	if digit := body[idx+len(retiringRow)]; digit < '0' || digit > '9' {
		t.Fatalf("EMS retiring is not numeric: %s", body)
	}

	r = httptest.NewRequest(http.MethodGet, "http://localhost/api/dev/live-source", nil)
	r.RemoteAddr = "127.0.0.1:10000"
	w = httptest.NewRecorder()
	d.handleDevLiveSource(w, r)
	var state map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state["epoch"] != float64(wsdevassets.CurrentStatus().Epoch) {
		t.Fatalf("status epoch = %#v, want %d", state["epoch"], wsdevassets.CurrentStatus().Epoch)
	}
	if retiring, ok := state["retiring"].(float64); !ok || retiring < 0 {
		t.Fatalf("status retiring = %#v, want a non-negative number", state["retiring"])
	}
}

func TestDevLiveTemplateExecutionError(t *testing.T) {
	f := startPageFixture(t)
	dash, _ := devSource(t)
	path := dash("dashboard.tmpl")
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, route string }{
		{"shell", "/"}, {"index", "/?frame=1"}, {"session", "/s/livesession?frame=1"},
	} {
		source := strings.Replace(string(good), `{{define "`+tc.name+`"}}`, `{{define "`+tc.name+`"}}{{.DevMissingField}}`, 1)
		if source == string(good) {
			t.Fatalf("missing template definition %s", tc.name)
		}
		if err := writeLiveAsset(t, path, []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
		// Parsing succeeds: this failure must travel through the Execute branch.
		if _, err := loadDashboardAssetsFor(wsdevassets.Current()); err != nil {
			t.Fatalf("execution fixture did not parse: %v", err)
		}
		code, body := get(t, f.base+tc.route)
		if code != 500 || !strings.Contains(body, "DevMissingField") || !strings.Contains(body, "/dev/ems") {
			t.Fatalf("%s execution failure = %d %s", tc.name, code, body)
		}
		last := lastLiveBuildError()
		if last == nil || last.Generation != wsdevassets.Current().Gen || !strings.Contains(last.Message, "DevMissingField") {
			t.Fatalf("execution error was not recorded: %#v", last)
		}
	}
}

func TestDevLiveRemintErrors(t *testing.T) {
	clock := &capClock{now: time.Unix(1_800_000_000, 0)}
	o := startOutsideFixture(t)
	o.d.fsNow = clock.read
	page := o.write(t, o.away, "page.html", "<h1>Outside file</h1>")
	link := o.linked(t, page)
	clock.advance(fsCapabilityTTL + time.Second)
	dash, _ := devSource(t)
	path := dash("dashboard.tmpl")
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	execution := strings.Replace(string(good), `{{define "file-remint"}}`, `{{define "file-remint"}}{{.DevMissingField}}`, 1)
	if execution == string(good) {
		t.Fatal("missing file-remint template")
	}
	for _, source := range []string{"{{if}}", execution} {
		if err := writeLiveAsset(t, path, []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodGet, link.View, nil)
		r.RemoteAddr, r.Host = o.local.peer, o.local.host
		r.Header.Set("Sec-Fetch-Site", "none")
		r.Header.Set("Sec-Fetch-Mode", "navigate")
		r.Header.Set("Sec-Fetch-Dest", "document")
		r.AddCookie(authCookie(t, o.d))
		w := authServe(o.d, r)
		if w.Code != 500 || !strings.Contains(w.Body.String(), "/dev/ems") {
			t.Fatalf("remint live failure = %d %s", w.Code, w.Body.String())
		}
		assertDevHeaders(t, w.Header(), "no-referrer")
	}
}

func TestDevRecoveryReturnTo(t *testing.T) {
	f := startPageFixture(t)
	for _, target := range []string{"/s/demo?tab=1", "", "https://evil.example", "//evil.example", `/\evil.example`, "/dev/ems/revert", "/dev/ems/%72evert", "/dev/ems/./revert", "/dev/ems/../ems/revert", "/dev/ems//revert", "/dev/ems/x/../revert", "/x\r\nLocation: evil", "/x\x00", "/x\x7f"} {
		t.Run(fmt.Sprintf("%q", target), func(t *testing.T) {
			devSource(t)
			body := url.Values{"return_to": {target}}.Encode()
			r := httptest.NewRequest(http.MethodPost, "http://localhost:29417/dev/ems/revert", strings.NewReader(body))
			r.RemoteAddr = "127.0.0.1:55000"
			r.Header.Set("Origin", "http://localhost:29417")
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.AddCookie(localhostTestCookie(t, f.d))
			w := httptest.NewRecorder()
			f.d.Handler().ServeHTTP(w, r)
			want := "/dev/ems?reverted=1"
			if target == "/s/demo?tab=1" {
				want = target
			}
			if w.Code != 303 || w.Header().Get("Location") != want || wsdevassets.Current().Root != nil {
				t.Fatalf("revert: status=%d location=%q active=%v", w.Code, w.Header().Get("Location"), wsdevassets.Current().Root != nil)
			}
		})
	}
}

func TestDevLiveRecoveryForm(t *testing.T) {
	snap := &wsdevassets.Snapshot{Root: new(wsdevassets.Root)}
	for _, tc := range []struct {
		name, peer, cookie, accept, label string
		full, embedded                    bool
	}{
		{name: "English", peer: "127.0.0.1:1", full: true, label: "Revert live source and reload"},
		{name: "Korean cookie", peer: "127.0.0.1:1", full: true, cookie: "ko", label: "라이브 소스 복구하고 새로고침"},
		{name: "Korean header", peer: "127.0.0.1:1", full: true, accept: "ko-KR,en;q=0.5", label: "라이브 소스 복구하고 새로고침"},
		{name: "LAN", peer: "192.168.1.2:1", full: true},
		{name: "fragment", peer: "127.0.0.1:1"},
		{name: "embedded", peer: "127.0.0.1:1", full: true, embedded: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "http://localhost/?frame=1&value=%22", nil)
			r.RemoteAddr = tc.peer
			r.Header.Set("Accept-Language", tc.accept)
			if tc.cookie != "" {
				r.AddCookie(&http.Cookie{Name: "ws_dashboard_lang", Value: tc.cookie})
			}
			current := snap
			if tc.embedded {
				current = &wsdevassets.Snapshot{}
			}
			w := httptest.NewRecorder()
			handled := writeLiveAssetError(w, r, current, fmt.Errorf("broken"), tc.full)
			if handled == tc.embedded {
				t.Fatal("wrong embedded handling")
			}
			body := w.Body.String()
			if tc.label == "" {
				if strings.Contains(body, "<form") {
					t.Fatal(body)
				}
				return
			}
			for _, want := range []string{`<form method="POST" action="/dev/ems/revert">`, `<input type="hidden" name="return_to" value="/?frame=1&amp;value=%22">`, `<button type="submit">` + tc.label + `</button>`, `<a href="/dev/ems">Open emergency recovery</a>`} {
				if !strings.Contains(body, want) {
					t.Errorf("missing %q: %s", want, body)
				}
			}
			if w.Header().Get("Content-Type") != "text/html; charset=utf-8" {
				t.Fatal(w.Header())
			}
			assertDevHeaders(t, w.Header(), "no-referrer")
		})
	}
}
