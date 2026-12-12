package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

const compatTier = "dashboard.companion_work_tier"
const compatBinding = "dashboard.companion_work_binding"
const compatUser = "remember the synthetic crimson kite"
const compatReply = "the synthetic crimson kite remains remembered"

type compatMeasured struct {
	Backend  string              `json:"backend"`
	Model    string              `json:"model"`
	Provider string              `json:"provider"`
	Effort   string              `json:"effort"`
	Prompt   string              `json:"prompt"`
	History  []wslive.RingRecord `json:"history"`
}

func compatJSON(t *testing.T, name string, value any) {
	t.Helper()
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("COMPAT_CASE"), name), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func compatReadJSON(t *testing.T, name string, value any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(os.Getenv("COMPAT_CASE"), name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, value); err != nil {
		t.Fatal(err)
	}
}

func compatOptions(t *testing.T) wsconfig.Options {
	t.Helper()
	base := os.Getenv("COMPAT_CASE")
	if base == "" {
		t.Fatal("COMPAT_CASE must identify an isolated script-created case")
	}
	opts := wsconfig.Options{ConfigHome: filepath.Join(base, "config"), CacheHome: filepath.Join(base, "cache")}
	for _, path := range []string{opts.ConfigHome, opts.CacheHome, filepath.Join(base, "workspace")} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("WS_CONFIG_HOME", opts.ConfigHome)
	t.Setenv("WS_CACHE_HOME", opts.CacheHome)
	return opts
}

func compatSet(t *testing.T, opts wsconfig.Options, key, value string) {
	t.Helper()
	r := wsconfig.NewResolver(opts, map[string]string{key: ""}, nil, nil)
	var err error
	if value == "" {
		err = r.Unset(key, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal})
	} else {
		err = r.Set(key, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal})
	}
	if err != nil {
		t.Fatal(err)
	}
}

func compatRaw(t *testing.T, opts wsconfig.Options) map[string]json.RawMessage {
	t.Helper()
	p, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]json.RawMessage
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func compatRuntime(t *testing.T, opts wsconfig.Options) (*companionRuntime, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(os.Getenv("COMPAT_CASE"), "workspace")
	store, err := wsmeta.Open(dir, wsmeta.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err := store.Cutover(context.Background(), wsmeta.CutoverOptions{Validate: map[string]wsmeta.LegacyValidator{wsmeta.StoreAgentRecord: wsagent.ValidateLegacyRecord}}); err != nil {
		t.Fatal(err)
	}
	snap, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	regs := wsagent.BuiltinBackendRegistrations()
	selected := map[string]wsagent.BackendRegistration{}
	for _, name := range []string{"claude", "codex", "werk"} {
		reg := regs[name]
		reg.Backend = wsagent.CompanionCompatBackend{Backend: &companionTestBackend{}, Harness: name}
		selected[name] = reg
	}
	keys := mcp.NewAgentKeyStore()
	holders := wsholder.New(wsholder.Options{Dir: filepath.Join(dir, "holders")})
	t.Cleanup(holders.Close)
	logs := &bytes.Buffer{}
	runner := wsagent.NewRunner(wsagent.Options{Dir: dir, Config: opts, Backends: selected, Keys: keys, LeadKeys: keys,
		Holders: wsagent.ManagerHost{Manager: holders},
		WSMCP: func(string) (wsagent.MCPCommand, error) {
			return wsagent.MCPCommand{Command: "/unused/synthetic-ws-mcp"}, nil
		},
	})
	runner.SetMeta(store, snap)
	runner.Start(nil)
	t.Cleanup(runner.Close)
	rt := newCompanionRuntime(dir, root, runner, nil, logs)
	rt.configOpts = opts
	// Never install newCompanionFixture's resolveLaunch override: all picks below
	// must run the actual version's role resolution and launch path.
	t.Cleanup(rt.Close)
	return rt, logs
}

func compatMeasure(t *testing.T, rt *companionRuntime, id string) compatMeasured {
	t.Helper()
	rec, ok := rt.agents.CompanionRecord(id)
	if !ok {
		t.Fatal("missing Brain record")
	}
	history, err := wslive.ReadRingRecords(wslive.RingDir(wsdashboard.SessionDir(rt.dir, id)))
	if err != nil {
		t.Fatal(err)
	}
	return compatMeasured{rec.Backend, rec.Model, rec.Provider, rec.Effort, rec.CompanionSystemPrompt, history}
}

func compatHistory(t *testing.T, got []wslive.RingRecord, want []wslive.RingRecord) {
	t.Helper()
	var a, b []string
	for _, r := range got {
		if r.Kind == wslive.RingUser || r.Kind == wslive.RingReply {
			a = append(a, r.Text)
		}
	}
	for _, r := range want {
		if r.Kind == wslive.RingUser || r.Kind == wslive.RingReply {
			b = append(b, r.Text)
		}
	}
	if !reflect.DeepEqual(a, b) || len(a) == 0 {
		t.Fatalf("visible history changed: %v != %v", a, b)
	}
}

// Recreate a fake running predecessor from the previous process's measured
// fields and ring, not a guessed target. Identity/store reattachment is not
// claimed; real Ensure, checkpoint construction and visible ring carry are.
func compatPredecessor(t *testing.T, rt *companionRuntime, prior compatMeasured) string {
	t.Helper()
	st, err := rt.agents.CreateLead(prior.Backend, rt.root, wsagent.LeadOptions{CompanionRole: mcp.CompanionRoleWork,
		CompanionSystemPrompt: prior.Prompt, Model: prior.Model, Provider: prior.Provider, Effort: prior.Effort})
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.agents.CompanionCompatRestore(st.ID, wsagent.Record{Backend: prior.Backend, Model: prior.Model,
		Provider: prior.Provider, Effort: prior.Effort, CompanionSystemPrompt: prior.Prompt}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.agents.SeedCompanionRing(st.ID, prior.History); err != nil {
		t.Fatal(err)
	}
	got := compatMeasure(t, rt, st.ID)
	if got.Backend != prior.Backend || got.Model != prior.Model || got.Provider != prior.Provider || got.Effort != prior.Effort {
		t.Fatal("measured predecessor was not restored exactly")
	}
	compatHistory(t, got.History, prior.History)
	return st.ID
}

func compatEnsure(t *testing.T, rt *companionRuntime, predecessor string, prior *compatMeasured) compatMeasured {
	t.Helper()
	info, err := rt.EnsureBrainSession(nil)
	if err != nil || !info.Ready {
		t.Fatalf("ensure: %+v %v", info, err)
	}
	if predecessor != "" && (info.ReplyID == predecessor || rt.agents.IsConversationOpen(predecessor)) {
		t.Fatal("Ensure did not hand off and close predecessor")
	}
	got := compatMeasure(t, rt, info.ReplyID)
	if prior != nil {
		if !strings.Contains(got.Prompt, "[companion handoff]") || !strings.Contains(got.Prompt, compatUser) || !strings.Contains(got.Prompt, compatReply) {
			t.Fatal("handoff checkpoint lost conversation")
		}
		compatHistory(t, got.History, prior.History)
	}
	// Reopen the runtime, retaining the same fake Runner, then reconcile twice.
	reopened := newCompanionRuntime(rt.dir, rt.root, rt.agents, nil, rt.logw)
	reopened.configOpts = rt.configOpts
	t.Cleanup(reopened.Close)
	for i := 0; i < 2; i++ {
		again, err := reopened.EnsureBrainSession(nil)
		if err != nil || again.ReplyID != info.ReplyID {
			t.Fatalf("reopen/reuse: %+v %v", again, err)
		}
	}
	return got
}

func TestCompanionChoiceCompatibilityProbe(t *testing.T) {
	opts := compatOptions(t)
	compatVersionAction(t, opts, os.Getenv("COMPAT_ACTION"))
}
