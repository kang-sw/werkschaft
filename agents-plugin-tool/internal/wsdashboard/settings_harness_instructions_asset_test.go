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

func TestSettingsHarnessInstructionsGeneratedAssetDevRoot(t *testing.T) {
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
	_, missingErr := generatedAssetFrom(root, settingsHarnessInstructionsModule)
	assertMissingGeneratedModule(t, settingsHarnessInstructionsModule, missingErr)
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })
	var lastName string
	for _, body := range []string{"export const renderHarnessInstructions = 1;", "export const renderHarnessInstructions = 2;"} {
		if err := writeLiveAsset(t, filepath.Join(gen, settingsHarnessInstructionsModule), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
		got, err := generatedAssetFrom(root, settingsHarnessInstructionsModule)
		if err != nil || string(got) != body {
			t.Fatalf("dev read: %s %v", got, err)
		}
		name, data := settingsHarnessInstructionsAsset()
		if !regexp.MustCompile("^settings-harness-instructions-[0-9a-f]{24}\\.mjs$").MatchString(name) || !bytes.Equal(got, data) || name == lastName {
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
	}
}

func TestSettingsHarnessInstructionsGeneratedAssetEmbedSmoke(t *testing.T) {
	wsdevassets.Revert()
	name, data := settingsHarnessInstructionsAsset()
	if name == "" && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run")
	}
	if name == "" || !bytes.Contains(data, []byte("renderHarnessInstructions")) {
		t.Fatal("build frontend before Go embed verification")
	}
}

// The Settings frame names the hashed module the Prompts card imports, and
// the name is empty only when the frontend build has not run.
func TestSettingsHarnessInstructionsModuleOnSettingsPage(t *testing.T) {
	wsdevassets.Revert()
	d := authFixture(t)
	d.config = settingsTestBackend(t)
	rec := settingsRequest(t, d, http.MethodGet, "/settings?scope=global&frame=1", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET settings frame = %d (%s)", rec.Code, rec.Body.String())
	}
	name, _ := settingsHarnessInstructionsAsset()
	src := ""
	if name != "" {
		src = "/s/" + name
	}
	if want := `data-settings-harness-instructions-module="` + src + `"`; !strings.Contains(rec.Body.String(), want) {
		t.Fatalf("settings frame lacks %s", want)
	}
}
