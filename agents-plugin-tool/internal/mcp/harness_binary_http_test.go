package mcp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// Exercise the catalog writer and account picker with the real backend-owned
// validator; handler-local fake checks cannot establish the all-writer contract.
func TestHarnessBinaryHTTPWritersShareValidationAndInvalidate(t *testing.T) {
	_, _, _ = manifestServer(t, dashboardPackages[0].dashboard)
	opts := wsconfig.Options{}
	backend, err := DashboardConfigBackend("ws", opts, NewDashboardSessionSource(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	traits := wsagent.BuiltinDashboardHarnesses()
	daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: t.TempDir(), Home: t.TempDir(), Config: backend, Harnesses: traits,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer daemon.Close()
	base := fmt.Sprintf("http://127.0.0.1:%d", daemon.Endpoint().Port)
	cookie := dashboardCookieForTest(t, daemon)
	post := func(route string, body any) *httptest.ResponseRecorder {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, base+route, strings.NewReader(string(raw)))
		req.RemoteAddr = "127.0.0.1:12345"
		req.AddCookie(cookie)
		req.Header.Set("Origin", base)
		out := httptest.NewRecorder()
		daemon.Handler().ServeHTTP(out, req)
		return out
	}
	name := "fixture"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for harness, trait := range traits {
		if trait.Binary == nil {
			continue
		}
		key := trait.Binary.ConfigKey
		_ = trait.Binary.Status()
		for _, route := range []string{"/api/config/set", "/api/account/harness-binary/select"} {
			for _, invalid := range []string{"relative", filepath.Join(t.TempDir(), "missing")} {
				body := map[string]any{"scope": "global", "key": key, "value": invalid}
				if strings.Contains(route, "harness-binary") {
					body = map[string]any{"harness": harness, "path": invalid}
				}
				out := post(route, body)
				if out.Code < 400 {
					t.Fatalf("%s accepted %q: %d %s", route, invalid, out.Code, out.Body)
				}
			}
		}
		out := post("/api/config/set", map[string]any{"scope": "global", "key": key, "value": path})
		if out.Code != 200 {
			t.Fatalf("catalog set: %d %s", out.Code, out.Body)
		}
		if got := trait.Binary.Status(); got.BinaryPath != path || got.ConfiguredOverride != path {
			t.Fatalf("catalog left stale status: %+v", got)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		out = post("/api/config/set", map[string]any{"scope": "global", "key": key, "value": path})
		if out.Code < 400 {
			t.Fatalf("same-value catalog save accepted removed binary: %d %s", out.Code, out.Body)
		}
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		out = post("/api/account/harness-binary/select", map[string]any{"harness": harness, "path": ""})
		if out.Code != 200 {
			t.Fatalf("restore Auto: %d %s", out.Code, out.Body)
		}
		if got := trait.Binary.Status(); got.ConfiguredOverride != "" {
			t.Fatalf("picker left stale override: %+v", got)
		}
	}
}
