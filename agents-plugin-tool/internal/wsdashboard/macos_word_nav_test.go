package wsdashboard

import (
	"strings"
	"testing"
)

// The whiteboard regions (note and comment textareas) render inside the
// dashboard pages, which mount MentionScript three times; the macOS word
// navigation script must ride that bundle ahead of the capsule editor.
func TestMacWordNavShipsInMentionBundle(t *testing.T) {
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	bundle := string(assets.data.MentionScript)
	nav := strings.Index(bundle, "window.WsMacWordNav =")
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
