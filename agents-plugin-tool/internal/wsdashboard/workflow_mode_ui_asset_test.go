package wsdashboard

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// TestWorkflowModeUIModuleDevRoot verifies dev-root asset lookup via
// generatedAssetFrom and readWithWordNav for workflow-mode-ui-classic.mjs:
// missing optional builds degrade cleanly without reaching static asset
// readers, and rebuilt modules on disk become immediately visible.
func TestWorkflowModeUIModuleDevRoot(t *testing.T) {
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

	_, missingErr := generatedAssetFrom(root, workflowModeUIModule)
	assertMissingGeneratedModule(t, workflowModeUIModule, missingErr)

	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })

	var seen []string
	read := func(name string) ([]byte, error) {
		return readWithWordNav(func(name string) ([]byte, error) {
			seen = append(seen, name)
			return nil, fs.ErrNotExist
		})(name)
	}

	got, readErr := read(workflowModeUIModule)
	assertMissingOptionalModuleRead(t, workflowModeUIModule, got, readErr)
	if len(seen) != 0 {
		t.Fatalf("%s reached wrapped static reader when missing: %v", workflowModeUIModule, seen)
	}

	const v1 = "var WsWorkflowModeUI = (() => ({ v: 1 }))();\nif (typeof window !== \"undefined\") window.WsWorkflowModeUI = WsWorkflowModeUI;\n"
	if err := writeLiveAsset(t, filepath.Join(gen, workflowModeUIModule), []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	if raw, err := generatedAssetFrom(root, workflowModeUIModule); err != nil || string(raw) != v1 {
		t.Fatalf("generatedAssetFrom(root, %s) = %q, %v; want %q", workflowModeUIModule, raw, err, v1)
	}
	if raw, err := read(workflowModeUIModule); err != nil || string(raw) != v1 {
		t.Fatalf("readWithWordNav(%s) = %q, %v; want %q", workflowModeUIModule, raw, err, v1)
	}
	if len(seen) != 0 {
		t.Fatalf("%s reached wrapped static reader when present: %v", workflowModeUIModule, seen)
	}
}

// TestWorkflowModeUIScriptOrderAndBundleMembership verifies workflow-mode-ui-classic.mjs
// is ordered ahead of onboarding in dashboardScriptFiles and ahead of settings
// and tier consumers in dashboardSettingsScriptFiles, omitted from the lazy
// tierRoutingScript bundle (since Hub already hosts it), and optionally
// readable via embeddedDashboardAsset.
func TestWorkflowModeUIScriptOrderAndBundleMembership(t *testing.T) {
	if workflowModeUIModule != "workflow-mode-ui-classic.mjs" {
		t.Fatalf("workflowModeUIModule = %q, want workflow-mode-ui-classic.mjs", workflowModeUIModule)
	}

	uiDashIdx := slices.Index(dashboardScriptFiles, workflowModeUIModule)
	onboardTiersIdx := slices.Index(dashboardScriptFiles, "dashboard-onboarding-tiers.js")
	onboardIdx := slices.Index(dashboardScriptFiles, "dashboard-onboarding.js")
	if uiDashIdx < 0 || onboardTiersIdx < 0 || onboardIdx < 0 || uiDashIdx >= onboardTiersIdx || uiDashIdx >= onboardIdx {
		t.Fatalf("dashboardScriptFiles order invalid: ui=%d onboarding-tiers=%d onboarding=%d", uiDashIdx, onboardTiersIdx, onboardIdx)
	}

	uiSettingsIdx := slices.Index(dashboardSettingsScriptFiles, workflowModeUIModule)
	tierPinsIdx := slices.Index(dashboardSettingsScriptFiles, tierPinsModule)
	settingsIdx := slices.Index(dashboardSettingsScriptFiles, "dashboard-settings.js")
	if uiSettingsIdx < 0 || tierPinsIdx < 0 || settingsIdx < 0 || uiSettingsIdx >= tierPinsIdx || uiSettingsIdx >= settingsIdx {
		t.Fatalf("dashboardSettingsScriptFiles order invalid: ui=%d tierPins=%d settings=%d", uiSettingsIdx, tierPinsIdx, settingsIdx)
	}

	if slices.Index(dashboardTierRoutingScriptFiles, workflowModeUIModule) >= 0 {
		t.Fatal("dashboardTierRoutingScriptFiles must not duplicate workflow-mode-ui-classic.mjs on lazy load")
	}

	if _, err := embeddedDashboardAsset(workflowModeUIModule); err != nil {
		t.Fatalf("embeddedDashboardAsset(%s) = %v", workflowModeUIModule, err)
	}

	// Verify source assembly succeeds via embedded reader even when the optional
	// generated module is absent or present.
	a, err := buildDashboardAssets(wsdevassets.Embedded(), embeddedDashboardAsset)
	if err != nil {
		t.Fatalf("buildDashboardAssets: %v", err)
	}
	if strings.Contains(a.tierRoutingScript, "window.WsWorkflowModeUI = WsWorkflowModeUI;") {
		t.Fatal("tierRoutingScript must not redefine window.WsWorkflowModeUI on lazy load")
	}
}

// TestWorkflowModeUIShipsAheadOfConsumers checks the built classic global and
// concrete served bundles: defined once ahead of onboarding in InlineScript and
// FrameScriptFile, defined once ahead of Settings/Tier consumers in
// SettingsScript and SettingsScriptFile, and absent from tierRoutingScript.
func TestWorkflowModeUIShipsAheadOfConsumers(t *testing.T) {
	wsdevassets.Revert()
	raw, err := generatedAssetFrom(nil, workflowModeUIModule)
	if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run; node frontend/build.mjs emits " + workflowModeUIModule)
	}
	if err != nil {
		t.Fatalf("build the frontend before building the daemon: %v", err)
	}
	if !bytes.Contains(raw, []byte("WsWorkflowModeUI =")) || !bytes.Contains(raw, []byte("window.WsWorkflowModeUI = WsWorkflowModeUI;")) {
		t.Fatalf("%s missing classic global export WsWorkflowModeUI", workflowModeUIModule)
	}

	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	assets.buildFrameFiles()

	inline := string(assets.data.InlineScript)
	defInline := strings.Index(inline, "window.WsWorkflowModeUI = WsWorkflowModeUI;")
	onboardInline := strings.Index(inline, "var CHAPTERS = [")
	if defInline < 0 || onboardInline < 0 || defInline >= onboardInline {
		t.Fatalf("InlineScript order invalid: define=%d onboarding=%d", defInline, onboardInline)
	}

	settings := string(assets.data.SettingsScript)
	defSettings := strings.Index(settings, "window.WsWorkflowModeUI = WsWorkflowModeUI;")
	tiersSettings := strings.Index(settings, "window.WsTierModel =")
	if defSettings < 0 || tiersSettings < 0 || defSettings >= tiersSettings {
		t.Fatalf("SettingsScript order invalid: define=%d tiers=%d", defSettings, tiersSettings)
	}

	for name, bundle := range map[string]string{
		"InlineScript":       inline,
		"ScriptFile":         string(assets.files[assets.data.ScriptFile].body),
		"SettingsScript":     settings,
		"SettingsScriptFile": string(assets.files[assets.data.SettingsScriptFile].body),
	} {
		if got := strings.Count(bundle, "window.WsWorkflowModeUI = WsWorkflowModeUI;"); got != 1 {
			t.Fatalf("%s must define window.WsWorkflowModeUI exactly once, got %d", name, got)
		}
	}

	if strings.Contains(assets.tierRoutingScript, "window.WsWorkflowModeUI = WsWorkflowModeUI;") {
		t.Fatal("tierRoutingScript must not redefine WsWorkflowModeUI on lazy load")
	}
}
