package wsdashboard

import (
	"encoding/json"
	"errors"
	"io/fs"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsi18n"
)

// settingsClientTable is the string table a language's Settings page loads,
// read back from the served immutable file.
func settingsClientTable(t *testing.T, a *dashboardAssets, lang string) map[string]string {
	t.Helper()
	file, ok := a.files[a.data.SettingsI18nFiles[lang]]
	if !ok {
		t.Fatalf("%s: no Settings i18n file", lang)
	}
	_, rest, found := strings.Cut(file.body, ", t: ")
	table, _, ok2 := strings.Cut(rest, " };\n")
	if !found || !ok2 {
		t.Fatalf("%s: unexpected Settings i18n script shape: %.120s", lang, file.body)
	}
	out := map[string]string{}
	if err := json.Unmarshal([]byte(table), &out); err != nil {
		t.Fatalf("%s: Settings i18n table: %v", lang, err)
	}
	return out
}

// tierRoutingClientTable is the string table a language's lazy tier-routing
// script merges into window.wsI18n.t, read back from the served immutable
// merge file built by tierRoutingI18nMergeScript.
func tierRoutingClientTable(t *testing.T, a *dashboardAssets, lang string) map[string]string {
	t.Helper()
	name := a.data.TierRoutingI18nFiles[lang]
	file, ok := a.files[name]
	if !ok || name == "" {
		t.Fatalf("%s: no Tier Routing i18n file", lang)
	}
	_, rest, found := strings.Cut(file.body, "Object.assign(w.t||{},")
	raw, _, found2 := strings.Cut(rest, ");})();")
	if !found || !found2 {
		t.Fatalf("%s: unexpected Tier Routing i18n script shape: %.120s", lang, file.body)
	}
	out := map[string]string{}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("%s: Tier Routing i18n table: %v", lang, err)
	}
	return out
}

// TestTierRoutingStringsCarrySingleSourceAndHarnessKeys: 18 of the 20
// js.settings.tier_routing.harness.* / .single_source.* keys now have literal
// FE call sites in the tier-routing assets, so the used-key sweep finds them
// directly. The remaining two — single_source.preview and
// single_source.preview_note — have no live consumer: their synthetic-preview
// UI was retired, but decision 6252 retains them in all 11 shipped locale
// tables as compatibility keys (the exact documented exceptions in
// wsi18n.TestEveryEnglishKeyIsUsed). Every one of the 20 must still actually
// ship: each locale's served Settings table (js.settings.*) and lazy
// tier-routing merge table (js.settings.tier_routing.* prefix) must both
// carry the localized value. The set is re-derived from the two namespaces
// plus the count — never a second copy of the 20-key list.
func TestTierRoutingStringsCarrySingleSourceAndHarnessKeys(t *testing.T) {
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	namespaces := []string{
		"js.settings.tier_routing.harness.",
		"js.settings.tier_routing.single_source.",
	}
	var want []string
	for key := range wsi18n.ClientTable(wsi18n.Default) {
		for _, ns := range namespaces {
			if strings.HasPrefix(key, ns) {
				want = append(want, key)
				break
			}
		}
	}
	sort.Strings(want)
	if len(want) != 20 {
		t.Fatalf("tier-routing harness+single-source keys = %d (%q), want exactly 20", len(want), want)
	}
	for _, lang := range wsi18n.Languages() {
		client := wsi18n.ClientTable(lang.Code)
		settings := settingsClientTable(t, a, lang.Code)
		routing := tierRoutingClientTable(t, a, lang.Code)
		for _, key := range want {
			value, ok := client[key]
			if !ok || value == "" || value == key {
				t.Errorf("%s: client table has %q = %q, want the localized text", lang.Code, key, value)
				continue
			}
			if got, ok := settings[key]; !ok || got != value {
				t.Errorf("%s: Settings page table has %s = %q, want %q", lang.Code, key, got, value)
			}
			if got, ok := routing[key]; !ok || got != value {
				t.Errorf("%s: Tier Routing table has %s = %q, want %q", lang.Code, key, got, value)
			}
		}
	}
}

// TestSettingsPageCarriesTheCompanionAgentsTermsNotice: the Settings page
// loads only its js.settings.* strings (the frame table is not loaded there),
// so the Companion Agents card's js.lead.agy.terms notice rendered as the raw
// key until the page's table kept it. Every language ships the localized text.
func TestSettingsPageCarriesTheCompanionAgentsTermsNotice(t *testing.T) {
	const key = "js.lead.agy.terms"
	harnessInstallKeyLiteral := regexp.MustCompile(`["'](js\.harness_install\.[a-z0-9_-]+)["']`)
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	harnessInstallKeys := map[string]struct{}{}
	harnessInstall, err := generatedAssetFrom(nil, harnessInstallModule)
	switch {
	case err == nil:
		for _, match := range harnessInstallKeyLiteral.FindAllStringSubmatch(string(harnessInstall), -1) {
			harnessInstallKeys[match[1]] = struct{}{}
		}
		if len(harnessInstallKeys) == 0 {
			t.Fatal("harness installer module has no quoted js.harness_install.* keys")
		}
	case errors.Is(err, fs.ErrNotExist):
		// The frontend build is optional; the other Settings checks still run.
	default:
		t.Fatalf("read harness installer module: %v", err)
	}
	sharedUsageKeys := map[string]struct{}{
		"js.usage.tm_resets_at":       {},
		"js.usage.werk_reset_daily":   {},
		"js.usage.werk_reset_weekly":  {},
		"js.usage.werk_reset_monthly": {},
	}
	// workflow-mode-ui-classic.mjs is bundled into both the Home frame and
	// SettingsScript (for workflow.mode summary + Tier Routing mode filter), so
	// settingsSharedI18nKeys pulls in its exact onboarding Page 0 / mode-bar
	// literals too. Keep this allowlist narrow so unrelated js.onboarding.*
	// keys can never leak into the Settings table.
	sharedWorkflowModeOnboardingKeys := map[string]struct{}{
		"js.onboarding.saving":                   {},
		"js.onboarding.step.workflow_non_sw":     {},
		"js.onboarding.step.tier_routing_non_sw": {},
		"js.onboarding.toc.hidden_in_mode":       {},
	}
	// The global Settings prepare.mode choices reuse the session controls' stage
	// labels. Only these four js.controls.* keys may ride along.
	sharedPrepareChoiceKeys := map[string]struct{}{
		"js.controls.prepare.off":     {},
		"js.controls.prepare.shadow":  {},
		"js.controls.prepare.warn":    {},
		"js.controls.prepare.enforce": {},
	}
	// The Settings HTTP Auth Store panel reuses the session controls' wording
	// on its "several usable slots for this scope" row pill.
	const curlCollisionKey = "js.controls.curl_collision"
	for _, lang := range wsi18n.Languages() {
		table := settingsClientTable(t, a, lang.Code)
		if got, want := table[curlCollisionKey], wsi18n.T(lang.Code, curlCollisionKey); got == "" || got == curlCollisionKey || got != want {
			t.Errorf("%s: Settings page table has %q = %q, want the localized collision pill %q", lang.Code, curlCollisionKey, got, want)
		}
		got, want := table[key], wsi18n.T(lang.Code, key)
		if got == "" || got == key || got != want || !strings.Contains(got, "Antigravity") {
			t.Errorf("%s: Settings page table has %q = %q, want the localized notice %q", lang.Code, key, got, want)
		}
		if _, ok := table["js.settings.title"]; !ok {
			t.Errorf("%s: Settings page table lost its js.settings.* strings", lang.Code)
		}
		for sharedKey := range sharedUsageKeys {
			got, want := table[sharedKey], wsi18n.T(lang.Code, sharedKey)
			if got == "" || got == sharedKey || got != want {
				t.Errorf("%s: Settings page table has %q = %q, want the localized reset label %q", lang.Code, sharedKey, got, want)
			}
		}
		for sharedKey := range harnessInstallKeys {
			got, want := table[sharedKey], wsi18n.T(lang.Code, sharedKey)
			if got == "" || got == sharedKey || got != want {
				t.Errorf("%s: Settings page table has %q = %q, want the localized installer label %q", lang.Code, sharedKey, got, want)
			}
		}
		for sharedKey := range sharedPrepareChoiceKeys {
			got, want := table[sharedKey], wsi18n.T(lang.Code, sharedKey)
			if got == "" || got == sharedKey || got != want {
				t.Errorf("%s: Settings page table has %q = %q, want the localized stage label %q", lang.Code, sharedKey, got, want)
			}
		}
		// Only the listed shared keys ride along: no other namespace leaks in.
		// js.hb.bundle.title titles the custom tier bundle badges Settings paints.
		for k := range table {
			_, isSharedUsageKey := sharedUsageKeys[k]
			_, isSharedHarnessInstallKey := harnessInstallKeys[k]
			_, isSharedWorkflowModeOnboardingKey := sharedWorkflowModeOnboardingKeys[k]
			_, isSharedPrepareChoiceKey := sharedPrepareChoiceKeys[k]
			isSharedWorkflowModeOnboardingPrefix := strings.HasPrefix(k, "js.onboarding.page0.") || strings.HasPrefix(k, "js.onboarding.mode_bar.")
			if !strings.HasPrefix(k, "js.settings.") && !strings.HasPrefix(k, "js.compaction_widget.") && !strings.HasPrefix(k, "js.computer_use.") && !strings.HasPrefix(k, "js.workflow.mode.") && !strings.HasPrefix(k, "js.cq.") && !strings.HasPrefix(k, "js.http_auth.") && !isSharedWorkflowModeOnboardingPrefix && !isSharedWorkflowModeOnboardingKey && k != key && k != curlCollisionKey && k != "js.hb.bundle.title" && k != "js.sup.default" && k != "js.lmenu.model.search" && k != "js.lead.ns.nomatch" && k != "js.lmenu.model.harness_default" && !isSharedUsageKey && !isSharedHarnessInstallKey && !isSharedPrepareChoiceKey {
				t.Errorf("%s: unexpected non-settings key %s in the Settings page table", lang.Code, k)
			}
		}
	}
}

func TestSettingsPageCarriesComputerUseModuleStrings(t *testing.T) {
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	for _, lang := range wsi18n.Languages() {
		table := settingsClientTable(t, a, lang.Code)
		for key, want := range wsi18n.ClientTable(lang.Code) {
			if strings.HasPrefix(key, "js.computer_use.") && (table[key] == "" || table[key] == key || table[key] != want) {
				t.Errorf("%s: Computer Use module key %s = %q, want %q", lang.Code, key, table[key], want)
			}
		}
		for _, key := range []string{"js.computer_use.missing", "js.computer_use.install", "js.computer_use.refresh"} {
			if table[key] == "" {
				t.Errorf("%s: missing Computer Use control %s", lang.Code, key)
			}
		}
	}
}

// TestSettingsPageCarriesWorkflowModeStrings: workflow.mode title/summary/badge
// keys arrive dynamically via /api/config/snapshot's modes[] metadata instead
// of literal keys in SettingsScript, so SettingsI18nFiles must include the
// js.workflow.mode.* namespace across every shipped language.
func TestSettingsPageCarriesWorkflowModeStrings(t *testing.T) {
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	required := []string{
		"js.workflow.mode.wsflow.title",
		"js.workflow.mode.vanilla.title",
		"js.workflow.mode.fallback",
		"js.workflow.mode.fallback_hint",
	}
	for _, lang := range wsi18n.Languages() {
		table := settingsClientTable(t, a, lang.Code)
		matched := 0
		for key, want := range wsi18n.ClientTable(lang.Code) {
			if !strings.HasPrefix(key, "js.workflow.mode.") {
				continue
			}
			matched++
			if table[key] == "" || table[key] == key || table[key] != want {
				t.Errorf("%s: workflow.mode key %s = %q, want %q", lang.Code, key, table[key], want)
			}
		}
		if matched < len(required) {
			t.Errorf("%s: matched %d js.workflow.mode.* keys, want at least %d", lang.Code, matched, len(required))
		}
		for _, key := range required {
			if table[key] == "" || table[key] == key {
				t.Errorf("%s: missing required workflow.mode key %s = %q", lang.Code, key, table[key])
			}
		}
	}
}

// TestSettingsScriptKeysAreInThePageTable: every client string the Settings
// scripts name literally is in the Settings page's table, so none renders as
// its raw key.
func TestSettingsScriptKeysAreInThePageTable(t *testing.T) {
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	keys := regexp.MustCompile(`["'](js\.[a-z0-9_]+(?:\.[a-z0-9_-]+)+)["']`).FindAllStringSubmatch(string(a.data.ShellScript)+"\n"+string(a.data.SettingsScript), -1)
	if len(keys) == 0 {
		t.Fatal("no client string keys found in the Settings script")
	}
	for _, lang := range wsi18n.Languages() {
		table := settingsClientTable(t, a, lang.Code)
		for _, m := range keys {
			if _, ok := table[m[1]]; !ok {
				if _, known := wsi18n.Lookup(lang.Code, m[1]); !known {
					continue // not a table key (a dotted data value, an id)
				}
				t.Errorf("%s: the Settings script shows %s but the Settings page table lacks it", lang.Code, m[1])
			}
		}
	}
}
