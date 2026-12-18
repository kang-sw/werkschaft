package wsdashboard

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsi18n"
)

// TestReadWithWordNavServesModelPicker verifies the build-independent
// generatedAssetFrom / readWithWordNav wiring for model-picker-classic.mjs:
// an unbuilt checkout returns nil, nil (no error), while a temp dev root serves
// the compiled classic script without falling back to static asset reads.
func TestReadWithWordNavServesModelPicker(t *testing.T) {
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
	_, missingErr := generatedAssetFrom(root, modelPickerModule)
	assertMissingGeneratedModule(t, modelPickerModule, missingErr)
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })

	var seen []string
	read := func(name string) ([]byte, error) {
		return readWithWordNav(func(name string) ([]byte, error) {
			seen = append(seen, name)
			return nil, fs.ErrNotExist
		})(name)
	}
	got, readErr := read(modelPickerModule)
	assertMissingOptionalModuleRead(t, modelPickerModule, got, readErr)
	if len(seen) != 0 {
		t.Fatalf("%s reached the wrapped reader when missing: %v", modelPickerModule, seen)
	}

	const body = "var WsModelPicker = (() => ({}))();\nwindow.WsModelPicker = WsModelPicker;\n"
	if err := writeLiveAsset(t, filepath.Join(gen, modelPickerModule), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, modelPickerModule); err != nil || string(got) != body {
		t.Fatalf("generatedAssetFrom(%s) = %q, %v; want %q", modelPickerModule, got, err, body)
	}
	if got, err := read(modelPickerModule); err != nil || string(got) != body {
		t.Fatalf("readWithWordNav(%s) = %q, %v; want %q", modelPickerModule, got, err, body)
	}
	if len(seen) != 0 {
		t.Fatalf("%s reached the wrapped static reader when present: %v", modelPickerModule, seen)
	}
}

// TestModelPickerAssetWiring pins the bundle membership and stylesheet host
// contract without requiring a Node build: the picker rides the mention bundle
// (shared by main, home, frame, command and lazy tier-routing hosts) and the
// standalone Settings script with wb/layout-phase.js installed first. The lazy
// tier-routing bundle omits the picker and its CSS omits the stylesheet so a
// loaded host never installs a second singleton or duplicate CSS.
func TestModelPickerAssetWiring(t *testing.T) {
	if modelPickerModule != "model-picker-classic.mjs" {
		t.Fatalf("modelPickerModule = %q, want model-picker-classic.mjs", modelPickerModule)
	}
	if slices.Index(dashboardMentionScriptFiles, modelPickerModule) < 0 {
		t.Fatalf("dashboardMentionScriptFiles must carry %s", modelPickerModule)
	}
	settingsPicker := slices.Index(dashboardSettingsScriptFiles, modelPickerModule)
	layout := slices.Index(dashboardSettingsScriptFiles, "wb/layout-phase.js")
	if layout < 0 || settingsPicker < 0 || layout >= settingsPicker {
		t.Fatalf("dashboardSettingsScriptFiles order invalid: layout-phase=%d model-picker=%d", layout, settingsPicker)
	}
	if slices.Index(dashboardTierRoutingScriptFiles, modelPickerModule) >= 0 {
		t.Fatal("dashboardTierRoutingScriptFiles must not duplicate model picker singleton on lazy load")
	}
	if got := slices.Index(dashboardStyleFiles, "dashboard-model-picker.css"); got < 0 || slices.Index(dashboardStyleFiles[got+1:], "dashboard-model-picker.css") >= 0 {
		t.Fatalf("dashboardStyleFiles must carry dashboard-model-picker.css exactly once: %v", dashboardStyleFiles)
	}

	a, err := buildDashboardAssets(wsdevassets.Embedded(), embeddedDashboardAsset)
	if err != nil {
		t.Fatal(err)
	}
	a.buildFrameFiles()
	pickerCSS := mustAsset(t, "dashboard-model-picker.css")
	frameCSS := string(a.files[a.data.FrameCSSFile].body)
	settingsCSS := string(a.files[a.data.SettingsCSSFile].body)
	if strings.Count(frameCSS, pickerCSS) != 1 {
		t.Fatalf("FrameCSSFile must carry the model picker stylesheet once, got %d", strings.Count(frameCSS, pickerCSS))
	}
	if strings.Contains(settingsCSS, pickerCSS) {
		t.Fatal("SettingsCSSFile must not duplicate dashboard-model-picker.css already in FrameCSSFile")
	}
	if strings.Contains(a.tierRoutingCSS, pickerCSS) || strings.Contains(a.tierRoutingScript, "window.WsModelPicker = WsModelPicker;") {
		t.Fatal("lazy tier-routing assets must not duplicate the model picker CSS or singleton")
	}
	settingsScript := string(a.data.SettingsScript)
	if strings.Count(settingsScript, "win.wsLayoutScheduler = api;") != 1 {
		t.Fatalf("SettingsScript must install the per-document layout scheduler once, got %d", strings.Count(settingsScript, "win.wsLayoutScheduler = api;"))
	}
}

// TestModelPickerShipsInMentionAndSettingsBundles checks the built classic
// global and the concrete served bundles: once in MentionScript, once in
// SettingsScript (with the shell prefix), absent from tierRoutingScript, and
// its stylesheet present once in FrameCSSFile, which standalone Settings links
// ahead of SettingsCSSFile.
func TestModelPickerShipsInMentionAndSettingsBundles(t *testing.T) {
	wsdevassets.Revert()
	raw, err := generatedAssetFrom(nil, modelPickerModule)
	if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run; node frontend/build.mjs emits " + modelPickerModule)
	}
	if err != nil {
		t.Fatalf("build the frontend before building the daemon: %v", err)
	}
	if !bytes.Contains(raw, []byte("var WsModelPicker =")) || !bytes.Contains(raw, []byte("window.WsModelPicker = WsModelPicker;")) {
		t.Fatalf("%s missing classic global export WsModelPicker", modelPickerModule)
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	assets.buildFrameFiles()
	mention := string(assets.data.MentionScript)
	settings := string(assets.data.SettingsScript)
	for name, bundle := range map[string]string{
		"MentionScript":      mention,
		"SettingsScript":     settings,
		"SettingsScriptFile": string(assets.files[assets.data.SettingsScriptFile].body),
		"FrameScriptFile":    string(assets.files[assets.data.FrameScriptFile].body),
	} {
		if got := strings.Count(bundle, "window.WsModelPicker = WsModelPicker;"); got != 1 {
			t.Fatalf("%s must define window.WsModelPicker exactly once, got %d", name, got)
		}
	}
	if strings.Contains(assets.tierRoutingScript, "window.WsModelPicker = WsModelPicker;") {
		t.Fatal("tierRoutingScript must not redefine WsModelPicker on lazy load")
	}
	picker := strings.Index(settings, "window.WsModelPicker = WsModelPicker;")
	combobox := strings.Index(settings, "var WsSettingsCombobox =")
	if picker < 0 || combobox < 0 || picker >= combobox {
		t.Fatalf("SettingsScript model picker must precede combobox consumer: picker=%d combobox=%d", picker, combobox)
	}
	pickerCSS := mustAsset(t, "dashboard-model-picker.css")
	frameCSS := string(assets.files[assets.data.FrameCSSFile].body)
	if strings.Count(frameCSS, pickerCSS) != 1 {
		t.Fatalf("FrameCSSFile model picker CSS count = %d, want 1", strings.Count(frameCSS, pickerCSS))
	}
}

// TestModelPickerSharedTranslationsInFrameAndInlineShell verifies the shared
// js.settings.combo.* labels used by the picker badges survive the framed and
// inline dashboard shell filtering in every language.
func TestModelPickerSharedTranslationsInFrameAndInlineShell(t *testing.T) {
	const prefixes = "js.settings.combo."
	a, err := buildDashboardAssets(wsdevassets.Embedded(), embeddedDashboardAsset)
	if err != nil {
		t.Fatal(err)
	}
	a.buildFrameFiles()
	for _, lang := range wsi18n.Languages() {
		inline := string(wsi18n.ScriptExceptKeeping(lang.Code, []string{"js.settings."}, companionShellSettingsKeepPrefixes))
		frame := a.files[a.data.FrameI18nFiles[lang.Code]].body
		for _, key := range []string{prefixes + "thinking", prefixes + "toggle", prefixes + "unavailable"} {
			want, ok := wsi18n.Lookup(lang.Code, key)
			if !ok || strings.TrimSpace(want) == "" {
				t.Errorf("%s: %s missing or empty", lang.Code, key)
				continue
			}
			for label, script := range map[string]string{"inline": inline, "frame": string(frame)} {
				if !strings.Contains(script, strconv.Quote(key)) || !strings.Contains(script, strconv.Quote(want)) {
					t.Errorf("%s: %s shell drops %s = %q", lang.Code, label, key, want)
				}
			}
		}
	}
}
