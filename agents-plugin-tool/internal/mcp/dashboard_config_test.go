package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// Legacy ws and wsflow caller fixtures share the retained package manifests.
// Keep both labels for tests that exercise the two caller policies.

var dashboardPackages = []struct {
	name      string
	own       string // the package's existing manifest
	dashboard string
	enabled   bool
}{
	{"ws", claudeManifestPath, filepath.Join("..", "..", "..", "agents-plugin-wsflow", "dashboard-config-manifest.json"), true},
	{"wsflow", claudeManifestPath, filepath.Join("..", "..", "..", "agents-plugin-wsflow", "dashboard-config-manifest.json"), true},
}

// companionTierPattern is the companion tier keys' declared grammar: empty,
// a bare tier, alias, bundle or <node>:<size>, optionally .<tier>.
const companionTierPattern = `^([a-z0-9][a-z0-9_:-]{0,63}(\.[a-z0-9][a-z0-9_-]{0,15})?)?$`

const voiceLanguagePattern = `^[ \t]*(?:(?i:auto)|[a-zA-Z]{2,3}(-[a-zA-Z0-9]{2,8})*(,[a-zA-Z]{2,3}(-[a-zA-Z0-9]{2,8})*){0,7})?[ \t]*$`

// dashboardOffManifest writes a copy of the retained dashboard manifest whose
// dashboard.enabled defaults off, for fixtures that need the opt-out path
// while the shipped manifest defaults it on.
func dashboardOffManifest(t *testing.T) string {
	t.Helper()
	m := readManifestJSON(t, dashboardPackages[0].dashboard)
	for _, k := range manifestKeyObjects(t, dashboardPackages[0].dashboard, m) {
		if k["key"] == DashboardEnabledKey {
			k["default"] = false
		}
	}
	body, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "dashboard-config-manifest.json")
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// dashboardServer builds a server whose launcher listed manifestList, with
// throwaway config and cache homes so no real tune leaks in.
func dashboardServer(t *testing.T, manifestList string) *Server {
	t.Helper()
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	t.Setenv(envConfigManifests, manifestList)
	s := NewServer(t.TempDir(), "test")
	t.Cleanup(s.Close)
	return s
}

func TestShippedDashboardManifestsLoadBesideEachPackageManifest(t *testing.T) {
	for _, pkg := range dashboardPackages {
		t.Run(pkg.name, func(t *testing.T) {
			// Launcher config files are the same on every platform, so they
			// join the two paths with ";", which every platform accepts.
			list := pkg.own + ";" + pkg.dashboard
			declared := loadDeclaredConfig(list)
			if len(declared.rejected) != 0 {
				t.Fatalf("rejected: %v", declared.rejected)
			}
			own := loadDeclaredConfig(pkg.own)
			if len(declared.keys) != len(own.keys)+57 {
				t.Fatalf("%d keys loaded, want the package's %d plus 57 dashboard keys", len(declared.keys), len(own.keys))
			}
			onboarding, ok := declared.lookup(DashboardOnboardingCompletedKey)
			if !ok || onboarding.Type != "boolean" || onboarding.DefaultValue != false || onboarding.DefaultScope != wsconfig.ScopeGlobal ||
				!wsconfig.GlobalOnly(DashboardOnboardingCompletedKey) || !strings.Contains(onboarding.Description, "Only the global value applies") {
				t.Fatalf("%s = %+v (declared %v), want a global-only boolean defaulting to false", DashboardOnboardingCompletedKey, onboarding, ok)
			}
			seeded, ok := declared.lookup(DashboardLangSeededKey)
			if !ok || seeded.Type != "boolean" || seeded.DefaultValue != false || seeded.DefaultScope != wsconfig.ScopeGlobal ||
				!wsconfig.GlobalOnly(DashboardLangSeededKey) || !strings.Contains(seeded.Description, "Only the global value applies") {
				t.Fatalf("%s = %+v (declared %v), want a global-only boolean defaulting to false", DashboardLangSeededKey, seeded, ok)
			}
			for _, tc := range []struct {
				key, kind, pattern string
				def                any
				enum               []string
				valid              string
				invalid            []string
			}{
				{"dashboard.companion_level", "enum", "", "off", []string{"off", "messenger", "avatar"}, "messenger", []string{"on", "true", "visual"}},
				{"dashboard.companion_enabled", "boolean", "", false, nil, "true", []string{"yes", "2"}},
				{"dashboard.companion_mode", "enum", "", "off", []string{"off", "visual", "full"}, "full", []string{"on", "true", "other"}},
				{"dashboard.companion_director", "enum", "", "rules", []string{"rules", "agent"}, "agent", []string{"sidecar", "lead-tool", "other"}},
				{"dashboard.companion_pack", "string", "^([a-z0-9][a-z0-9_-]{0,63})?$", "", nil, "auto", []string{"Bad pack"}},
				{"dashboard.companion_preset", "string", "^[a-z0-9][a-z0-9_-]{0,63}$", "werkschaft-d1", nil, "preset_1", []string{"-bad"}},
				{"dashboard.companion_agent_cooldown_seconds", "integer", "", int64(30), nil, "3600", []string{"9", "3601", "soon"}},
				{"dashboard.companion_agent_hourly_cap", "integer", "", int64(20), nil, "120", []string{"0", "121", "many"}},
				// Entries are judged one by one in the modal, so the key itself
				// accepts any text; an invalid entry never fails the whole key.
				{"dashboard.companion_sources", "string", "", "", nil, "https://example.invalid/packs.git http://bad", nil},
				{"dashboard.extension_sources", "string", "", "", nil, "https://example.invalid/ext.git http://bad", nil},
				{wsdashboard.ExtMailArchiveDBPathKey, "string", "", "", nil, `D:\mail archive\mail-archive.sqlite`, nil},
				{"dashboard.companion_soul", "string", "^([a-z0-9][a-z0-9_-]{0,63})?$", "", nil, "work_soul-1", []string{"Bad Soul", "-bad"}},
				{"dashboard.companion_soul_dir", "string", "", "", nil, "~/companion-soul", nil},
				{"dashboard.companion_body_tier", "string", companionTierPattern, "", nil, "claude.small", []string{"Claude.small", "a b", ".small", "claude."}},
				{"dashboard.companion_work_tier", "string", companionTierPattern, "", nil, "review:large", []string{"-medium", "x.y.z"}},
				{"dashboard.voice_language", "string", voiceLanguagePattern, "", nil, "ko,en", []string{"English language"}},
			} {
				key, ok := declared.lookup(tc.key)
				if !ok || key.Type != tc.kind || key.DefaultValue != tc.def || key.DefaultScope != wsconfig.ScopeGlobal || key.Pattern != tc.pattern || !reflect.DeepEqual(key.Enum, tc.enum) {
					t.Errorf("%s declaration = %+v (declared %v), want %+v", tc.key, key, ok, tc)
					continue
				}
				if _, err := key.parse(tc.valid); err != nil {
					t.Errorf("%s rejected %q: %v", tc.key, tc.valid, err)
				}
				for _, invalid := range tc.invalid {
					if _, err := key.parse(invalid); err == nil {
						t.Errorf("%s accepted %q", tc.key, invalid)
					}
				}
			}
			voiceLanguage, ok := declared.lookup("dashboard.voice_language")
			if !ok {
				t.Fatal("dashboard.voice_language is not declared")
			}
			for _, tc := range []struct{ raw, want string }{
				{"auto", "auto"},
				{"AUTO", "AUTO"},
				{" AUTO ", "AUTO"},
				{" ko,en ", "ko,en"},
			} {
				if _, err := voiceLanguage.parse(tc.raw); err != nil {
					t.Errorf("dashboard.voice_language rejected %q: %v", tc.raw, err)
				}
				got, err := voiceLanguage.normalize(tc.raw)
				if err != nil || got != tc.want {
					t.Errorf("dashboard.voice_language normalize(%q) = %q, %v; want %q", tc.raw, got, err, tc.want)
				}
			}
			// Companion keys are global-only: registered with wsconfig,
			// and companion tier / soul descriptions state so explicitly.
			for _, companionKey := range []string{
				wsdashboard.CompanionLevelKey, wsdashboard.CompanionEnabledKey, wsdashboard.CompanionModeKey, wsdashboard.CompanionDirectorKey,
				wsdashboard.CompanionPackKey, wsdashboard.CompanionPresetKey, wsdashboard.CompanionStageSceneKey,
				wsdashboard.CompanionOutfitKey, wsdashboard.CompanionHairKey, wsdashboard.CompanionEyesKey,
				wsdashboard.CompanionAttachmentsKey, wsdashboard.CompanionPaletteKey,
				wsdashboard.CompanionAgentCooldownKey, wsdashboard.CompanionAgentHourlyCapKey,
				wsdashboard.CompanionSourcesKey, wsdashboard.CompanionSoulKey, wsdashboard.CompanionSoulDirKey,
				wsdashboard.CompanionBodyTierKey, wsdashboard.CompanionWorkTierKey,
			} {
				if !wsconfig.GlobalOnly(companionKey) {
					t.Errorf("%s must be registered global-only in manifestGlobalOnlyKeys", companionKey)
				}
			}
			for _, tierKey := range []string{wsdashboard.CompanionBodyTierKey, wsdashboard.CompanionWorkTierKey, wsdashboard.CompanionSoulKey, wsdashboard.CompanionSoulDirKey} {
				tier, _ := declared.lookup(tierKey)
				if !strings.Contains(tier.Description, "Only the global value applies") {
					t.Errorf("%s description must state that only the global value applies: %q", tierKey, tier.Description)
				}
				if (tierKey == wsdashboard.CompanionBodyTierKey || tierKey == wsdashboard.CompanionWorkTierKey) && strings.Contains(strings.ToLower(tier.Description), "project") {
					t.Errorf("%s description must not mention project scope: %q", tierKey, tier.Description)
				}
			}
			enabled, ok := declared.lookup(DashboardEnabledKey)
			if !ok || enabled.DefaultValue != pkg.enabled {
				t.Fatalf("%s = %+v (declared %v), want default %v", DashboardEnabledKey, enabled.DefaultValue, ok, pkg.enabled)
			}
			if _, ok := declared.lookup("dashboard.pi_spawn_enabled"); ok {
				t.Fatal("retired dashboard setting is still declared")
			}
			port, ok := declared.lookup(DashboardPortKey)
			if !ok || port.DefaultValue != int64(wsdashboard.DefaultPort) {
				t.Fatalf("%s = %+v (declared %v), want default %d", DashboardPortKey, port.DefaultValue, ok, wsdashboard.DefaultPort)
			}
			lan, ok := declared.lookup(DashboardLANKey)
			if !ok || lan.DefaultValue != false || lan.DefaultScope != wsconfig.ScopeGlobal {
				t.Fatalf("%s = %+v (declared %v), want default false at global scope", DashboardLANKey, lan, ok)
			}
			if !strings.Contains(lan.Description, "Only the global value applies") {
				t.Fatalf("%s description must state that only the global value applies: %q", DashboardLANKey, lan.Description)
			}
			undelivered, ok := declared.lookup(DashboardMailboxUndeliveredKey)
			if !ok || undelivered.DefaultValue != int64(3) || undelivered.DefaultScope != wsconfig.ScopeGlobal {
				t.Fatalf("%s = %+v (declared %v), want default 3 at global scope", DashboardMailboxUndeliveredKey, undelivered, ok)
			}
			if _, err := undelivered.parse("0"); err == nil {
				t.Fatal("undelivered threshold accepted 0")
			}
			// The mail archive path applies at the next daemon start and is
			// never copied automatically: relocation is a manual move of
			// the single .sqlite file, safe only after a successful WAL
			// checkpoint and a clean archive close are verified (daemon exit
			// alone does not guarantee either), and only the global value
			// applies.
			archivePath, ok := declared.lookup(wsdashboard.ExtMailArchiveDBPathKey)
			if !ok {
				t.Fatal(wsdashboard.ExtMailArchiveDBPathKey + " is not declared")
			}
			if _, registered := manifestGlobalOnlyKeys[wsdashboard.ExtMailArchiveDBPathKey]; !registered {
				t.Errorf("%s must be registered in manifestGlobalOnlyKeys", wsdashboard.ExtMailArchiveDBPathKey)
			}
			if !wsconfig.GlobalOnly(wsdashboard.ExtMailArchiveDBPathKey) {
				t.Errorf("%s must be registered global-only", wsdashboard.ExtMailArchiveDBPathKey)
			}
			for _, phrase := range []string{"mail-archive.sqlite", "next daemon start", "never copies", "successful WAL checkpoint", "clean archive close", "daemon exit alone does not guarantee", "sidecars", "reopen the original", "retry", "Only the global value applies"} {
				if !strings.Contains(archivePath.Description, phrase) {
					t.Errorf("%s description must state %q: %q", wsdashboard.ExtMailArchiveDBPathKey, phrase, archivePath.Description)
				}
			}
			got := dashboardServer(t, list).DashboardSettings()
			if want := (DashboardSettings{Enabled: pkg.enabled, Port: wsdashboard.DefaultPort}); got != want {
				t.Fatalf("DashboardSettings = %+v, want %+v", got, want)
			}
		})
	}
}

// TestDashboardOffWithoutALoadedDashboardManifest: a missing or unparsable
// dashboard manifest leaves the dashboard off, while the package's own
// manifest still loads and the server still builds.
func TestDashboardOffWithoutALoadedDashboardManifest(t *testing.T) {
	broken := filepath.Join(t.TempDir(), "dashboard-config-manifest.json")
	if err := os.WriteFile(broken, []byte(`{"schema_version": 1, "namespace": "dashboard.", "keys": [`), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, list := range map[string]string{
		"missing":    claudeManifestPath + ";" + filepath.Join(t.TempDir(), "absent.json"),
		"unparsable": claudeManifestPath + ";" + broken,
		"unlisted":   claudeManifestPath,
		"empty":      "",
	} {
		t.Run(name, func(t *testing.T) {
			server := dashboardServer(t, list)
			if got := server.DashboardSettings(); got.Enabled || got.Port != wsdashboard.DefaultPort {
				t.Fatalf("DashboardSettings = %+v, want off with the default port", got)
			}
			if list != "" {
				if _, ok := server.declared.lookup("claude.status_band_enabled"); !ok {
					t.Fatal("the package's own manifest did not load beside the failed one")
				}
			}
		})
	}
}

func TestSplitManifestListAcceptsSemicolonOnEveryPlatform(t *testing.T) {
	t.Parallel()

	got := splitManifestList("a.json;b.json" + string(os.PathListSeparator) + "c.json")
	if want := []string{"a.json", "b.json", "c.json"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("splitManifestList = %q, want %q", got, want)
	}
}

// TestDashboardSettingsReadTunedValues: global tunes reach the keyless
// startup read; clone overrides require a session anchor.
func TestDashboardSettingsReadTunedValues(t *testing.T) {
	list := dashboardPackages[0].own + ";" + dashboardPackages[0].dashboard
	server := dashboardServer(t, list)
	r := wsconfig.NewResolver(wsconfig.Options{RepoRoot: server.root}, nil, nil, nil)
	if err := r.Set(DashboardEnabledKey, "false", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if err := r.Set(DashboardPortKey, "31999", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if got, want := server.DashboardSettings(), (DashboardSettings{Enabled: false, Port: 31999}); got != want {
		t.Fatalf("DashboardSettings = %+v, want %+v", got, want)
	}
	// Startup has no clone anchor, so a project override cannot shadow it.
	if err := r.Set(DashboardEnabledKey, "true", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeProject}); err != nil {
		t.Fatal(err)
	}
	if got := server.DashboardSettings(); got.Enabled {
		t.Fatalf("keyless startup read a clone override: %+v", got)
	}
	// An invalid stored port falls back to the manifest default.
	if err := r.Set(DashboardPortKey, "not-a-port", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if got := server.DashboardSettings(); got.Port != wsdashboard.DefaultPort {
		t.Fatalf("port with an invalid stored value = %d, want %d", got.Port, wsdashboard.DefaultPort)
	}
}

// TestDashboardLANIsGlobalOnly: one daemon serves every session on the
// machine, so a project-layer value neither writes nor reads, while a global
// value turns LAN on.
func TestDashboardLANIsGlobalOnly(t *testing.T) {
	list := dashboardPackages[0].own + ";" + dashboardPackages[0].dashboard
	server := dashboardServer(t, list)
	r := wsconfig.NewResolver(wsconfig.Options{}, nil, nil, nil)
	if err := r.Set(DashboardLANKey, "true", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeProject}); err == nil {
		t.Fatalf("a project-scope write of %s was accepted, want a global-only refusal", DashboardLANKey)
	}
	// A project file written by hand (an older or hand-edited one) is ignored.
	projectFile, err := wsconfig.Path(wsconfig.Options{RepoRoot: server.root})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(projectFile), 0o755); err != nil {
		t.Fatal(err)
	}
	project := `{"schema_version": 1, "overrides": {"` + DashboardLANKey + `": "true"}}`
	if err := os.WriteFile(projectFile, []byte(project), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := server.DashboardSettings(); got.LAN {
		t.Fatalf("DashboardSettings = %+v, want LAN off with only a project-layer value", got)
	}
	if err := r.Set(DashboardLANKey, "true", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if got := server.DashboardSettings(); !got.LAN {
		t.Fatalf("DashboardSettings = %+v, want LAN on with a global-layer value", got)
	}
}

// TestDashboardLANOffWhenUndeclared: without the key's manifest entry the
// setting is off, as the dashboard keys are.
func TestDashboardLANOffWhenUndeclared(t *testing.T) {
	if got := dashboardServer(t, claudeManifestPath).DashboardSettings(); got.LAN {
		t.Fatalf("DashboardSettings = %+v, want LAN off", got)
	}
}

func TestSettingsDevSourceSwapGlobalOnly(t *testing.T) {
	dashboardServer(t, dashboardPackages[0].own+";"+dashboardPackages[0].dashboard)
	r := wsconfig.NewResolver(wsconfig.Options{}, nil, nil, nil)
	const key = "dashboard.dev_source_swap_enabled"
	if err := r.Set(key, "true", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeProject}); err == nil {
		t.Fatal("project scope accepted")
	}
	if err := r.Set(key, "true", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
}
