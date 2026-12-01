package wsdashboard

import (
	"bytes"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestCompanionSceneGeneratedAssetsAndRoutes(t *testing.T) {
	SetDevAssets(nil)
	t.Cleanup(func() { SetDevAssets(nil) })
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	f := startPageFixture(t)
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gen := filepath.Join(src, "internal", "wsdashboard", "assets", "generated")
	if err := os.MkdirAll(gen, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	SetDevAssets(root)

	render := func() string {
		t.Helper()
		data := assets.data
		data.SceneFiles = companionSceneFiles()
		var buf bytes.Buffer
		if err := assets.templateFor("en").ExecuteTemplate(&buf, "shell", shellPageData{Lang: "en", Assets: data}); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}
	if strings.Contains(render(), "window.wsCompanionSceneModules =") {
		t.Fatal("absent modules emitted URLs")
	}
	for _, id := range []string{"engine", "colosseum", "moraine"} {
		t.Run(id, func(t *testing.T) {
			stem := "companion-scene-" + id
			module := stem + ".mjs"
			data, err := generatedAssetFrom(root, module)
			if !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("absent module: %v", err)
			}
			if name, body := hashFrontendModule(stem, data, err); name != "" || body != nil {
				t.Fatal("missing module acquired a name")
			}
			if name, body := companionSceneAsset(id); name != "" || body != nil {
				t.Fatal("dev assets fell back to embed")
			}
			if name, body := hashFrontendModule(stem, nil, nil); name != "" || body != nil {
				t.Fatal("empty module acquired a name")
			}

			route := func(path string, authenticated bool) *http.Response {
				t.Helper()
				req := authRequest("GET", "/s/"+path, "")
				req.Header.Set("Sec-Fetch-Mode", "cors")
				if authenticated {
					req.AddCookie(authCookie(t, f.d))
				}
				return authServe(f.d, req).Result()
			}
			missing := stem + "-" + strings.Repeat("0", 24) + ".mjs"
			if got := route(missing, true); got.StatusCode != http.StatusNotFound {
				t.Fatalf("absent route: %d", got.StatusCode)
			}
			if got := route(missing, false); got.StatusCode != http.StatusUnauthorized {
				t.Fatalf("absent route bypassed auth: %d", got.StatusCode)
			}
			var previous string
			for _, body := range []string{"export const v = 1;", "export const v = 2;"} {
				if err := os.WriteFile(filepath.Join(gen, module), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
				raw, err := generatedAssetFrom(root, module)
				if err != nil || string(raw) != body {
					t.Fatalf("module read = %q, %v", raw, err)
				}
				name, served := companionSceneAsset(id)
				expected, _ := hashFrontendModule(stem, raw, nil)
				if name != expected || !regexp.MustCompile("^"+stem+`-[0-9a-f]{24}\.mjs$`).MatchString(name) || string(served) != body || name == previous {
					t.Fatalf("hash = %q, previous %q", name, previous)
				}
				previous = name
				req := authRequest("GET", "/s/"+name, "")
				req.Header.Set("Sec-Fetch-Mode", "cors")
				if got := authServe(f.d, req); got.Code != http.StatusUnauthorized {
					t.Fatalf("module bypassed auth: %d", got.Code)
				}
				req.AddCookie(authCookie(t, f.d))
				got := authServe(f.d, req)
				if got.Code != http.StatusOK || got.Body.String() != body {
					t.Fatalf("served %d: %s", got.Code, got.Body.String())
				}
				if got.Header().Get("Content-Type") != "text/javascript; charset=utf-8" || got.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
					t.Fatalf("headers: %v", got.Header())
				}
				page := render()
				if !strings.Contains(page, "/s/"+name) || !strings.Contains(page, "window.wsCompanionSceneModules =") {
					t.Fatal("present module URL omitted")
				}
				for other := range companionSceneAssets {
					_, present := companionSceneFiles()[other]
					if !present && strings.Contains(page, "/s/companion-scene-"+other+"-") {
						t.Fatalf("absent %s emitted", other)
					}
				}
			}
			if got := route(missing, true); got.StatusCode != http.StatusNotFound {
				t.Fatalf("wrong hash: %d", got.StatusCode)
			}
			if err := os.Remove(filepath.Join(gen, module)); err != nil {
				t.Fatal(err)
			}
			if got := route(previous, true); got.StatusCode != http.StatusNotFound {
				t.Fatalf("removed module still served: %d", got.StatusCode)
			}
		})
	}
	if strings.Contains(render(), "window.wsCompanionSceneModules =") {
		t.Fatal("removed modules emitted URLs")
	}
}

// Built modules are optional for Go-only checkouts. The URL inventory must omit
// an absent embedded module instead of advertising a route that cannot load.
func TestCompanionSceneOptionalEmbeddedNames(t *testing.T) {
	SetDevAssets(nil)
	t.Cleanup(func() { SetDevAssets(nil) })
	files := companionSceneFiles()
	for _, id := range []string{"engine", "colosseum", "moraine"} {
		stem := "companion-scene-" + id
		raw, err := generatedAssetFrom(nil, stem+".mjs")
		expected, body := hashFrontendModule(stem, raw, err)
		name, data := companionSceneAsset(id)
		if name != expected || !bytes.Equal(data, body) {
			t.Fatalf("%s embedded name = %q, want %q", id, name, expected)
		}
		if expected == "" {
			if _, present := files[id]; present {
				t.Fatalf("absent %s advertised a module URL", id)
			}
		} else if files[id] != expected {
			t.Fatalf("built %s omitted its module URL", id)
		}
	}
}
