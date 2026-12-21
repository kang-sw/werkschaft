package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestConfigListStructuredCloneViews(t *testing.T) {
	s, keys := cloneSessionPair(t)
	paths := [2]string{}
	for i, key := range keys {
		opts := s.sessionConfigOptions(key)
		var err error
		paths[i], err = wsconfig.Path(opts)
		if err != nil {
			t.Fatal(err)
		}
		resp := keyedCall(t, s, 100+i, key, "config.tune", map[string]any{
			"key": wsconfig.ItemAgentTierRouting, "scope": "project",
			"value": map[string]any{"bare": map[string]any{"large": []string{"claude.small", "codex.small"}[i]}},
		})
		if toolIsError(t, resp) {
			t.Fatal(toolText(t, resp))
		}
		r := wsconfig.NewResolver(opts, nil, nil, nil)
		for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeRepo, wsconfig.ScopeProject} {
			raw := json.RawMessage(fmt.Sprintf(`{"clone":%d,"scope":%q}`, i, scope))
			if err := r.SetStructured("worktree.profile.sample", raw, scope); err != nil {
				t.Fatal(err)
			}
		}
	}
	if paths[0] == paths[1] {
		t.Fatalf("clone paths coincide: %s", paths[0])
	}
	for i, key := range keys {
		resp := keyedCall(t, s, 110+i, key, "config.list", map[string]any{"format": "json"})
		if toolIsError(t, resp) {
			t.Fatal(toolText(t, resp))
		}
		var view wsconfig.View
		if err := json.Unmarshal([]byte(toolText(t, resp)), &view); err != nil {
			t.Fatal(err)
		}
		opts := s.sessionConfigOptions(key)
		global, _ := wsconfig.GlobalPath(opts)
		repo, _ := wsconfig.RepoPath(opts)
		if view.Path != paths[i] || view.Paths == nil || view.Paths.Project != paths[i] || view.Paths.Global != global || view.Paths.Repo != repo {
			t.Fatalf("paths: %+v", view)
		}
		rows := map[string]wsconfig.ScopedItem{}
		for _, row := range view.ResolvedOverrides {
			rows[row.Key] = row
		}
		for _, name := range []string{wsconfig.ItemAgentTierRouting, "worktree.profile.sample"} {
			row := rows[name]
			if row.Scope != wsconfig.ScopeProject || row.Value != "<object>" || len(row.StructuredValue) == 0 {
				t.Fatalf("row %s: %+v", name, row)
			}
		}
		if !strings.Contains(string(rows["worktree.profile.sample"].StructuredValue), fmt.Sprintf(`"clone":%d`, i)) {
			t.Fatalf("wrong clone row: %+v", rows)
		}
		text := toolText(t, keyedCall(t, s, 120+i, key, "config.list", map[string]any{}))
		for _, want := range []string{"path: " + paths[i], "  project: " + paths[i], "  global: " + global, "  repo: " + repo, "agent.tier_routing: <object>  [scope:project]", "worktree.profile.sample: <object>  [scope:project]"} {
			if !strings.Contains(text, want) {
				t.Fatalf("missing %q in %s", want, text)
			}
		}
	}
	resp := callToolOnce(t, s, 130, "config.list", map[string]any{"format": "json"})
	if toolIsError(t, resp) {
		t.Fatal(toolText(t, resp))
	}
	var view wsconfig.View
	if err := json.Unmarshal([]byte(toolText(t, resp)), &view); err != nil {
		t.Fatal(err)
	}
	if view.Path != "" || view.Paths == nil || view.Paths.Project != "" || view.Paths.Repo != "" {
		t.Fatalf("unanchored paths: %+v", view)
	}
	for _, row := range view.ResolvedOverrides {
		if row.Scope == wsconfig.ScopeProject {
			t.Fatalf("unanchored project row: %+v", row)
		}
	}
	text := toolText(t, callToolOnce(t, s, 131, "config.list", map[string]any{}))
	if !strings.Contains(text, "  project: none (no session root anchors it)") {
		t.Fatalf("unanchored text: %s", text)
	}
}

func TestConfigListStructuredDiscoveryHidden(t *testing.T) {
	f := roleRenderFixture(t)
	opts := f.s.sessionConfigOptions(f.leadKey)
	r := wsconfig.NewResolver(opts, nil, nil, nil)
	const hidden = "agent.tier_routing_dynamic"
	if err := r.SetStructured(hidden, json.RawMessage(`{"enabled":true}`), wsconfig.ScopeProject); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"json", "text"} {
		resp := keyedCall(t, f.s, 140, f.leadKey, "config.list", map[string]any{"format": format})
		if toolIsError(t, resp) {
			t.Fatal(toolText(t, resp))
		}
		if strings.Contains(toolText(t, resp), hidden) {
			t.Fatalf("hidden key leaked: %s", toolText(t, resp))
		}
	}
}

func TestConfigListDeprecatedTinyAndClassifierHiddenButPreserved(t *testing.T) {
	f := roleRenderFixture(t)
	opts := f.s.sessionConfigOptions(f.leadKey)
	r := wsconfig.NewResolver(opts, builtinConfigDefaults(), nil, nil)
	const tinyValue = `{"harness":"claude","model":"haiku","effort":"low"}`
	if err := r.Set(wsconfig.ItemAgentTiny, tinyValue, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if err := r.Set(wsconfig.ItemAgentTierRoutingDynamicClassifier, "codex.small", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"json", "text"} {
		resp := keyedCall(t, f.s, 145, f.leadKey, "config.list", map[string]any{"format": format})
		if toolIsError(t, resp) {
			t.Fatal(toolText(t, resp))
		}
		out := toolText(t, resp)
		// Positive sentinel before the absence assertions.
		if !strings.Contains(out, "workflow.lang") {
			t.Fatalf("config.list sentinel workflow.lang missing in %s output; listing did not render:\n%s", format, out)
		}
		for _, hidden := range []string{wsconfig.ItemAgentTiny, wsconfig.ItemAgentTierRoutingDynamicClassifier} {
			if strings.Contains(out, hidden) {
				t.Fatalf("hidden deprecated key %s leaked in %s output: %s", hidden, format, out)
			}
		}
	}
	// Hiding must not mutate the stored legacy values: direct resolver
	// reads still carry them.
	if v, err := r.Get(f.leadKey, wsconfig.ItemAgentTiny); err != nil || v.Value != tinyValue {
		t.Fatalf("tiny after config.list = (%+v, %v), want preserved %s", v, err, tinyValue)
	}
	if v, err := r.Get(f.leadKey, wsconfig.ItemAgentTierRoutingDynamicClassifier); err != nil || v.Value != "codex.small" {
		t.Fatalf("classifier after config.list = (%+v, %v), want preserved codex.small", v, err)
	}
}

func TestConfigListHiddenDiscoveryPreservesRAMSnapshotUnderConcurrency(t *testing.T) {
	f := roleRenderFixture(t)
	opts := f.s.sessionConfigOptions(f.leadKey)
	r := wsconfig.NewResolver(opts, builtinConfigDefaults(), nil, nil)
	const (
		hiddenScalar     = wsconfig.ItemAgentTierRoutingDynamic
		hiddenStructured = wsconfig.ItemAgentTierRoutingDynamicClassifier
	)
	if err := r.Set(hiddenScalar, "true", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeProject}); err != nil {
		t.Fatal(err)
	}
	if err := r.SetStructured(hiddenStructured, json.RawMessage(`{"tier":"small"}`), wsconfig.ScopeProject); err != nil {
		t.Fatal(err)
	}

	classifierOK := func(raw []byte) bool {
		var value struct{ Tier string }
		return json.Unmarshal(raw, &value) == nil && value.Tier == "small"
	}
	// config.list must omit both hidden keys from the returned View and catalog,
	// without mutating the underlying wsconfig RAM snapshot.
	for _, format := range []string{"json", "text"} {
		resp := keyedCall(t, f.s, 150, f.leadKey, "config.list", map[string]any{"format": format})
		if toolIsError(t, resp) {
			t.Fatal(toolText(t, resp))
		}
		text := toolText(t, resp)
		if strings.Contains(text, hiddenScalar) || strings.Contains(text, hiddenStructured) {
			t.Fatalf("hidden key leaked in %s output: %s", format, text)
		}
	}

	gotScalar, err := r.Get(f.leadKey, hiddenScalar)
	if err != nil || gotScalar.Value != "true" || gotScalar.Scope != wsconfig.ScopeProject {
		t.Fatalf("after config.list scalar Get = %+v, %v; want true at project", gotScalar, err)
	}
	loaded, err := wsconfig.Load(opts)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Overrides[hiddenScalar] != "true" {
		t.Fatalf("Load().Overrides[%s] = %q, want true", hiddenScalar, loaded.Overrides[hiddenScalar])
	}
	if !classifierOK(loaded.StructuredOverrides[hiddenStructured]) {
		t.Fatalf("Load().StructuredOverrides[%s] = %q", hiddenStructured, string(loaded.StructuredOverrides[hiddenStructured]))
	}

	// Concurrent config.list calls and direct RAM snapshot/resolver reads must be race-free.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 25 {
				resp := f.s.handleConfigList(json.RawMessage("1"), map[string]any{
					"session_key": f.leadKey,
					"format":      "json",
				})
				if resp.Error != nil {
					t.Errorf("concurrent handleConfigList error: %+v", resp.Error)
					return
				}
			}
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 25 {
				rv, gerr := r.Get(f.leadKey, hiddenScalar)
				if gerr != nil || rv.Value != "true" {
					t.Errorf("concurrent r.Get = %+v, %v", rv, gerr)
					return
				}
				cfg, lerr := wsconfig.Load(opts)
				if lerr != nil || cfg.Overrides[hiddenScalar] != "true" || !classifierOK(cfg.StructuredOverrides[hiddenStructured]) {
					t.Errorf("concurrent wsconfig.Load = %+v, %v", cfg, lerr)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func TestConfigListRetiredPiKeysHiddenButPreserved(t *testing.T) {
	f := roleRenderFixture(t)
	opts := f.s.sessionConfigOptions(f.leadKey)
	r := wsconfig.NewResolver(opts, builtinConfigDefaults(), nil, nil)
	retired := map[string]string{
		"pi.dashboard_enabled":           "false",
		"pi.compaction_advisory_percent": "42%",
		"dashboard.pi_spawn_enabled":     "false",
	}
	for key, value := range retired {
		if err := r.Set(key, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		// Also seed the project scope: View.Config is loaded from the
		// project file, so the Config-map filtering branches need project
		// entries to be exercised (global entries only reach
		// ResolvedOverrides).
		if err := r.Set(key, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeProject}); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.SetStructured("pi.structured_sample", json.RawMessage(`{"retired":true}`), wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	if err := r.SetStructured("pi.structured_sample", json.RawMessage(`{"retired":true}`), wsconfig.ScopeProject); err != nil {
		t.Fatal(err)
	}
	globalPath, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(globalPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"json", "text"} {
		resp := keyedCall(t, f.s, 160, f.leadKey, "config.list", map[string]any{"format": format})
		if toolIsError(t, resp) {
			t.Fatal(toolText(t, resp))
		}
		out := toolText(t, resp)
		if !strings.Contains(out, "workflow.lang") {
			t.Fatalf("config.list sentinel workflow.lang missing in %s output:\n%s", format, out)
		}
		for key := range retired {
			if strings.Contains(out, key) {
				t.Fatalf("retired key %s leaked in %s output: %s", key, format, out)
			}
		}
		if strings.Contains(out, "pi.structured_sample") || strings.Contains(out, `"retired":true`) {
			t.Fatalf("retired structured key leaked in %s output: %s", format, out)
		}
		if format == "json" {
			var view wsconfig.View
			if err := json.Unmarshal([]byte(out), &view); err != nil {
				t.Fatal(err)
			}
			for key := range retired {
				if _, ok := view.Config.Overrides[key]; ok {
					t.Fatalf("retired key %s in Config.Overrides", key)
				}
			}
			if _, ok := view.Config.StructuredOverrides["pi.structured_sample"]; ok {
				t.Fatal("retired structured key in Config.StructuredOverrides")
			}
			for _, row := range view.ResolvedOverrides {
				if isRetiredConfigKey(row.Key) {
					t.Fatalf("retired key %s in ResolvedOverrides", row.Key)
				}
			}
		}
	}
	// Resolver reads still return the stored retired values.
	for key, want := range retired {
		if v, err := r.Get(f.leadKey, key); err != nil || v.Value != want {
			t.Fatalf("Get(%s) = (%+v, %v), want %s", key, v, err, want)
		}
	}
	// config.list and refused tunes leave the file bytes identical.
	for key := range retired {
		resp := keyedCall(t, f.s, 161, f.leadKey, "config.tune", map[string]any{"key": key, "value": "true"})
		if !toolIsError(t, resp) {
			t.Fatalf("config.tune accepted retired key %s: %s", key, toolText(t, resp))
		}
	}
	after, err := os.ReadFile(globalPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("global config bytes changed by list/refused tune:\nbefore: %s\nafter:  %s", before, after)
	}
	// An unrelated accepted write preserves retired entries/values through
	// the existing writer (JSON re-serialization is allowed).
	if err := r.Set("workflow.lang", "en", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(globalPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg wsconfig.Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	for key, want := range retired {
		if cfg.Overrides[key] != want {
			t.Fatalf("unrelated write lost retired key %s: got %q want %q", key, cfg.Overrides[key], want)
		}
		if v, err := r.Get(f.leadKey, key); err != nil || v.Value != want {
			t.Fatalf("Get(%s) after unrelated write = (%+v, %v)", key, v, err)
		}
	}
	if _, ok := cfg.StructuredOverrides["pi.structured_sample"]; !ok {
		t.Fatal("unrelated write lost retired structured key")
	}
}
