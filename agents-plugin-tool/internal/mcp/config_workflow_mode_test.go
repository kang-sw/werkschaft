package mcp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// workflowModeGet reads workflow.mode through config.get (JSON) for the
// given session key and pins both the value and its winning scope.
func workflowModeGet(t *testing.T, server *Server, id int, sessionKey, wantValue, wantScope string) {
	t.Helper()
	got := configGetJSON(t, server, id, map[string]any{"key": wsconfig.ItemWorkflowMode, "session_key": sessionKey})
	if got.Value != wantValue || got.Scope != wantScope {
		t.Fatalf("config.get workflow.mode = %q/%q, want %q/%q", got.Value, got.Scope, wantValue, wantScope)
	}
}

// workflowModeTuneOK tunes workflow.mode as the lead and returns the reply
// text; workflowModeTuneErr asserts a refused tune instead.
func workflowModeTuneOK(t *testing.T, server *Server, id int, sessionKey string, args map[string]any) string {
	t.Helper()
	args["key"] = wsconfig.ItemWorkflowMode
	resp := keyedCall(t, server, id, sessionKey, "config.tune", args)
	if toolIsError(t, resp) {
		t.Fatalf("config.tune workflow.mode(%v) failed: %s", args, toolText(t, resp))
	}
	return toolText(t, resp)
}

func workflowModeTuneErr(t *testing.T, server *Server, id int, sessionKey string, args map[string]any, want string) {
	t.Helper()
	resp := keyedCall(t, server, id, sessionKey, "config.tune", args)
	if !toolIsError(t, resp) || !strings.Contains(toolText(t, resp), want) {
		t.Fatalf("config.tune(%v) = %s, want error containing %q", args, resp, want)
	}
}

// assertWorkflowModeFileOverrides reads a scope file's raw overrides and
// pins the bare workflow.mode string with no harness-bucketed siblings.
func assertWorkflowModeFileOverrides(t *testing.T, path, want string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var members struct {
		Overrides map[string]json.RawMessage `json:"overrides"`
	}
	if err := json.Unmarshal(raw, &members); err != nil {
		t.Fatalf("%s: %v\n%s", path, err, raw)
	}
	modeRaw, ok := members.Overrides[wsconfig.ItemWorkflowMode]
	if !ok {
		t.Fatalf("%s overrides = %v, want bare %s\n%s", path, members.Overrides, wsconfig.ItemWorkflowMode, raw)
	}
	var mode string
	if err := json.Unmarshal(modeRaw, &mode); err != nil || mode != want {
		t.Fatalf("%s workflow.mode = %s (%v), want plain string %q", path, modeRaw, err, want)
	}
	for key := range members.Overrides {
		if strings.HasPrefix(key, wsconfig.ItemWorkflowMode+".") {
			t.Fatalf("%s carries harness-bucketed override %q\n%s", path, key, raw)
		}
	}
}

// TestWorkflowModeConfigTuneGetRoundTripFourScopes drives the real lead
// config.tune/config.get path through every scope (session writes go through
// the production sessionConfigAdapter over the real session store): the
// scope-less write lands in global, higher scopes shadow lower ones, and
// each reset steps the effective value back down to builtin. The two enum
// values alternate per layer so every step changes the winning scope.
func TestWorkflowModeConfigTuneGetRoundTripFourScopes(t *testing.T) {
	server, root, key := profileServer(t)
	adapter := sessionConfigAdapter{s: server.sessions}
	nextID := 962000
	callID := func() int { nextID++; return nextID }

	workflowModeGet(t, server, callID(), key, "wsflow", "builtin")

	// Scope-less write: the declared default scope is global.
	if text := workflowModeTuneOK(t, server, callID(), key, map[string]any{"value": "vanilla"}); !strings.Contains(text, "workflow.mode: vanilla [scope:global]") {
		t.Fatalf("global tune reply = %q", text)
	}
	workflowModeGet(t, server, callID(), key, "vanilla", "global")

	workflowModeTuneOK(t, server, callID(), key, map[string]any{"value": "wsflow", "scope": "repo"})
	workflowModeGet(t, server, callID(), key, "wsflow", "repo")

	// A harness selector is accepted but never buckets this key.
	workflowModeTuneOK(t, server, callID(), key, map[string]any{"value": "vanilla", "scope": "project", "harness": "claude"})
	workflowModeGet(t, server, callID(), key, "vanilla", "project")

	workflowModeTuneOK(t, server, callID(), key, map[string]any{"value": "wsflow", "scope": "session"})
	workflowModeGet(t, server, callID(), key, "wsflow", "session")

	// The real SessionWriter path stored the bare key on the session record.
	if value, ok := adapter.GetOverride(key, wsconfig.ItemWorkflowMode); !ok || value != "wsflow" {
		t.Fatalf("session adapter override = %q/%t, want wsflow/true", value, ok)
	}
	for _, stored := range adapter.ListOverrideKeys(key) {
		if strings.HasPrefix(stored, wsconfig.ItemWorkflowMode+".") {
			t.Fatalf("session record carries harness-bucketed key %q", stored)
		}
	}

	// Every file layer holds the bare string; no bucket spellings anywhere.
	globalPath, err := wsconfig.GlobalPath(wsconfig.Options{ConfigHome: os.Getenv(wsconfig.EnvConfigHome)})
	if err != nil {
		t.Fatal(err)
	}
	assertWorkflowModeFileOverrides(t, globalPath, "vanilla")
	assertWorkflowModeFileOverrides(t, filepath.Join(root, ".ws-workflow", "config.json"), "wsflow")
	projectPath, err := wsconfig.Path(server.sessionConfigOptions(key))
	if err != nil {
		t.Fatal(err)
	}
	assertWorkflowModeFileOverrides(t, projectPath, "vanilla")

	// A second lead session on the same server shares the file layers but
	// not the first session's session-scope value.
	otherKey, _ := parseLoginResponse(t, callLogin(t, server, callID(), root, nil))
	workflowModeGet(t, server, callID(), otherKey, "vanilla", "project")
	if _, ok := adapter.GetOverride(otherKey, wsconfig.ItemWorkflowMode); ok {
		t.Fatal("second lead session sees the first session's session-scope workflow.mode")
	}

	// Resets step down one layer at a time; values are canonicalized on the
	// way in (trimmed, lower-cased) before storage.
	reset := func(scope string) {
		t.Helper()
		args := map[string]any{"reset": true}
		if scope != "" {
			args["scope"] = scope
		}
		workflowModeTuneOK(t, server, callID(), key, args)
	}
	reset("session")
	workflowModeGet(t, server, callID(), key, "vanilla", "project")
	reset("project")
	workflowModeGet(t, server, callID(), key, "wsflow", "repo")
	reset("repo")
	workflowModeGet(t, server, callID(), key, "vanilla", "global")
	reset("")
	workflowModeGet(t, server, callID(), key, "wsflow", "builtin")

	workflowModeTuneOK(t, server, callID(), key, map[string]any{"value": " VANILLA ", "scope": "session"})
	workflowModeGet(t, server, callID(), key, "vanilla", "session")
	if value, ok := adapter.GetOverride(key, wsconfig.ItemWorkflowMode); !ok || value != "vanilla" {
		t.Fatalf("canonical session override = %q/%t, want stored vanilla", value, ok)
	}
	reset("session")
	workflowModeGet(t, server, callID(), key, "wsflow", "builtin")
}

// TestWorkflowModeConfigTuneRejectsWithoutMutation: invalid enum values,
// non-string and structured-object attempts, a harness-bucketed key
// spelling, and missing/unknown/worker authority (writes and resets alike)
// all fail before any write, leaving the stored global value byte-identical.
func TestWorkflowModeConfigTuneRejectsWithoutMutation(t *testing.T) {
	server, root, key := profileServer(t)
	adapter := sessionConfigAdapter{s: server.sessions}
	nextID := 962200
	callID := func() int { nextID++; return nextID }

	workflowModeTuneOK(t, server, callID(), key, map[string]any{"value": "vanilla"})
	globalPath, err := wsconfig.GlobalPath(wsconfig.Options{ConfigHome: os.Getenv(wsconfig.EnvConfigHome)})
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(globalPath)
	if err != nil {
		t.Fatal(err)
	}
	repoPath := filepath.Join(root, ".ws-workflow", "config.json")

	workerKey, _ := parseLoginResponse(t, callLogin(t, server, callID(), root, map[string]any{
		"parent_session_key": key, "capability": "leaf",
	}))
	delegateKey, _ := parseLoginResponse(t, callLogin(t, server, callID(), root, map[string]any{
		"parent_session_key": key, "capability": "delegate",
	}))

	rejects := []struct {
		name string
		call func() string
		want string
	}{
		{"invalid enum", func() string {
			return keyedCall(t, server, callID(), key, "config.tune", map[string]any{"key": wsconfig.ItemWorkflowMode, "value": "bogus", "scope": "global"})
		}, "must be one of wsflow, vanilla"},
		{"empty value", func() string {
			return keyedCall(t, server, callID(), key, "config.tune", map[string]any{"key": wsconfig.ItemWorkflowMode, "value": "", "scope": "global"})
		}, "must be one of wsflow, vanilla"},
		{"numeric value", func() string {
			return keyedCall(t, server, callID(), key, "config.tune", map[string]any{"key": wsconfig.ItemWorkflowMode, "value": 42, "scope": "global"})
		}, "value must be a string; got number"},
		{"structured object value", func() string {
			return keyedCall(t, server, callID(), key, "config.tune", map[string]any{"key": wsconfig.ItemWorkflowMode, "value": map[string]any{"mode": "wsflow"}, "scope": "session"})
		}, "value must be a string; got object"},
		{"boolean value", func() string {
			return keyedCall(t, server, callID(), key, "config.tune", map[string]any{"key": wsconfig.ItemWorkflowMode, "value": true, "scope": "global"})
		}, "value must be a string; got boolean"},
		{"harness-bucketed key", func() string {
			return keyedCall(t, server, callID(), key, "config.tune", map[string]any{"key": wsconfig.ItemWorkflowMode + ".claude", "value": "vanilla", "scope": "global"})
		}, "unknown config key"},
		{"missing session_key", func() string {
			return callToolOnce(t, server, callID(), "config.tune", map[string]any{"key": wsconfig.ItemWorkflowMode, "value": "wsflow", "scope": "global"})
		}, "session_key is required"},
		{"unknown session_key", func() string {
			return keyedCall(t, server, callID(), "missing-session-key", "config.tune", map[string]any{"key": wsconfig.ItemWorkflowMode, "value": "wsflow", "scope": "global"})
		}, "unknown_session"},
		// Leaf workers and delegates never reach the handler: config.tune is
		// absent from their tool profiles (the dispatch-level lead check
		// behind that gate stays as defense in depth). Both fail pre-write.
		{"worker write", func() string {
			return keyedCall(t, server, callID(), workerKey, "config.tune", map[string]any{"key": wsconfig.ItemWorkflowMode, "value": "wsflow", "scope": "session"})
		}, "tool not available"},
		{"worker reset", func() string {
			return keyedCall(t, server, callID(), workerKey, "config.tune", map[string]any{"key": wsconfig.ItemWorkflowMode, "reset": true, "scope": "global"})
		}, "tool not available"},
		{"delegate write", func() string {
			return keyedCall(t, server, callID(), delegateKey, "config.tune", map[string]any{"key": wsconfig.ItemWorkflowMode, "value": "wsflow", "scope": "session"})
		}, "tool not available"},
		{"delegate reset", func() string {
			return keyedCall(t, server, callID(), delegateKey, "config.tune", map[string]any{"key": wsconfig.ItemWorkflowMode, "reset": true, "scope": "global"})
		}, "tool not available"},
		{"missing session_key reset", func() string {
			return callToolOnce(t, server, callID(), "config.tune", map[string]any{"key": wsconfig.ItemWorkflowMode, "reset": true, "scope": "global"})
		}, "session_key is required"},
	}
	for _, tc := range rejects {
		resp := tc.call()
		// Profile-gate refusals (the leaf worker cases) carry their message in
		// the JSON-RPC error envelope, handler refusals in the tool text.
		envelopeErr := strings.Contains(resp, `"error"`)
		text := resp
		if !envelopeErr {
			text = toolText(t, resp)
		}
		isErr := envelopeErr || toolIsError(t, resp)
		if !isErr || !strings.Contains(text, tc.want) {
			t.Fatalf("%s: config.tune = %s, want error containing %q", tc.name, resp, tc.want)
		}
	}

	// Behind the profile gate, the handler itself refuses a worker.
	if entry := registryEntryByKey(wsconfig.ItemWorkflowMode); !entry.RequiresLeadAuthority {
		t.Fatalf("workflow.mode RequiresLeadAuthority = false, want true")
	}
	for _, args := range []map[string]any{
		{"session_key": workerKey, "key": wsconfig.ItemWorkflowMode, "value": "wsflow", "scope": "session"},
		{"session_key": workerKey, "key": wsconfig.ItemWorkflowMode, "reset": true, "scope": "global"},
	} {
		raw, err := json.Marshal(server.handleConfigTune(json.RawMessage("1"), args))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "session_key must belong to a lead session") {
			t.Fatalf("direct worker handleConfigTune(%v) = %s, want lead refusal", args, raw)
		}
	}

	// Nothing mutated: the global file is byte-identical, no repo file was
	// created, and neither session record gained the key.
	workflowModeGet(t, server, callID(), key, "vanilla", "global")
	after, err := os.ReadFile(globalPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("global file changed under refused tunes:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if _, err := os.Stat(repoPath); !os.IsNotExist(err) {
		t.Fatalf("refused tunes touched %s: %v", repoPath, err)
	}
	for _, sess := range []string{key, workerKey, delegateKey} {
		if _, ok := adapter.GetOverride(sess, wsconfig.ItemWorkflowMode); ok {
			t.Fatalf("session %q gained a workflow.mode override from refused tunes", sess)
		}
	}
}

// TestWorkflowModeVisibleInConfigListAfterPersist: workflow.mode is live
// in config.list discovery (resolved view and the lead-tune catalog alike)
// in both formats even after a value is persisted, while direct config.get
// still reads it and lead authority / agentless visibility stay declared.
func TestWorkflowModeVisibleInConfigListAfterPersist(t *testing.T) {
	server, _, key := profileServer(t)
	workflowModeTuneOK(t, server, 962400, key, map[string]any{"value": "vanilla"})
	workflowModeTuneOK(t, server, 962401, key, map[string]any{"value": "vanilla", "scope": "session"})
	workflowModeGet(t, server, 962402, key, "vanilla", "session")

	for i, args := range []map[string]any{nil, {"format": "json"}} {
		resp := keyedCall(t, server, 962410+i, key, "config.list", args)
		if toolIsError(t, resp) {
			t.Fatalf("config.list failed: %s", toolText(t, resp))
		}
		if out := toolText(t, resp); !strings.Contains(out, wsconfig.ItemWorkflowMode) {
			t.Fatalf("config.list(args=%v) does not expose persisted workflow.mode:\n%s", args, out)
		}
	}
	// The JSON knob list is the lead-tune catalog surface: exactly one knob
	// must name the key (substring checks above cover the view, this pins
	// knobs), its Current must resolve to the persisted session value, and
	// the registry row must stay lead-only and agent-visible.
	if entry := registryEntryByKey(wsconfig.ItemWorkflowMode); entry.Unimplemented || entry.HideFromDiscovery || entry.HiddenFromDiscovery() || !entry.NoAgentVisible || !entry.RequiresLeadAuthority {
		t.Fatalf("workflow.mode registry flags = (Unimplemented=%t, HideFromDiscovery=%t, Hidden=%t, NoAgentVisible=%t, RequiresLeadAuthority=%t), want live, agent-visible, lead-only", entry.Unimplemented, entry.HideFromDiscovery, entry.HiddenFromDiscovery(), entry.NoAgentVisible, entry.RequiresLeadAuthority)
	}
	resp := keyedCall(t, server, 962420, key, "config.list", map[string]any{"format": "json"})
	var view struct {
		Knobs []struct {
			ID      string          `json:"id"`
			Current json.RawMessage `json:"current"`
		} `json:"knobs"`
	}
	if err := json.Unmarshal([]byte(toolText(t, resp)), &view); err != nil {
		t.Fatalf("config.list json: %v\n%s", err, toolText(t, resp))
	}
	knobCount := 0
	for _, knob := range view.Knobs {
		if knob.ID == wsconfig.ItemWorkflowMode {
			knobCount++
			var current struct {
				Value string `json:"value"`
				Scope string `json:"scope"`
			}
			if err := json.Unmarshal(knob.Current, &current); err != nil {
				t.Fatalf("workflow.mode knob current: %v (%s)", err, knob.Current)
			}
			if current.Value != "vanilla" || current.Scope != "session" {
				t.Fatalf("workflow.mode knob current = %+v, want vanilla/session", current)
			}
		}
	}
	if knobCount != 1 {
		t.Fatalf("lead-tune catalog carries %d workflow.mode knobs, want exactly 1", knobCount)
	}
}

// TestWorkflowModeProductionDashboardCatalog: the shipped dashboard catalog
// (built from the registry by dashboardConfigCatalog) carries workflow.mode
// as a plain string enum derived from the mode registry with the wsflow
// builtin, validates through the same Normalize the MCP path uses, rejects
// structured/non-string attempts, and classifies the key workflow/portable
// for transfer (a stored global value exports as a portable record).
func TestWorkflowModeProductionDashboardCatalog(t *testing.T) {
	catalog, err := DashboardConfigCatalog("wsflow")
	if err != nil {
		t.Fatal(err)
	}
	entry := catalog.Entry(wsconfig.ItemWorkflowMode, nil, wsconfig.ScopeGlobal, wsconfigservice.Layers{})
	wantEnum := make([]string, 0)
	for _, spec := range wsflowmode.List() {
		wantEnum = append(wantEnum, string(spec.ID))
	}
	if !slices.Equal(entry.Enum, wantEnum) {
		t.Fatalf("catalog enum = %v, want registry %v", entry.Enum, wantEnum)
	}
	if entry.Type != "string" || entry.Default != "wsflow" {
		t.Fatalf("catalog entry type/default = %q/%v, want string/wsflow", entry.Type, entry.Default)
	}
	if entry.DisabledReason != "" {
		t.Fatalf("catalog entry disabled at global scope: %q", entry.DisabledReason)
	}

	set := func(value any, selectors map[string]string) (wsconfigservice.Mutation, error) {
		return catalog.Validate(wsconfig.ScopeGlobal, wsconfigservice.Operation{
			Key: wsconfig.ItemWorkflowMode, Action: "set", Value: value, Selectors: selectors,
		})
	}
	if _, err := set("bogus", nil); !errors.Is(err, wsconfigservice.ErrInvalid) {
		t.Fatalf("catalog accepted bogus mode: %v", err)
	}
	if _, err := set(map[string]any{"mode": "vanilla"}, nil); !errors.Is(err, wsconfigservice.ErrInvalid) {
		t.Fatalf("catalog accepted structured mode value: %v", err)
	}
	if _, err := set("vanilla", map[string]string{"harness": "claude"}); !errors.Is(err, wsconfigservice.ErrInvalid) {
		t.Fatalf("catalog accepted a harness selector for the bare key: %v", err)
	}
	mutation, err := set(" VANILLA ", nil)
	if err != nil {
		t.Fatalf("catalog rejected canonicalizable vanilla: %v", err)
	}
	if mutation.Scalar != "vanilla" || mutation.StoredKey != wsconfig.ItemWorkflowMode {
		t.Fatalf("mutation = %+v, want scalar vanilla at the bare key", mutation)
	}
	reset, err := catalog.Validate(wsconfig.ScopeGlobal, wsconfigservice.Operation{Key: wsconfig.ItemWorkflowMode, Action: "reset"})
	if err != nil || reset.StoredKey != wsconfig.ItemWorkflowMode {
		t.Fatalf("catalog reset = %+v, %v", reset, err)
	}

	category, disposition := wsconfigservice.TransferClassification(wsconfig.ItemWorkflowMode)
	if category != "workflow" || disposition != "portable" {
		t.Fatalf("transfer classification = %s/%s, want workflow/portable", category, disposition)
	}
	opts := wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir()}
	resolver := wsconfig.NewResolver(opts, map[string]string{wsconfig.ItemWorkflowMode: "wsflow"}, nil, nil)
	if err := resolver.Set(wsconfig.ItemWorkflowMode, "vanilla", wsconfig.SetOptions{}); err != nil {
		t.Fatal(err)
	}
	bundle, err := catalog.StoredTransfer(opts)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, record := range bundle.Records {
		if record.Key == wsconfig.ItemWorkflowMode && record.Scope == wsconfig.ScopeGlobal && string(record.Value) == `"vanilla"` {
			found = true
		}
	}
	if !found {
		t.Fatalf("stored transfer carries no portable workflow.mode record: %+v (diagnostics %+v)", bundle.Records, bundle.Diagnostics)
	}
	for _, diag := range bundle.Diagnostics {
		if diag.Key == wsconfig.ItemWorkflowMode {
			t.Fatalf("workflow.mode transfer diagnostic: %+v", diag)
		}
	}
}
