package mcp

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

func setPrepareMode(t *testing.T, s *Server, key, mode string, scope wsconfig.Scope) {
	t.Helper()
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	if err := resolver.Set(wsconfig.ItemPrepareMode, mode, wsconfig.SetOptions{ExplicitScope: scope, SessionKey: key}); err != nil {
		t.Fatal(err)
	}
}

// prepareWireNames returns the tools/list names of s.
func prepareWireNames(t *testing.T, s *Server) map[string]bool {
	t.Helper()
	var resp struct {
		Result struct {
			Tools []map[string]any `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(callToolsList(t, s)), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Result.Tools) == 0 {
		t.Fatal("tools/list is empty")
	}
	return discoveryToolNames(resp.Result.Tools)
}

// Every surface that can offer prepare follows prepare.mode, in both
// directions, without a reconnect.
func TestPrepareVisibilityFollowsMode(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
	bindPrepareTestCapabilities(t, s, f.hosted)
	key := f.hosted
	check := func(stage string, want bool) (codeCatalogKey, codeSurfaceKey) {
		t.Helper()
		entry, found := s.lookupSession(key)
		if !found {
			t.Fatal("no session")
		}
		for surface, got := range map[string]bool{
			"tools/list":     prepareWireNames(t, s)[prepareTool],
			"call discovery": discoveryToolNames(s.callDiscoveryTools(key, entry, found))[prepareTool],
			"code mode":      discoveryToolNames(s.codeModeDiscoveryTools(key, entry, found))[prepareTool],
			"ws/do binding":  !strings.Contains(doResponseText(runDo(t, s, key, `return ws.prepare({intent: "x"})`)), "static validation failed"),
		} {
			if got != want {
				t.Errorf("%s: prepare on %s = %t, want %t", stage, surface, got, want)
			}
		}
		return s.codeModeCapabilityKeys(key, entry, found)
	}

	offCatalog, offSurface := check("builtin", false)
	for _, mode := range []string{PrepareModeShadow, PrepareModeWarn, PrepareModeEnforce} {
		setPrepareMode(t, s, key, mode, wsconfig.ScopeProject)
		ck, sk := check(mode, true)
		if reflect.DeepEqual(ck, offCatalog) || reflect.DeepEqual(sk, offSurface) {
			t.Errorf("%s keeps the cached off-mode catalog", mode)
		}
	}
	// A session override wins over the project value.
	setPrepareMode(t, s, key, PrepareModeOff, wsconfig.ScopeSession)
	ck, sk := check("session off", false)
	if !reflect.DeepEqual(ck, offCatalog) || !reflect.DeepEqual(sk, offSurface) {
		t.Error("turning prepare off does not restore the off-mode catalog keys")
	}
}

func TestPrepareOffCallRefusedWithoutSideEffects(t *testing.T) {
	t.Parallel()
	s, _, lead := newParallelManifestServer(t)
	args := map[string]any{"session_key": lead, "intent": "fix the parser"}
	before, _ := s.lookupSession(lead)
	resp := s.callTool(context.Background(), doRequest(json.RawMessage("1"), prepareTool, args, map[string]any{"x-codex-turn-metadata": map[string]any{}}))
	if !responseIsError(resp) || !strings.HasPrefix(doResponseText(resp), "prepare_disabled: ") {
		t.Fatalf("off-mode call = %q", doResponseText(resp))
	}
	if after, _ := s.lookupSession(lead); !reflect.DeepEqual(after, before) {
		t.Errorf("off-mode call changed the session: %+v -> %+v", before, after)
	}
	s.rootMu.Lock()
	harness := s.sessionHarness
	s.rootMu.Unlock()
	if harness != "" {
		t.Errorf("off-mode call recorded harness %q", harness)
	}

	// A keyless call and a call from ws/do are refused too.
	if text := doResponseText(s.callTool(context.Background(), doRequest(json.RawMessage("2"), prepareTool, map[string]any{"intent": "x"}, nil))); !strings.HasPrefix(text, "prepare_disabled: ") {
		t.Errorf("keyless off-mode call = %q", text)
	}
	if resp := runDo(t, s, lead, `return ws.prepare({intent: "x"})`); !responseIsError(resp) {
		t.Errorf("ws/do reached prepare while off: %q", doResponseText(resp))
	}

	setPrepareMode(t, s, lead, PrepareModeShadow, wsconfig.ScopeSession)
	if text := doResponseText(s.callTool(context.Background(), doRequest(json.RawMessage("3"), prepareTool, args, nil))); strings.Contains(text, "prepare_disabled") {
		t.Errorf("shadow call still refused: %q", text)
	}
}

// Workers may call prepare whatever their write authority is.
func TestPrepareIsChildSafe(t *testing.T) {
	t.Parallel()
	if !slices.Contains(wsagent.ChildSafeWSTools, prepareTool) {
		t.Fatal("prepare is not in the child-safe tools")
	}
	for _, scope := range []toolRole{roleLead, roleDelegate, roleLeaf} {
		if !roleAllowsTool(scope, prepareTool) {
			t.Errorf("%s may not call prepare", scope)
		}
	}
}

// Discovery and settings offer all four modes. Mode writes remain valid;
// active warn/grace calls report preparation separately from their values.
func TestPrepareModeOffersAllFourModes(t *testing.T) {
	t.Parallel()
	offered := []string{PrepareModeOff, PrepareModeShadow, PrepareModeWarn, PrepareModeEnforce}
	entry := registryEntryByKey(wsconfig.ItemPrepareMode)
	if entry.HiddenFromDiscovery() || registryEntryByKey(wsconfig.ItemPrepareTimeoutSec).HiddenFromDiscovery() {
		t.Fatal("prepare settings are hidden from discovery")
	}
	if len(entry.ValueFields) != 1 || !slices.Equal(entry.ValueFields[0].Enum, offered) {
		t.Fatalf("prepare.mode value fields = %+v, want %v", entry.ValueFields, offered)
	}
	for _, pkg := range []string{"ws", "wsflow"} {
		catalog, err := DashboardConfigCatalog(pkg)
		if err != nil {
			t.Fatal(err)
		}
		layers := wsconfigservice.Layers{SessionAvailable: true, Files: map[wsconfig.Scope]wsconfig.Config{wsconfig.ScopeGlobal: {}}}
		if got := catalog.Entry(wsconfig.ItemPrepareMode, nil, wsconfig.ScopeGlobal, layers).Enum; !slices.Equal(got, offered) {
			t.Errorf("%s settings page choices = %v, want %v", pkg, got, offered)
		}
	}

	s, _, lead := newParallelManifestServer(t)
	bindPrepareTestCapabilities(t, s, lead)
	list := keyedCall(t, s, 954000, lead, "config.list", map[string]any{"format": "json"})
	if out := toolText(t, list); toolIsError(t, list) || !strings.Contains(out, wsconfig.ItemPrepareMode) || !strings.Contains(out, wsconfig.ItemPrepareTimeoutSec) || !strings.Contains(out, PrepareModeWarn+`"`) || !strings.Contains(out, PrepareModeEnforce+`"`) {
		t.Fatalf("config.list does not offer the prepare settings as expected:\n%s", out)
	}

	contents := func(raw string, wantWarning bool) []contentBlock {
		t.Helper()
		var resp response
		if err := json.Unmarshal([]byte(raw), &resp); err != nil || responseIsError(resp) {
			t.Fatalf("settings call failed: %v %s", err, raw)
		}
		blocks := doContentBlocks(resp.Result.(map[string]any)["content"])
		want := 1
		if wantWarning {
			want = 2
		}
		if len(blocks) != want || strings.Contains(blocks[0].Text, "warning:") {
			t.Fatalf("settings value/warning blocks: %+v", blocks)
		}
		if wantWarning && !strings.HasPrefix(blocks[1].Text, "prepare_warning:") {
			t.Fatalf("missing separate preparation warning: %+v", blocks)
		}
		return blocks
	}
	for i, mode := range offered {
		resp := keyedCall(t, s, 954010+2*i, lead, "config.tune", map[string]any{"key": wsconfig.ItemPrepareMode, "value": mode})
		// Admission uses the previous mode. The final write enters from warn;
		// earlier writes enter from off/shadow.
		contents(resp, i == 3)
		raw := keyedCall(t, s, 954011+2*i, lead, "config.get", map[string]any{"key": wsconfig.ItemPrepareMode, "format": "json"})
		blocks := contents(raw, mode == PrepareModeWarn || mode == PrepareModeEnforce)
		var got configGetResult
		if err := json.Unmarshal([]byte(blocks[0].Text), &got); err != nil || got.Value != mode {
			t.Errorf("stored prepare.mode = %+v, error=%v, want %s", got, err, mode)
		}
	}
}
