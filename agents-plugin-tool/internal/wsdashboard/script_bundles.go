package wsdashboard

import (
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// ScriptPart is one ordered source or synthetic fragment in a served classic
// script bundle. File is module-relative; synthetic wrappers and separators
// intentionally leave it empty.
type ScriptPart struct {
	File string
	Body string
}

const globalDockingModule = "global-docking-classic.mjs"

// Loaded by the docking adapter on first visible use, outside the classic bundle.
const tasksPanelModule = "tasks-panel.mjs"

var dashboardMentionScriptFiles = []string{"mention.js", "companion-remote-toggle.mjs", macWordNavModule, voiceChunkerModule, "capsules-helpers.js", "capsules-render.js", "capsules.js", "md-parser.js", "md-editor.js", "ws-input-helpers.js", "ws-input.js", bundleBadgeModule, tierPinsModule, modelPickerModule, sessionHireModelModule, cronCapsuleModelModule, routerStackModule, "dashboard-compact-composer.js"}
var dashboardOverviewLeadScriptFiles = []string{overviewAgentsModule, hudExecBadgesModule, execHudModelModule, hudCardModule}
var dashboardWebScriptFiles = []string{"webcard-native.js", "webcard.js"}
var dashboardCardsLeadScriptFiles = []string{cardScrollStoreModule, globalDockingModule, "gallery.js", "gal-rail-preview.js", "dashboard-weather-feed.js", "dashboard-shader-pack-feed.js", "gal-launch-weather.js", "gal-launch-helpers.js", "gal-launch.js"}
var dashboardTierRoutingScriptFiles = []string{bundleBadgeModule, tierPinsModule, "dashboard-settings-tiers-badges.js", "dashboard-settings-combobox.js", "dashboard-settings-tiers-model-reach.js", "dashboard-settings-tiers-model.js", "dashboard-settings-tiers-bundle-ops.js", "dashboard-settings-tiers-graph-layout.js", "dashboard-settings-tiers-graph.js", "dashboard-settings-tiers-bundle-matrix.js", "dashboard-settings-tiers-bundle-modal-controls.js", "dashboard-settings-tiers-bundle-modal-render.js", "dashboard-settings-tiers-bundle-modal.js", "dashboard-settings-tiers-tip.js", "dashboard-settings-tiers-drag.js", "dashboard-settings-tiers-inspector-helpers.js", "dashboard-settings-tiers-inspector.js", "dashboard-settings-tiers-state.js", "dashboard-settings-tiers-actions.js", "dashboard-settings-tiers.js"}
var dashboardSettingsScriptFiles = []string{"wb/layout-phase.js", "hold-confirm.js", httpAuthModalModule, httpAuthRequestsModelModule, "dashboard-settings-extras.js", workflowModeUIModule, bundleBadgeModule, tierPinsModule, modelPickerModule, "dashboard-settings-tiers-badges.js", "dashboard-settings-combobox.js", "dashboard-settings-tiers-model-reach.js", "dashboard-settings-tiers-model.js", "dashboard-settings-tiers-bundle-ops.js", "dashboard-settings-tiers-graph-layout.js", "dashboard-settings-tiers-graph.js", "dashboard-settings-tiers-bundle-matrix.js", "dashboard-settings-tiers-bundle-modal-controls.js", "dashboard-settings-tiers-bundle-modal-render.js", "dashboard-settings-tiers-bundle-modal.js", "dashboard-settings-tiers-tip.js", "dashboard-settings-tiers-drag.js", "dashboard-settings-tiers-inspector-helpers.js", "dashboard-settings-tiers-inspector.js", "dashboard-settings-tiers-state.js", "dashboard-settings-tiers-actions.js", "dashboard-settings-tiers.js", "dashboard-settings-preferences.js", "dashboard-desktop-caps.js", "dashboard-voice-native-duck.js", "dashboard-voice-native.js", "dashboard-settings-account-shared.js", harnessBinaryPickerModule, harnessInstallModule, "dashboard-settings-account-binary.js", "dashboard-settings-account-harness-render.js", "dashboard-settings-account-harness.js", "dashboard-settings-account-runtime.js", "dashboard-settings-account-pirpc-pty.js", "dashboard-settings-account-pirpc-picker.js", "dashboard-settings-account-pirpc-native.js", "dashboard-settings-account-pirpc.js", "dashboard-settings-account.js", "dashboard-settings-adapters.js", "dashboard-settings-voice-model.js", "dashboard-settings-voice-modal.js", "dashboard-settings-voice.js", "dashboard-settings-companion-agents.js", "dashboard-companion-scenes.js", "dashboard-settings-companion.js", "dashboard-vrm-discovery.js", "dashboard-settings-companion-packs.js", "dashboard-settings-companion-sources.js", "dashboard-settings-companion-soul.js", "dashboard-settings-companion-memory-queue.js", "dashboard-settings-extensions-state.js", "dashboard-settings-extensions-cards.js", "dashboard-settings-extensions.js", "dashboard-settings-about.js", "dashboard-settings-appearance-messenger.js", "dashboard-settings-weather.js", "dashboard-shader-pack-feed.js", "dashboard-settings-appearance-shader-dev.js", "dashboard-settings-appearance-controls.js", "dashboard-settings-appearance.js", "dashboard-numeric-input.js", "dashboard-compaction-widget.js", "dashboard-settings-rows-controls.js", "dashboard-settings-rows.js", "dashboard-settings-tier-matrix.js", "dashboard-settings-http-auth.js", "dashboard-settings-nav.js", "dashboard-settings-search.js", "dashboard-settings-sections.js", "dashboard-settings-render.js", "dashboard-settings.js"}
var dashboardShellScriptFiles = []string{"command-shortcut-classic.mjs", "shell.js"}

func dashboardJoinedScript(get func(string) string, generated map[string]string, names []string, sep string) string {
	var out strings.Builder
	for i, name := range names {
		if i > 0 {
			out.WriteString(sep)
		}
		if body, ok := generated[name]; ok {
			out.WriteString(body)
		} else {
			out.WriteString(get(name))
		}
	}
	return out.String()
}

// ScriptBundles returns the source fragments that are concatenated into the
// dashboard's classic script bundles. Generated modules are not included:
// their TypeScript sources are checked directly by the caller.
func ScriptBundles() (map[string][]ScriptPart, error) {
	bundles := make(map[string][]ScriptPart)
	add := func(name string, files []string, sep string) error {
		parts, err := dashboardScriptParts(files, sep)
		if err != nil {
			return fmt.Errorf("dashboard script bundle %s: %w", name, err)
		}
		bundles[name] = parts
		return nil
	}
	for name, files := range map[string][]string{
		"dashboard": dashboardScriptFiles,
		"rail":      railScriptFiles,
		"companion": companionScriptFiles,
		"tracker":   trackerScriptFiles,
		"usage":     usageScriptFiles,
		"cards":     cardsScriptFiles,
		"preview":   previewScriptFiles,
		"files":     filesScriptFiles,
	} {
		if err := add(name, files, ""); err != nil {
			return nil, err
		}
	}

	for name, spec := range map[string]struct {
		files []string
		sep   string
	}{
		"mention":    {dashboardMentionScriptFiles, "\n"},
		"web":        {dashboardWebScriptFiles, "\n;\n"},
		"cards-lead": {dashboardCardsLeadScriptFiles, "\n;\n"},
	} {
		if err := add(name, spec.files, spec.sep); err != nil {
			return nil, err
		}
	}
	overviewLead, err := dashboardScriptParts(dashboardOverviewLeadScriptFiles, "\n;\n")
	if err != nil {
		return nil, err
	}
	overviewFrags, err := dashboardScriptParts(overviewScriptFiles, "")
	if err != nil {
		return nil, err
	}
	bundles["overview"] = append(append(append([]ScriptPart(nil), overviewLead...), ScriptPart{Body: "\n;\n"}), overviewFrags...)
	lead, err := dashboardScriptParts(dashboardCardsLeadScriptFiles, "\n;\n")
	if err != nil {
		return nil, err
	}
	frags, err := dashboardScriptParts(cardsScriptFiles, "")
	if err != nil {
		return nil, err
	}
	bundles["cards"] = append(append(append([]ScriptPart(nil), lead...), ScriptPart{Body: "\n;\n"}), frags...)

	whiteboardBundles, err := wswhiteboard.ScriptBundles()
	if err != nil {
		return nil, err
	}
	formParts := convertWhiteboardParts(whiteboardBundles["form"])
	viewerParts := convertWhiteboardParts(whiteboardBundles["viewer"])
	bundles["whiteboard-form"] = formParts
	assets, err := loadDashboardAssets()
	if err != nil {
		return nil, err
	}
	// Source-map aliases used by serving code are intentionally unchanged.
	// Rehydrate frame fragments from spans over the retained body (parts are
	// dropped); wb spans are re-qualified below, virtual assets expand here.
	frameSource := assets.frameInspectionParts()
	var frame []ScriptPart
	replacements := map[string][]ScriptPart{
		"answers.js": convertWhiteboardParts(whiteboardBundles["answers"]),
		"preview.js": bundles["preview"],
		"rail.js":    bundles["rail"],
	}
	shellParts, shellErr := dashboardScriptParts(dashboardShellScriptFiles, "\n;\n")
	if shellErr != nil {
		return nil, shellErr
	}
	replacements["shell.js"] = shellParts
	for _, part := range frameSource {
		if part.wb && part.file != "" {
			part.file = "wb/" + strings.TrimPrefix(part.file, "wb/")
		}
		if replacement, ok := replacements[part.file]; ok {
			frame = append(frame, replacement...)
			continue
		}
		if part.file == "mermaid-init.js" || part.file == "math-init.js" {
			part.file = "wb/" + part.file
		}
		converted, convertErr := addDashboardParts([]scriptPart{part})
		if convertErr != nil {
			return nil, convertErr
		}
		frame = append(frame, converted...)
	}
	bundles["frame"] = frame
	bundles["frame-web"], err = dashboardScriptParts(dashboardWebScriptFiles, "\n;\n")
	if err != nil {
		return nil, err
	}
	for name, spec := range map[string]struct {
		files []string
		sep   string
	}{
		"tier-routing": {dashboardTierRoutingScriptFiles, "\n;\n"},
		"settings":     {dashboardSettingsScriptFiles, "\n;\n"},
		"shell":        {dashboardShellScriptFiles, "\n;\n"},
	} {
		if err := add(name, spec.files, spec.sep); err != nil {
			return nil, err
		}
	}
	companionPage, err := dashboardScriptParts(companionScriptFiles, "")
	if err != nil {
		return nil, err
	}
	bundles["companion-page"] = append([]ScriptPart{{Body: "\n;\n"}}, companionPage...)
	studio, err := dashboardScriptParts(companionRigStudioScriptFiles, "\n;\n")
	if err != nil {
		return nil, err
	}
	viewerParts = convertWhiteboardParts(whiteboardBundles["viewer"])
	bundles["companion-rig-studio"] = append(append(append([]ScriptPart(nil), viewerParts...), ScriptPart{Body: "\n;\n"}), studio...)
	return bundles, nil
}

func dashboardCompanionPageScript(get func(string) string, launcher string) string {
	return launcher + "\n;\n" + dashboardJoinedScript(get, nil, companionScriptFiles, "")
}

func convertWhiteboardParts(in []wswhiteboard.ScriptPart) []ScriptPart {
	out := make([]ScriptPart, len(in))
	for i, part := range in {
		out[i] = ScriptPart{File: part.File, Body: part.Body}
	}
	return out
}

func dashboardScriptParts(names []string, sep string) ([]ScriptPart, error) {
	parts := make([]ScriptPart, 0, len(names)*2)
	for i, name := range names {
		if i > 0 && sep != "" {
			parts = append(parts, ScriptPart{Body: sep})
		}
		if strings.HasSuffix(name, ".mjs") {
			continue
		}
		var body []byte
		var err error
		if name == "wb/layout-phase.js" {
			body, err = wswhiteboard.LayoutPhaseScriptFor(wsdevassets.Embedded())
		} else if name == "wb/residency-ledger.js" {
			body, err = wswhiteboard.ResidencyLedgerScriptFor(wsdevassets.Embedded())
		} else if name == "wb/activity-lease.js" {
			body, err = wswhiteboard.ActivityLeaseScriptFor(wsdevassets.Embedded())
		} else {
			body, err = embeddedDashboardAsset(name)
		}
		if err != nil {
			return nil, err
		}
		if len(body) == 0 {
			continue
		}
		parts = append(parts, ScriptPart{File: dashboardManifestPath(name), Body: string(body)})
	}
	return parts, nil
}

func dashboardManifestPath(name string) string {
	if strings.HasPrefix(name, "wb/") {
		return "internal/wswhiteboard/assets/" + strings.TrimPrefix(name, "wb/")
	}
	return "internal/wsdashboard/assets/" + name
}

func addDashboardParts(in []scriptPart) ([]ScriptPart, error) {
	out := make([]ScriptPart, 0, len(in))
	for _, part := range in {
		if part.generated || (part.file != "" && strings.HasSuffix(part.file, ".mjs")) {
			continue
		}
		file := ""
		if part.file != "" {
			file = dashboardManifestPath(part.file)
		}
		out = append(out, ScriptPart{File: file, Body: part.content})
	}
	return out, nil
}
