//go:build heavy

package wsdashboard

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// TestAssetIDFollowsAssetContent pins the identity's input: the same assets
// give the same identity on every build, and a changed script, stylesheet,
// or template gives another.
func TestAssetIDFollowsAssetContent(t *testing.T) {
	if testing.Short() {
		t.Skip("rebuilds the embedded dashboard for every asset")
	}
	build := func(edit string) string {
		t.Helper()
		a, err := buildDashboardAssets(wsdevassets.Embedded(), func(name string) ([]byte, error) {
			raw, err := embeddedDashboardAsset(name)
			if name == edit {
				raw = append(append([]byte{}, raw...), "\n/*edit*/"...)
			}
			return raw, err
		})
		if err != nil {
			t.Fatal(err)
		}
		return a.data.ID
	}
	base := build("")
	if base == "" || build("") != base {
		t.Fatalf("the same assets gave identities %q and %q", base, build(""))
	}
	if a, _ := loadDashboardAssets(); a.data.ID != base {
		t.Errorf("the embedded assets' identity %q differs from a rebuild's %q", a.data.ID, base)
	}
	names := append([]string{}, dashboardScriptFiles...)
	names = append(names, dashboardStyleFiles...)
	names = append(names, trackerStyleFiles...)
	names = append(names, usageScriptFiles...)
	names = append(names, "dashboard.tmpl", "rail.js", "shell.js", "memo.js", "memo.css", "usage.css")
	for _, name := range names {
		// Compiled modules bypass the injected reader (readWithWordNavFor serves
		// them from the generated module set); the live-tree test below edits
		// them where the dev source root actually reads them.
		if generatedModuleName.MatchString(name) {
			continue
		}
		if build(name) == base {
			t.Errorf("an edit to %s keeps the identity", name)
		}
	}
}

func TestDevAssetsIDFollowsEverySourceFragment(t *testing.T) {
	dash, wb := devSource(t)
	base, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, files := range [][]string{dashboardScriptFiles, dashboardStyleFiles, trackerStyleFiles} {
		for _, name := range files {
			paths = append(paths, devFragmentPath(dash, wb, name))
		}
	}
	whiteboard, err := filepath.Glob(wb("page*.css"))
	if err != nil || len(whiteboard) == 0 {
		t.Fatalf("whiteboard stylesheet sources: %v, %v", whiteboard, err)
	}
	paths = append(paths, whiteboard...)
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := writeLiveAsset(t, path, raw, 0o644); err != nil {
					t.Fatal(err)
				}
			}()
			if err := writeLiveAsset(t, path, append(append([]byte{}, raw...), "\n/*fragment edit*/"...), 0o644); err != nil {
				t.Fatal(err)
			}
			a, err := loadDashboardAssets()
			if err != nil {
				t.Fatal(err)
			}
			if a.data.ID == base.data.ID {
				t.Errorf("an edit to %s keeps the identity", path)
			}
		})
	}
}

// devFragmentPath maps a logical dashboard fragment name to the dev-tree file
// a live build reads: wb/* fragments come from the whiteboard assets, and
// compiled modules from the generated module directory (pages.go).
func devFragmentPath(dash, wb func(string) string, name string) string {
	if rest, ok := strings.CutPrefix(name, "wb/"); ok {
		return wb(rest)
	}
	if generatedModuleName.MatchString(name) {
		return dash(generatedAssetDir + "/" + name)
	}
	return dash(name)
}

// A whiteboard fragment is shared by the inline page and the external frame
// stylesheet. Its content must reach both the reload identity and the URL.
func TestWhiteboardFragmentChangesFrameAsset(t *testing.T) {
	_, wb := devSource(t)
	f := startPageFixture(t)
	base, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	paths, err := filepath.Glob(wb("page*.css"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("whiteboard stylesheet sources: %v, %v", paths, err)
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := writeLiveAsset(t, path, raw, 0o644); err != nil {
					t.Error(err)
				}
			})
			const marker = "\n/* whiteboard cache identity regression */\n"
			if err := writeLiveAsset(t, path, append(append([]byte(nil), raw...), marker...), 0o644); err != nil {
				t.Fatal(err)
			}
			changed, err := loadDashboardAssets()
			if err != nil {
				t.Fatal(err)
			}
			name := changed.data.FrameWhiteboardFile
			if changed.data.ID == base.data.ID || name == base.data.FrameWhiteboardFile {
				t.Fatalf("whiteboard edit did not change asset ID and frame URL: %q, %q", changed.data.ID, name)
			}
			css := string(changed.data.WhiteboardCSS)
			sum := sha256.Sum256([]byte(css))
			if want := "dashboard-" + hex.EncodeToString(sum[:12]) + ".css"; name != want || !strings.Contains(css, marker) {
				t.Fatalf("frame stylesheet name/content = %q; want %q and marker", name, want)
			}
			request := func(target string) *http.Request {
				r := authRequest(http.MethodGet, target, "")
				r.Host = fmt.Sprintf("127.0.0.1:%d", f.d.Endpoint().Port)
				r.AddCookie(authCookie(t, f.d))
				return r
			}
			page := authServe(f.d, request("/s/livesession?frame=1"))
			if page.Code != http.StatusOK || dataAssets(t, page.Body.String()) != changed.data.ID || !strings.Contains(page.Body.String(), `<link rel="stylesheet" href="/s/`+name+`">`) {
				t.Fatalf("frame did not reference updated identity and stylesheet: status %d", page.Code)
			}
			asset := authServe(f.d, request("/s/"+name))
			if asset.Code != http.StatusOK || asset.Body.String() != css || asset.Header().Get("Content-Type") != "text/css; charset=utf-8" || asset.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" || asset.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Fatalf("frame stylesheet response: status %d, headers %v", asset.Code, asset.Header())
			}
		})
	}
}

// TestDevAssetsIDFollowsTheServedFiles pins dev assets: the identity follows
// the files on disk, so a page and the stream it opens agree while nothing
// changed (no reload) and disagree once a file did (one reload).
func TestDevAssetsIDFollowsTheServedFiles(t *testing.T) {
	dash, _ := devSource(t)
	f := startPageFixture(t)
	_, page := get(t, f.base+"/s/livesession?frame=1")
	before := dataAssets(t, page)
	if before == "" {
		t.Fatal("the dev page carries no data-assets")
	}
	if got := firstAssets(t, f.base+"/s/livesession/events"); got != before {
		t.Fatalf("unchanged dev files: the stream names %q, the page %q", got, before)
	}
	editFile(t, dash("dashboard.js"), "(function", "/*devid*/(function")
	stream := firstAssets(t, f.base+"/s/livesession/events")
	if stream == before {
		t.Fatal("a script edit keeps the dev identity")
	}
	_, page = get(t, f.base+"/s/livesession?frame=1")
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	_, script := get(t, f.base+"/s/"+a.data.ScriptFile)
	if !strings.Contains(page, a.data.ScriptFile) || !strings.Contains(script, "/*devid*/") || dataAssets(t, page) != stream {
		t.Errorf("the reloaded dev page carries %q, the stream %q", dataAssets(t, page), stream)
	}
}
