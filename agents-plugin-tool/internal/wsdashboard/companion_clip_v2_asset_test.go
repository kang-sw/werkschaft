package wsdashboard

import (
	"bytes"
	"net/http"
	"os"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestCompanionClipV2ModuleRoute(t *testing.T) {
	wsdevassets.Revert()
	name, data := companionClipV2Asset()
	if name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("build the frontend before testing the clip engine asset")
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
	if res := get(companionClipV2Module, false); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated engine alias returned %d", res.StatusCode)
	}
	res := get(companionClipV2Module, true)
	if res.StatusCode != http.StatusTemporaryRedirect || res.Header.Get("Location") != "/s/"+name ||
		res.Header.Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("engine alias returned %d %v", res.StatusCode, res.Header)
	}
	req := authRequest("GET", "/s/"+name, "")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.AddCookie(authCookie(t, f.d))
	got := authServe(f.d, req)
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), data) ||
		got.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("immutable engine returned %d and %d bytes", got.Code, got.Body.Len())
	}
}
