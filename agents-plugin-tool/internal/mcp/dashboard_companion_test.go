package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/net/websocket"
)

var companionKeys = []string{
	wsdashboard.CompanionMessengerThemeKey,
	wsdashboard.CompanionLevelKey, wsdashboard.CompanionEnabledKey, wsdashboard.CompanionDirectorKey, wsdashboard.CompanionPackKey,
	wsdashboard.CompanionPresetKey, wsdashboard.CompanionStageSceneKey, wsdashboard.CompanionStageSceneViewKey, wsdashboard.CompanionStageSceneTodKey, wsdashboard.CompanionStageSceneQualityKey, wsdashboard.CompanionOutfitKey, wsdashboard.CompanionHairKey,
	wsdashboard.CompanionEyesKey, wsdashboard.CompanionAttachmentsKey, wsdashboard.CompanionPaletteKey,
	wsdashboard.CompanionAgentCooldownKey, wsdashboard.CompanionAgentHourlyCapKey, wsdashboard.CompanionSourcesKey,
	wsdashboard.CompanionSoulKey, wsdashboard.CompanionSoulDirKey,
}

func TestCompanionConfigTypedValues(t *testing.T) {
	t.Parallel()

	catalog, err := DashboardConfigCatalog("ws")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range companionKeys {
		if !wsdashboard.IsCompanionConfigKey(key) || !wsconfig.GlobalOnly(key) {
			t.Errorf("%s is not a companion key registered global-only", key)
		}
	}
	defaults := wsdashboard.CompanionConfig{Level: "off", Director: "rules", Pack: "", Preset: "werkschaft-d1", StageScene: "off", WindowMode: "bottom", MessengerTheme: "default", StageSceneTod: "auto", StageSceneQuality: "balanced", AgentCooldownSeconds: 30, AgentHourlyCap: 20}
	for _, tc := range []struct {
		name, overrides string
		want            wsdashboard.CompanionConfig
	}{
		{"unset", `{}`, defaults},
		{"valid", `{"overrides":{"dashboard.companion_enabled":"true","dashboard.companion_director":"agent",` +
			`"dashboard.companion_agent_cooldown_seconds":"45","dashboard.companion_agent_hourly_cap":"120",` +
			`"dashboard.companion_sources":"https://example.invalid/a.git https://example.invalid/b.zip"}}`,
			wsdashboard.CompanionConfig{Level: "messenger", Enabled: true, Director: "agent", Pack: "", Preset: "werkschaft-d1", StageScene: "off", WindowMode: "bottom", MessengerTheme: "default", StageSceneTod: "auto", StageSceneQuality: "balanced", AgentCooldownSeconds: 45, AgentHourlyCap: 120,
				Sources: "https://example.invalid/a.git https://example.invalid/b.zip"}},
		{"bounds", `{"overrides":{"dashboard.companion_agent_cooldown_seconds":"10","dashboard.companion_agent_hourly_cap":"1"}}`,
			wsdashboard.CompanionConfig{Level: "off", Director: "rules", Pack: "", Preset: "werkschaft-d1", StageScene: "off", WindowMode: "bottom", MessengerTheme: "default", StageSceneTod: "auto", StageSceneQuality: "balanced", AgentCooldownSeconds: 10, AgentHourlyCap: 1}},
		{"invalid stored values fall back to defaults", `{"overrides":{"dashboard.companion_enabled":"maybe",` +
			`"dashboard.companion_director":"sidecar","dashboard.companion_agent_cooldown_seconds":"9",` +
			`"dashboard.companion_agent_hourly_cap":"121"}}`, defaults},
		{"removed and non-numeric values fall back to defaults", `{"overrides":{"dashboard.companion_enabled":"visual",` +
			`"dashboard.companion_director":"lead-tool","dashboard.companion_agent_cooldown_seconds":"soon",` +
			`"dashboard.companion_agent_hourly_cap":""}}`, defaults},
		{"one invalid value leaves its neighbors", `{"overrides":{"dashboard.companion_enabled":"true","dashboard.companion_agent_hourly_cap":"0"}}`,
			wsdashboard.CompanionConfig{Level: "messenger", Enabled: true, Director: "rules", Pack: "", Preset: "werkschaft-d1", StageScene: "off", WindowMode: "bottom", MessengerTheme: "default", StageSceneTod: "auto", StageSceneQuality: "balanced", AgentCooldownSeconds: 30, AgentHourlyCap: 20}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir()}
			path, err := wsconfig.GlobalPath(opts)
			if err != nil {
				t.Fatal(err)
			}
			mustWrite(t, filepath.Dir(path), filepath.Base(path), tc.overrides)
			got, err := dashboardCompanionConfig(catalog, opts)
			if err != nil || got != tc.want {
				t.Fatalf("config = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

func TestCompanionConfigMessengerTheme(t *testing.T) {
	t.Parallel()

	catalog, err := DashboardConfigCatalog("ws")
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"mint", "future", ""} {
		opts := wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir()}
		path, err := wsconfig.GlobalPath(opts)
		if err != nil {
			t.Fatal(err)
		}
		raw := fmt.Sprintf(`{"overrides":{"dashboard.companion_messenger_theme":%q}}`, value)
		mustWrite(t, filepath.Dir(path), filepath.Base(path), raw)
		got, err := dashboardCompanionConfig(catalog, opts)
		want := "default"
		if value == "mint" {
			want = value
		}
		if err != nil || got.MessengerTheme != want {
			t.Fatalf("projection = %+v, %v", got, err)
		}
		after, err := os.ReadFile(path)
		if err != nil || string(after) != raw {
			t.Fatalf("projection rewrote stored value: %s, %v", after, err)
		}
	}
}

func TestCompanionWardrobeConfig(t *testing.T) {
	t.Parallel()

	catalog, err := DashboardConfigCatalog("ws")
	if err != nil {
		t.Fatal(err)
	}
	pair := func(n int) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = fmt.Sprintf("s%d=a%d", i, i)
		}
		return strings.Join(parts, " ")
	}
	id64 := strings.Repeat("a", 64)
	accept := map[string][]string{
		wsdashboard.CompanionOutfitKey:      {"", "street", "a_b-c9", id64},
		wsdashboard.CompanionHairKey:        {"", "street"},
		wsdashboard.CompanionEyesKey:        {"", "street"},
		wsdashboard.CompanionAttachmentsKey: {"", "headdress=cap", "headdress=cap tail=none", pair(16)},
		wsdashboard.CompanionPaletteKey:     {"", "skin=#AABBCC", "skin=#AABBCC trim=#010203", "Skin=#aabbcc"},
	}
	reject := map[string][]string{
		wsdashboard.CompanionOutfitKey:      {"Street", "-x", id64 + "a", " street", "street ", "a b"},
		wsdashboard.CompanionHairKey:        {"Street", "-x", id64 + "a"},
		wsdashboard.CompanionEyesKey:        {"Street", "-x", id64 + "a"},
		wsdashboard.CompanionAttachmentsKey: {"headdress=cap  tail=x", "tail=", "tail", pair(17), " headdress=cap", "headdress=cap ", "Head=cap", "head=Cap"},
		wsdashboard.CompanionPaletteKey:     {"skin=#abc", "skin=red", "skin=#GGGGGG", " skin=#aabbcc", "skin=#aabbcc ", "skin=#aabbcc  trim=#010203"},
	}
	for key, values := range accept {
		for _, value := range values {
			if _, err := catalog.Validate(wsconfig.ScopeGlobal, wsconfigservice.Operation{Key: key, Action: "set", Value: value}); err != nil {
				t.Errorf("%s rejects %q: %v", key, value, err)
			}
		}
	}
	for key, values := range reject {
		for _, value := range values {
			if _, err := catalog.Validate(wsconfig.ScopeGlobal, wsconfigservice.Operation{Key: key, Action: "set", Value: value}); err == nil {
				t.Errorf("%s accepts %q", key, value)
			}
		}
	}

	opts := wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir()}
	path, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Dir(path), filepath.Base(path), `{"overrides":{"dashboard.companion_outfit":"street","dashboard.companion_hair":"bob",`+
		`"dashboard.companion_eyes":"wide","dashboard.companion_attachments":"headdress=cap tail=none","dashboard.companion_palette":"skin=#AABBCC"}}`)
	got, err := dashboardCompanionConfig(catalog, opts)
	if err != nil {
		t.Fatal(err)
	}
	if got.Outfit != "street" || got.Hair != "bob" || got.Eyes != "wide" ||
		got.Attachments != "headdress=cap tail=none" || got.Palette != "skin=#AABBCC" {
		t.Fatalf("wardrobe config = %+v", got)
	}
	mustWrite(t, filepath.Dir(path), filepath.Base(path), `{"overrides":{"dashboard.companion_outfit":"Street","dashboard.companion_hair":"-x",`+
		`"dashboard.companion_eyes":"a b","dashboard.companion_attachments":"tail=","dashboard.companion_palette":"skin=red"}}`)
	wsconfig.InvalidatePath(path) // Publish fixture bytes before checking value normalization.
	got, err = dashboardCompanionConfig(catalog, opts)
	if err != nil {
		t.Fatal(err)
	}
	if got.Outfit != "" || got.Hair != "" || got.Eyes != "" || got.Attachments != "" || got.Palette != "" {
		t.Fatalf("invalid stored wardrobe values did not fall back: %+v", got)
	}
}

func TestCompanionGlobalOnly(t *testing.T) {
	s := dashboardServer(t, dashboardPackages[0].dashboard)
	key, err := s.sessions.mint(s.root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	opts := s.configOptions()
	opts.RepoRoot = s.root
	project, err := wsconfig.Path(opts)
	if err != nil {
		t.Fatal(err)
	}
	repo, _ := wsconfig.RepoPath(opts)
	enabled := wsdashboard.CompanionEnabledKey
	for _, path := range []string{project, repo} {
		mustWrite(t, filepath.Dir(path), filepath.Base(path), `{"overrides":{"dashboard.companion_enabled":"true","dashboard.companion_agent_hourly_cap":"99"}}`)
	}
	if err := s.sessions.setOverride(key, enabled, "true"); err != nil {
		t.Fatal(err)
	}
	catalog, err := DashboardConfigCatalog("wsflow")
	if err != nil {
		t.Fatal(err)
	}
	tune := wsconfig.NewResolver(opts, nil, nil, nil)
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeProject, wsconfig.ScopeRepo, wsconfig.ScopeSession} {
		for _, item := range companionKeys {
			if !wsconfig.GlobalOnly(item) {
				t.Fatalf("%s is not registered global-only", item)
			}
			for _, action := range []string{"set", "reset"} {
				op := wsconfigservice.Operation{Key: item, Action: action}
				if action == "set" {
					op.Value = "ignored"
				}
				if _, err := catalog.Validate(scope, op); err != wsconfigservice.ErrScope {
					t.Errorf("%s %s in %s: %v, want scope refusal", item, action, scope, err)
				}
			}
			target := wsconfig.SetOptions{ExplicitScope: scope, SessionKey: key}
			if err := tune.Set(item, "ignored", target); err == nil || !strings.Contains(err.Error(), "global-only") {
				t.Errorf("%s set in %s: %v, want scope refusal", item, scope, err)
			}
			if err := tune.Unset(item, target); err == nil || !strings.Contains(err.Error(), "global-only") {
				t.Errorf("%s reset in %s: %v, want scope refusal", item, scope, err)
			}
		}
	}
	for _, want := range []bool{false, true} {
		got, err := s.resolveConfigGet(key, enabled)
		if err != nil || got.Value != want {
			t.Fatalf("resolved enabled = %v, %v; want %v", got.Value, err, want)
		}
		shell, err := dashboardCompanionConfig(catalog, opts)
		if err != nil || shell.Enabled != want || shell.AgentHourlyCap != 20 {
			t.Fatalf("shell = %+v, %v; want enabled %v and the default hourly cap 20 (project, repo, and session layers must not apply)", shell, err, want)
		}
		if !want {
			if err := tune.Set(enabled, "true", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tune.Set(wsdashboard.CompanionPackKey, "../invalid", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if got, err := dashboardCompanionConfig(catalog, opts); err != nil || got.Pack != "" {
		t.Fatalf("invalid persisted pack resolved to %q, %v", got.Pack, err)
	}
	path, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := tune.Set(enabled, "true", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) {
		t.Fatalf("unchanged tune replaced config: %v", err)
	}
}

func TestCompanionStdioHandoff(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if root := os.Getenv("WS_TEST_COMPANION_ROOT"); root != "" {
		t.Setenv("WS_CACHE_HOME", os.Getenv("WS_TEST_COMPANION_CACHE"))
		t.Setenv("WS_CONFIG_HOME", os.Getenv("WS_TEST_COMPANION_CONFIG"))
		t.Setenv(envConfigManifests, dashboardPackages[0].dashboard)
		s := NewServer(root, "test")
		defer s.Close()
		if err := s.ServeStdio(context.Background(), os.Stdin, os.Stdout); err != nil {
			t.Fatal(err)
		}
		return
	}
	opts := wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir()}
	root := t.TempDir()
	dir, err := wsdashboard.Dir(opts.CacheHome)
	if err != nil {
		t.Fatal(err)
	}
	backend, err := DashboardConfigBackend("ws", opts, NewDashboardSessionSource(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: dir, Home: t.TempDir(), Config: backend})
	if err != nil {
		t.Fatal(err)
	}
	defer daemon.Close()
	base := fmt.Sprintf("http://127.0.0.1:%d", daemon.Endpoint().Port)
	cookie := dashboardCookieForTest(t, daemon)
	open := func() *websocket.Conn {
		t.Helper()
		cfg, err := websocket.NewConfig("ws"+strings.TrimPrefix(base, "http")+"/rail/events", base)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Header.Set("Cookie", cookie.String())
		conn, err := websocket.DialConfig(cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	want := wsdashboard.CompanionConfig{Level: "off", Director: "rules", Pack: "", Preset: "werkschaft-d1", StageScene: "off", WindowMode: "bottom", MessengerTheme: "default", StageSceneTod: "auto", StageSceneQuality: "balanced", AgentCooldownSeconds: 30, AgentHourlyCap: 20}
	stream, disconnected := open(), open()
	expectCompanion(t, stream, want)
	expectCompanion(t, disconnected, want)
	_ = disconnected.Close()

	// The companion keys are global-only declared keys, so config.tune needs
	// a lead session_key; register one in the cache the stdio child shares.
	leadKey, err := (&sessionStore{cacheHome: opts.CacheHome}).mint(root, roleLead, "companion-stdio-parent")
	if err != nil {
		t.Fatal(err)
	}
	tune := func(configHome string, args map[string]any) {
		t.Helper()
		args["session_key"] = leadKey
		rawArgs, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCompanionStdioHandoff$")
		cmd.Env = append(os.Environ(), "WS_TEST_COMPANION_ROOT="+root,
			"WS_TEST_COMPANION_CACHE="+opts.CacheHome, "WS_TEST_COMPANION_CONFIG="+configHome)
		cmd.Stdin = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"config.tune","arguments":` + string(rawArgs) + "}}\n")
		raw, err := cmd.CombinedOutput()
		line, _, _ := strings.Cut(string(raw), "\n")
		var reply struct {
			Result *struct{ IsError bool } `json:"result"`
		}
		if err != nil || json.Unmarshal([]byte(line), &reply) != nil || reply.Result == nil || reply.Result.IsError {
			t.Fatalf("stdio config.tune: %v, %s", err, raw)
		}
	}
	tune(opts.ConfigHome, map[string]any{"key": "dashboard.companion_stage_scene", "value": "midwater"})
	want.StageScene = "midwater"
	expectCompanion(t, stream, want)

	tune(opts.ConfigHome, map[string]any{"key": "dashboard.companion_enabled", "value": "true"})
	want.Level, want.Enabled = "messenger", true
	expectCompanion(t, stream, want)
	reconnected := open()
	expectCompanion(t, reconnected, want)

	mutate := func(origin string) int {
		req := httptest.NewRequest(http.MethodPost, base+"/api/config/set", strings.NewReader(
			`{"scope":"global","key":"dashboard.companion_pack","value":"auto"}`))
		req.RemoteAddr = "127.0.0.1:12345"
		req.AddCookie(cookie)
		req.Header.Set("Origin", origin)
		out := httptest.NewRecorder()
		daemon.Handler().ServeHTTP(out, req)
		return out.Code
	}
	if code := mutate("http://example.test"); code != http.StatusForbidden {
		t.Fatalf("cross-origin companion mutation returned %d", code)
	}
	if code := mutate(base); code != http.StatusOK {
		t.Fatalf("trusted companion mutation returned %d", code)
	}
	want.Pack = "auto"
	expectCompanion(t, stream, want)
	expectCompanion(t, reconnected, want)

	tune(t.TempDir(), map[string]any{"key": "dashboard.companion_enabled", "value": "true"})
	tune(opts.ConfigHome, map[string]any{"key": "dashboard.companion_enabled", "reset": true})
	want.Level, want.Enabled = "off", false
	expectCompanion(t, stream, want)
	expectCompanion(t, reconnected, want)

	// A 0.51.0 stdio client's deprecated companion_mode write reaches the
	// daemon's shells the same way and resets the same way.
	tune(opts.ConfigHome, map[string]any{"key": "dashboard.companion_mode", "value": "full"})
	// The pack is stored now, so the legacy on picks avatar.
	want.Level, want.Enabled = "avatar", true
	expectCompanion(t, stream, want)
	expectCompanion(t, reconnected, want)
	tune(opts.ConfigHome, map[string]any{"key": "dashboard.companion_mode", "reset": true})
	want.Level, want.Enabled = "off", false
	expectCompanion(t, stream, want)
	expectCompanion(t, reconnected, want)

	for _, path := range []string{"/", "/api/config/snapshot"} {
		req := httptest.NewRequest(http.MethodGet, base+path, nil)
		req.RemoteAddr = "127.0.0.1:12345"
		req.AddCookie(cookie)
		out := httptest.NewRecorder()
		daemon.Handler().ServeHTTP(out, req)
		jsonConfig, _ := json.Marshal(want)
		if out.Code != http.StatusOK || !strings.Contains(out.Body.String(), string(jsonConfig)) {
			t.Fatalf("%s did not bootstrap %s (status %d)", path, jsonConfig, out.Code)
		}
	}
}

func expectCompanion(t *testing.T, conn *websocket.Conn, want wsdashboard.CompanionConfig) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	for {
		var frame struct {
			Event string          `json:"event"`
			Data  json.RawMessage `json:"data"`
		}
		var raw string
		if err := websocket.Message.Receive(conn, &raw); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(raw), &frame); err != nil {
			t.Fatal(err)
		}
		if frame.Event != "companion" {
			continue
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(frame.Data, &fields); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"outfit", "hair", "eyes", "attachments", "palette"} {
			if _, ok := fields[name]; !ok {
				t.Fatalf("companion event lacks %q: %s", name, raw)
			}
		}
		var got wsdashboard.CompanionConfig
		if err := json.Unmarshal(frame.Data, &got); err != nil || got != want {
			t.Fatalf("companion event = %s, %v; want %+v", raw, err, want)
		}
		return
	}
}

func TestCompanionSceneConfigValidationAndPreservation(t *testing.T) {
	t.Parallel()

	catalog, err := DashboardConfigCatalog("ws")
	if err != nil {
		t.Fatal(err)
	}
	for key, values := range map[string][]string{
		wsdashboard.CompanionWindowModeKey:        {"bottom", "scene-front", "menu-slot", "menu-full"},
		wsdashboard.CompanionStageSceneKey:        {"colosseum", "moraine"},
		wsdashboard.CompanionStageSceneTodKey:     {"auto", "day", "golden", "blue"},
		wsdashboard.CompanionStageSceneQualityKey: {"low", "balanced", "high"},
	} {
		for _, value := range values {
			if _, err := catalog.Validate(wsconfig.ScopeGlobal, wsconfigservice.Operation{Key: key, Action: "set", Value: value}); err != nil {
				t.Fatalf("%s=%s: %v", key, value, err)
			}
		}
		if _, err := catalog.Validate(wsconfig.ScopeGlobal, wsconfigservice.Operation{Key: key, Action: "set", Value: "unknown"}); err == nil {
			t.Fatalf("accepted unknown %s", key)
		}
		if _, err := catalog.Validate(wsconfig.ScopeProject, wsconfigservice.Operation{Key: key, Action: "set", Value: values[0]}); err == nil {
			t.Fatalf("accepted project %s", key)
		}
	}
	for _, value := range []string{"", "grand-rim", "outlook", "unknown", "future-view"} {
		if _, err := catalog.Validate(wsconfig.ScopeGlobal, wsconfigservice.Operation{Key: wsdashboard.CompanionStageSceneViewKey, Action: "set", Value: value}); err != nil {
			t.Fatalf("view %q: %v", value, err)
		}
	}
	opts := wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir()}
	path, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	raw := `{"overrides":{"dashboard.companion_stage_scene":"future-scene","dashboard.companion_stage_scene_view":"future-view","dashboard.companion_stage_scene_tod":"future-tod","dashboard.companion_stage_scene_quality":"future-quality","dashboard.companion_window_mode":"future-mode","dashboard.future_companion_key":"retained"}}`
	mustWrite(t, filepath.Dir(path), filepath.Base(path), raw)
	got, err := dashboardCompanionConfig(catalog, opts)
	if err != nil || got.WindowMode != "bottom" || got.StageSceneView != "future-view" || got.StageScene != "off" || got.StageSceneTod != "auto" || got.StageSceneQuality != "balanced" {
		t.Fatalf("fallback: %+v, %v", got, err)
	}
	stored, err := os.ReadFile(path)
	if err != nil || string(stored) != raw {
		t.Fatalf("read rewrote unknown overrides: %s, %v", stored, err)
	}

	// An unrelated old-style scalar write must preserve keys it does not interpret.
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	if err := resolver.Set(wsdashboard.CompanionDirectorKey, "rules", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	overrides, err := wsconfig.GlobalOverrides(opts)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		wsdashboard.CompanionWindowModeKey:        "future-mode",
		wsdashboard.CompanionStageSceneKey:        "future-scene",
		wsdashboard.CompanionStageSceneViewKey:    "future-view",
		wsdashboard.CompanionStageSceneTodKey:     "future-tod",
		wsdashboard.CompanionStageSceneQualityKey: "future-quality",
		"dashboard.future_companion_key":          "retained",
	} {
		if overrides[key] != want {
			t.Fatalf("write lost %s: %v", key, overrides)
		}
	}
	for _, scene := range []string{"colosseum", "moraine"} {
		mustWrite(t, filepath.Dir(path), filepath.Base(path), `{"overrides":{"dashboard.companion_stage_scene":"`+scene+`","dashboard.companion_stage_scene_tod":"blue","dashboard.companion_stage_scene_quality":"high"}}`)
		wsconfig.InvalidatePath(path) // Publish fixture bytes before checking value normalization.
		got, err := dashboardCompanionConfig(catalog, opts)
		if err != nil || got.WindowMode != "bottom" || got.StageScene != scene || got.StageSceneTod != "blue" || got.StageSceneQuality != "high" {
			t.Fatalf("scene: %+v, %v", got, err)
		}
	}
}
