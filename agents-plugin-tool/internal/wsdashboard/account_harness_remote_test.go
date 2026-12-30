package wsdashboard

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Freeze a synthetic usage probe in flight. The HTTP reverify action can
// clear its auth hold without running a usage command or reading credentials.
func rhPlan(f *hiFixture) {
	f.d.planUsage = &planUsageStore{
		resolveAgy:  func() (string, []string, error) { return "", nil, errors.New("offline fixture") },
		agySlotInit: true, agySlotID: wscred.DefaultAccountSlotID,
		agyProbing: true, agyProbed: true, agyAuthHold: true,
		agyStatus: agyStatusSignInRequired,
	}
}

func rhError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var body struct{ Error string }
	hiJSON(t, w, status, &body)
	if body.Error != code {
		t.Fatalf("account error=%s want=%q", w.Body, code)
	}
}

func rhNoPrivate(t *testing.T, value any, privatePath string) {
	t.Helper()
	banned := map[string]bool{
		"install_attempt": true, "configured_override": true, "binary_path": true, "binary_error": true,
		"discovered_binaries": true, "slot_id": true, "single_slot": true, "billed_latch": true,
		"slots": true, "slot_login_modes": true, "slot_sign_in": true, "local_keys": true, "voice_keys": true,
		"account": true, "accounts": true, "keys": true, "secrets": true, "path": true, "log_tail": true,
		"conversations": true, "openai": true, "openai_accounts": true, "openrouter": true, "harness_auth": true,
	}
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, item := range x {
				if banned[k] {
					t.Errorf("private field %q in remote response", k)
				}
				walk(item)
			}
		case []any:
			for _, item := range x {
				walk(item)
			}
		case string:
			if strings.Contains(x, privatePath) || strings.Contains(x, "private-install-log") {
				t.Errorf("private value in remote response")
			}
		}
	}
	walk(value)
}

func rhProvider(t *testing.T, value any, name string) map[string]any {
	t.Helper()
	p, ok := value.(map[string]any)
	if !ok || p["harness"] != name {
		t.Fatalf("provider=%v want=%q", value, name)
	}
	allowed := []string{"harness", "label", "available", "probed", "probing", "auth_required", "status", "sign_in", "binary_source", "version", "install"}
	for k := range p {
		if !slices.Contains(allowed, k) {
			t.Errorf("unexpected provider field %q", k)
		}
	}
	for _, k := range []string{"label", "available", "probed", "probing", "auth_required", "sign_in", "binary_source", "install"} {
		if _, ok := p[k]; !ok {
			t.Errorf("missing remote provider field %q", k)
		}
	}
	install, ok := p["install"].(map[string]any)
	if !ok || len(install) != 4 || install["can_run"] != false || install["host_os"] != runtime.GOOS || install["shell"] == "" || install["command"] == "" {
		t.Fatalf("remote install preview=%v", p["install"])
	}
	return p
}

func TestRemoteHarnessExactAccountActions(t *testing.T) {
	allowed := []struct {
		action, method, body string
		status               int
		code                 string
	}{
		{"harness-auth/status", "GET", "", 200, ""},
		{"harness-binary/rescan", "POST", "{}", 200, ""},
		{"harness-auth/start", "POST", `{"harness":"claude"}`, 503, "cli_unavailable"},
		{"harness-auth/complete", "POST", `{"attempt":"stale","input":"fixture-code"}`, 409, "sign_in_changed"},
		{"harness-auth/cancel", "POST", `{"attempt":"stale"}`, 409, "sign_in_changed"},
		{"harness-auth/reverify", "POST", `{"harness":"agy"}`, 202, ""},
	}
	for _, tc := range allowed {
		t.Run(tc.action, func(t *testing.T) {
			f := newHIFixture(t)
			rhPlan(f)
			w := f.do(tc.method, "/api/account/"+tc.action, tc.body, true)
			if tc.code != "" {
				rhError(t, w, tc.status, tc.code)
			} else {
				hiJSON(t, w, tc.status, nil)
			}
			wrong := "GET"
			if tc.method == "GET" {
				wrong = "POST"
			}
			w = f.do(wrong, "/api/account/"+tc.action, tc.body, true)
			rhError(t, w, 405, "method_not_allowed")
			if w.Header().Get("Allow") != tc.method {
				t.Fatal("missing allowed method")
			}
		})
	}
	for _, action := range []string{
		"status", "key", "endpoints", "consent", "consent/dismiss", "openai/switch", "sign-in/start", "sign-in/status", "sign-in/complete", "sign-in/cancel", "sign-out",
		"slots/add", "slots/remove", "slots/rename", "slots/switch", "slots/sign-in/start", "slots/sign-in/status", "slots/sign-in/complete", "slots/sign-in/cancel",
		"harness-binary/select", "harness-auth", "harness-auth/status/", "harness-auth/start/extra", "harness-auth/reverify/extra", "harness-binary/rescan/extra", "pi/status", "unknown",
	} {
		t.Run("denied/"+action, func(t *testing.T) {
			f := newHIFixture(t)
			for _, method := range []string{"GET", "POST"} {
				rhError(t, f.do(method, "/api/account/"+action, "{}", true), 404, "not_found")
			}
			if f.runs.Load() != 0 || len(f.order) != 0 {
				t.Fatal("denied account action had side effects")
			}
		})
	}
	f := newHIFixture(t)
	hiJSON(t, f.do("GET", "/settings", "", true), 403, nil)
	hiError(t, f.do("POST", "/api/harness/claude/install", "{}", true), 404, "not_found")
	hiError(t, f.do("POST", "/api/harness/claude/install/cancel", "{}", true), 404, "not_found")
}

func TestRemoteHarnessViewerMatrix(t *testing.T) {
	for _, action := range []struct {
		path, method, body string
		pass               int
	}{
		{"/api/account/harness-auth/status", "GET", "", 200},
		{"/api/account/harness-binary/rescan", "POST", "{}", 200},
		{"/api/account/harness-auth/start", "POST", `{"harness":"claude"}`, 503},
		{"/api/account/harness-auth/complete", "POST", `{"attempt":"stale","input":"code"}`, 409},
		{"/api/account/harness-auth/cancel", "POST", `{"attempt":"stale"}`, 409},
		{"/api/account/harness-auth/reverify", "POST", `{"harness":"agy"}`, 202},
	} {
		t.Run(action.path, func(t *testing.T) {
			for _, tc := range []struct {
				name   string
				remote bool
				mod    func(*hiFixture, *http.Request)
				want   int
			}{
				{"LAN token", true, nil, action.pass},
				{"local cookie", false, nil, action.pass},
				{"IPv6 local", false, func(_ *hiFixture, r *http.Request) {
					r.RemoteAddr = "[::1]:50000"
					r.Host = "[::1]:43210"
					r.Header.Set("Origin", "http://"+r.Host)
				}, action.pass},
				{"remote peer loopback Host", true, func(_ *hiFixture, r *http.Request) {
					r.Host = "localhost:43210"
					r.Header.Set("Origin", "http://"+r.Host)
				}, action.pass},
				{"loopback peer remote Host", true, func(_ *hiFixture, r *http.Request) { r.RemoteAddr = "127.0.0.1:50000" }, action.pass},
				{"missing LAN token", true, func(_ *hiFixture, r *http.Request) { r.Header.Del("Cookie") }, 401},
				{"wrong LAN token", true, func(_ *hiFixture, r *http.Request) { r.Header.Set("Cookie", lanTokenCookie+"=wrong") }, 401},
				{"localhost cookie on LAN", true, func(f *hiFixture, r *http.Request) { r.Header.Del("Cookie"); r.AddCookie(f.local) }, 401},
				{"LAN token on localhost", false, func(f *hiFixture, r *http.Request) { r.Header.Del("Cookie"); r.AddCookie(f.remote) }, 401},
				{"forged local cookie nonlocal peer", false, func(_ *hiFixture, r *http.Request) { r.RemoteAddr = "192.0.2.20:50000" }, 401},
				{"rebound Host local cookie", false, func(_ *hiFixture, r *http.Request) {
					r.Host = "untrusted.invalid:43210"
					r.Header.Set("Origin", "http://"+r.Host)
				}, 401},
				{"Origin mismatch", true, func(_ *hiFixture, r *http.Request) { r.Header.Set("Origin", "http://untrusted.invalid") }, 403},
				{"opaque Origin", true, func(_ *hiFixture, r *http.Request) { r.Header.Set("Origin", "null") }, 403},
				{"duplicate Origin", true, func(_ *hiFixture, r *http.Request) { r.Header.Add("Origin", "http://"+r.Host) }, 403},
				{"cross-site metadata", true, func(_ *hiFixture, r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, 403},
				{"agent direct context", true, func(_ *hiFixture, r *http.Request) {
					*r = *r.WithContext(context.WithValue(r.Context(), daemonCurlKey{}, true))
				}, 403},
			} {
				t.Run(tc.name, func(t *testing.T) {
					f := newHIFixture(t)
					rhPlan(f)
					w := f.do(action.method, action.path, action.body, tc.remote, func(r *http.Request) {
						if tc.mod != nil {
							tc.mod(f, r)
						}
					})
					hiJSON(t, w, tc.want, nil)
					if tc.want == 401 || tc.want == 403 {
						f.mu.Lock()
						n := len(f.order)
						f.mu.Unlock()
						if n != 0 || f.runs.Load() != 0 {
							t.Fatal("denied viewer mutated state")
						}
					}
				})
			}
			f := newHIFixture(t)
			rhPlan(f)
			r := f.request(action.method, action.path, action.body, true)
			r = r.WithContext(context.WithValue(r.Context(), daemonCurlKey{}, true))
			w := httptest.NewRecorder()
			f.d.handleAccount(w, r)
			rhError(t, w, 403, "forbidden")
			if !isDaemonCurlForbiddenPath(action.path) {
				t.Fatalf("self-curl path not blocked: %s", action.path)
			}
			missing := f.do(action.method, action.path, action.body, true, func(r *http.Request) { r.Header.Del("Origin") })
			if action.method == "GET" {
				hiJSON(t, missing, 200, nil)
			} else {
				rhError(t, missing, 403, "origin_required")
			}
		})
	}
}

func TestRemoteHarnessProjectionsAndLocalShapes(t *testing.T) {
	f := newHIFixture(t)
	rhPlan(f)
	// Seed sensitive local-only progress for every installed provider, so all
	// three response projections must explicitly discard it.
	for _, name := range []string{"claude", "codex", "agy"} {
		a := &harnessInstallWork{view: harnessInstallAttempt{Attempt: "private-install-attempt", State: "failed", Reason: "network"}}
		a.appendTail("private-install-log")
		f.d.harnessInstalls.mu.Lock()
		if f.d.harnessInstalls.attempts == nil {
			f.d.harnessInstalls.attempts = map[string]*harnessInstallWork{}
		}
		f.d.harnessInstalls.attempts[name] = a
		f.d.harnessInstalls.mu.Unlock()
	}
	f.d.harnessAuth.state = harnessAuthSignInStatus{
		State: "waiting", Attempt: "auth-attempt", Harness: "codex", Mode: "device_auth",
		VerifyURL: "https://auth.openai.com/codex/device", UserCode: "ABCD-56789", StdinReady: true,
	}
	for _, route := range []struct{ method, path, body string }{
		{"GET", "/api/account/harness-auth/status", ""},
		{"POST", "/api/account/harness-binary/rescan", "{}"},
		{"POST", "/api/account/harness-auth/reverify", `{"harness":"agy"}`},
	} {
		t.Run(route.path, func(t *testing.T) {
			status := 200
			if strings.HasSuffix(route.path, "reverify") {
				status = 202
			}
			var payload map[string]any
			hiJSON(t, f.do(route.method, route.path, route.body, true), status, &payload)
			rhNoPrivate(t, payload, f.d.dir)
			if status == 202 {
				rhProvider(t, payload, "agy")
				if _, ok := payload["providers"]; ok {
					t.Fatal("reverify should return one provider")
				}
				return
			}
			if len(payload) != 2 {
				t.Fatalf("remote top-level keys=%v", payload)
			}
			providers, ok := payload["providers"].([]any)
			if !ok || len(providers) != 3 {
				t.Fatalf("remote providers=%v", payload["providers"])
			}
			names := []string{}
			for _, item := range providers {
				name := item.(map[string]any)["harness"].(string)
				p := rhProvider(t, item, name)
				names = append(names, name)
				if name != "agy" && p["status"] != "unknown" {
					t.Fatalf("unprobed auth status=%v", p["status"])
				}
				s := p["sign_in"].(map[string]any)
				if name == "codex" && (s["state"] != "waiting" || s["attempt"] != "auth-attempt") {
					t.Fatalf("provider lost current sign-in: %v", s)
				}
			}
			slices.Sort(names)
			if !reflect.DeepEqual(names, []string{"agy", "claude", "codex"}) {
				t.Fatalf("remote providers=%v", names)
			}
			s := payload["sign_in"].(map[string]any)
			if s["state"] != "waiting" || s["user_code"] != "ABCD-56789" || s["verify_url"] == "" {
				t.Fatalf("global sign-in=%v", s)
			}
		})
	}
	for _, route := range []struct {
		method, path, body string
		key                string
	}{
		{"GET", "/api/account/status", "", "harness_auth"},
		{"GET", "/api/account/harness-auth/status", "", "providers"},
		{"POST", "/api/account/harness-binary/rescan", "{}", "harness_auth"},
	} {
		var payload map[string]any
		hiJSON(t, f.do(route.method, route.path, route.body, false), 200, &payload)
		providers, ok := payload[route.key].([]any)
		if !ok || len(providers) != 4 {
			t.Fatalf("local shape=%v", payload)
		}
		var codex map[string]any
		for _, item := range providers {
			p := item.(map[string]any)
			if p["harness"] == "codex" {
				codex = p
			}
		}
		if codex == nil || codex["binary_path"] == "" || codex["configured_override"] == "" || codex["discovered_binaries"] == nil || codex["install_attempt"] == nil {
			t.Fatalf("local discovery/progress fields lost: %v", codex)
		}
		if codex["install"].(map[string]any)["can_run"] != true {
			t.Fatal("local install permission lost")
		}
	}
	var projected map[string]any
	hiJSON(t, f.do("POST", "/api/account/harness-auth/reverify", `{"harness":"agy"}`, false), 202, &projected)
	if projected["slot_id"] != wscred.DefaultAccountSlotID || projected["install_attempt"] == nil || projected["binary_path"] == "" {
		t.Fatalf("local reverify shape lost: %v", projected)
	}
}

func TestRemoteHarnessRequiresInstalledCLI(t *testing.T) {
	for _, name := range []string{"claude", "codex", "agy"} {
		for _, kind := range []string{"missing", "missing_override", "binary_error"} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				f := newHIFixture(t)
				rhPlan(f)
				var calls atomic.Int32
				f.d.harnessAuthCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
					calls.Add(1)
					return "", nil, errors.New("offline fixture")
				}
				f.mu.Lock()
				s := f.status[name]
				switch kind {
				case "missing":
					s.BinaryPath = ""
				case "missing_override":
					s.BinarySource = "missing_override"
				case "binary_error":
					s.BinaryError = "fixture discovery failure"
				}
				f.status[name] = s
				f.mu.Unlock()
				rhError(t, f.do("POST", "/api/account/harness-auth/start", fmt.Sprintf(`{"harness":%q}`, name), true), 503, "cli_unavailable")
				if calls.Load() != 0 {
					t.Fatal("login command resolved despite unavailable binary")
				}
				rhError(t, f.do("POST", "/api/account/harness-auth/reverify", fmt.Sprintf(`{"harness":%q}`, name), true), 503, "cli_unavailable")
			})
		}
	}
}

// This subprocess is the test executable, never a vendor CLI. Arguments,
// rather than ambient WS_* variables, identify it through TestMain's scrubber.
func TestRemoteHarnessChildProcess(t *testing.T) {
	i := slices.Index(os.Args, "--remote-harness-child")
	if i < 0 {
		return
	}
	if i+2 >= len(os.Args) {
		os.Exit(2)
	}
	capture := os.Args[i+1]
	env := map[string]string{"browser": os.Getenv("BROWSER"), "binary_env": os.Getenv("HARNESS_BINARY_FIXTURE")}
	raw, err := json.Marshal(env)
	if err != nil {
		os.Exit(3)
	}
	if err = os.WriteFile(capture, raw, 0o600); err != nil {
		os.Exit(4)
	}
	fmt.Println("https://auth.example/authorize")
	fmt.Println("https://auth.openai.com/codex/device")
	fmt.Println("ABCD-56789")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		os.Exit(5)
	}
	if strings.TrimSpace(line) != "fixture-approved" {
		os.Exit(6)
	}
	os.Exit(0)
}

func rhLoginFixture(t *testing.T, name string) (*hiFixture, string, *atomic.Int32, *string) {
	t.Helper()
	t.Setenv("BROWSER", "fixture-inherited-browser")
	f := newHIFixture(t)
	if name == "agy" {
		rhPlan(f)
	}
	capture := filepath.Join(f.d.dir, "child-env.json")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	mode := new(string)
	opened := new(atomic.Int32)
	f.d.openSystem = func(string) error { opened.Add(1); return nil }
	f.d.harnessAuthCmd = func(harness string, m wscred.SlotLoginMode) (string, []string, error) {
		if harness != name {
			return "", nil, errors.New("wrong fixture harness")
		}
		*mode = string(m)
		return exe, []string{"-test.run=^TestRemoteHarnessChildProcess$", "--", "--remote-harness-child", capture, string(m)}, nil
	}
	f.d.harnesses[name].Binary.Environment = func(env []string) []string {
		env = replaceEnvVar(env, "HARNESS_BINARY_FIXTURE", "applied")
		return replaceEnvVar(env, "BROWSER", "fixture-custom-browser")
	}
	return f, capture, opened, mode
}

func rhStatus(t *testing.T, f *hiFixture, remote bool, predicate func(harnessAuthSignInStatus) bool) harnessAuthSignInStatus {
	t.Helper()
	var state harnessAuthSignInStatus
	wstestutil.Wait(t, "login HTTP status", func() (bool, string) {
		var payload struct {
			SignIn harnessAuthSignInStatus `json:"sign_in"`
		}
		hiJSON(t, f.do("GET", "/api/account/harness-auth/status", "", remote), 200, &payload)
		state = payload.SignIn
		return predicate(state), fmt.Sprintf("state=%s mode=%s", state.State, state.Mode)
	})
	return state
}

func TestRemoteHarnessLoginBoundary(t *testing.T) {
	for _, name := range []string{"claude", "codex", "agy"} {
		for _, remote := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/remote_%v", name, remote), func(t *testing.T) {
				f, capture, opened, mode := rhLoginFixture(t, name)
				body := fmt.Sprintf(`{"harness":%q,"mode":"browser","copy_only":false}`, name)
				var started harnessAuthSignInStatus
				hiJSON(t, f.do("POST", "/api/account/harness-auth/start", body, remote), 202, &started)
				wantMode := "browser"
				if remote && name == "codex" {
					wantMode = "device_auth"
				}
				if started.Attempt == "" || started.Mode != wantMode || *mode != wantMode {
					t.Fatalf("start=%+v resolved mode=%q", started, *mode)
				}
				waiting := rhStatus(t, f, remote, func(s harnessAuthSignInStatus) bool {
					return s.State == "waiting" && s.AuthorizeURL != "" && s.VerifyURL != "" && s.UserCode == "ABCD-56789" && s.StdinReady
				})
				if waiting.Attempt != started.Attempt || waiting.Harness != name {
					t.Fatalf("status lost attempt: %+v", waiting)
				}
				data, err := os.ReadFile(capture)
				if err != nil {
					t.Fatal(err)
				}
				var env map[string]string
				if err = json.Unmarshal(data, &env); err != nil {
					t.Fatal(err)
				}
				wantBrowser := "fixture-custom-browser"
				if remote && name == "claude" && runtime.GOOS != "windows" {
					wantBrowser = "/usr/bin/false"
				}
				if env["browser"] != wantBrowser || env["binary_env"] != "applied" {
					t.Fatalf("child env=%v want browser=%q", env, wantBrowser)
				}
				// Global sign-in is single-flight regardless of viewer.
				rhError(t, f.do("POST", "/api/account/harness-auth/start", body, remote), 409, "sign_in_in_progress")
				if remote && name == "codex" {
					rhError(t, f.do("POST", "/api/account/harness-auth/complete", fmt.Sprintf(`{"attempt":%q,"input":"fixture-approved"}`, started.Attempt), remote), 409, "callback_not_ready")
					// Device approval arrives outside the browser form. Feed the fake
					// child directly; the normal complete route is deliberately closed.
					f.d.harnessAuth.mu.Lock()
					stdin := f.d.harnessAuth.stdin
					f.d.harnessAuth.mu.Unlock()
					f.d.harnessAuth.stdinMu.Lock()
					_, err = io.WriteString(stdin, "fixture-approved\n")
					f.d.harnessAuth.stdinMu.Unlock()
					if err != nil {
						t.Fatal(err)
					}
				} else {
					hiJSON(t, f.do("POST", "/api/account/harness-auth/complete", fmt.Sprintf(`{"harness":%q,"attempt":%q,"input":"fixture-approved"}`, name, started.Attempt), remote), 202, nil)
				}
				terminal := rhStatus(t, f, remote, func(s harnessAuthSignInStatus) bool { return s.State == "succeeded" })
				if terminal.AuthorizeURL != "" || terminal.VerifyURL != "" || terminal.UserCode != "" || terminal.StdinReady {
					t.Fatalf("terminal retained auth fields=%+v", terminal)
				}
				wstestutil.Wait(t, "successful login cache notification", func() (bool, string) { return f.d.accountRev.Load() > 0, "account unchanged" })
				wantOpened := int32(0)
				if !remote && name == "agy" {
					wantOpened = 1
				}
				if opened.Load() != wantOpened {
					t.Fatalf("opener calls=%d want=%d", opened.Load(), wantOpened)
				}
				// Closing the fake process is a causal barrier for the zero-opener assertion.
				var payload map[string]any
				hiJSON(t, f.do("GET", "/api/account/harness-auth/status", "", remote), 200, &payload)
				if remote {
					rhNoPrivate(t, payload, f.d.dir)
				}
			})
		}
	}
}

func TestRemoteHarnessLoginCancel(t *testing.T) {
	f, _, opened, _ := rhLoginFixture(t, "agy")
	var started harnessAuthSignInStatus
	hiJSON(t, f.do("POST", "/api/account/harness-auth/start", `{"harness":"agy","copy_only":false}`, true), 202, &started)
	rhStatus(t, f, true, func(s harnessAuthSignInStatus) bool { return s.UserCode != "" && s.StdinReady })
	rhError(t, f.do("POST", "/api/account/harness-auth/cancel", `{"attempt":"stale"}`, true), 409, "sign_in_changed")
	var cancelled harnessAuthSignInStatus
	hiJSON(t, f.do("POST", "/api/account/harness-auth/cancel", fmt.Sprintf(`{"attempt":%q,"harness":"agy"}`, started.Attempt), true), 202, &cancelled)
	if cancelled.State != "cancelling" || cancelled.Attempt != started.Attempt {
		t.Fatalf("cancel=%+v", cancelled)
	}
	state := rhStatus(t, f, true, func(s harnessAuthSignInStatus) bool { return s.State == "cancelled" })
	if state.UserCode != "" || state.AuthorizeURL != "" || state.VerifyURL != "" || opened.Load() != 0 {
		t.Fatal("cancelled remote login retained fields or opened browser")
	}
	rhError(t, f.do("POST", "/api/account/harness-auth/cancel", fmt.Sprintf(`{"attempt":%q}`, started.Attempt), true), 409, "sign_in_changed")
}

func TestRemoteHarnessBinarySelectBoundary(t *testing.T) {
	f := newHIFixture(t)
	var selected atomic.Int32
	f.d.harnesses["claude"].Binary.Validate = func(string) error { return nil }
	f.d.harnesses["claude"].Binary.Select = func(string) error { selected.Add(1); return nil }
	body := `{"harness":"claude","path":""}`
	rhError(t, f.do("POST", "/api/account/harness-binary/select", body, true), 404, "not_found")
	if selected.Load() != 0 {
		t.Fatal("remote selection mutated override")
	}
	var local map[string]any
	hiJSON(t, f.do("POST", "/api/account/harness-binary/select", body, false), 200, &local)
	if selected.Load() != 1 || local["harness_auth"] == nil || local["providers"] != nil {
		t.Fatalf("local select changed shape=%v calls=%d", local, selected.Load())
	}
	for _, name := range []string{"claude", "codex"} {
		rhError(t, f.do("POST", "/api/account/harness-auth/reverify", fmt.Sprintf(`{"harness":%q}`, name), true), 503, "cli_unavailable")
	}
}

func TestRemoteHarnessLocalDeviceAuthUnchanged(t *testing.T) {
	for _, copyOnly := range []bool{false, true} {
		t.Run(fmt.Sprintf("copy_only_%v", copyOnly), func(t *testing.T) {
			f, _, opened, mode := rhLoginFixture(t, "codex")
			var started harnessAuthSignInStatus
			hiJSON(t, f.do("POST", "/api/account/harness-auth/start", fmt.Sprintf(`{"harness":"codex","mode":"device_auth","copy_only":%v}`, copyOnly), false), 202, &started)
			if *mode != "device_auth" {
				t.Fatalf("local mode=%q", *mode)
			}
			rhStatus(t, f, false, func(s harnessAuthSignInStatus) bool { return s.VerifyURL != "" && s.UserCode != "" && s.StdinReady })
			rhError(t, f.do("POST", "/api/account/harness-auth/complete", fmt.Sprintf(`{"attempt":%q,"input":"fixture-approved"}`, started.Attempt), false), 409, "callback_not_ready")
			f.d.harnessAuth.mu.Lock()
			stdin := f.d.harnessAuth.stdin
			f.d.harnessAuth.mu.Unlock()
			f.d.harnessAuth.stdinMu.Lock()
			_, err := io.WriteString(stdin, "fixture-approved\n")
			f.d.harnessAuth.stdinMu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			rhStatus(t, f, false, func(s harnessAuthSignInStatus) bool { return s.State == "succeeded" })
			wstestutil.Wait(t, "local device login cache notification", func() (bool, string) { return f.d.accountRev.Load() > 0, "account unchanged" })
			want := int32(1)
			if copyOnly {
				want = 0
			}
			if opened.Load() != want {
				t.Fatalf("local opener=%d want=%d", opened.Load(), want)
			}
		})
	}
}
