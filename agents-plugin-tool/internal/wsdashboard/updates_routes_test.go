package wsdashboard

// Route suites for /api/updates*, /api/harness/{name}/stop and /update.
// Every process row lives in the synthetic wsproctree backend of the stop
// suites (no host process table, no real signal), the remote registry is
// an in-process RoundTripper, and the update child is a per-daemon fake
// callback: no request reaches the network, installs or kills anything.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsharnessupdate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const urHost = "127.0.0.1:7777"

// urRunner is the injected update child. It mirrors wsharnessupdate.Run's
// contract: preflight runs last before the child, and its error yields
// binary_locked without starting anything.
type urRunner struct {
	mu     sync.Mutex
	calls  []string // name + " " + binaryPath
	before func(name string)
	gates  map[string]chan struct{}
	result func(name string) wsharnessupdate.Result
}

func (r *urRunner) run(ctx context.Context, name, binaryPath string, preflight func() error) wsharnessupdate.Result {
	r.mu.Lock()
	r.calls = append(r.calls, name+" "+binaryPath)
	before, gate, result := r.before, r.gates[name], r.result
	r.mu.Unlock()
	if before != nil {
		before(name)
	}
	if err := preflight(); err != nil {
		return wsharnessupdate.Result{Code: wsharnessupdate.CodeBinaryLocked, Message: "preflight", ExitCode: -1, Err: err}
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
		}
	}
	if result != nil {
		return result(name)
	}
	return wsharnessupdate.Result{Started: true, ExitCode: 0}
}

func (r *urRunner) count(name string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, c := range r.calls {
		if strings.HasPrefix(c, name+" ") {
			n++
		}
	}
	return n
}

func (r *urRunner) all() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string{}, r.calls...)
}

type urFixture struct {
	t      *testing.T
	w      *hsWorld
	h      http.Handler
	reg    *updatesFakeRegistry
	clk    *updatesFakeClock
	runner *urRunner
	claude hsInstall
	codex  hsInstall

	mu       sync.Mutex
	paths    map[string]string
	versions map[string]string
	next     map[string]string // version a Rescan installs
	rescans  map[string]int
}

func newURFixture(t *testing.T) *urFixture {
	t.Helper()
	claude, codex := hsClaudeShape(t), hsCodexShape(t)
	f := &urFixture{
		t:      t,
		w:      newHSWorld(t, map[string]hsInstall{"claude": claude, "codex": codex}),
		reg:    &updatesFakeRegistry{},
		clk:    newUpdatesFakeClock(),
		runner: &urRunner{gates: map[string]chan struct{}{}},
		claude: claude,
		codex:  codex,
		paths: map[string]string{
			"claude": claude.shim,
			"codex":  codex.shim,
			"agy":    hsWrite(t, filepath.Join(wstestutil.CanonicalTempDir(t), "custom", "agy.exe"), "exe"),
		},
		versions: map[string]string{"claude": "2.1.0 (Claude Code)", "codex": "codex-cli 0.1.0", "agy": "agy 1.6.4"},
		next:     map[string]string{},
		rescans:  map[string]int{},
	}
	launches := map[string]func() (string, []string, error){"claude": claude.launch, "codex": codex.launch}
	traits := HarnessTraitSet{}
	for name := range f.paths {
		traits[name] = HarnessTraits{Binary: f.binary(name, launches[name])}
	}
	d := f.w.d
	d.harnesses = traits
	d.updates.client = &http.Client{Transport: f.reg}
	d.updates.now = f.clk.Now
	d.harnessUpdatePlatform = "windows"
	d.harnessUpdateRun = f.runner.run
	t.Cleanup(d.updates.shutdown)
	mux := http.NewServeMux()
	d.registerUpdatesRoutes(mux)
	f.h = mux
	return f
}

func (f *urFixture) binary(name string, launch func() (string, []string, error)) *HarnessBinaryTraits {
	return &HarnessBinaryTraits{
		Status: func() HarnessBinaryStatus {
			f.mu.Lock()
			defer f.mu.Unlock()
			return HarnessBinaryStatus{BinaryPath: f.paths[name], BinarySource: "path", Version: f.versions[name]}
		},
		Launch: launch,
		Rescan: func(context.Context) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.rescans[name]++
			if v := f.next[name]; v != "" {
				f.versions[name] = v
			}
		},
	}
}

func (f *urFixture) set(m map[string]string, name, value string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m[name] = value
}

func (f *urFixture) rescanCounts() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]int{}
	for k, v := range f.rescans {
		out[k] = v
	}
	return out
}

// sideEffects lists every mutating call the fakes recorded.
func (f *urFixture) sideEffects() []string {
	var out []string
	for _, c := range f.runner.all() {
		out = append(out, "run "+c)
	}
	for _, p := range f.w.agents.pausedCalls() {
		out = append(out, "pause "+p)
	}
	stops, shardStops, drains := f.w.holders.calls()
	for _, s := range append(append(stops, shardStops...), drains...) {
		out = append(out, "holder "+s)
	}
	for _, p := range f.w.pool.calls() {
		out = append(out, "pool "+p)
	}
	for _, pid := range f.w.be.killedPIDs() {
		out = append(out, "kill "+strconv.Itoa(pid))
	}
	return out
}

func (f *urFixture) noScan(on bool) {
	f.w.be.mu.Lock()
	f.w.be.noScan = on
	f.w.be.mu.Unlock()
}

// urDo serves one request as the dashboard page on this machine; mods
// adjust it into the variant under test.
func (f *urFixture) do(method, target, body string, mods ...func(*http.Request)) *httptest.ResponseRecorder {
	return urServe(f.h, method, target, body, mods...)
}

func urServe(h http.Handler, method, target, body string, mods ...func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:50000"
	req.Host = urHost
	req.Header.Set("Origin", "http://"+urHost)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, mod := range mods {
		mod(req)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

type urEnvelope struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error *struct {
		Code    string          `json:"code"`
		Message string          `json:"message"`
		Details json.RawMessage `json:"details"`
	} `json:"error"`
}

// urDecode checks the shared response contract (no-store, JSON envelope)
// and the status, and answers the envelope.
func urDecode(t *testing.T, label string, rec *httptest.ResponseRecorder, status int, code string) urEnvelope {
	t.Helper()
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("%s: Cache-Control = %q, want no-store", label, got)
	}
	var env urEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("%s: body %q is not an envelope: %v", label, rec.Body.String(), err)
	}
	if rec.Code != status {
		t.Fatalf("%s: status = %d (%s), want %d", label, rec.Code, rec.Body.String(), status)
	}
	switch {
	case code == "" && (!env.OK || env.Error != nil || len(env.Data) == 0):
		t.Fatalf("%s: envelope = %s, want ok with data", label, rec.Body.String())
	case code != "" && (env.OK || env.Error == nil || env.Error.Code != code || env.Error.Message == ""):
		t.Fatalf("%s: envelope = %s, want error %s", label, rec.Body.String(), code)
	}
	return env
}

func urKeys(t *testing.T, raw json.RawMessage) []string {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("not an object: %s", raw)
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func urInto(t *testing.T, raw json.RawMessage, into any) {
	t.Helper()
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
}

type urRoute struct{ method, path, body string }

var urRoutes = []urRoute{
	{http.MethodGet, "/api/updates", ""},
	{http.MethodPost, "/api/updates/check", "{}"},
	{http.MethodPost, "/api/harness/claude/stop", `{"dry_run":true}`},
	{http.MethodPost, "/api/harness/claude/stop", `{"confirmed_processes":[]}`},
	{http.MethodPost, "/api/harness/claude/update", "{}"},
}

func TestUpdatesRoutesAccessMatrix(t *testing.T) {
	f := newURFixture(t)
	f.noScan(true)
	refusals := []struct {
		name   string
		mod    func(*http.Request)
		status int
		code   string
	}{
		{"LAN peer", func(r *http.Request) { r.RemoteAddr = "192.168.7.30:50000" }, http.StatusNotFound, "not_found"},
		{"LAN host", func(r *http.Request) {
			r.Host = "192.168.7.20:7777"
			r.Header.Set("Origin", "http://192.168.7.20:7777")
		}, http.StatusNotFound, "not_found"},
		{"rebinding host", func(r *http.Request) {
			r.Host = "evil.example:7777"
			r.Header.Set("Origin", "http://evil.example:7777")
		}, http.StatusNotFound, "not_found"},
		{"agent self-curl", func(r *http.Request) { *r = *r.WithContext(context.WithValue(r.Context(), daemonCurlKey{}, true)) }, http.StatusForbidden, "forbidden"},
		{"cross origin", func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") }, http.StatusForbidden, "origin_required"},
		{"https origin", func(r *http.Request) { r.Header.Set("Origin", "https://"+urHost) }, http.StatusForbidden, "origin_required"},
		{"null origin", func(r *http.Request) { r.Header.Set("Origin", "null") }, http.StatusForbidden, "origin_required"},
		{"two origins", func(r *http.Request) { r.Header.Add("Origin", "http://"+urHost) }, http.StatusForbidden, "origin_required"},
		{"cross-site fetch", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, http.StatusForbidden, "origin_required"},
		{"same-site fetch", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-site") }, http.StatusForbidden, "origin_required"},
		{"two fetch sites", func(r *http.Request) { r.Header.Add("Sec-Fetch-Site", "same-origin") }, http.StatusForbidden, "origin_required"},
		{"no origin, no fetch metadata", func(r *http.Request) {
			r.Header.Del("Origin")
			r.Header.Del("Sec-Fetch-Site")
		}, http.StatusForbidden, "origin_required"},
		{"no origin, user navigation", func(r *http.Request) {
			r.Header.Del("Origin")
			r.Header.Set("Sec-Fetch-Site", "none")
		}, http.StatusForbidden, "origin_required"},
	}
	for _, route := range urRoutes {
		for _, ref := range refusals {
			label := route.method + " " + route.path + " as " + ref.name
			urDecode(t, label, f.do(route.method, route.path, route.body, ref.mod), ref.status, ref.code)
		}
		wrong := http.MethodPost
		if route.method == http.MethodPost {
			wrong = http.MethodGet
		}
		for _, m := range []string{wrong, http.MethodHead, http.MethodPut} {
			rec := f.do(m, route.path, route.body)
			if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != route.method || rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("%s %s = %d Allow=%q, want 405 Allow %s", m, route.path, rec.Code, rec.Header().Get("Allow"), route.method)
			}
		}
		if route.method == http.MethodPost {
			// A POST must carry the Origin, even when marked same-origin.
			rec := f.do(route.method, route.path, route.body, func(r *http.Request) { r.Header.Del("Origin") })
			urDecode(t, route.path+" POST without Origin", rec, http.StatusForbidden, "origin_required")
		}
	}
	if fx := f.sideEffects(); len(fx) != 0 || f.reg.count() != 0 || len(f.rescanCounts()) != 0 {
		t.Fatalf("refused requests had effects: %v registry=%d rescans=%v", fx, f.reg.count(), f.rescanCounts())
	}

	// A browser's same-origin GET fetch omits Origin and passes.
	rec := f.do(http.MethodGet, "/api/updates", "", func(r *http.Request) { r.Header.Del("Origin") })
	urDecode(t, "same-origin GET without Origin", rec, http.StatusOK, "")
	urDecode(t, "same-origin GET with Origin", f.do(http.MethodGet, "/api/updates", ""), http.StatusOK, "")
}

func TestUpdatesRoutesMaliciousBodies(t *testing.T) {
	f := newURFixture(t)
	f.noScan(true)
	big := `{"confirmed_processes":[` + strings.Repeat(`{"pid":1,"birth":"b"},`, 1200) + `{"pid":1,"birth":"b"}]}`
	many := `{"confirmed_processes":[` + strings.Repeat(`{"pid":1,"birth":"b"},`, harnessConfirmMax) + `{"pid":1,"birth":"b"}]}`
	stopBodies := []string{
		"", " ", "null", "[]", `"x"`, "{}", "{", `{"dry_run":true`,
		`{"dry_run":false}`, `{"dry_run":"true"}`, `{"dry_run":1}`, `{"dry_run":null}`,
		`{"dry_run":true,"confirmed_processes":[]}`, `{"dry_run":true,"dry_run":true}`,
		`{"dry_run":true} {}`, `{"dry_run":true}x`, `{"dry_run":true}null`, `{"extra":1}`,
		`{"dry_run":true,"extra":1}`, `{"DRY_RUN":true}`,
		`{"confirmed_processes":null}`, `{"confirmed_processes":{}}`, `{"confirmed_processes":"[]"}`,
		`{"confirmed_processes":[null]}`, `{"confirmed_processes":[[]]}`,
		`{"confirmed_processes":[{"pid":1}]}`, `{"confirmed_processes":[{"birth":"b"}]}`,
		`{"confirmed_processes":[{"pid":1,"birth":""}]}`, `{"confirmed_processes":[{"pid":0,"birth":"b"}]}`,
		`{"confirmed_processes":[{"pid":-1,"birth":"b"}]}`, `{"confirmed_processes":[{"pid":1.5,"birth":"b"}]}`,
		`{"confirmed_processes":[{"pid":"1","birth":"b"}]}`, `{"confirmed_processes":[{"pid":null,"birth":"b"}]}`,
		`{"confirmed_processes":[{"pid":1,"birth":null}]}`, `{"confirmed_processes":[{"pid":1,"birth":7}]}`,
		`{"confirmed_processes":[{"pid":4294967296,"birth":"b"}]}`, `{"confirmed_processes":[{"pid":1e3,"birth":"b"}]}`,
		`{"confirmed_processes":[{"pid":1,"birth":"b","image_path":"x"}]}`,
		`{"confirmed_processes":[{"pid":1,"pid":2,"birth":"b"}]}`,
		`{"confirmed_processes":[{"pid":1,"birth":"b\u0000"}]}`,
		`{"confirmed_processes":[{"pid":1,"birth":"` + strings.Repeat("b", harnessBirthMax+1) + `"}]}`,
		many, big,
	}
	for _, body := range stopBodies {
		label := "stop body " + body
		if len(label) > 80 {
			label = label[:80]
		}
		urDecode(t, label, f.do(http.MethodPost, "/api/harness/claude/stop", body), http.StatusBadRequest, "invalid_request")
	}
	for _, path := range []string{"/api/harness/claude/update", "/api/updates/check"} {
		for _, body := range []string{"", "null", "[]", `{"x":1}`, `{"dry_run":true}`, "{} {}", "{}x", "{", strings.Repeat(" ", updatesRequestMax+1) + "{}"} {
			urDecode(t, path+" body "+strings.TrimSpace(body), f.do(http.MethodPost, path, body), http.StatusBadRequest, "invalid_request")
		}
	}
	if fx := f.sideEffects(); len(fx) != 0 || f.reg.count() != 0 || len(f.rescanCounts()) != 0 {
		t.Fatalf("rejected bodies had effects: %v registry=%d rescans=%v", fx, f.reg.count(), f.rescanCounts())
	}
}

func TestUpdatesRoutesUnknownHarness(t *testing.T) {
	f := newURFixture(t)
	f.noScan(true)
	delete(f.w.d.harnesses, "codex")
	for _, path := range []string{
		"/api/harness/nope/update", "/api/harness/Claude/stop", "/api/harness/claude",
		"/api/harness/claude/", "/api/harness/claude/upgrade", "/api/harness/claude/stop/x",
		"/api/harness/codex/update", "/api/harness/codex/stop", "/api/harness/claude%2Fstop/update",
	} {
		body := "{}"
		if strings.HasSuffix(path, "/stop") {
			body = `{"dry_run":true}`
		}
		urDecode(t, path, f.do(http.MethodPost, path, body), http.StatusNotFound, "not_found")
	}
	var payload updatesPayload
	urInto(t, urDecode(t, "GET", f.do(http.MethodGet, "/api/updates", ""), http.StatusOK, "").Data, &payload)
	for _, h := range payload.Harnesses {
		if h.Name == "codex" {
			t.Fatalf("an unregistered harness is listed: %+v", h)
		}
	}
	if fx := f.sideEffects(); len(fx) != 0 {
		t.Fatalf("unknown harness requests had effects: %v", fx)
	}
}

func TestUpdatesRoutesUnsupportedPlatform(t *testing.T) {
	for _, platform := range []string{"darwin", "linux"} {
		t.Run(platform, func(t *testing.T) {
			f := newURFixture(t)
			f.noScan(true)
			f.w.d.harnessUpdatePlatform = platform
			urDecode(t, "dry run", f.do(http.MethodPost, "/api/harness/claude/stop", `{"dry_run":true}`), http.StatusConflict, "unsupported_platform")
			urDecode(t, "stop", f.do(http.MethodPost, "/api/harness/claude/stop", `{"confirmed_processes":[]}`), http.StatusConflict, "unsupported_platform")
			urDecode(t, "update", f.do(http.MethodPost, "/api/harness/claude/update", "{}"), http.StatusConflict, "unsupported_platform")
			var payload updatesPayload
			urInto(t, urDecode(t, "GET", f.do(http.MethodGet, "/api/updates", ""), http.StatusOK, "").Data, &payload)
			if payload.Platform != platform {
				t.Fatalf("platform = %q, want %q", payload.Platform, platform)
			}
			for _, h := range payload.Harnesses {
				if h.CanAutoUpdate {
					t.Fatalf("%s offers one-click update on %s", h.Name, platform)
				}
			}
			if fx := f.sideEffects(); len(fx) != 0 {
				t.Fatalf("unsupported platform requests had effects: %v", fx)
			}
		})
	}
}

func TestUpdatesRoutesGetPayload(t *testing.T) {
	f := newURFixture(t)
	f.noScan(true)
	f.w.agents.setSessions("claude", HarnessUpdateSession{ID: "r-lead", Title: "Lead A", Kind: "lead"})
	rec := f.do(http.MethodGet, "/api/updates", "")
	env := urDecode(t, "GET", rec, http.StatusOK, "")
	hsEqual(t, "envelope keys", urKeys(t, rec.Body.Bytes()), []string{"data", "ok"})
	hsEqual(t, "payload keys", urKeys(t, env.Data), []string{"check_error", "checked_at", "harnesses", "platform", "remote_check_enabled", "ttl_seconds"})
	var raw struct {
		Harnesses []json.RawMessage `json:"harnesses"`
	}
	urInto(t, env.Data, &raw)
	for _, h := range raw.Harnesses {
		hsEqual(t, "harness keys", urKeys(t, h), []string{
			"available", "binary_path", "can_auto_update", "channel", "cmd", "current", "current_raw",
			"label", "latest", "name", "remote_check", "sessions", "update_available",
		})
	}
	var p updatesPayload
	urInto(t, env.Data, &p)
	if p.Platform != "windows" || p.TTLSeconds != 86400 || !p.RemoteCheckEnabled || p.CheckError != "" || p.CheckedAt != f.clk.Now().UnixMilli() {
		t.Fatalf("payload header = %+v", p)
	}
	var names []string
	byName := map[string]harnessUpdate{}
	for _, h := range p.Harnesses {
		names = append(names, h.Name)
		byName[h.Name] = h
	}
	var catalog []string
	for _, tg := range wsharnessupdate.Catalog() {
		catalog = append(catalog, tg.Name)
		if byName[tg.Name].Label != tg.Label {
			t.Errorf("%s label = %q, want the catalog's %q", tg.Name, byName[tg.Name].Label, tg.Label)
		}
	}
	hsEqual(t, "harness order", names, catalog)

	claude := byName["claude"]
	want := harnessUpdate{
		Name: "claude", Label: claude.Label, Available: true, Current: "2.1.0", CurrentRaw: "2.1.0 (Claude Code)",
		Latest: updatesTestVersion(hsPackage(t, "claude")), UpdateAvailable: true, RemoteCheck: "ok",
		Channel: "npm", CanAutoUpdate: true, Cmd: claude.Cmd, BinaryPath: f.claude.shim,
		Sessions: []HarnessUpdateSession{{ID: "r-lead", Title: "Lead A", Kind: "lead"}},
	}
	if claude.Cmd == "" || !reflect.DeepEqual(claude, want) {
		t.Fatalf("claude = %+v\nwant %+v", claude, want)
	}
	codex := byName["codex"]
	if codex.Current != "0.1.0" || !codex.UpdateAvailable || codex.Channel != "npm" || !codex.CanAutoUpdate || codex.Sessions == nil || len(codex.Sessions) != 0 {
		t.Fatalf("codex = %+v", codex)
	}
	agy := byName["agy"]
	if agy.RemoteCheck != "unsupported" || agy.Latest != "" || agy.UpdateAvailable || agy.CanAutoUpdate || agy.Channel != "unknown" || agy.Current != "1.6.4" {
		t.Fatalf("agy = %+v", agy)
	}
	if fx := f.sideEffects(); len(fx) != 0 || len(f.rescanCounts()) != 0 {
		t.Fatalf("GET had effects: %v rescans=%v", fx, f.rescanCounts())
	}
}

// A daemon without the production update host (a page fixture) never
// reaches the network; a forced check still rescans local binaries.
func TestUpdatesRoutesOfflineWithoutHost(t *testing.T) {
	f := newURFixture(t)
	f.noScan(true)
	f.w.d.agents = nil
	var p updatesPayload
	urInto(t, urDecode(t, "GET", f.do(http.MethodGet, "/api/updates", ""), http.StatusOK, "").Data, &p)
	if p.RemoteCheckEnabled || p.CheckedAt != 0 {
		t.Fatalf("payload = %+v, want remote checks off", p)
	}
	for _, h := range p.Harnesses {
		if (h.RemoteCheck != "disabled" && h.RemoteCheck != "unsupported") || h.UpdateAvailable {
			t.Fatalf("%s = %+v", h.Name, h)
		}
	}
	urDecode(t, "check", f.do(http.MethodPost, "/api/updates/check", "{}"), http.StatusOK, "")
	if f.reg.count() != 0 {
		t.Fatalf("registry requests = %v, want none", f.reg.requested())
	}
	hsEqual(t, "rescans", f.rescanCounts(), map[string]int{"claude": 1, "codex": 1, "agy": 1})
}

func TestUpdatesRoutesCheckForcesRemoteAndRescan(t *testing.T) {
	f := newURFixture(t)
	f.noScan(true)
	f.set(f.next, "claude", updatesTestVersion(hsPackage(t, "claude"))+" (Claude Code)")
	var p updatesPayload
	urInto(t, urDecode(t, "check", f.do(http.MethodPost, "/api/updates/check", "{}"), http.StatusOK, "").Data, &p)
	npm := len(npmTargetsOrSkip(t))
	if f.reg.count() != npm {
		t.Fatalf("registry requests = %v, want one per npm target", f.reg.requested())
	}
	hsEqual(t, "rescans", f.rescanCounts(), map[string]int{"claude": 1, "codex": 1, "agy": 1})
	for _, h := range p.Harnesses {
		if h.Name == "claude" && (h.UpdateAvailable || h.Current != h.Latest) {
			t.Fatalf("claude after rescan = %+v, want up to date", h)
		}
	}
	// Inside the 2s minimum interval: cached payload, no rescan, no lookup.
	urDecode(t, "check again", f.do(http.MethodPost, "/api/updates/check", "{}"), http.StatusOK, "")
	if f.reg.count() != npm || f.rescanCounts()["claude"] != 1 {
		t.Fatalf("check inside the interval reached out: registry=%d rescans=%v", f.reg.count(), f.rescanCounts())
	}
	f.clk.Advance(3 * time.Second)
	urDecode(t, "check later", f.do(http.MethodPost, "/api/updates/check", "{}"), http.StatusOK, "")
	if f.reg.count() != 2*npm || f.rescanCounts()["claude"] != 2 {
		t.Fatalf("check after the interval: registry=%d rescans=%v", f.reg.count(), f.rescanCounts())
	}
	if fx := f.sideEffects(); len(fx) != 0 {
		t.Fatalf("check had stop/update effects: %v", fx)
	}
}

func TestUpdatesRoutesStopPlanConsentAndStalePlan(t *testing.T) {
	f := newURFixture(t)
	ext := hsProc(600, 1, f.claude.main)
	f.w.be.add(ext)
	f.w.agents.setSessions("claude", HarnessUpdateSession{ID: "r-lead", Title: "Lead A", Kind: "lead"})

	env := urDecode(t, "dry run", f.do(http.MethodPost, "/api/harness/claude/stop", `{"dry_run":true}`), http.StatusOK, "")
	hsEqual(t, "plan keys", urKeys(t, env.Data), []string{"external_processes", "sessions"})
	var plan harnessStopPlan
	urInto(t, env.Data, &plan)
	hsEqual(t, "plan sessions", hsSessionIDs(plan.Sessions), []string{"r-lead"})
	hsEqual(t, "plan external", plan.ExternalProcesses, []harnessExternalProcess{{PID: 600, Birth: ext.Birth, ImagePath: f.claude.main}})
	if fx := f.sideEffects(); len(fx) != 0 {
		t.Fatalf("dry run had effects: %v", fx)
	}

	// A stale plan (the incarnation changed) terminates nothing.
	env = urDecode(t, "stale confirm", f.do(http.MethodPost, "/api/harness/claude/stop", `{"confirmed_processes":[{"pid":600,"birth":"birth-stale"}]}`), http.StatusConflict, "binary_locked")
	var locked harnessLockDetails
	urInto(t, env.Error.Details, &locked)
	if locked.BinaryPath != f.claude.shim || !reflect.DeepEqual(locked.PIDs, []int{600}) {
		t.Fatalf("binary_locked details = %+v", locked)
	}
	if k := f.w.be.killedPIDs(); len(k) != 0 {
		t.Fatalf("stale confirmation killed %v", k)
	}
	hsEqual(t, "paused", f.w.agents.pausedCalls(), []string{"claude/r-lead"})

	env = urDecode(t, "confirm", f.do(http.MethodPost, "/api/harness/claude/stop", `{"confirmed_processes":[{"pid":600,"birth":"`+ext.Birth+`"}]}`), http.StatusOK, "")
	var res harnessStopResult
	urInto(t, env.Data, &res)
	hsEqual(t, "stop keys", urKeys(t, env.Data), []string{"stopped"})
	if res.Stopped != 1 || !reflect.DeepEqual(f.w.be.killedPIDs(), []int{600}) {
		t.Fatalf("stop = %+v killed=%v", res, f.w.be.killedPIDs())
	}
	if n := len(f.runner.all()); n != 0 {
		t.Fatalf("stop ran the update child %d times", n)
	}
}

func TestUpdatesRoutesUpdateSuccess(t *testing.T) {
	f := newURFixture(t)
	urDecode(t, "GET", f.do(http.MethodGet, "/api/updates", ""), http.StatusOK, "")
	latest := updatesTestVersion(hsPackage(t, "claude"))
	f.set(f.next, "claude", latest+" (Claude Code)")
	env := urDecode(t, "update", f.do(http.MethodPost, "/api/harness/claude/update", "{}"), http.StatusOK, "")
	hsEqual(t, "data keys", urKeys(t, env.Data), []string{"harness"})
	var done harnessUpdateDone
	urInto(t, env.Data, &done)
	h := done.Harness
	if h.Name != "claude" || h.Current != latest || h.Latest != latest || h.UpdateAvailable || h.RemoteCheck != "ok" || h.Sessions == nil {
		t.Fatalf("updated harness = %+v", h)
	}
	hsEqual(t, "runs", f.runner.all(), []string{"claude " + f.claude.shim})
	hsEqual(t, "rescans", f.rescanCounts(), map[string]int{"claude": 1})
	if p := f.w.agents.pausedCalls(); len(p) != 0 {
		t.Fatalf("update paused sessions: %v", p)
	}
	if n := f.reg.count(); n != len(npmTargetsOrSkip(t)) {
		t.Fatalf("update reached the registry: %v", f.reg.requested())
	}
}

func TestUpdatesRoutesUpdateRefusals(t *testing.T) {
	t.Run("manual", func(t *testing.T) {
		f := newURFixture(t)
		f.noScan(true)
		f.set(f.paths, "claude", hsWrite(t, filepath.Join(wstestutil.CanonicalTempDir(t), "custom", "claude.exe"), "exe"))
		env := urDecode(t, "update", f.do(http.MethodPost, "/api/harness/claude/update", "{}"), http.StatusConflict, "manual_update_required")
		var details harnessManualDetails
		urInto(t, env.Error.Details, &details)
		hsEqual(t, "details keys", urKeys(t, env.Error.Details), []string{"channel", "cmd"})
		if details.Channel != "unknown" {
			t.Fatalf("details = %+v", details)
		}
		urDecode(t, "agy", f.do(http.MethodPost, "/api/harness/agy/update", "{}"), http.StatusConflict, "manual_update_required")
		if fx := f.sideEffects(); len(fx) != 0 {
			t.Fatalf("manual refusal had effects: %v", fx)
		}
	})
	t.Run("live session", func(t *testing.T) {
		f := newURFixture(t)
		f.w.agents.setSessions("claude", HarnessUpdateSession{ID: "r-lead", Title: "Lead A", Kind: "lead"})
		env := urDecode(t, "update", f.do(http.MethodPost, "/api/harness/claude/update", "{}"), http.StatusConflict, "binary_locked")
		var details harnessUpdateLockDetails
		urInto(t, env.Error.Details, &details)
		if details.BinaryPath != f.claude.shim || details.PIDs == nil || !reflect.DeepEqual(hsSessionIDs(details.Sessions), []string{"r-lead"}) || details.ExitCode != nil {
			t.Fatalf("details = %+v", details)
		}
		if p := f.w.agents.pausedCalls(); len(p) != 0 || len(f.rescanCounts()) != 0 {
			t.Fatalf("refused update paused %v or rescanned %v", p, f.rescanCounts())
		}
	})
	t.Run("running process", func(t *testing.T) {
		f := newURFixture(t)
		f.w.be.add(hsProc(600, 1, f.claude.main))
		env := urDecode(t, "update", f.do(http.MethodPost, "/api/harness/claude/update", "{}"), http.StatusConflict, "binary_locked")
		var details harnessUpdateLockDetails
		urInto(t, env.Error.Details, &details)
		hsEqual(t, "pids", details.PIDs, []int{600})
		if k := f.w.be.killedPIDs(); len(k) != 0 {
			t.Fatalf("preflight killed %v", k)
		}
	})
	t.Run("binary changed", func(t *testing.T) {
		f := newURFixture(t)
		f.runner.before = func(string) { f.set(f.paths, "claude", f.codex.shim) }
		urDecode(t, "update", f.do(http.MethodPost, "/api/harness/claude/update", "{}"), http.StatusConflict, "binary_changed")
		if len(f.rescanCounts()) != 0 {
			t.Fatalf("refused update rescanned %v", f.rescanCounts())
		}
	})
}

func TestUpdatesRoutesUpdateResultMapping(t *testing.T) {
	secret := errors.New("raw-cause-secret-token")
	for _, tc := range []struct {
		name   string
		res    wsharnessupdate.Result
		status int
		code   string
		check  func(t *testing.T, details json.RawMessage)
	}{
		{"child lock", wsharnessupdate.Result{Code: wsharnessupdate.CodeBinaryLocked, Started: true, ExitCode: 1, Output: "npm ERR! code EBUSY", Err: secret}, http.StatusConflict, "binary_locked",
			func(t *testing.T, raw json.RawMessage) {
				var d harnessUpdateLockDetails
				urInto(t, raw, &d)
				if d.Output == "" || d.ExitCode == nil || *d.ExitCode != 1 || d.PIDs == nil {
					t.Fatalf("details = %s", raw)
				}
			}},
		{"exit status", wsharnessupdate.Result{Code: wsharnessupdate.CodeUpdateFailed, Started: true, ExitCode: 2, Output: "boom", Err: secret}, http.StatusBadGateway, "update_failed",
			func(t *testing.T, raw json.RawMessage) {
				hsEqual(t, "details keys", urKeys(t, raw), []string{"exit_code", "output", "output_truncated", "timed_out"})
				var d harnessUpdateFailedDetails
				urInto(t, raw, &d)
				hsEqual(t, "details", d, harnessUpdateFailedDetails{Output: "boom", ExitCode: 2})
			}},
		{"timeout", wsharnessupdate.Result{Code: wsharnessupdate.CodeUpdateFailed, Started: true, ExitCode: -1, TimedOut: true, Output: "partial", OutputTruncated: true, Err: secret}, http.StatusBadGateway, "update_failed",
			func(t *testing.T, raw json.RawMessage) {
				var d harnessUpdateFailedDetails
				urInto(t, raw, &d)
				hsEqual(t, "details", d, harnessUpdateFailedDetails{Output: "partial", OutputTruncated: true, ExitCode: -1, TimedOut: true})
			}},
		{"launch failure", wsharnessupdate.Result{Code: wsharnessupdate.CodeUpdateFailed, ExitCode: -1, Err: secret}, http.StatusBadGateway, "update_failed", nil},
		{"manual", wsharnessupdate.Result{Code: wsharnessupdate.CodeManualUpdateRequired, Channel: "npm", Cmd: "copy me", ExitCode: -1, Err: secret}, http.StatusConflict, "manual_update_required",
			func(t *testing.T, raw json.RawMessage) {
				var d harnessManualDetails
				urInto(t, raw, &d)
				hsEqual(t, "details", d, harnessManualDetails{Channel: "npm", Cmd: "copy me"})
			}},
		{"unsupported", wsharnessupdate.Result{Code: wsharnessupdate.CodeUnsupportedPlatform, ExitCode: -1, Err: secret}, http.StatusConflict, "unsupported_platform", nil},
		{"unknown code", wsharnessupdate.Result{Code: "surprise", ExitCode: -1, Err: secret}, http.StatusInternalServerError, "internal_error", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newURFixture(t)
			f.runner.result = func(string) wsharnessupdate.Result { return tc.res }
			rec := f.do(http.MethodPost, "/api/harness/claude/update", "{}")
			env := urDecode(t, tc.name, rec, tc.status, tc.code)
			if strings.Contains(rec.Body.String(), secret.Error()) {
				t.Fatalf("response leaks the raw cause: %s", rec.Body.String())
			}
			if tc.check != nil {
				tc.check(t, env.Error.Details)
			}
			if f.runner.count("claude") != 1 || len(f.rescanCounts()) != 0 {
				t.Fatalf("runs=%v rescans=%v, want one run and no rescan", f.runner.all(), f.rescanCounts())
			}
		})
	}
}

type urAsync struct {
	done chan struct{}
	rec  *httptest.ResponseRecorder
}

func (f *urFixture) async(method, target, body string) *urAsync {
	a := &urAsync{done: make(chan struct{})}
	go func() {
		defer close(a.done)
		a.rec = urServe(f.h, method, target, body)
	}()
	return a
}

func (f *urFixture) joined(name string) int {
	g := &f.w.d.harnessOps
	g.mu.Lock()
	defer g.mu.Unlock()
	if op := g.ops[name]; op != nil {
		return op.joined
	}
	return -1
}

func TestUpdatesRoutesPerHarnessConcurrency(t *testing.T) {
	f := newURFixture(t)
	gate := make(chan struct{})
	f.runner.gates["claude"] = gate

	first := f.async(http.MethodPost, "/api/harness/claude/update", "{}")
	wstestutil.Wait(t, "claude update child running", func() (bool, string) {
		return f.runner.count("claude") == 1, strings.Join(f.runner.all(), ",")
	})
	// Stops and plans of the same harness never interleave with its update.
	for _, body := range []string{`{"dry_run":true}`, `{"confirmed_processes":[]}`} {
		env := urDecode(t, "stop during update", f.do(http.MethodPost, "/api/harness/claude/stop", body), http.StatusConflict, "harness_busy")
		var busy harnessBusyDetails
		urInto(t, env.Error.Details, &busy)
		hsEqual(t, "busy", busy, harnessBusyDetails{Operation: "update"})
	}
	// Another harness is independent.
	urDecode(t, "codex update", f.do(http.MethodPost, "/api/harness/codex/update", "{}"), http.StatusOK, "")
	// A second update of the same harness joins the one in flight.
	second := f.async(http.MethodPost, "/api/harness/claude/update", "{}")
	wstestutil.Wait(t, "second update joined", func() (bool, string) {
		n := f.joined("claude")
		return n == 1, "joined=" + strconv.Itoa(n)
	})
	close(gate)
	wstestutil.WaitSignal(t, "first update answered", first.done)
	wstestutil.WaitSignal(t, "second update answered", second.done)
	urDecode(t, "first", first.rec, http.StatusOK, "")
	urDecode(t, "second", second.rec, http.StatusOK, "")
	if first.rec.Body.String() != second.rec.Body.String() {
		t.Fatalf("joined answers differ:\n%s\n%s", first.rec.Body.String(), second.rec.Body.String())
	}
	if f.runner.count("claude") != 1 || f.runner.count("codex") != 1 {
		t.Fatalf("runs = %v, want one per harness", f.runner.all())
	}
	if p := f.w.agents.pausedCalls(); len(p) != 0 {
		t.Fatalf("busy refusals paused %v", p)
	}

	// An update during a confirmed stop is refused.
	release := make(chan struct{})
	f.w.agents.setSessions("claude", HarnessUpdateSession{ID: "r-lead", Title: "Lead A", Kind: "lead"})
	f.w.agents.onPause = func(string, string) { <-release }
	stop := f.async(http.MethodPost, "/api/harness/claude/stop", `{"confirmed_processes":[]}`)
	wstestutil.Wait(t, "stop pausing", func() (bool, string) {
		return len(f.w.agents.pausedCalls()) == 1, strings.Join(f.w.agents.pausedCalls(), ",")
	})
	env := urDecode(t, "update during stop", f.do(http.MethodPost, "/api/harness/claude/update", "{}"), http.StatusConflict, "harness_busy")
	var busy harnessBusyDetails
	urInto(t, env.Error.Details, &busy)
	hsEqual(t, "busy", busy, harnessBusyDetails{Operation: "stop"})
	urDecode(t, "second stop during stop", f.do(http.MethodPost, "/api/harness/claude/stop", `{"confirmed_processes":[]}`), http.StatusConflict, "harness_busy")
	close(release)
	wstestutil.WaitSignal(t, "stop answered", stop.done)
	urDecode(t, "stop", stop.rec, http.StatusOK, "")
	if f.runner.count("claude") != 1 {
		t.Fatalf("update ran during a stop: %v", f.runner.all())
	}
	// Released: the next update runs.
	urDecode(t, "update after stop", f.do(http.MethodPost, "/api/harness/claude/update", "{}"), http.StatusOK, "")
	if f.runner.count("claude") != 2 {
		t.Fatalf("runs = %v", f.runner.all())
	}
}

// urDirAgents gives the fixture's runner a cache directory, so remote
// check results persist across fixtures that share it (a daemon restart).
type urDirAgents struct {
	*hsAgents
	dir string
}

func (a urDirAgents) HarnessUpdateDir() string { return a.dir }

// newURFixtureAt is newURFixture whose runner directory is dir.
func newURFixtureAt(t *testing.T, dir string) *urFixture {
	t.Helper()
	f := newURFixture(t)
	f.w.d.agents = urDirAgents{hsAgents: f.w.agents, dir: dir}
	return f
}

// urConfig is a dashboard config backend over its own global config
// directory, holding value for the update-check key when set.
func urConfig(t *testing.T, value string) *ConfigBackend {
	t.Helper()
	opts := wsconfig.Options{ConfigHome: wstestutil.CanonicalTempDir(t)}
	if value != "" {
		path, err := wsconfig.GlobalPath(opts)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(map[string]any{"overrides": map[string]string{ConfigKeyHarnessUpdateCheckEnabled: value}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return &ConfigBackend{Options: opts}
}

func (f *urFixture) payload(method, target string) updatesPayload {
	f.t.Helper()
	body := ""
	if method == http.MethodPost {
		body = "{}"
	}
	var p updatesPayload
	urInto(f.t, urDecode(f.t, method+" "+target, f.do(method, target, body), http.StatusOK, "").Data, &p)
	return p
}

func urHarness(t *testing.T, p updatesPayload, name string) harnessUpdate {
	t.Helper()
	for _, h := range p.Harnesses {
		if h.Name == name {
			return h
		}
	}
	t.Fatalf("payload lists no %s: %+v", name, p.Harnesses)
	return harnessUpdate{}
}

// A failed remote check after a good one keeps the update badge: latest,
// remote_check and update_available survive while check_error and
// checked_at report the failure, across a daemon restart, until a later
// successful check replaces and clears them.
func TestUpdatesRoutesFailedCheckKeepsKnownUpdate(t *testing.T) {
	npm := len(npmTargetsOrSkip(t))
	dir := wstestutil.CanonicalTempDir(t)
	f := newURFixtureAt(t, dir)
	f.noScan(true)
	latest := updatesTestVersion(hsPackage(t, "claude"))
	assertBadge := func(label string, p updatesPayload, version string) {
		t.Helper()
		claude := urHarness(t, p, "claude")
		if claude.Latest != version || claude.RemoteCheck != remoteCheckOK || !claude.UpdateAvailable {
			t.Fatalf("%s: claude = %+v, want latest %s with update_available", label, claude, version)
		}
	}

	p := f.payload(http.MethodPost, "/api/updates/check")
	assertBadge("first check", p, latest)
	if p.CheckError != "" {
		t.Fatalf("first check error = %q", p.CheckError)
	}

	updatesSetHandle(f.reg, func(r *http.Request) (*http.Response, error) {
		return updatesResp(r, http.StatusBadGateway, "{}"), nil
	})
	f.clk.Advance(3 * time.Second)
	failedAt := f.clk.Now().UnixMilli()
	p = f.payload(http.MethodPost, "/api/updates/check")
	if f.reg.count() != 2*npm {
		t.Fatalf("registry requests = %d, want %d", f.reg.count(), 2*npm)
	}
	if p.CheckedAt != failedAt || !strings.Contains(p.CheckError, "claude: HTTP 502") {
		t.Fatalf("failed check payload: checked_at=%d check_error=%q, want %d and claude's HTTP 502", p.CheckedAt, p.CheckError, failedAt)
	}
	assertBadge("after failure", p, latest)
	if got := f.payload(http.MethodGet, "/api/updates"); got.CheckError != p.CheckError || got.CheckedAt != failedAt {
		t.Fatalf("GET after failure = checked_at %d check_error %q", got.CheckedAt, got.CheckError)
	} else {
		assertBadge("GET after failure", got, latest)
	}
	if f.reg.count() != 2*npm {
		t.Fatalf("GET inside the TTL re-requested: %d", f.reg.count())
	}

	// A restarted daemon serves the persisted merged state without requests.
	r := newURFixtureAt(t, dir)
	r.noScan(true)
	r.clk.Advance(3 * time.Second)
	updatesSetHandle(r.reg, func(req *http.Request) (*http.Response, error) {
		t.Errorf("restarted daemon requested %s inside the TTL", req.URL)
		return nil, errors.New("unexpected")
	})
	got := r.payload(http.MethodGet, "/api/updates")
	if got.CheckedAt != failedAt || got.CheckError != p.CheckError {
		t.Fatalf("restart payload: checked_at=%d check_error=%q", got.CheckedAt, got.CheckError)
	}
	assertBadge("after restart", got, latest)

	// A later successful check replaces the release and clears the error.
	newer := updatesNewerVersion(hsPackage(t, "claude"))
	updatesSetHandle(r.reg, func(req *http.Request) (*http.Response, error) { return updatesNewer(req), nil })
	r.clk.Advance(3 * time.Second)
	got = r.payload(http.MethodPost, "/api/updates/check")
	if got.CheckError != "" || got.CheckedAt != r.clk.Now().UnixMilli() {
		t.Fatalf("recovered payload: checked_at=%d check_error=%q", got.CheckedAt, got.CheckError)
	}
	assertBadge("after recovery", got, newer)
	if fx := f.sideEffects(); len(fx) != 0 {
		t.Fatalf("checks had stop/update effects: %v", fx)
	}
}

// The global opt-out, read from a real global config file, stops every
// remote request (lazy GET past the TTL and forced POST alike, before and
// after a restart) and hides earlier results instead of claiming them.
func TestUpdatesRoutesGlobalOptOut(t *testing.T) {
	npm := len(npmTargetsOrSkip(t))
	dir := wstestutil.CanonicalTempDir(t)
	f := newURFixtureAt(t, dir)
	f.noScan(true)
	f.w.d.config = urConfig(t, "")
	p := f.payload(http.MethodPost, "/api/updates/check")
	if !p.RemoteCheckEnabled || !urHarness(t, p, "claude").UpdateAvailable || f.reg.count() != npm {
		t.Fatalf("enabled seed check: %+v requests=%d", p, f.reg.count())
	}
	requests := f.reg.count()

	assertOff := func(label string, f *urFixture, p updatesPayload) {
		t.Helper()
		if p.RemoteCheckEnabled || p.CheckedAt != 0 || p.CheckError != "" {
			t.Fatalf("%s: header = enabled %v checked_at %d check_error %q, want no claims", label, p.RemoteCheckEnabled, p.CheckedAt, p.CheckError)
		}
		for _, h := range p.Harnesses {
			if (h.RemoteCheck != remoteCheckDisabled && h.RemoteCheck != remoteCheckUnsupported) || h.Latest != "" || h.UpdateAvailable {
				t.Fatalf("%s: %s = %+v, want no remote claims", label, h.Name, h)
			}
		}
	}
	off := urConfig(t, "false")
	f.w.d.config = off
	f.clk.Advance(2 * updatesCacheTTL) // expired: an enabled GET would check
	assertOff("GET", f, f.payload(http.MethodGet, "/api/updates"))
	assertOff("forced check", f, f.payload(http.MethodPost, "/api/updates/check"))
	if f.reg.count() != requests {
		t.Fatalf("opted-out daemon made %d registry requests", f.reg.count()-requests)
	}
	if got := f.rescanCounts()["claude"]; got != 2 {
		t.Fatalf("forced check rescans = %v, want the local rescan to stay available", f.rescanCounts())
	}

	// A restarted daemon with the opt-out ignores the persisted good state.
	r := newURFixtureAt(t, dir)
	r.noScan(true)
	r.w.d.config = off
	r.clk.Advance(2 * updatesCacheTTL)
	assertOff("restart GET", r, r.payload(http.MethodGet, "/api/updates"))
	r.clk.Advance(3 * time.Second)
	assertOff("restart forced check", r, r.payload(http.MethodPost, "/api/updates/check"))
	if r.reg.count() != 0 {
		t.Fatalf("opted-out restart made %d registry requests", r.reg.count())
	}
}
