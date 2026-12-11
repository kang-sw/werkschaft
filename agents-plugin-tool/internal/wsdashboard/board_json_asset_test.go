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

func TestBoardJSONGeneratedDevModule(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0o755); err != nil {
		t.Fatal(err)
	}
	const body = "export function createBoardJson() {}"
	if err := os.WriteFile(filepath.Join(gen, boardJSONModule), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, boardJSONModule); err != nil || string(got) != body {
		t.Fatalf("board json dev module = %q, %v", got, err)
	}
}

func TestBoardJSONAssetRoute(t *testing.T) {
	wsdevassets.Revert()
	name, data := boardJSONAsset()
	if name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("board-json.mjs missing when WS_REQUIRE_FRONTEND_BUILD=1")
		}
		t.Skip("frontend build has not run")
	}
	if !regexp.MustCompile(`^board-json-[0-9a-f]{24}\.mjs$`).MatchString(name) {
		t.Fatalf("expected content-hashed filename, got %s", name)
	}
	f := startPageFixture(t)
	req := authRequest("GET", "/s/"+name, "")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	if got := authServe(f.d, req); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated module request: got %d, want 401", got.Code)
	}
	req.AddCookie(authCookie(t, f.d))
	got := authServe(f.d, req)
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), data) {
		t.Fatalf("authenticated module request: got %d and %d bytes", got.Code, got.Body.Len())
	}
	if got.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		got.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatalf("unexpected module headers: %v", got.Header())
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if assets.data.BoardJSONFile != name {
		t.Fatalf("dashboard assets BoardJSONFile = %q, want %q", assets.data.BoardJSONFile, name)
	}
	pageReq := authRequest("GET", "/s/boardsession?frame=1", "")
	pageReq.AddCookie(authCookie(t, f.d))
	pageResp := authServe(f.d, pageReq)
	if pageResp.Code != http.StatusOK {
		t.Fatalf("session page: got %d, want 200", pageResp.Code)
	}
	wantAttr := `data-board-json-module="/s/` + name + `"`
	if !strings.Contains(pageResp.Body.String(), wantAttr) {
		t.Fatalf("session page missing %s", wantAttr)
	}
}
