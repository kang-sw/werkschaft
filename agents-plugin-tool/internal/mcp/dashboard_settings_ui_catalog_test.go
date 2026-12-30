package mcp

import (
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wspackage"
)

func TestDashboardSettingsUICatalog(t *testing.T) {
	t.Setenv(wspackage.EnvDevCheckout, "")
	raw, err := os.ReadFile("../wsdashboard/assets/dashboard-settings-catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var ui []struct {
		Key, Section, Control, Label, Description, Surface, Subgroup string
		Selectors                                                    []string
	}
	if err := json.Unmarshal(raw, &ui); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(ui))
	for _, row := range ui {
		if row.Section == "profiles" {
			t.Errorf("%s: retired profiles section", row.Key)
		}
		if row.Subgroup != "" && !regexp.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`).MatchString(row.Subgroup) {
			t.Errorf("%s: malformed subgroup %q", row.Key, row.Subgroup)
		}
		if strings.HasPrefix(row.Key, "dashboard.voice_") && row.Surface != "voice" {
			t.Errorf("%s: expected voice surface", row.Key)
		}
		if row.Key == "dashboard.extension_sources" && row.Surface != "extensions" {
			t.Error("extension_sources must use extensions surface")
		}
		if row.Key == "dashboard.lang_seeded" && (row.Section != "dashboard" || row.Subgroup != "dash-notify" || row.Surface != "") {
			t.Error("lang_seeded must remain visible in dash-notify")
		}
		if row.Key == "dashboard.ext_mail_archive_db_path" && (row.Section != "dashboard" || row.Control != "text" || row.Surface != "" || len(row.Selectors) != 0) {
			t.Errorf("ext_mail_archive_db_path must be a plain dashboard text row: %+v", row)
		}
		if row.Key == "compaction.native_fallback_percent" && row.Section != "compaction" {
			t.Error("native fallback must remain in compaction")
		}

		if row.Key == wsconfig.ItemFSReadConfinement && (row.Section != "execution" || row.Control != "choice" || row.Surface != "hidden" || len(row.Selectors) != 0) {
			t.Errorf("%s: expected hidden execution choice without selectors: %+v", row.Key, row)
		}

		if row.Key == wsconfig.ItemFSPipeEnabled && (row.Section != "execution" || row.Control != "toggle" || row.Surface != "hidden" || len(row.Selectors) != 0) {
			t.Errorf("%s: expected hidden execution toggle without selectors: %+v", row.Key, row)
		}

		keys = append(keys, row.Key)
		if row.Surface != "" && !validCatalogSurface(row.Surface) {
			t.Errorf("%s: surface %q is not one of %v", row.Key, row.Surface, catalogSurfaces)
		}
		if row.Label == row.Description || !strings.HasPrefix(row.Label, "js.settings.key.") ||
			!strings.HasPrefix(row.Description, "js.settings.key.") {
			t.Errorf("%s: label and description require distinct settings translation IDs", row.Key)
		}
	}
	for _, name := range []string{"ws", "wsflow"} {
		t.Run(name, func(t *testing.T) {
			catalog, err := DashboardConfigCatalog(name)
			if err != nil {
				t.Fatal(err)
			}
			if err := catalog.Compare(keys); err != nil {
				t.Fatal(err)
			}
			for _, broken := range [][]string{keys[1:], append(slices.Clone(keys), keys[0]), append(slices.Clone(keys), "unknown.setting")} {
				if err := catalog.Compare(broken); err == nil {
					t.Error("accepted changed UI keys")
				}
			}

			// workflow.prefer_subagent resolves through every scope, so its row
			// is editable at session, project, and repo scope, while a truly
			// global-only key (bootstrap_alarm) stays restricted there.
			for _, scope := range []wsconfig.Scope{wsconfig.ScopeSession, wsconfig.ScopeProject, wsconfig.ScopeRepo} {
				scoped := map[string]wsconfigservice.Entry{}
				for _, entry := range catalog.Entries(scope, wsconfigservice.Layers{}) {
					scoped[entry.Key] = entry
				}
				if entry, ok := scoped[wsconfig.ItemWorkflowPreferSubagent]; !ok || !entry.Editable || entry.DisabledReason != "" {
					t.Errorf("%s at %s scope = %+v, want editable", wsconfig.ItemWorkflowPreferSubagent, scope, entry)
				}
				if entry, ok := scoped[wsconfig.ItemBootstrapAlarm]; !ok || entry.Editable || entry.DisabledReason != "global_only" {
					t.Errorf("%s at %s scope = %+v, want global_only", wsconfig.ItemBootstrapAlarm, scope, entry)
				}
			}

			projection := catalog.Entries(wsconfig.ScopeGlobal, wsconfigservice.Layers{})
			entries := make(map[string]wsconfigservice.Entry)
			for _, entry := range projection {
				entries[wsconfigservice.FamilyKey(entry.Key)] = entry
			}
			for _, row := range ui {
				entry, ok := entries[row.Key]
				if !ok {
					if row.Key == wsconfig.HarnessInstructionsPrefix+"*" {
						if row.Control != "harness_instructions" || row.Section != "prompts" || len(row.Selectors) != 0 {
							t.Errorf("unexpected harness instructions row: %+v", row)
						}
						continue
					}
					if !slices.Contains([]string{"agent.profile.*", "worktree.profile.*"}, row.Key) || row.Control != "profile" ||
						row.Section != map[string]string{"worktree.profile.*": "execution", "agent.profile.*": "agents"}[row.Key] || len(row.Selectors) != 0 {
						t.Errorf("unexpected unprojected row: %+v", row)
					}
					continue
				}
				if len(entry.Selectors) != len(row.Selectors) {
					t.Errorf("%s: UI selectors %v, daemon selectors %v", row.Key, row.Selectors, entry.Selectors)
				}
				for _, selector := range row.Selectors {
					if _, ok := entry.Selectors[selector]; !ok {
						t.Errorf("%s: selector %s unavailable", row.Key, selector)
					}
				}
				switch entry.Type {
				case "boolean", "integer", "enum", "tier":
					want := map[string]string{"boolean": "toggle", "integer": "number", "enum": "choice", "tier": "tier"}[entry.Type]
					if row.Control != want {
						t.Errorf("%s: UI control %q for daemon type %s, want %s", row.Key, row.Control, entry.Type, want)
					}
				}
				if row.Key == "agent.werk_endpoints" && (row.Section != "account" || row.Control != "werk_endpoints") {
					t.Errorf("%s: want the structured Account editor, got %s / %s", row.Key, row.Section, row.Control)
				}
				if row.Key == "dashboard.companion_messenger_theme" || wsdashboard.IsWeatherConfigKey(row.Key) {
					if row.Section != "appearance" {
						t.Errorf("%s: expected appearance section", row.Key)
					}
				} else if strings.HasPrefix(row.Key, "dashboard.companion_") {
					if row.Section != "companion" {
						t.Errorf("%s: companion section = %s", row.Key, row.Section)
					}
				} else if prefix, _, _ := strings.Cut(row.Key, "."); slices.Contains([]string{"claude", "agy", "dashboard", "pi"}, prefix) && row.Section != prefix {
					t.Errorf("%s: adapter section = %s", row.Key, row.Section)
				}
			}
		})
	}
}

// The tier routing page holds, in order, the Tier Routing graph editor
// (agent.tier_routing) first, then the active tier-routing knob rows (expose,
// guidance), while unimplemented (dynamic, dynamic classifier) and deprecated
// (aliases) rows stay cataloged with non-panel surfaces.
func TestDashboardSettingsUICatalogTierRoutingSection(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile("../wsdashboard/assets/dashboard-settings-catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var ui []struct{ Key, Section, Control, Surface string }
	if err := json.Unmarshal(raw, &ui); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, row := range ui {
		if row.Section == "tier_routing" {
			got = append(got, row.Key+"/"+row.Control+"/"+row.Surface)
		}
	}
	want := []string{
		wsconfig.ItemAgentTierRouting + "/tier_routing/",
		wsconfig.ItemAgentTierRoutingBadges + "/text/tier_routing",
		wsconfig.ItemAgentTierRoutingTierBadges + "/text/tier_routing",
		wsconfig.ItemAgentTierRoutingExpose + "/toggle/",
		wsconfig.ItemAgentTierRoutingGuidance + "/textarea/",
		wsconfig.ItemAgentRejectBareSpawnTier + "/toggle/",
		wsconfig.ItemAgentTierRoutingDynamic + "/toggle/unimplemented",
		wsconfig.ItemAgentTierRoutingDynamicClassifier + "/text/deprecated",
		wsconfig.ItemAgentTierAliases + "/text/deprecated",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("tier_routing rows = %v, want %v", got, want)
	}
	// The daemon still declares the deprecated key (old config.tune writes and
	// alias resolution keep working), and the expose toggle's default is off.
	catalog, err := DashboardConfigCatalog("ws")
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string]wsconfigservice.Entry{}
	for _, entry := range catalog.Entries(wsconfig.ScopeGlobal, wsconfigservice.Layers{}) {
		entries[entry.Key] = entry
	}
	if _, ok := entries[wsconfig.ItemAgentTierAliases]; !ok {
		t.Fatalf("%s left the daemon catalog", wsconfig.ItemAgentTierAliases)
	}
	expose, ok := entries[wsconfig.ItemAgentTierRoutingExpose]
	if !ok || expose.Default != "off" || !slices.Equal(expose.Enum, []string{"on", "off"}) {
		t.Fatalf("%s entry = %+v, want default off and the on/off domain", wsconfig.ItemAgentTierRoutingExpose, expose)
	}
	if guidance, ok := entries[wsconfig.ItemAgentTierRoutingGuidance]; !ok || len(guidance.Enum) != 0 {
		t.Fatalf("%s entry = %+v, want free-form text", wsconfig.ItemAgentTierRoutingGuidance, guidance)
	}
	if dynamic, ok := entries[wsconfig.ItemAgentTierRoutingDynamic]; !ok || dynamic.Default != false || dynamic.Type != "boolean" {
		t.Fatalf("%s entry = %+v, want default false boolean", wsconfig.ItemAgentTierRoutingDynamic, dynamic)
	}
	if classifier, ok := entries[wsconfig.ItemAgentTierRoutingDynamicClassifier]; !ok || len(classifier.Enum) != 0 {
		t.Fatalf("%s entry = %+v, want free-form text", wsconfig.ItemAgentTierRoutingDynamicClassifier, classifier)
	}
}

// catalogSurfaces lists the values a catalog row's optional surface field may
// take. An absent surface means the settings panel.
var catalogSurfaces = []string{"deprecated", "unimplemented", "voice", "extensions", "tier_routing", "hidden"}

func validCatalogSurface(surface string) bool { return slices.Contains(catalogSurfaces, surface) }

func TestDashboardSettingsUICatalogSurface(t *testing.T) {
	t.Parallel()

	if !validCatalogSurface("deprecated") || !validCatalogSurface("unimplemented") || !validCatalogSurface("hidden") || validCatalogSurface("companion-modal") || validCatalogSurface("") || validCatalogSurface("panel") || validCatalogSurface("Deprecated") {
		t.Fatal("surface validation must accept only catalogSurfaces")
	}
	raw, err := os.ReadFile("../wsdashboard/assets/dashboard-settings-catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var ui []struct{ Key, Section, Surface, Subgroup string }
	if err := json.Unmarshal(raw, &ui); err != nil {
		t.Fatal(err)
	}
	deprecatedKeys := []string{
		"workflow.profile",
		wsconfig.ItemAgentTierAliases,
		wsconfig.ItemAgentUserMessagePreRouter,
		// agent.tiny and the dynamic classifier are deprecated in favor of
		// the decision role in agent.tier_routing; their registry and
		// dashboard catalog rows stay for legacy direct access.
		wsconfig.ItemAgentTierRoutingDynamicClassifier,
		wsconfig.ItemAgentTiny,
		"dashboard.companion_mode",
		// The three-state companion_level replaced the binary toggle.
		"dashboard.companion_enabled",
		"dashboard.companion_preset",
		"dashboard.companion_outfit",
		"dashboard.companion_hair",
		"dashboard.companion_eyes",
		"dashboard.companion_attachments",
		"dashboard.companion_palette",
		// compaction.summary_mode is deprecated: compaction always uses the pooled summarizer.
		wsconfig.ItemCompactionSummaryMode,
		// git.merge's size guard is byte-based; the line keys stay declared.
		wsconfig.ItemGitMergeSizeSoftLines,
		wsconfig.ItemGitMergeSizeHardLines,
	}
	unimplementedKeys := []string{
		wsconfig.ItemAgentTierRoutingDynamic,
	}
	var panelCompanion []string
	for _, row := range ui {
		if slices.Contains([]string{wsconfig.ItemFSReadConfinement, wsconfig.ItemFSPipeEnabled}, row.Key) {
			if row.Surface != "hidden" {
				t.Errorf("%s: expected hidden surface, got %q", row.Key, row.Surface)
			}
		} else if row.Surface == "hidden" {
			t.Errorf("%s: unexpected hidden surface", row.Key)
		} else if slices.Contains(deprecatedKeys, row.Key) {
			if row.Surface != "deprecated" {
				t.Errorf("%s is deprecated and must be hidden from the panel, surface %q", row.Key, row.Surface)
			}
		} else if row.Surface == "deprecated" {
			t.Errorf("%s: unexpected deprecated surface", row.Key)
		} else if slices.Contains(unimplementedKeys, row.Key) {
			if row.Surface != "unimplemented" {
				t.Errorf("%s is unimplemented and must be hidden from the panel, surface %q", row.Key, row.Surface)
			}
		} else if row.Surface == "unimplemented" {
			t.Errorf("%s: unexpected unimplemented surface", row.Key)
		} else if row.Key == "dashboard.companion_messenger_theme" || wsdashboard.IsWeatherConfigKey(row.Key) {
			if row.Section != "appearance" || row.Surface != "" {
				t.Errorf("%s: expected Appearance panel", row.Key)
			}
		} else if strings.HasPrefix(row.Key, "dashboard.companion_") {
			if row.Surface != "" {
				t.Errorf("%s: companion settings must render on the settings panel, surface %q", row.Key, row.Surface)
			}
			if row.Section != "companion" {
				t.Errorf("%s: companion row left the companion section: %s", row.Key, row.Section)
			}
			panelCompanion = append(panelCompanion, row.Key)
		}
	}
	want := []string{
		"dashboard.companion_agent_cooldown_seconds", "dashboard.companion_agent_hourly_cap",
		"dashboard.companion_body_tier", "dashboard.companion_director", "dashboard.companion_level",
		"dashboard.companion_pack", "dashboard.companion_soul", "dashboard.companion_soul_dir",
		"dashboard.companion_sources", "dashboard.companion_stage_scene", "dashboard.companion_stage_scene_quality", "dashboard.companion_stage_scene_tod", "dashboard.companion_stage_scene_view", "dashboard.companion_window_mode", "dashboard.companion_work_binding", "dashboard.companion_work_tier",
	}
	slices.Sort(panelCompanion)
	if !slices.Equal(panelCompanion, want) {
		t.Fatalf("panel companion rows = %v, want %v", panelCompanion, want)
	}
	rows := map[string]struct{ Surface string }{}
	for _, row := range ui {
		rows[row.Key] = struct{ Surface string }{Surface: row.Surface}
	}
	for _, key := range []string{wsconfig.ItemFSReadConfinement, wsconfig.ItemFSPipeEnabled} {
		if row, ok := rows[key]; !ok || row.Surface != "hidden" {
			t.Fatalf("%s catalog row = %+v, want hidden surface", key, row)
		}
	}
	if row, ok := rows[wsconfig.ItemAgentUserMessagePreRouter]; !ok || row.Surface != "deprecated" {
		t.Fatalf("%s catalog row = %+v, want deprecated surface", wsconfig.ItemAgentUserMessagePreRouter, row)
	}
	for _, key := range []string{wsconfig.ItemAgentTiny, wsconfig.ItemAgentTierRoutingDynamicClassifier} {
		if row, ok := rows[key]; !ok || row.Surface != "deprecated" {
			t.Fatalf("%s catalog row = %+v, want deprecated surface", key, row)
		}
	}
	// These keys are live on the settings panel: an absent surface means
	// the panel (not unimplemented/deprecated), matching their live knobs.
	for _, key := range []string{wsconfig.ItemWorkflowMode, wsconfig.ItemPrepareMode, wsconfig.ItemPrepareTimeoutSec} {
		if row, ok := rows[key]; !ok || row.Surface != "" {
			t.Fatalf("%s catalog row = %+v, want panel surface (\"\")", key, row)
		}
	}
}

func TestUnimplementedConfigKeysHiddenFromDiscoveryButWritable(t *testing.T) {
	t.Parallel()
	if !(configKeyEntry{Unimplemented: true}).HiddenFromDiscovery() {
		t.Fatal("Unimplemented: true must imply HiddenFromDiscovery()")
	}
	hiddenKeys := []string{
		wsconfig.ItemAgentTierRoutingDynamic, wsconfig.ItemAgentTierRoutingDynamicClassifier,
	}
	for _, key := range hiddenKeys {
		entry := registryEntryByKey(key)
		if !entry.Unimplemented || !entry.HideFromDiscovery || !entry.HiddenFromDiscovery() {
			t.Fatalf("%s registry flags = (Unimplemented=%t, HideFromDiscovery=%t), want both true", key, entry.Unimplemented, entry.HideFromDiscovery)
		}
	}
	s, _, lead := newParallelManifestServer(t)

	assertHidden := func(id int) {
		t.Helper()
		for i, args := range []map[string]any{nil, {"format": "json"}} {
			resp := keyedCall(t, s, id+i, lead, "config.list", args)
			if toolIsError(t, resp) {
				t.Fatal(toolText(t, resp))
			}
			out := toolText(t, resp)
			for _, key := range hiddenKeys {
				if strings.Contains(out, key) {
					t.Fatalf("config.list exposed unimplemented key %s:\n%s", key, out)
				}
			}
		}
	}

	assertHidden(941000)

	// Direct config.tune writes and config.get reads remain allowed for dev/dogfood testing.
	if resp := keyedCall(t, s, 941010, lead, "config.tune", map[string]any{
		"key": wsconfig.ItemAgentTierRoutingDynamic, "value": "true",
	}); toolIsError(t, resp) {
		t.Fatalf("config.tune dynamic: %s", toolText(t, resp))
	}
	if resp := keyedCall(t, s, 941011, lead, "config.tune", map[string]any{
		"key": wsconfig.ItemAgentTierRoutingDynamicClassifier, "value": "codex.small",
	}); toolIsError(t, resp) {
		t.Fatalf("config.tune classifier: %s", toolText(t, resp))
	}
	if got := configGetJSON(t, s, 941012, map[string]any{"session_key": lead, "key": wsconfig.ItemAgentTierRoutingDynamic}); got.Value != "true" {
		t.Fatalf("config.get dynamic = %+v, want true", got)
	}
	if got := configGetJSON(t, s, 941013, map[string]any{"session_key": lead, "key": wsconfig.ItemAgentTierRoutingDynamicClassifier}); got.Value != "codex.small" {
		t.Fatalf("config.get classifier = %+v, want codex.small", got)
	}
	prepare := []struct{ key, value, builtin string }{
		{wsconfig.ItemPrepareMode, "shadow", "off"},
		{wsconfig.ItemPrepareTimeoutSec, "240", "180"},
	}
	for i, tc := range prepare {
		if resp := keyedCall(t, s, 941014+2*i, lead, "config.tune", map[string]any{"key": tc.key, "value": tc.value}); toolIsError(t, resp) {
			t.Fatalf("config.tune %s: %s", tc.key, toolText(t, resp))
		}
		if got := configGetJSON(t, s, 941015+2*i, map[string]any{"session_key": lead, "key": tc.key}); got.Value != tc.value {
			t.Fatalf("config.get %s = %+v, want %v", tc.key, got, tc.value)
		}
	}

	// Stored values remain hidden from config.list discovery.
	assertHidden(941020)

	// Reset restores defaults.
	if resp := keyedCall(t, s, 941030, lead, "config.tune", map[string]any{
		"key": wsconfig.ItemAgentTierRoutingDynamic, "reset": true,
	}); toolIsError(t, resp) {
		t.Fatalf("reset dynamic: %s", toolText(t, resp))
	}
	if got := configGetJSON(t, s, 941031, map[string]any{"session_key": lead, "key": wsconfig.ItemAgentTierRoutingDynamic}); got.Value != "false" {
		t.Fatalf("config.get dynamic after reset = %+v, want false", got)
	}
	for i, tc := range prepare {
		if resp := keyedCall(t, s, 941032+2*i, lead, "config.tune", map[string]any{"key": tc.key, "reset": true}); toolIsError(t, resp) {
			t.Fatalf("reset %s: %s", tc.key, toolText(t, resp))
		}
		if got := configGetJSON(t, s, 941033+2*i, map[string]any{"session_key": lead, "key": tc.key}); got.Value != tc.builtin {
			t.Fatalf("config.get %s after reset = %+v, want %v", tc.key, got, tc.builtin)
		}
	}
}

// TestDeprecatedTinyHiddenFromDiscoveryButWritable pins contract (6187):
// agent.tiny and agent.tier_routing_dynamic_classifier stay registered for
// legacy direct config.tune/config.get (with their validators), carry
// deprecated descriptions and HideFromDiscovery, and are absent from
// config.list discovery (view and tuning knobs) in both formats. The
// classifier keeps its Unimplemented reservation flag; tiny does not gain it.
func TestDeprecatedTinyHiddenFromDiscoveryButWritable(t *testing.T) {
	t.Parallel()

	deprecated := []string{wsconfig.ItemAgentTiny, wsconfig.ItemAgentTierRoutingDynamicClassifier}
	for _, key := range deprecated {
		entry := registryEntryByKey(key)
		if entry.Key == "" {
			t.Fatalf("%s left the registry", key)
		}
		if !entry.HideFromDiscovery || !entry.HiddenFromDiscovery() {
			t.Fatalf("%s registry flags = (HideFromDiscovery=%t), want hidden from discovery", key, entry.HideFromDiscovery)
		}
		if len(entry.ValueFields) == 0 || !strings.HasPrefix(entry.ValueFields[0].Description, "Deprecated;") {
			t.Fatalf("%s value description = %+v, want Deprecated-prefixed", key, entry.ValueFields)
		}
	}
	if entry := registryEntryByKey(wsconfig.ItemAgentTierRoutingDynamicClassifier); !entry.Unimplemented {
		t.Fatal("dynamic classifier must keep its Unimplemented reservation flag")
	}
	if entry := registryEntryByKey(wsconfig.ItemAgentTiny); entry.Unimplemented {
		t.Fatal("agent.tiny is a deprecated-but-implemented legacy key, must not be Unimplemented")
	}

	s, _, lead := newParallelManifestServer(t)

	assertHidden := func(id int) {
		t.Helper()
		for i, args := range []map[string]any{nil, {"format": "json"}} {
			resp := keyedCall(t, s, id+i, lead, "config.list", args)
			if toolIsError(t, resp) {
				t.Fatal(toolText(t, resp))
			}
			out := toolText(t, resp)
			// Positive sentinel: a visible key proves the listing rendered
			// before asserting the deprecated keys are absent from it.
			if !strings.Contains(out, "workflow.lang") {
				t.Fatalf("config.list sentinel workflow.lang missing; listing did not render:\n%s", out)
			}
			for _, key := range deprecated {
				if strings.Contains(out, key) {
					t.Fatalf("config.list exposed deprecated key %s:\n%s", key, out)
				}
			}
		}
	}
	assertHidden(942000)

	// Legacy direct writes/reads still work, with unchanged validation.
	const tinyValue = `{"harness":"codex","model":"gpt-5.6-luna","effort":"low"}`
	if resp := keyedCall(t, s, 942010, lead, "config.tune", map[string]any{
		"key": wsconfig.ItemAgentTiny, "value": tinyValue,
	}); toolIsError(t, resp) {
		t.Fatalf("config.tune tiny (legacy direct): %s", toolText(t, resp))
	}
	if got := configGetJSON(t, s, 942011, map[string]any{"session_key": lead, "key": wsconfig.ItemAgentTiny}); got.Value != tinyValue {
		t.Fatalf("config.get tiny = %+v, want %s", got, tinyValue)
	}
	if resp := keyedCall(t, s, 942012, lead, "config.tune", map[string]any{
		"key": wsconfig.ItemAgentTierRoutingDynamicClassifier, "value": "codex.small",
	}); toolIsError(t, resp) {
		t.Fatalf("config.tune classifier (legacy direct): %s", toolText(t, resp))
	}
	if got := configGetJSON(t, s, 942013, map[string]any{"session_key": lead, "key": wsconfig.ItemAgentTierRoutingDynamicClassifier}); got.Value != "codex.small" {
		t.Fatalf("config.get classifier = %+v, want codex.small", got)
	}
	if resp := keyedCall(t, s, 942014, lead, "config.tune", map[string]any{
		"key": wsconfig.ItemAgentTiny, "value": `{"harness":"claude"}`,
	}); !toolIsError(t, resp) || !strings.Contains(toolText(t, resp), wsconfig.ItemAgentTiny+" requires") {
		t.Fatalf("malformed tiny tune = %q, want validation error naming %s", toolText(t, resp), wsconfig.ItemAgentTiny)
	}
	if resp := keyedCall(t, s, 942015, lead, "config.tune", map[string]any{
		"key": wsconfig.ItemAgentTierRoutingDynamicClassifier, "value": "claude small",
	}); !toolIsError(t, resp) || !strings.Contains(toolText(t, resp), "whitespace") {
		t.Fatalf("whitespace classifier tune = %q, want whitespace rejection", toolText(t, resp))
	}

	// Stored values remain hidden from config.list discovery.
	assertHidden(942020)

	// Legacy resets still clear the stored values.
	for i, key := range deprecated {
		if resp := keyedCall(t, s, 942030+i, lead, "config.tune", map[string]any{
			"key": key, "reset": true,
		}); toolIsError(t, resp) {
			t.Fatalf("reset %s: %s", key, toolText(t, resp))
		}
	}
	if got := configGetJSON(t, s, 942040, map[string]any{"session_key": lead, "key": wsconfig.ItemAgentTiny}); got.Value == tinyValue {
		t.Fatalf("config.get tiny after reset = %+v, want cleared", got)
	}
	if got := configGetJSON(t, s, 942041, map[string]any{"session_key": lead, "key": wsconfig.ItemAgentTierRoutingDynamicClassifier}); got.Value == "codex.small" {
		t.Fatalf("config.get classifier after reset = %+v, want cleared", got)
	}
}

func TestSettingsHarnessUpdateCheckGlobalOnlyDefaultTrue(t *testing.T) {
	dashboardServer(t, dashboardPackages[0].own+";"+dashboardPackages[0].dashboard)
	r := wsconfig.NewResolver(wsconfig.Options{}, nil, nil, nil)
	const key = "dashboard.harness_update_check_enabled"
	if err := r.Set(key, "false", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeProject}); err == nil {
		t.Fatal("project scope accepted")
	}
	if err := r.Set(key, "false", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(dashboardPackages[0].dashboard)
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Keys []struct {
			Key          string `json:"key"`
			Default      any    `json:"default"`
			DefaultScope string `json:"default_scope"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	for _, k := range manifest.Keys {
		if k.Key != key {
			continue
		}
		if d, ok := k.Default.(bool); !ok || !d || k.DefaultScope != "global" {
			t.Fatalf("declaration = %+v, want default true at global scope", k)
		}
		return
	}
	t.Fatal("manifest key missing")
}
