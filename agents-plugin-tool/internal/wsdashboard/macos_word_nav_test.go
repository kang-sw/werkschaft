package wsdashboard

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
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
