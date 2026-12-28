package wsdashboard

import (
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/dop251/goja"
	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wssplash"
)

var startupCanonicalStages = []string{
	wssplash.StageLock, wssplash.StageMetadata, wssplash.StageSubsystems, wssplash.StageAgents,
	wssplash.StageServer, wssplash.StageIndex, wssplash.StageReady,
}

func newBootSwitcher(stage string, aborted bool) *daemonHandlerSwitcher {
	st := newStartupStatusState(7, "boot-1", false)
	st.setStage(stage)
	s := newDaemonHandlerSwitcher(st)
	if aborted {
		s.abort()
	}
	return s
}

// bootAnswer sends one loopback request; headers are name, value pairs.
func bootAnswer(s *daemonHandlerSwitcher, method, path string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:29417"+path, nil)
	r.RemoteAddr = "127.0.0.1:50001"
	for i := 0; i < len(headers); i += 2 {
		r.Header.Add(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func bootPage(t *testing.T, stage string, headers ...string) string {
	t.Helper()
	w := bootAnswer(newBootSwitcher(stage, false), http.MethodGet, "/", append([]string{"Sec-Fetch-Mode", "navigate"}, headers...)...)
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("navigation = %d %q, want a 503 page", w.Code, w.Header().Get("Content-Type"))
	}
	return w.Body.String()
}

func bootModes(t *testing.T, run func(t *testing.T, aborted bool)) {
	t.Run("startup", func(t *testing.T) { run(t, false) })
	t.Run("aborted", func(t *testing.T) { run(t, true) })
}

func TestStartupBootPageNegotiation(t *testing.T) {
	const htmlAccept = "text/html,application/xhtml+xml,*/*;q=0.8"
	for _, tc := range []struct {
		name, method, path string
		headers            []string
		page               bool
	}{
		{"mode navigate", "GET", "/", []string{"Sec-Fetch-Mode", "navigate"}, true},
		{"dest document", "GET", "/s/abc", []string{"Sec-Fetch-Dest", "document"}, true},
		{"dest iframe", "GET", "/s/abc?frame=1", []string{"Sec-Fetch-Dest", "iframe", "Sec-Fetch-Mode", "navigate"}, true},
		{"head", "HEAD", "/", []string{"Sec-Fetch-Mode", "navigate"}, true},
		{"accept only", "GET", "/", []string{"Accept", htmlAccept}, true},
		{"second accept line", "GET", "/", []string{"Accept", "application/json", "Accept", "Text/HTML"}, true},
		{"path like an excluded one", "GET", "/apiary", []string{"Sec-Fetch-Mode", "navigate"}, true},
		{"fetch accepting html", "GET", "/", []string{"Sec-Fetch-Mode", "cors", "Sec-Fetch-Dest", "empty", "Accept", htmlAccept}, false},
		{"mode only, accepting html", "GET", "/", []string{"Sec-Fetch-Mode", "same-origin", "Accept", htmlAccept}, false},
		{"dest only, accepting html", "GET", "/", []string{"Sec-Fetch-Dest", "image", "Accept", htmlAccept}, false},
		{"client without headers", "GET", "/", nil, false},
		{"accept anything", "GET", "/", []string{"Accept", "*/*"}, false},
		{"post", "POST", "/", []string{"Sec-Fetch-Mode", "navigate", "Accept", htmlAccept}, false},
		{"api", "GET", "/api/sessions", []string{"Sec-Fetch-Mode", "navigate", "Accept", htmlAccept}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bootModes(t, func(t *testing.T, aborted bool) {
				w := bootAnswer(newBootSwitcher(wssplash.StageAgents, aborted), tc.method, tc.path, tc.headers...)
				want := "application/json"
				if tc.page {
					want = "text/html; charset=utf-8"
				}
				if got := w.Header().Get("Content-Type"); w.Code != http.StatusServiceUnavailable || got != want {
					t.Fatalf("%s %s = %d %q, want 503 %q", tc.method, tc.path, w.Code, got, want)
				}
			})
		})
	}
}

// Every caller but a document navigation gets the bytes it always got, and the
// machine-read routes answer them to a navigation too.
func TestStartupBootPageKeepsJSONCallers(t *testing.T) {
	const body = `{"ready":false,"stage":"agents","seq":4,"total":7,"label":"Reattaching sessions","pid":7,"boot_id":"boot-1"}` + "\n"
	header := http.Header{
		"Cache-Control":          {"no-store"},
		"Content-Type":           {"application/json"},
		"X-Content-Type-Options": {"nosniff"},
	}
	bootModes(t, func(t *testing.T, aborted bool) {
		s := newBootSwitcher(wssplash.StageAgents, aborted)
		check := func(method, path string, code int, headers ...string) {
			t.Helper()
			w := bootAnswer(s, method, path, headers...)
			if w.Code != code || w.Body.String() != body || !reflect.DeepEqual(w.Header(), header) {
				t.Errorf("%s %s = %d %v %q, want %d %v %q", method, path, w.Code, w.Header(), w.Body, code, header, body)
			}
		}
		navigate := []string{"Sec-Fetch-Mode", "navigate", "Sec-Fetch-Dest", "document", "Accept", "text/html"}
		check("GET", "/", 503)
		check("GET", "/s/abc", 503, "Sec-Fetch-Mode", "cors", "Accept", "text/html")
		check("POST", "/shutdown", 503, navigate...)
		check("GET", "/api/sessions", 503, navigate...)
		check("GET", "/health", 503, navigate...)
		status := http.StatusOK
		if aborted {
			status = http.StatusServiceUnavailable
			check("GET", ProxyHTTPPath, 503, navigate...)
		}
		check("GET", StartupStatusPath, status, navigate...)
	})
}

func TestStartupBootPageHeaders(t *testing.T) {
	bootModes(t, func(t *testing.T, aborted bool) {
		srv := httptest.NewServer(newBootSwitcher(wssplash.StageAgents, aborted))
		defer srv.Close()
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			req, err := http.NewRequest(method, srv.URL+"/s/abc?frame=1", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Sec-Fetch-Dest", "iframe")
			resp, err := srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != http.StatusServiceUnavailable || (len(raw) == 0) != (method == http.MethodHead) {
				t.Errorf("%s = %d with %d bytes", method, resp.StatusCode, len(raw))
			}
			for name, want := range map[string]string{
				"Content-Type":           "text/html; charset=utf-8",
				"Cache-Control":          "no-store",
				"X-Content-Type-Options": "nosniff",
				"X-Frame-Options":        "SAMEORIGIN",
			} {
				if got := resp.Header.Values(name); len(got) != 1 || got[0] != want {
					t.Errorf("%s: %s = %q, want %q", method, name, got, want)
				}
			}
			directives := map[string]bool{}
			for _, d := range strings.Split(resp.Header.Get("Content-Security-Policy"), ";") {
				directives[strings.TrimSpace(d)] = true
			}
			for _, want := range []string{"default-src 'none'", "style-src 'unsafe-inline'", "script-src 'unsafe-inline'", "connect-src 'self'", "frame-ancestors 'self'"} {
				if !directives[want] {
					t.Errorf("%s: policy %v lacks %q", method, directives, want)
				}
			}
		}
	})
}

func TestStartupBootPageRefusesNonLoopback(t *testing.T) {
	bootModes(t, func(t *testing.T, aborted bool) {
		r := httptest.NewRequest(http.MethodGet, "http://dash.example/", nil)
		r.RemoteAddr = "127.0.0.1:50001"
		r.Header.Set("Sec-Fetch-Mode", "navigate")
		w := httptest.NewRecorder()
		newBootSwitcher(wssplash.StageAgents, aborted).ServeHTTP(w, r)
		if w.Code != http.StatusForbidden || w.Body.String() != "forbidden\n" {
			t.Fatalf("navigation for another host = %d %q, want 403", w.Code, w.Body)
		}
	})
}

// bootText is the text of the page's element id.
func bootText(t *testing.T, page, id string) string {
	t.Helper()
	m := regexp.MustCompile(`id="` + id + `"[^>]*>([^<]*)<`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("the page has no element %q", id)
	}
	return html.UnescapeString(m[1])
}

func bootProgressTag(t *testing.T, page string) string {
	t.Helper()
	tag := regexp.MustCompile(`<div id="startup-progress"[^>]*>`).FindString(page)
	if tag == "" {
		t.Fatal("the page has no progress bar")
	}
	return tag
}

func TestStartupBootPageThemes(t *testing.T) {
	for cookie, want := range map[string]string{"": "dark", "dark": "dark", "light": "light"} {
		page := bootPage(t, wssplash.StageAgents, "Cookie", themeCookie+"="+cookie)
		if !strings.Contains(page, ` data-theme="`+want+`"`) {
			t.Errorf("theme cookie %q: the page is not %s", cookie, want)
		}
	}
	page := bootPage(t, wssplash.StageAgents)
	for _, color := range []string{themeColorDark, "#1e2024", themeColorLight} {
		if !strings.Contains(page, color) {
			t.Errorf("the page lacks the palette color %s", color)
		}
	}
}

func TestStartupBootPageLocales(t *testing.T) {
	langs := wsi18n.Languages()
	if len(langs) != 11 {
		t.Fatalf("%d locales, want 11", len(langs))
	}
	for _, lang := range langs {
		table := wsi18n.Table(lang.Code)
		for i, stage := range startupCanonicalStages {
			page := bootPage(t, stage, "Cookie", wsi18n.CookieName+"="+lang.Code)
			if !strings.Contains(page, `<html lang="`+lang.Code+`"`) {
				t.Fatalf("%s: the page is in another language", lang.Code)
			}
			if got, want := bootText(t, page, "startup-stage"), table["startup.stage."+stage]; want == "" || got != want {
				t.Errorf("%s: stage %s reads %q, want %q", lang.Code, stage, got, want)
			}
			if got, want := bootText(t, page, "startup-hint"), table["startup.boot.hint"]; want == "" || got != want {
				t.Errorf("%s: hint reads %q, want %q", lang.Code, got, want)
			}
			if title := table["startup.boot.title"]; title == "" || !strings.Contains(page, "<h1>"+html.EscapeString(title)+"</h1>") {
				t.Errorf("%s: the page lacks its title %q", lang.Code, title)
			}
			seq := strconv.Itoa(i + 1)
			if tag := bootProgressTag(t, page); !strings.Contains(tag, `data-mode="determinate"`) ||
				!strings.Contains(tag, `aria-valuenow="`+seq+`"`) || bootText(t, page, "startup-step") != seq+" / 7" {
				t.Errorf("%s: stage %s progress = %s", lang.Code, stage, tag)
			}
		}
	}
}

func TestStartupBootPageGenericStages(t *testing.T) {
	for _, lang := range []string{"en", "ko"} {
		for _, stage := range []string{successorStageCutover, successorStageCutoverRecovered, `<b>"future"`} {
			page := bootPage(t, stage, "Cookie", wsi18n.CookieName+"="+lang)
			if got, want := bootText(t, page, "startup-stage"), wsi18n.Table(lang)["startup.boot.waiting"]; got != want {
				t.Errorf("%s: stage %s reads %q, want %q", lang, stage, got, want)
			}
			if tag := bootProgressTag(t, page); !strings.Contains(tag, `data-mode="indeterminate"`) || strings.Contains(tag, "aria-valuenow") {
				t.Errorf("%s: stage %s progress = %s", lang, stage, tag)
			}
			if bootText(t, page, "startup-step") != "" || strings.Contains(page, "<b>") {
				t.Errorf("%s: stage %s shows a step or raw markup", lang, stage)
			}
		}
	}
}

// bootScript runs the page's own script against a fake document, a fake clock
// and a scripted /health. Reloading only counts.
type bootScript struct {
	t         *testing.T
	vm        *goja.Runtime
	unhandled int
}

const bootScriptHost = `
var clock = 0, epoch = 1000000, timers = [], polls = 0, reloads = 0, health = null, els = {}, window = {};
window.origin = "http://127.0.0.1:29417";
window.sessionStorage = { getItem: function (k) { return k in stored ? stored[k] : null; }, setItem: function (k, v) { stored[k] = v; } };
var document = { getElementById: function (id) {
  return els[id] || (els[id] = { textContent: "", hidden: true, style: {}, attrs: {},
    setAttribute: function (k, v) { this.attrs[k] = String(v); }, removeAttribute: function (k) { delete this.attrs[k]; } });
} };
var performance = { now: function () { return clock; } };
Date.now = function () { return epoch + clock; };
var location = { reload: function () { reloads++; } };
function setTimeout(fn, ms) { var t = { fn: fn, at: clock + ms }; timers.push(t); return t; }
function clearTimeout(t) { timers = timers.filter(function (x) { return x !== t; }); }
function AbortController() { var self = this; this.signal = {}; this.abort = function () { if (self.signal.onabort) self.signal.onabort(); }; }
function fetch(url, init) {
  if (url !== "/health" || init.cache !== "no-store") throw new Error("unexpected fetch " + url);
  polls++;
  if (health === "hang") return new Promise(function (_, reject) { init.signal.onabort = function () { reject(new Error("aborted")); }; });
  if (!health) return Promise.reject(new TypeError("Failed to fetch"));
  var h = health;
  return Promise.resolve({ status: h.status, json: function () { return h.body ? Promise.resolve(h.body) : Promise.reject(new SyntaxError("not JSON")); } });
}
function step(until) {
  timers.sort(function (a, b) { return a.at - b.at; });
  if (!timers.length || timers[0].at > until) { clock = until; return false; }
  var t = timers.shift(); clock = t.at; t.fn(); return true;
}
`

// startBootScript loads the page of one navigation. stored is the tab's
// sessionStorage; setup changes the host before the page script runs.
func startBootScript(t *testing.T, stored map[string]string, setup string) *bootScript {
	t.Helper()
	page := bootPage(t, wssplash.StageAgents)
	_, rest, ok := strings.Cut(page, "<script>")
	script, _, closed := strings.Cut(rest, "</script>")
	if !ok || !closed || strings.Contains(rest, "<script") {
		t.Fatal("the page does not hold exactly one inline script")
	}
	b := &bootScript{t: t, vm: goja.New()}
	b.vm.SetPromiseRejectionTracker(func(_ *goja.Promise, op goja.PromiseRejectionOperation) {
		if op == goja.PromiseRejectionReject {
			b.unhandled++
		} else {
			b.unhandled--
		}
	})
	if err := b.vm.Set("stored", stored); err != nil {
		t.Fatal(err)
	}
	b.run(bootScriptHost)
	b.run(setup)
	b.run(script)
	return b
}

func (b *bootScript) run(src string) goja.Value {
	b.t.Helper()
	v, err := b.vm.RunString(src)
	if err != nil {
		b.t.Fatalf("uncaught script error: %v", err)
	}
	if b.unhandled != 0 {
		b.t.Fatalf("%d unhandled promise rejections", b.unhandled)
	}
	return v
}

func (b *bootScript) advance(ms int) {
	b.t.Helper()
	until := b.num("clock") + ms
	for b.run(fmt.Sprintf("step(%d)", until)).ToBoolean() {
	}
}

func (b *bootScript) num(expr string) int { b.t.Helper(); return int(b.run(expr).ToInteger()) }

func (b *bootScript) str(expr string) string { b.t.Helper(); return b.run(expr).String() }

// reloadsAfter answers 200 from now on and reports the milliseconds until the
// page reloads.
func (b *bootScript) reloadsAfter(limit int) int {
	b.t.Helper()
	b.run(`health = { status: 200 }`)
	start := b.num("clock")
	for b.num("reloads") == 0 {
		if b.num("clock")-start > limit {
			b.t.Fatalf("no reload within %d ms of 200", limit)
		}
		b.advance(50)
	}
	return b.num("clock") - start
}

func TestStartupBootScriptFollowsStagesAcrossARestart(t *testing.T) {
	b := startBootScript(t, map[string]string{}, `health = { status: 503, body: { stage: "server", seq: 5, total: 7, label: "English label" } }`)
	if b.str(`els["startup-stage"].textContent`) != wsi18n.Table("en")["startup.stage.server"] ||
		b.str(`els["startup-step"].textContent`) != "5 / 7" ||
		b.str(`els["startup-progress"].attrs["data-mode"]`) != "determinate" ||
		b.str(`els["startup-progress-fill"].style.width`) != "71%" {
		t.Fatalf("a known stage renders as %s", b.str("JSON.stringify(els)"))
	}
	if b.run(`els["startup-hint"].hidden`).ToBoolean() {
		t.Error("a page that recovers by itself hides the hint")
	}
	generic := func(when string) {
		t.Helper()
		if b.str(`els["startup-stage"].textContent`) != wsi18n.Table("en")["startup.boot.waiting"] ||
			b.str(`els["startup-step"].textContent`) != "" ||
			b.str(`els["startup-progress"].attrs["data-mode"]`) != "indeterminate" ||
			b.run(`"aria-valuenow" in els["startup-progress"].attrs`).ToBoolean() {
			t.Fatalf("%s renders as %s", when, b.str("JSON.stringify(els)"))
		}
	}
	for _, body := range []string{`{ stage: "cutover", label: "x" }`, `{ stage: "constructor", seq: 1, total: 7 }`, `{}`, `null`} {
		b.run(`health = { status: 503, body: ` + body + ` }`)
		b.advance(startupBootPollMs)
		generic("body " + body)
	}
	// No give-up: ten minutes of refused connections keep the poll rate.
	b.run(`health = null`)
	before := b.num("polls")
	b.advance(600000)
	generic("an unreachable daemon")
	if got := b.num("polls") - before; got != 600000/startupBootPollMs {
		t.Errorf("%d polls in ten minutes, want one per %d ms", got, startupBootPollMs)
	}
	// A poll that is never answered is abandoned and the next one runs.
	b.run(`health = "hang"`)
	b.advance(startupBootPollMs)
	before = b.num("polls")
	b.advance(startupBootStallMs + startupBootPollMs)
	if b.num("polls") <= before {
		t.Error("an unanswered poll ends the loop")
	}
	if b.num("reloads") != 0 {
		t.Fatal("the page reloaded before /health answered 200")
	}
	if got := b.reloadsAfter(60000); got < startupBootReloadMinMs {
		t.Errorf("the page reloaded %d ms after 200, want at least %d", got, startupBootReloadMinMs)
	}
	b.advance(60000)
	if got := b.num("reloads"); got != 1 {
		t.Errorf("%d reloads, want one", got)
	}
}

func TestStartupBootScriptNeedsReadinessToLast(t *testing.T) {
	b := startBootScript(t, map[string]string{}, `health = { status: 200 }`)
	b.run(`health = { status: 503, body: { stage: "agents", seq: 4, total: 7 } }`)
	b.advance(startupBootPollMs * 4)
	if b.num("reloads") != 0 {
		t.Fatal("one 200 followed by 503 reloaded the page")
	}
	b.reloadsAfter(60000)
}

// Reloads that land back on the boot page grow apart up to the cap; an old
// record starts over.
func TestStartupBootScriptBacksOffRapidReloads(t *testing.T) {
	stored := map[string]string{}
	epoch := 1000000
	load := func() int {
		b := startBootScript(t, stored, fmt.Sprintf(`epoch = %d; health = { status: 200 }`, epoch))
		took := b.reloadsAfter(startupBootReloadMaxMs * 2)
		epoch += took
		return took
	}
	want := startupBootReloadMinMs
	for i := 0; i < 9; i++ {
		if got := load(); got < want || got > want+50 {
			t.Fatalf("reload %d came after %d ms, want %d", i+1, got, want)
		}
		want = min(want*2, startupBootReloadMaxMs)
	}
	if len(stored) != 1 || stored[startupBootReloadKey] == "" {
		t.Fatalf("sessionStorage = %v, want only %s", stored, startupBootReloadKey)
	}
	epoch += startupBootReloadResetMs
	if got := load(); got > startupBootReloadMinMs+50 {
		t.Errorf("an old record still delays the reload by %d ms", got)
	}
	stored[startupBootReloadKey] = "garbage"
	if got := load(); got > startupBootReloadMinMs+50 {
		t.Errorf("an unreadable record delays the reload by %d ms", got)
	}
}

func TestStartupBootScriptWithoutStorage(t *testing.T) {
	const getterThrows = `Object.defineProperty(window, "sessionStorage", { get: function () { throw new Error("SecurityError"); } });`
	for name, setup := range map[string]string{
		"getter throws": getterThrows,
		"write throws":  `window.sessionStorage.setItem = function () { throw new Error("QuotaExceededError"); };`,
	} {
		t.Run(name, func(t *testing.T) {
			b := startBootScript(t, map[string]string{}, setup+`health = { status: 200 };`)
			if got := b.reloadsAfter(60000); got < startupBootReloadBlindMs {
				t.Errorf("reload after %d ms, want at least %d", got, startupBootReloadBlindMs)
			}
		})
	}
	t.Run("opaque origin", func(t *testing.T) {
		b := startBootScript(t, map[string]string{}, getterThrows+`window.origin = "null"; health = { status: 200 };`)
		b.advance(600000)
		if b.num("polls") != 0 || b.num("reloads") != 0 || b.num("timers.length") != 0 {
			t.Errorf("an opaque-origin frame made %d polls and %d reloads", b.num("polls"), b.num("reloads"))
		}
		if !b.run(`els["startup-hint"] === undefined || els["startup-hint"].hidden`).ToBoolean() {
			t.Error("an opaque-origin frame promises to open by itself")
		}
	})
}
