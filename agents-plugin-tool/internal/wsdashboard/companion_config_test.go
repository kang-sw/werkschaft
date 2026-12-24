package wsdashboard

import (
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsi18n"
)

func TestCompanionStageSceneBeforeSnapshot(t *testing.T) {
	var state companionState
	if got := state.current().config.StageScene; got != "off" {
		t.Fatalf("stage scene before the first snapshot = %q; want off", got)
	}
}

func TestCompanionConfigNotificationRequiresMachineCredential(t *testing.T) {
	d := authFixture(t)
	opts := wsconfig.Options{ConfigHome: t.TempDir()}
	loads := 0
	d.config = &ConfigBackend{Options: opts, LoadCompanion: func() (CompanionConfig, error) {
		loads++
		return CompanionConfig{Enabled: true}, nil
	}}
	path, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, credential, origin, configID string
		cookie                             bool
		want                               int
	}{
		{name: "missing bearer", configID: companionConfigID(path), want: http.StatusForbidden},
		{name: "browser credential", cookie: true, configID: companionConfigID(path), want: http.StatusForbidden},
		{name: "browser origin", credential: d.endpoint.Token, origin: "http://127.0.0.1:43210", configID: companionConfigID(path), want: http.StatusForbidden},
		{name: "different config home", credential: d.endpoint.Token, configID: companionConfigID(filepath.Join(t.TempDir(), "config.json")), want: http.StatusNoContent},
		{name: "matching config home", credential: d.endpoint.Token, configID: companionConfigID(path), want: http.StatusNoContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := authRequest(http.MethodPost, companionChangedPath, "")
			req.Header.Set(companionConfigHeader, tc.configID)
			if tc.credential != "" {
				req.Header.Set("Authorization", "Bearer "+tc.credential)
			}
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.cookie {
				req.AddCookie(authCookie(t, d))
			}
			if got := authServe(d, req); got.Code != tc.want {
				t.Fatalf("status = %d, want %d", got.Code, tc.want)
			}
		})
	}
	if loads != 1 || !d.companion.current().config.Enabled {
		t.Fatalf("companion settings reloaded %d times: %+v", loads, d.companion.current().config)
	}
	current := d.companion.current()
	if handled := d.NotifyCompanionConfigChange(t.TempDir(), path); handled {
		t.Fatal("handled a notification for a different daemon state directory")
	}
	if handled := d.NotifyCompanionConfigChange(d.dir, path); !handled || loads != 2 {
		t.Fatalf("hosted notification handled = %v, loads = %d", handled, loads)
	}
	if got := d.companion.current(); got != current {
		t.Fatalf("unchanged companion values published a fresh snapshot: %+v", got.config)
	}
}

// Home and the shell share model picker labels as well as companion settings.
func TestCompanionShellDropsSettingsStrings(t *testing.T) {
	for _, lang := range wsi18n.Languages() {
		script := string(wsi18n.ScriptExceptKeeping(lang.Code, []string{"js.settings."}, companionShellSettingsKeepPrefixes))
		for _, dropped := range []string{
			"js.settings.save",
			"js.settings.key.dashboard.companion_stage_scene_tod.label",
			"js.settings.key.dashboard.companion_stage_scene_quality.label",
			"js.settings.key.dashboard.lan_enabled.label",
			"js.settings.key.dashboard.companion_pack.label",
			"js.settings.companion.group.core.title",
		} {
			if strings.Contains(script, strconv.Quote(dropped)) {
				t.Errorf("%s: the shell keeps settings-page string %s", lang.Code, dropped)
			}
		}
		for id := range wsi18n.Table(lang.Code) {
			if !strings.HasPrefix(id, "js.settings.") {
				continue
			}
			keep := id == "js.settings.title" || strings.HasPrefix(id, "js.settings.combo.") || strings.HasPrefix(id, "js.settings.key.dashboard.companion_window_mode.") || strings.HasPrefix(id, "js.settings.key.dashboard.companion_stage_scene.") || strings.HasPrefix(id, "js.settings.key.dashboard.companion_stage_scene_view.") || strings.HasPrefix(id, "js.settings.companion.agents.") || id == "js.settings.key.dashboard.companion_work_tier.label" || id == "js.settings.key.dashboard.companion_body_tier.label"
			if strings.Contains(script, strconv.Quote(id)) != keep {
				t.Errorf("%s: settings key %s kept = %v", lang.Code, id, !keep)
			}
		}
		for _, id := range []string{"js.settings.companion.agents.title", "js.settings.companion.agents.default_model", "js.settings.key.dashboard.companion_work_tier.label", "js.settings.key.dashboard.companion_body_tier.label", "js.settings.key.dashboard.companion_stage_scene.label", "js.settings.key.dashboard.companion_stage_scene.colosseum", "js.settings.key.dashboard.companion_stage_scene.moraine", "js.settings.key.dashboard.companion_stage_scene.off", "js.settings.key.dashboard.companion_stage_scene_view.label", "js.settings.key.dashboard.companion_stage_scene_view.grand-rim", "js.settings.key.dashboard.companion_stage_scene_view.sunbeam", "js.settings.key.dashboard.companion_stage_scene_view.arch-portal", "js.settings.key.dashboard.companion_stage_scene_view.facade", "js.settings.key.dashboard.companion_stage_scene_view.sky-crown", "js.settings.key.dashboard.companion_stage_scene_view.outlook", "js.companion.settings", "js.companion.return_home", "js.companion.reset_size", "js.companion.hide", "js.companion.reload"} {
			if !strings.Contains(script, strconv.Quote(id)) {
				t.Errorf("%s: the shell lacks companion string %s", lang.Code, id)
			}
		}
	}
}

func TestCompanionShellSettingsTitle(t *testing.T) {
	for _, lang := range wsi18n.Languages() {
		const key = "js.settings.title"
		want, ok := wsi18n.Lookup(lang.Code, key)
		if !ok || strings.TrimSpace(want) == "" {
			t.Errorf("%s: %s is missing or empty", lang.Code, key)
			continue
		}
		script := string(wsi18n.ScriptExceptKeeping(lang.Code, []string{"js.settings."}, companionShellSettingsKeepPrefixes))
		if !strings.Contains(script, strconv.Quote(key)) || !strings.Contains(script, strconv.Quote(want)) {
			t.Errorf("%s: shell payload drops %s = %q", lang.Code, key, want)
		}
	}

	for _, tc := range []struct {
		lang, want string
	}{
		{lang: "ko", want: "설정"},
		{lang: "en", want: "Settings"},
	} {
		got, ok := wsi18n.Lookup(tc.lang, "js.settings.title")
		if !ok || !strings.Contains(strings.ToLower(got), strings.ToLower(tc.want)) {
			t.Errorf("%s: js.settings.title = %q, want it to contain %q", tc.lang, got, tc.want)
		}
	}
}

func TestVoiceI18nKeysSurviveCompanionShellFiltering(t *testing.T) {
	source, err := dashboardTestAsset("dashboard-voice-meeting.js")
	if err != nil {
		t.Fatal(err)
	}
	keys := regexp.MustCompile(`"(js\.[a-z0-9_.]+)"`).FindAllStringSubmatch(string(source), -1)
	if len(keys) == 0 {
		t.Fatal("dashboard-voice-meeting.js declares no js.* i18n keys")
	}
	for _, lang := range wsi18n.Languages() {
		script := string(wsi18n.ScriptExceptKeeping(lang.Code, []string{"js.settings."}, companionShellSettingsKeepPrefixes))
		for _, match := range keys {
			key := match[1]
			value, ok := wsi18n.Lookup(lang.Code, key)
			if !ok || strings.TrimSpace(value) == "" {
				t.Errorf("%s: Voice key %s is missing or empty", lang.Code, key)
				continue
			}
			if !strings.Contains(script, strconv.Quote(key)) || !strings.Contains(script, strconv.Quote(value)) {
				t.Errorf("%s: Voice key %s or value %q does not survive shell filtering", lang.Code, key, value)
			}
		}
	}
}

// reloadAgents is an agent host that keeps global configuration in memory
// and counts the daemon's requests to reread it.
type reloadAgents struct{ reloads int }

func (a *reloadAgents) Handler() http.Handler               { return http.NotFoundHandler() }
func (a *reloadAgents) Start(func(replyID, project string)) {}
func (a *reloadAgents) InboxChanged(string)                 {}
func (a *reloadAgents) Close()                              {}
func (a *reloadAgents) ReloadGlobalConfig()                 { a.reloads++ }

// TestGlobalConfigNotificationReloadsTheAgentHost: an authenticated
// invalidation of this daemon's own global file, by the route or in process,
// rereads the agent host's global settings too; a refused request, another
// config home, and another daemon's state directory do not.
func TestGlobalConfigNotificationReloadsTheAgentHost(t *testing.T) {
	d := authFixture(t)
	opts := wsconfig.Options{ConfigHome: t.TempDir()}
	agents := &reloadAgents{}
	d.agents = agents
	d.config = &ConfigBackend{Options: opts, LoadCompanion: func() (CompanionConfig, error) { return CompanionConfig{}, nil }}
	path, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	send := func(credential, configID string) int {
		req := authRequest(http.MethodPost, companionChangedPath, "")
		req.Header.Set(companionConfigHeader, configID)
		if credential != "" {
			req.Header.Set("Authorization", "Bearer "+credential)
		}
		return authServe(d, req).Code
	}
	if code := send("", companionConfigID(path)); code != http.StatusForbidden || agents.reloads != 0 {
		t.Fatalf("unauthenticated: status %d, reloads %d", code, agents.reloads)
	}
	if code := send(d.endpoint.Token, companionConfigID(filepath.Join(t.TempDir(), "config.json"))); code != http.StatusNoContent || agents.reloads != 0 {
		t.Fatalf("another config home: status %d, reloads %d", code, agents.reloads)
	}
	if code := send(d.endpoint.Token, companionConfigID(path)); code != http.StatusNoContent || agents.reloads != 1 {
		t.Fatalf("matching: status %d, reloads %d", code, agents.reloads)
	}
	if d.NotifyCompanionConfigChange(t.TempDir(), path) || agents.reloads != 1 {
		t.Fatalf("another state directory reloaded: %d", agents.reloads)
	}
	if !d.NotifyCompanionConfigChange(d.dir, path) || agents.reloads != 2 {
		t.Fatalf("in-process notification: reloads %d", agents.reloads)
	}
	for _, key := range []string{CompanionEnabledKey, CompanionDirectorKey, wsconfig.ItemAgentKeepAwakeDuringTurns, wsconfig.ItemBootstrapAlarm} {
		if !IsDaemonGlobalConfigKey(key) {
			t.Errorf("%s is not a daemon global key", key)
		}
	}
	if IsDaemonGlobalConfigKey(wsconfig.ItemAgentChildWaitingDays) {
		t.Error("agent.child_waiting_days is read once per start, not invalidated")
	}
}

func TestCompanionConfigMessengerThemeRefresh(t *testing.T) {
	d := authFixture(t)
	value := "default"
	d.config = &ConfigBackend{LoadCompanion: func() (CompanionConfig, error) {
		return CompanionConfig{MessengerTheme: value}, nil
	}}
	if err := d.refreshCompanion(); err != nil {
		t.Fatal(err)
	}
	old := d.companion.current()
	value = "mint"
	if err := d.refreshCompanion(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-old.wake:
	default:
		t.Fatal("theme change did not wake subscribers")
	}
	if got := d.companion.current().config.MessengerTheme; got != "mint" {
		t.Fatal(got)
	}
}

func TestHomeCompanionAgentStrings(t *testing.T) {
	var source []byte
	for _, name := range []string{"dashboard-onboarding-vrm.js", "dashboard-onboarding-vrm-ui.js"} {
		part, err := dashboardTestAsset(name)
		if err != nil {
			t.Fatal(err)
		}
		source = append(source, part...)
	}
	keys := regexp.MustCompile(`"(js\.[a-z0-9_.]+)"`).FindAllStringSubmatch(string(source), -1)
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	for _, lang := range wsi18n.Languages() {
		inline := string(wsi18n.ScriptExceptKeeping(lang.Code, []string{"js.settings."}, companionShellSettingsKeepPrefixes))
		frame := a.files[a.data.FrameI18nFiles[lang.Code]].body
		for _, key := range keys {
			if _, ok := wsi18n.Lookup(lang.Code, key[1]); !ok {
				t.Errorf("%s: Step 3 lacks translation %s", lang.Code, key[1])
			}
			if !strings.Contains(inline, strconv.Quote(key[1])) || !strings.Contains(frame, strconv.Quote(key[1])) {
				t.Errorf("%s: inline/framed Home drops Step 3 string %s", lang.Code, key[1])
			}
		}
	}
}
