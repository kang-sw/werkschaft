package wsdashboard

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// The whiteboard regions (note and comment textareas) render inside the
// dashboard pages, which mount MentionScript three times; the macOS word
// navigation script must ride that bundle ahead of the capsule editor.
func TestMacWordNavShipsInMentionBundle(t *testing.T) {
	if _, err := generatedAsset(macWordNavModule); errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run; node frontend/build.mjs emits " + macWordNavModule)
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	bundle := string(assets.data.MentionScript)
	nav := strings.Index(bundle, "WsMacWordNav =")
	caps := strings.Index(bundle, "window.WsCapsules =")
	if nav < 0 || caps < 0 || nav > caps {
		t.Fatalf("WsMacWordNav at %d must precede WsCapsules at %d in the mention bundle", nav, caps)
	}
	page, err := dashboardFS.ReadFile("assets/dashboard.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(page), "<script>{{.Assets.MentionScript}}</script>"); got != 3 {
		t.Errorf("mention bundle has %d page mounts, want 3", got)
	}
}

// The word-navigation unit suite is TypeScript that node runs directly, so it
// needs no frontend build; CI also runs it through the frontend verify script.
func TestMacWordNavNodeSuite(t *testing.T) {
	runNodeTestSuite(t, "../../frontend/src/lib/macos-word-nav.test.ts")
}

// Baseline suite that covers the Tier Routing graph-first Settings check.
func TestFrontendSettingsSectionNodeSuite(t *testing.T) {
	runNodeTestSuite(t, "frontend-settings-section.test.js")
}

// The classic build rides the mention bundle through the generated-module
// reader; a dev source root serves it from its generated directory.
func TestMacWordNavGeneratedAssetDevRoot(t *testing.T) {
	src, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0755); err != nil {
		t.Fatal(err)
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	_, missingErr := generatedAssetFrom(root, macWordNavModule)
	assertMissingGeneratedModule(t, macWordNavModule, missingErr)
	const body = "window.WsMacWordNav = {};"
	if err := writeLiveAsset(t, filepath.Join(gen, macWordNavModule), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, macWordNavModule); err != nil || string(got) != body {
		t.Fatalf("dev read = %q, %v", got, err)
	}
}

// readWithWordNav treats a missing build as an empty script and passes every
// other asset name through to the wrapped reader untouched.
func TestReadWithWordNavMissingBuildFallback(t *testing.T) {
	src, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0755); err != nil {
		t.Fatal(err)
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })

	wrapped := errors.New("wrapped reader failure")
	var seen []string
	read := func(name string) ([]byte, error) {
		// Each request captures the revision published by the preceding edit.
		return readWithWordNav(func(name string) ([]byte, error) {
			seen = append(seen, name)
			return []byte("other:" + name), wrapped
		})(name)
	}
	got, err := read(macWordNavModule)
	assertMissingOptionalModuleRead(t, macWordNavModule, got, err)
	if len(seen) != 0 {
		t.Fatalf("the word-nav module reached the wrapped reader: %v", seen)
	}
	if got, err := read("dashboard.tmpl"); string(got) != "other:dashboard.tmpl" || !errors.Is(err, wrapped) {
		t.Fatalf("other asset = %q, %v; want the wrapped reader's result", got, err)
	}
	const body = "window.WsMacWordNav = {};"
	if err := writeLiveAsset(t, filepath.Join(gen, macWordNavModule), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := read(macWordNavModule); err != nil || string(got) != body {
		t.Fatalf("built module = %q, %v", got, err)
	}
}
