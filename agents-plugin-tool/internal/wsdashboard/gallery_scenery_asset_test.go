package wsdashboard

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestGallerySceneryAsset(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0755); err != nil {
		t.Fatal(err)
	}
	wsdevassets.Revert()
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	f := startPageFixture(t)
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })
	const body = "export function mount() {}"
	sum := sha256.Sum256([]byte(body))
	expected := fmt.Sprintf("gallery-scenery-%x.mjs", sum[:12])
	for _, present := range []bool{false, true} {
		if present {
			if err := writeLiveAsset(t, filepath.Join(gen, gallerySceneryModule), []byte(body), 0644); err != nil {
				t.Fatal(err)
			}
			got, err := generatedAssetFrom(root, gallerySceneryModule)
			if err != nil || string(got) != body {
				t.Fatalf("dev module = %q, %v", got, err)
			}
		}
		name := gallerySceneryAssetName()
		wantName := ""
		if present {
			wantName = expected
		}
		if name != wantName {
			t.Fatalf("name = %q, want %q", name, wantName)
		}
		if present && string(gallerySceneryAssetBytes()) != body {
			t.Fatal("module body mismatch")
		}
		request := authRequest("GET", "/s/"+expected, "")
		request.Header.Set("Sec-Fetch-Mode", "cors")
		if got := authServe(f.d, request); got.Code != http.StatusUnauthorized {
			t.Fatalf("unguarded module: %d", got.Code)
		}
		request.AddCookie(authCookie(t, f.d))
		got := authServe(f.d, request)
		want := http.StatusNotFound
		if present {
			want = http.StatusOK
		}
		if got.Code != want {
			t.Fatalf("present=%v status=%d, want %d", present, got.Code, want)
		}
		if present && (got.Body.String() != body || got.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" || got.Header().Get("Content-Type") != "text/javascript; charset=utf-8") {
			t.Fatalf("module response: %v %s", got.Header(), got.Body.String())
		}
		data := assets.data
		data.GallerySceneryFile = name
		var out bytes.Buffer
		if err := assets.templateFor("").ExecuteTemplate(&out, "session", sessionPageData{Assets: data}); err != nil {
			t.Fatal(err)
		}
		htmlTag := out.String()
		if start := strings.Index(htmlTag, "<html"); start >= 0 {
			if end := strings.IndexByte(htmlTag[start:], '>'); end >= 0 {
				htmlTag = htmlTag[start : start+end+1]
			}
		}
		attr := `data-gallery-scenery-module="/s/` + expected + `"`
		if strings.Contains(htmlTag, attr) != present {
			t.Fatalf("present=%v missing/unexpected module attribute", present)
		}
		if !present && strings.Contains(htmlTag, "data-gallery-scenery-module") {
			t.Fatal("absent module emitted an attribute")
		}
	}
}
