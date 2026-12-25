package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// Ticket 261225-bug-config-tune-declared-global-only-lead-authority (#417):
// a global-only declared config key (manifest, extraDeclaredConfigKeys, or a
// registry row built from declaredConfigKey.entry()) is a machine-wide write,
// so config.tune demands a lead session_key for it. Keyless and unknown-key
// local calls skip roleAllowsTool, so the handler gate is their only guard.

// configTuneLeadKey registers a lead-scoped session key in s's session store.
// It carries a parent so the key is not a top-level lead: a keyed call then
// skips dashboard and mailbox registration, which these config tests do not
// exercise. requireLeadSessionKey admits any lead-scoped key.
func configTuneLeadKey(t *testing.T, s *Server) string {
	t.Helper()
	key, err := s.sessions.mint(s.root, roleLead, "config-tune-test-parent")
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// declaredGlobalOnlyMatrix is the set of declared global-only keys the
// refusal and lead-path tests write, with a value each accepts.
func declaredGlobalOnlyMatrix(t *testing.T) []struct{ key, value string } {
	t.Helper()
	name := "codex-fixture"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	exe := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return []struct{ key, value string }{
		{wsconfig.ComputerUsePathKey, filepath.Join(t.TempDir(), "gotto-hando")},
		{wsconfig.ComputerUseMirrorKey, "https://mirror.example.test/gotto-hando"},
		{"dashboard.harness_binary_codex", exe},
		{DashboardLANKey, "true"},
	}
}

// globalConfigState is the persisted global config file and the resolved
// value of each watched key: a refused write must change neither.
type globalConfigState struct {
	exists bool
	raw    string
	values map[string]string
}

func snapshotGlobalConfig(t *testing.T, s *Server, keys ...string) globalConfigState {
	t.Helper()
	path, err := wsconfig.GlobalPath(s.configOptions())
	if err != nil {
		t.Fatal(err)
	}
	state := globalConfigState{values: map[string]string{}}
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		state.exists, state.raw = true, string(raw)
	case !os.IsNotExist(err):
		t.Fatal(err)
	}
	for _, key := range keys {
		got, err := s.resolveConfigGet("", key)
		if err != nil {
			t.Fatalf("config.get %s: %v", key, err)
		}
		state.values[key] = fmt.Sprint(got.Value)
	}
	return state
}

func assertGlobalConfigUnchanged(t *testing.T, label string, before, after globalConfigState) {
	t.Helper()
	if before.exists != after.exists || before.raw != after.raw {
		t.Errorf("%s: global config changed (exists %v -> %v):\nbefore %s\nafter  %s", label, before.exists, after.exists, before.raw, after.raw)
	}
	for key, value := range before.values {
		if after.values[key] != value {
			t.Errorf("%s: %s resolved %q -> %q", label, key, value, after.values[key])
		}
	}
}

// configTuneCall runs config.tune through the full tools/call dispatch.
func configTuneCall(s *Server, args map[string]any) response {
	return s.callTool(context.Background(), doRequest(json.RawMessage("1"), "config.tune", args, nil))
}

func TestDeclaredGlobalOnlyEntriesRequireLeadAuthority(t *testing.T) {
	t.Parallel()
	covered := map[string]bool{}
	check := func(origin string, entry configKeyEntry) {
		t.Helper()
		if !wsconfig.GlobalOnly(entry.Key) {
			return
		}
		covered[entry.Key] = true
		// A row that sets the flag explicitly passes either way; only a
		// missing flag fails.
		if !entry.RequiresLeadAuthority {
			t.Errorf("%s %s is global-only but RequiresLeadAuthority is false", origin, entry.Key)
		}
	}
	for _, entry := range configRegistry {
		check("configRegistry", entry)
	}
	for _, k := range extraDeclaredConfigKeys() {
		check("extraDeclaredConfigKeys", k.entry())
	}
	// The dashboard manifest is launcher-loaded from a shipped file, so its
	// global-only keys project from the key name alone.
	for key := range manifestGlobalOnlyKeys {
		if !wsconfig.GlobalOnly(key) {
			t.Errorf("manifestGlobalOnlyKeys %s is not registered global-only", key)
		}
		check("manifestGlobalOnlyKeys", declaredConfigKey{Key: key}.entry())
	}
	// Every key the shipped dashboard manifest declares, as loaded.
	shipped := loadDeclaredConfig(dashboardPackages[0].dashboard)
	if len(shipped.rejected) != 0 || len(shipped.keys) == 0 {
		t.Fatalf("shipped dashboard manifest: %d keys, rejected %v", len(shipped.keys), shipped.rejected)
	}
	for _, k := range shipped.sortedKeys() {
		entry := k.entry()
		check("shipped dashboard manifest", entry)
		if !wsconfig.GlobalOnly(k.Key) && entry.RequiresLeadAuthority {
			t.Errorf("shipped dashboard manifest %s is not global-only but requires lead authority", k.Key)
		}
	}
	for _, key := range []string{wsconfig.ComputerUsePathKey, wsconfig.ComputerUseMirrorKey, "dashboard.harness_binary_claude", "dashboard.harness_binary_codex", "dashboard.harness_binary_agy"} {
		if !covered[key] {
			t.Errorf("%s was not covered by the invariant walk", key)
		}
	}

	// Non-global-only declared keys keep the flag off.
	for _, key := range []string{DashboardEnabledKey, DashboardPortKey} {
		k, ok := shipped.lookup(key)
		if !ok {
			t.Fatalf("%s is not declared by the shipped dashboard manifest", key)
		}
		if wsconfig.GlobalOnly(key) || k.entry().RequiresLeadAuthority {
			t.Errorf("%s: GlobalOnly=%v RequiresLeadAuthority=%v, want both false", key, wsconfig.GlobalOnly(key), k.entry().RequiresLeadAuthority)
		}
	}
	acme := loadDeclaredConfig(writeManifest(t, "acme.json", testManifest))
	for _, k := range acme.sortedKeys() {
		if k.entry().RequiresLeadAuthority {
			t.Errorf("synthetic %s requires lead authority", k.Key)
		}
	}
	if (declaredConfigKey{Key: "acme.synthetic", DefaultScope: wsconfig.ScopeGlobal}).entry().RequiresLeadAuthority {
		t.Error("a non-global-only declared key with a global default scope requires lead authority")
	}

	// Walk wsconfig's whole global-only set: every key is either covered
	// above or a documented exemption config.tune never writes.
	exempt := map[string]string{
		// No configRegistry or extraDeclaredConfigKeys row: config.tune
		// answers unknown key (asserted below).
		wsconfig.ItemWorkflowSkepticalPosture: "unknown config key",
		// handleConfigTune refuses it before any write.
		wsconfig.ItemCompanionWorkBinding: "read-only here",
	}
	var walked []string
	for _, key := range wsconfig.RegisteredItemKeys() {
		if !wsconfig.GlobalOnly(key) || covered[key] {
			continue
		}
		if _, ok := exempt[key]; ok {
			continue
		}
		// agent.harness_instructions.* is refused outright by handleConfigTune.
		if strings.HasPrefix(key, wsconfig.HarnessInstructionsPrefix) {
			continue
		}
		walked = append(walked, key)
	}
	sort.Strings(walked)
	for _, key := range walked {
		entry, ok := resolveConfigEntryForKey(key)
		if !ok {
			t.Errorf("wsconfig global-only %s has no config.tune row and no documented exemption", key)
			continue
		}
		check("resolveConfigEntryForKey", entry)
	}
	if _, ok := resolveConfigEntryForKey(wsconfig.ItemWorkflowSkepticalPosture); ok {
		t.Errorf("%s resolves a config.tune row; it must stay unexposed", wsconfig.ItemWorkflowSkepticalPosture)
	}

	// The exemptions are refused by config.tune even for a lead key, with
	// zero write.
	s, _, lead := newParallelManifestServer(t, dashboardPackages[0].dashboard)
	if _, ok := s.declared.lookup(wsconfig.ItemWorkflowSkepticalPosture); ok {
		t.Errorf("%s is manifest-declared; it must stay unexposed", wsconfig.ItemWorkflowSkepticalPosture)
	}
	exempt[wsconfig.HarnessInstructionsPrefix+"claude"] = "Settings page"
	for key, want := range exempt {
		before := snapshotGlobalConfig(t, s)
		resp := configTuneCall(s, map[string]any{"key": key, "value": "x", "session_key": lead})
		if text := doResponseText(resp); !responseIsError(resp) || !strings.Contains(text, want) {
			t.Errorf("config.tune %s with a lead key = %q, want a refusal containing %q", key, text, want)
		}
		assertGlobalConfigUnchanged(t, "exempt "+key, before, snapshotGlobalConfig(t, s))
	}
}

func TestConfigTuneDeclaredGlobalOnlyRefusalMatrix(t *testing.T) {
	t.Parallel()
	s, root, _ := newParallelManifestServer(t, dashboardPackages[0].dashboard)
	delegate, err := s.sessions.mint(root, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := s.sessions.mint(root, roleLeaf, "")
	if err != nil {
		t.Fatal(err)
	}
	matrix := declaredGlobalOnlyMatrix(t)
	var keys []string
	for _, tc := range matrix {
		entry, ok := resolveConfigEntryForKey(tc.key)
		if !ok {
			declared, isDeclared := s.declared.lookup(tc.key)
			if !isDeclared {
				t.Fatalf("%s does not resolve on the dashboard-manifest server", tc.key)
			}
			entry = declared.entry()
		}
		if !entry.RequiresLeadAuthority || entry.Declared == nil {
			t.Fatalf("%s: RequiresLeadAuthority=%v declared=%v, want a lead-authority declared row", tc.key, entry.RequiresLeadAuthority, entry.Declared != nil)
		}
		keys = append(keys, tc.key)
	}

	for _, tc := range matrix {
		for _, caller := range []struct {
			name string
			key  any // nil omits session_key
			want []string
		}{
			{"omitted", nil, []string{"session_key is required"}},
			{"blank", "  ", []string{"session_key is required"}},
			{"unknown", "ws-unknown-417-session-key", []string{"unknown_session"}},
			// The role gate may refuse a lead-only tool before the handler;
			// either refusal is a pre-write refusal.
			{"delegate", delegate, []string{"must belong to a lead session", "tool not available"}},
			{"leaf", leaf, []string{"must belong to a lead session", "tool not available"}},
		} {
			label := tc.key + "/" + caller.name
			args := map[string]any{"key": tc.key, "value": tc.value}
			if caller.key != nil {
				args["session_key"] = caller.key
			}
			before := snapshotGlobalConfig(t, s, keys...)
			resp := configTuneCall(s, args)
			text := doResponseText(resp)
			if !responseIsError(resp) || !containsAny(text, caller.want) {
				t.Errorf("%s: config.tune = %q, want a refusal containing one of %q", label, text, caller.want)
			}
			assertGlobalConfigUnchanged(t, label, before, snapshotGlobalConfig(t, s, keys...))
		}
		// The handler gate holds on its own for non-lead keys, behind any
		// role gate.
		for _, caller := range []struct{ name, key string }{{"delegate", delegate}, {"leaf", leaf}} {
			label := tc.key + "/handler-" + caller.name
			before := snapshotGlobalConfig(t, s, keys...)
			resp := s.handleConfigTune(json.RawMessage("1"), map[string]any{"key": tc.key, "value": tc.value, "session_key": caller.key})
			if text := doResponseText(resp); !responseIsError(resp) || !strings.Contains(text, "config.tune: session_key must belong to a lead session") {
				t.Errorf("%s: handleConfigTune = %q, want the lead-session refusal", label, text)
			}
			assertGlobalConfigUnchanged(t, label, before, snapshotGlobalConfig(t, s, keys...))
		}
	}
}

func containsAny(text string, wants []string) bool {
	for _, want := range wants {
		if strings.Contains(text, want) {
			return true
		}
	}
	return false
}

func TestConfigTuneDeclaredGlobalOnlyLeadPaths(t *testing.T) {
	// Not parallel: the hosted connection reads its identity from the
	// process environment (hostedSessionEnv).
	t.Run("registered lead key", func(t *testing.T) {
		s, _, _ := newParallelManifestServer(t, dashboardPackages[0].dashboard)
		lead := configTuneLeadKey(t, s)
		for _, tc := range declaredGlobalOnlyMatrix(t) {
			resp := configTuneCall(s, map[string]any{"key": tc.key, "value": tc.value, "session_key": lead})
			if responseIsError(resp) {
				t.Fatalf("config.tune %s with a lead key: %s", tc.key, doResponseText(resp))
			}
			if got, ok := wsconfig.GlobalOverride(s.configOptions(), tc.key); !ok || got != tc.value {
				t.Errorf("%s global override = %q, %v; want %q", tc.key, got, ok, tc.value)
			}
			if got, err := s.resolveConfigGet("", tc.key); err != nil || fmt.Sprint(got.Value) != tc.value {
				t.Errorf("%s resolved = %v, %v; want %q", tc.key, got.Value, err, tc.value)
			}
		}
	})

	t.Run("hosted lead omits session_key", func(t *testing.T) {
		useLeadProfile(t)
		t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
		t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
		t.Setenv(envConfigManifests, "")
		t.Setenv(envHostedSession, "")
		t.Setenv(envHostedSessionKey, "")
		root := t.TempDir()
		initGit(t, root)
		hosted, err := NewAgentKeyStore().MintLead(root)
		if err != nil {
			t.Fatal(err)
		}
		hostedSessionEnv(t, hosted)
		s := NewServer(root, "test")
		t.Cleanup(s.Close)
		if s.hostedSessionKey() != hosted {
			t.Fatal("precondition: the connection is the hosted session's")
		}
		for i, tc := range []struct {
			key, value string
			sessionKey any // nil omits session_key
		}{
			{wsconfig.ComputerUsePathKey, filepath.Join(t.TempDir(), "gotto-hando"), nil},
			{wsconfig.ComputerUseMirrorKey, "https://mirror.example.test/hosted", ""},
		} {
			args := map[string]any{"key": tc.key, "value": tc.value}
			if tc.sessionKey != nil {
				args["session_key"] = tc.sessionKey
			}
			resp := callToolOnce(t, s, 10+i, "config.tune", args)
			if toolIsError(t, resp) {
				t.Fatalf("hosted config.tune %s (session_key %v): %s", tc.key, tc.sessionKey, resp)
			}
			if got, ok := wsconfig.GlobalOverride(s.configOptions(), tc.key); !ok || got != tc.value {
				t.Errorf("hosted %s global override = %q, %v; want %q", tc.key, got, ok, tc.value)
			}
		}
	})

	t.Run("non-global-only declared keys stay keyless", func(t *testing.T) {
		s, _, _ := newParallelManifestServer(t, dashboardPackages[0].dashboard)
		for _, tc := range []struct{ key, value string }{{DashboardPortKey, "7431"}, {"acme.limit", "4"}} {
			k, ok := s.declared.lookup(tc.key)
			if !ok || k.entry().RequiresLeadAuthority {
				t.Fatalf("%s: declared %v, RequiresLeadAuthority %v", tc.key, ok, k.entry().RequiresLeadAuthority)
			}
			// A keyless project write has no clone anchor, so write the
			// global scope: even a machine-wide write of a key that is not
			// global-only needs no lead key.
			resp := configTuneCall(s, map[string]any{"key": tc.key, "value": tc.value, "scope": "global"})
			if responseIsError(resp) {
				t.Fatalf("keyless config.tune %s: %s", tc.key, doResponseText(resp))
			}
			if got, ok := wsconfig.GlobalOverride(s.configOptions(), tc.key); !ok || got != tc.value {
				t.Errorf("%s global override = %q, %v; want %q", tc.key, got, ok, tc.value)
			}
			if got, err := s.resolveConfigGet("", tc.key); err != nil || fmt.Sprint(got.Value) != tc.value {
				t.Errorf("%s resolved = %v, %v; want %q", tc.key, got.Value, err, tc.value)
			}
		}
	})
}

func TestDoConfigTuneDeclaredGlobalOnlyMatrix(t *testing.T) {
	t.Parallel()
	s, root, _ := newParallelManifestServer(t, dashboardPackages[0].dashboard)
	lead := configTuneLeadKey(t, s)
	delegate, err := s.sessions.mint(root, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := s.sessions.mint(root, roleLeaf, "")
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{wsconfig.ComputerUseMirrorKey, "dashboard.harness_binary_codex"}
	exe := ""
	for _, tc := range declaredGlobalOnlyMatrix(t) {
		if tc.key == "dashboard.harness_binary_codex" {
			exe = tc.value
		}
	}
	script := func(key, value, innerKey string) string {
		return fmt.Sprintf(`ws.config.tune({key:%q,value:%q,session_key:%q}); return "ok";`, key, value, innerKey)
	}

	for _, tc := range []struct {
		name, outer, inner string
		want               []string
	}{
		{"blank outer and inner", "", "", []string{"session_key is required"}},
		{"unknown inner", lead, "ws-unknown-417-session-key", []string{"unknown_session"}},
		{"delegate inner", lead, delegate, []string{"must belong to a lead session", "tool not available"}},
		{"leaf inner", lead, leaf, []string{"must belong to a lead session", "tool not available"}},
		{"delegate outer autofill", delegate, "", []string{"must belong to a lead session", "tool not available"}},
	} {
		for _, target := range []struct{ key, value string }{{wsconfig.ComputerUseMirrorKey, "https://mirror.example.test/do"}, {"dashboard.harness_binary_codex", exe}} {
			label := tc.name + "/" + target.key
			before := snapshotGlobalConfig(t, s, keys...)
			resp := runDo(t, s, tc.outer, script(target.key, target.value, tc.inner))
			if text := doResponseText(resp); !responseIsError(resp) || !containsAny(text, tc.want) {
				t.Errorf("%s: ws/do = %q, want a refusal containing one of %q", label, text, tc.want)
			}
			assertGlobalConfigUnchanged(t, label, before, snapshotGlobalConfig(t, s, keys...))
		}
	}

	for _, tc := range []struct{ name, outer, inner, value string }{
		{"lead outer autofills blank inner", lead, "", "https://mirror.example.test/autofill"},
		{"explicit lead inner", "", lead, "https://mirror.example.test/explicit"},
	} {
		resp := runDo(t, s, tc.outer, script(wsconfig.ComputerUseMirrorKey, tc.value, tc.inner))
		if responseIsError(resp) {
			t.Fatalf("%s: ws/do refused: %s", tc.name, doResponseText(resp))
		}
		if got, ok := wsconfig.GlobalOverride(s.configOptions(), wsconfig.ComputerUseMirrorKey); !ok || got != tc.value {
			t.Errorf("%s: global override = %q, %v; want %q", tc.name, got, ok, tc.value)
		}
	}
}
