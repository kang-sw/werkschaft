package wsdashboard

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// TestAlertHistoryModuleDevRootAndRoute: the bell module resolves from a dev
// root's generated directory under its content-hashed name, the session
// routes serve it to an authenticated page only, and the shell <html> names
// it only when it exists.
func TestAlertHistoryModuleDevRootAndRoute(t *testing.T) {
	wsdevassets.Revert()
	t.Cleanup(func() { wsdevassets.Revert() })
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
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	wsdevassets.Swap(root)

	renderShell := func(file string) string {
		t.Helper()
		data := assets.data
		data.AlertHistoryFile = file
		var buf bytes.Buffer
		if err := assets.templateFor("en").ExecuteTemplate(&buf, "shell", shellPageData{Lang: "en", Assets: data}); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}
	htmlTag := func(page string) string {
		start := strings.Index(page, "<html")
		end := strings.IndexByte(page[start:], '>')
		return page[start : start+end+1]
	}

	if name, _ := alertHistoryAsset(); name != "" {
		t.Fatalf("absent module resolved to %q", name)
	}
	if strings.Contains(htmlTag(renderShell("")), "data-alert-history-module") {
		t.Fatal("absent module emitted an attribute")
	}

	const body = "export function mountAlertHistory() {}"
	if err := writeLiveAsset(t, filepath.Join(gen, alertHistoryModule), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, alertHistoryModule); err != nil || string(got) != body {
		t.Fatalf("%q %v", got, err)
	}
	name, data := alertHistoryAsset()
	if !regexp.MustCompile(`^alert-history-[0-9a-f]{24}\.mjs$`).MatchString(name) || string(data) != body {
		t.Fatalf("dev module = %q (%d bytes)", name, len(data))
	}

	request := authRequest("GET", "/s/"+name, "")
	request.Header.Set("Sec-Fetch-Mode", "cors")
	if got := authServe(f.d, request); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated module request: got %d, want 401", got.Code)
	}
	request.AddCookie(authCookie(t, f.d))
	got := authServe(f.d, request)
	if got.Code != http.StatusOK || got.Body.String() != body {
		t.Fatalf("authenticated module request: got %d %q", got.Code, got.Body.String())
	}
	if got.Header().Get("Content-Type") != "text/javascript; charset=utf-8" || got.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("unexpected module headers: %v", got.Header())
	}
	stale := authRequest("GET", "/s/alert-history-000000000000000000000000.mjs", "")
	stale.Header.Set("Sec-Fetch-Mode", "cors")
	stale.AddCookie(authCookie(t, f.d))
	if got := authServe(f.d, stale); got.Code != http.StatusNotFound {
		t.Fatalf("stale module name: got %d, want 404", got.Code)
	}

	page := renderShell(name)
	if !strings.Contains(htmlTag(page), `data-alert-history-module="/s/`+name+`"`) {
		t.Fatalf("shell <html> lacks the module attribute: %s", htmlTag(page))
	}
	center := page[strings.Index(page, `<div class="top-center" id="slot-top-center">`):]
	center = center[:strings.Index(center, `<div class="top-end">`)]
	qs := strings.Index(center, `id="qsslot"`)
	bell := strings.Index(center, `<button type="button" class="ah-btn" id="ah-btn"`)
	if qs < 0 || bell < qs {
		t.Fatalf("the bell must follow the search pill inside .top-center: %s", center)
	}
	for _, want := range []string{`aria-haspopup="dialog"`, `aria-controls="ah-pop"`, `aria-expanded="false"`, `aria-label="Alarm history"`, `class="ah-badge" hidden`, `class="ah-armed" hidden`} {
		if !strings.Contains(center[bell:], want) {
			t.Errorf("bell markup lacks %s", want)
		}
	}
	if !strings.Contains(center[bell:], ` hidden aria-haspopup`) {
		t.Error("the bell must render hidden until its first history load")
	}
}
