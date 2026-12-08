package wsdashboard

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestSettingsTransferGeneratedAssetDevRoot(t *testing.T) {
	// Initialize page assets before installing the intentionally minimal module root.
	f := startPageFixture(t)
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	gen := filepath.Join(src, "internal", "wsdashboard", "assets", "generated")
	if err := os.MkdirAll(gen, 0755); err != nil {
		t.Fatal(err)
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	_, missingErr := generatedAssetFrom(root, settingsTransferModule)
	assertMissingGeneratedModule(t, settingsTransferModule, missingErr)
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })
	var lastName string
	for _, body := range []string{"export const openSettingsTransfer = 1;", "export const openSettingsTransfer = 2;"} {
		if err := writeLiveAsset(t, filepath.Join(gen, settingsTransferModule), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
		got, err := generatedAssetFrom(root, settingsTransferModule)
		if err != nil || string(got) != body {
			t.Fatalf("dev read: %s %v", got, err)
		}
		name, data := settingsTransferAsset()
		if !regexp.MustCompile("^settings-transfer-[0-9a-f]{24}\\.mjs$").MatchString(name) || !bytes.Equal(got, data) || name == lastName {
			t.Fatalf("fresh hashed dev module: %s %s", name, data)
		}
		lastName = name
		req := authRequest("GET", "/s/"+name, "")
		req.Header.Set("Sec-Fetch-Mode", "cors")
		if got := authServe(f.d, req); got.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated module: %d", got.Code)
		}
		req.AddCookie(authCookie(t, f.d))
		res := authServe(f.d, req)
		if res.Code != http.StatusOK || !bytes.Equal(res.Body.Bytes(), data) {
			t.Fatalf("guarded module: %d %s", res.Code, res.Body.String())
		}
		if res.Header().Get("Content-Type") != "text/javascript; charset=utf-8" || res.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
			t.Fatalf("module headers: %v", res.Header())
		}
	}
}

func TestSettingsTransferGeneratedAssetEmbedSmoke(t *testing.T) {
	wsdevassets.Revert()
	name, data := settingsTransferAsset()
	if name == "" && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run")
	}
	if name == "" || !bytes.Contains(data, []byte("openSettingsTransfer")) {
		t.Fatal("build frontend before Go embed verification")
	}
}
