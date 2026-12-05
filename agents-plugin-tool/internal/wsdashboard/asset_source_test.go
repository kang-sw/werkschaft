package wsdashboard

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// dashboardTestAsset reads logical sources as the renderer does. Individual
// fragments are intentionally not valid standalone scripts.
func dashboardTestAsset(name string) ([]byte, error) {
	return readDashboardSource(embeddedDashboardAsset, strings.TrimPrefix(name, "assets/"))
}

func dashboardExpectedAssetFiles(name string, files []string) []string {
	want := append([]string(nil), files...)
	var insertAfter, asset string
	switch name {
	case "dashboard.js":
		insertAfter, asset = "dashboard-shell-bridge.js", "dashboard-native-browser.js"
	case "dashboard.css":
		insertAfter, asset = "dashboard-board.css", "dashboard-webcard-native.css"
	default:
		return want
	}
	for i, file := range want {
		if file == insertAfter {
			want = append(want, "")
			copy(want[i+2:], want[i+1:])
			want[i+1] = asset
			return want
		}
	}
	return want
}

func TestDashboardAssetSourceAssembly(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files []string
	}{
		// merged asset order follows pages.go
		{"tracker.css", []string{"tracker.css", "tracker-items.css", "tracker-window.css", "tracker-views.css", "tracker-menus.css", "tracker-org.css"}},
		{"tracker.js", []string{"tracker.js", "tracker-org-editor.js", "tracker-org-actions.js", "tracker-view-helpers.js", "tracker-item-rows.js", "tracker-panel.js", "tracker-wiki.js", "tracker-drawer-views.js", "tracker-window-side.js", "tracker-window.js", "tracker-forms.js", "tracker-menu.js", "tracker-picker.js", "tracker-writes.js", "tracker-render.js", "tracker-mount.js"}},
		{"cards.js", []string{"cards.js", "cards-toolbar.js", "cards-gallery.js", "cards-gallery-nav.js", "cards-gallery-global.js", "cards-zoom.js", "cards-unit.js", "cards-sheet.js", "cards-drag.js", "cards-convo.js", "cards-convo-strip.js", "cards-mount.js"}},
		{"files.js", []string{"files-dnd.js", "files.js", "files-views.js", "files-search.js", "files-write.js", "files-dom.js"}},
		{"dashboard-companion.js", []string{"dashboard-companion-builtins.js", "dashboard-companion-scenes.js", "dashboard-companion-packs.js", "dashboard-companion-focus.js", "dashboard-companion-compositor.js", "dashboard-companion-scenarios.js", "dashboard-companion-state-machine.js", "dashboard-companion-menu.js", "dashboard-companion-reflex.js", "dashboard-companion-guide.js", "dashboard-companion-quip.js", "dashboard-companion-alert.js", "dashboard-companion-vrm-fx.js", "dashboard-companion-vrm-studio.js", "dashboard-companion-vrm-motion.js", "dashboard-companion-vrm-props-paint.js", "dashboard-companion-vrm-props-stickers.js", "dashboard-companion-vrm-props-models.js", "dashboard-companion-vrm-props-math.js", "dashboard-companion-vrm-props.js", "dashboard-companion-vrm-badge.js", "dashboard-companion-vrm-variants.js", "dashboard-companion-vrm-pose-beats.js", "dashboard-companion-vrm-pose.js", "dashboard-companion-vrm-ik.js", "dashboard-companion-vrm-clip.js", "dashboard-companion-clip-v2.js", "dashboard-companion-vrm-clip-solvers.js", "dashboard-companion-vrm-clip-rig.js", "dashboard-companion-vrm-phone-tap.js", "dashboard-companion-vrm-colead-state.js", "dashboard-companion-vrm-colead-frame.js", "dashboard-companion-vrm-colead.js", "dashboard-companion-vrm-speech.js", "dashboard-companion-vrm-expr.js", "dashboard-companion-vrm-viewport-bounds.js", "dashboard-companion-vrm-viewport.js", "dashboard-companion-vrm-textures.js", "dashboard-companion-vrm-avatar.js", "dashboard-companion-vrm.js", "dashboard-companion-messenger-md.js", "dashboard-companion-messenger-resize.js", "dashboard-companion-messenger-control.js", "dashboard-companion-messenger.js", "dashboard-companion-messenger-presence.js", "dashboard-companion-messenger-host.js", "dashboard-companion-stage-signals.js", "dashboard-companion-stage-geometry.js", "dashboard-companion-stage-layout.js", "dashboard-companion-stage-bay.js", "dashboard-companion-stage-window.js", "dashboard-companion-stage.js"}},
		{"dashboard-companion.css", []string{"dashboard-companion.css", "dashboard-companion-quip.css", "dashboard-companion-messenger.css", "dashboard-companion-messenger-cards.css", "dashboard-companion-messenger-themes.css", "dashboard-companion-messenger-host.css", "dashboard-companion-guide.css", "dashboard-companion-window-modes.css"}},
		{"usage.css", []string{"usage.css", "usage-werk.css", "usage-token-views.css"}},
		{"rail.js", []string{"rail.js"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := dashboardExpectedAssetFiles(tc.name, tc.files)
			var calls []string
			raw, err := readDashboardSource(func(name string) ([]byte, error) {
				calls = append(calls, name)
				return []byte("<" + name + ">"), nil
			}, tc.name)
			want := "<" + strings.Join(files, "><") + ">"
			if err != nil || string(raw) != want || strings.Join(calls, ",") != strings.Join(files, ",") {
				t.Fatalf("assembly = %q, %v, reads %v; want %q, reads %v", raw, err, calls, want, files)
			}
			for _, missing := range files {
				failure := errors.New("missing " + missing)
				_, err := readDashboardSource(func(name string) ([]byte, error) {
					if name == missing {
						return nil, failure
					}
					return []byte(name), nil
				}, tc.name)
				if !errors.Is(err, failure) {
					t.Errorf("missing %s: got %v", missing, err)
				}
			}
		})
	}
}

func TestCompanionPreviewCSSIsSettingsOnly(t *testing.T) {
	if slices.Contains(companionStyleFiles, "dashboard-companion-messenger-preview.css") {
		t.Fatal("dashboard-companion-messenger-preview.css must not be in companionStyleFiles")
	}
	previewRaw, err := embeddedDashboardAsset("dashboard-companion-messenger-preview.css")
	if err != nil {
		t.Fatalf("read preview CSS: %v", err)
	}
	a, err := buildDashboardAssets(embeddedDashboardAsset)
	if err != nil {
		t.Fatalf("buildDashboardAssets: %v", err)
	}
	if strings.Contains(string(a.data.CompanionCSS), "ws-cm-popup--preview") {
		t.Error("CompanionCSS must not include dashboard-companion-messenger-preview.css")
	}
	if !strings.Contains(string(a.data.SettingsCSS), string(previewRaw)) {
		t.Error("SettingsCSS must include dashboard-companion-messenger-preview.css")
	}
}
