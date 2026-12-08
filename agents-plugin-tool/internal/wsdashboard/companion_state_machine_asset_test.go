package wsdashboard

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestCompanionStateMachineModuleRoute(t *testing.T) {
	wsdevassets.Revert()
	name, data := companionStateMachineAsset()
	if name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("build the frontend before testing the state-machine host asset")
		}
		t.Skip("frontend build has not run")
	}
	f := startPageFixture(t)
	get := func(path string, authenticated bool) *http.Response {
		req := authRequest("GET", "/s/"+path, "")
		req.Header.Set("Sec-Fetch-Mode", "cors")
		if authenticated {
			req.AddCookie(authCookie(t, f.d))
		}
		return authServe(f.d, req).Result()
	}
	if res := get(companionStateMachineModule, false); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated host alias returned %d", res.StatusCode)
	}
	res := get(companionStateMachineModule, true)
	if res.StatusCode != http.StatusTemporaryRedirect || res.Header.Get("Location") != "/s/"+name ||
		res.Header.Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("host alias returned %d %v", res.StatusCode, res.Header)
	}
	req := authRequest("GET", "/s/"+name, "")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.AddCookie(authCookie(t, f.d))
	got := authServe(f.d, req)
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), data) ||
		got.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("immutable host returned %d and %d bytes", got.Code, got.Body.Len())
	}
	// The bridge is inlined into the sandbox page, never served as a module.
	for _, path := range []string{companionStateMachineBridge, "companion-state-machine-x.mjs"} {
		if res := get(path, true); res.StatusCode != http.StatusNotFound {
			t.Fatalf("%s returned %d", path, res.StatusCode)
		}
	}
}

// The embedded bridge must inline as a module: a "<!--" in it would make the
// daemon serve the unavailable stand-in instead.
func TestCompanionStateMachineEmbeddedBridgeInlines(t *testing.T) {
	data, err := generatedAssetFrom(nil, companionStateMachineBridge)
	if err != nil {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatalf("build the frontend before testing the bridge: %v", err)
		}
		t.Skip("frontend build has not run")
	}
	script, module := companionStateMachineBridgeScript(data, nil)
	if !module || strings.Contains(strings.ToLower(script), "</script") || !strings.Contains(script, "new Worker(") {
		t.Fatalf("embedded bridge does not inline as a module (%d bytes)", len(data))
	}
}

// The sandbox page reads the bridge through the dev-assets root when one is
// set, so a rebuilt bridge reaches the page without restarting the daemon.
func TestCompanionStateMachineSandboxDevBridge(t *testing.T) {
	src := rigStudioAuthorDevRoot(t)
	d := authFixture(t)
	cookie := authCookie(t, d)
	fetch := func() string {
		req := authRequest("GET", companionStateMachineSandboxRoute, "")
		req.AddCookie(cookie)
		w := authServe(d, req)
		if w.Code != http.StatusOK {
			t.Fatalf("sandbox: %d %s", w.Code, w.Body)
		}
		return w.Body.String()
	}
	if body := fetch(); !strings.Contains(body, `error:"bridge unavailable"`) || strings.Contains(body, `type="module"`) {
		t.Fatalf("missing dev bridge without the stand-in:\n%s", body)
	}
	const marker = `/* dev bridge */ parent.postMessage({type:"ready",generationId:0,ok:true,durationMs:0},"*");`
	if err := writeLiveAsset(t, filepath.Join(src, devAssetDir, generatedAssetDir, companionStateMachineBridge), []byte(marker), 0o644); err != nil {
		t.Fatal(err)
	}
	if body := fetch(); !strings.Contains(body, `<script type="module" nonce=`) || !strings.Contains(body, marker) {
		t.Fatalf("dev bridge not inlined:\n%s", body)
	}
}
