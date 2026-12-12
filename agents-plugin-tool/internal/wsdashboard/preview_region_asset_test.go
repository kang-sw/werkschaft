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

func TestPreviewRegionModuleDevRoot(t *testing.T) {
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
	const body = "export function sanitizeLineage() {}"
	if err := writeLiveAsset(t, filepath.Join(gen, previewRegionModule), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, previewRegionModule); err != nil || string(got) != body {
		t.Fatalf("%q %v", got, err)
	}
}

func TestPreviewResponderDevRoot(t *testing.T) {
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
	if got := previewResponderFor(&wsdevassets.Snapshot{Root: root}); got != previewLineageResponder {
		t.Fatal("missing live responder did not select the classic fallback")
	}
	const body = "window.addEventListener('message', function() {});"
	file := filepath.Join(gen, captureResponderModule)
	if err := writeLiveAsset(t, file, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, captureResponderModule); err != nil || string(got) != body {
		t.Fatalf("%q %v", got, err)
	}
	snap := &wsdevassets.Snapshot{Root: root, Gen: 1}
	want := "(function(){\n" + body + "\n})();"
	if got := previewResponderFor(snap); got != want {
		t.Fatalf("bad live wrapper: %q", got)
	}
	for i, bad := range []string{"<!--", "</ScRiPt>", "]]>", ""} {
		if err := writeLiveAsset(t, file, []byte(bad), 0644); err != nil {
			t.Fatal(err)
		}
		next := &wsdevassets.Snapshot{Root: root, Gen: uint64(i + 2)}
		if got := previewResponderFor(next); got != previewLineageResponder {
			t.Fatalf("inlined unsafe responder %q", bad)
		}
		if previewResponderFor(snap) != want {
			t.Fatal("live edit changed an existing snapshot")
		}
		snap, want = next, previewLineageResponder
	}
}

func TestPreviewRegionAssetRoute(t *testing.T) {
	wsdevassets.Revert()
	name, data := previewRegionAsset()
	if name == "" {
		t.Skip("frontend build has not run")
	}
	if !regexp.MustCompile(`^preview-region-capture-[0-9a-f]{24}\.mjs$`).MatchString(name) {
		t.Fatalf("expected content-hashed filename, got %s", name)
	}
	f := startPageFixture(t)
	request := authRequest("GET", "/s/"+name, "")
	request.Header.Set("Sec-Fetch-Mode", "cors")
	if got := authServe(f.d, request); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated module request: got %d, want 401", got.Code)
	}
	request.AddCookie(authCookie(t, f.d))
	got := authServe(f.d, request)
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), data) {
		t.Fatalf("authenticated module request: got %d and %d bytes", got.Code, got.Body.Len())
	}
	if got.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		got.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatalf("unexpected module headers: %v", got.Header())
	}
	request = authRequest("GET", "/s/livesession?frame=1", "")
	request.AddCookie(authCookie(t, f.d))
	page := authServe(f.d, request)
	if page.Code != http.StatusOK || !bytes.Contains(page.Body.Bytes(), []byte(`data-preview-region-module="/s/`+name+`"`)) {
		t.Fatalf("session page missing module URL: status %d", page.Code)
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if assets.data.PreviewRegionFile != name {
		t.Fatal("dashboard assets must carry preview-region-capture module name")
	}
}

func TestCaptureSerializationDevRoot(t *testing.T) {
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
	read := func(string) ([]byte, error) { return []byte("// classic composer"), nil }
	check := func(snap *wsdevassets.Snapshot, want string) {
		t.Helper()
		got, err := readWithCaptureSerializationFor(snap, read)("dashboard-composer-delivery.js")
		if err != nil || string(got) != want {
			t.Fatalf("wrapper: %q, %v; want %q", got, err, want)
		}
		other, err := readWithCaptureSerializationFor(snap, read)("unrelated.js")
		if err != nil || string(other) != "// classic composer" {
			t.Fatalf("injected codec into unrelated asset: %q, %v", other, err)
		}
	}
	check(&wsdevassets.Snapshot{Root: root}, "// classic composer")
	const body = "window.WsCaptureSerialization = {};"
	file := filepath.Join(gen, captureSerializationModule)
	if err := writeLiveAsset(t, file, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, captureSerializationModule); err != nil || string(got) != body {
		t.Fatalf("live module: %q, %v", got, err)
	}
	check(&wsdevassets.Snapshot{Root: root, Gen: 1}, "(function(){\n"+body+"\n})();\n// classic composer")
	for i, bad := range []string{"", "<!--", "</ScRiPt>", "]]>"} {
		if err := writeLiveAsset(t, file, []byte(bad), 0644); err != nil {
			t.Fatal(err)
		}
		check(&wsdevassets.Snapshot{Root: root, Gen: uint64(i + 2)}, "// classic composer")
	}
}
