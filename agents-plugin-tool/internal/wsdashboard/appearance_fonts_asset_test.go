package wsdashboard

import (
	"bytes"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestAppearanceFontsGeneratedAssetDevRoot(t *testing.T) {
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
	if _, err := generatedAssetFrom(root, appearanceFontsModule); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing dev module must not fall back to embed: %v", err)
	}
	SetDevAssets(root)
	t.Cleanup(func() { SetDevAssets(nil) })
	var lastName string
	for _, body := range []string{"export const sanitizeFontFamily = 1;", "export const sanitizeFontFamily = 2;"} {
		if err := os.WriteFile(filepath.Join(gen, appearanceFontsModule), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
		got, err := generatedAssetFrom(root, appearanceFontsModule)
		if err != nil || string(got) != body {
			t.Fatalf("dev read: %s %v", got, err)
		}
		name, data := appearanceFontsAsset()
		if !regexp.MustCompile("^appearance-fonts-[0-9a-f]{24}\\.mjs$").MatchString(name) || !bytes.Equal(got, data) || name == lastName {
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

func TestAppearanceFontsGeneratedAssetEmbedSmoke(t *testing.T) {
	SetDevAssets(nil)
	name, data := appearanceFontsAsset()
	if name == "" && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run")
	}
	if name == "" || !bytes.Contains(data, []byte("sanitizeFontFamily")) {
		t.Fatal("build frontend before Go embed verification")
	}
}
