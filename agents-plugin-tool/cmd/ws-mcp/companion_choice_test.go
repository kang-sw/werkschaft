package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

func TestCompanionChoiceActivePairReadback(t *testing.T) {
	rt, opts := companionTierRuntime(t, "claude", "codex")
	choice := wsconfig.CompanionModelChoice{Harness: "codex", Model: "direct-model"}
	if err := wsconfig.SaveCompanionWorkChoice(opts, "", &choice); err != nil {
		t.Fatal(err)
	}
	read := rt.AgentsReadback().(companionAgentsReadback)
	if !read.Work.Direct || read.Work.Model != choice.Model || read.Work.Configured != "" || read.Body.Direct {
		t.Fatalf("readback = %+v", read)
	}
	raw, err := json.Marshal(read)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "companion.d-") || strings.Contains(string(raw), "pair_id") {
		t.Fatalf("local pair escaped readback: %s", raw)
	}
	if read.Options[0].Harness != "claude" || read.Options[0].Model != "claude-medium" {
		t.Fatalf("auto confirmation target absent: %+v", read.Options[0])
	}
	if read.Body.Model != "claude-small" {
		t.Fatalf("body changed: %+v", read.Body)
	}
	// Editing the old scalar disables the private binding without deleting it.
	setCompanionTier(t, opts, wsconfig.ScopeGlobal, wsconfig.ItemCompanionWorkTier, "claude.large")
	res := rt.resolveRole(mcp.CompanionRoleWork)
	if res.Direct || res.Harness != "claude" || res.Model != "claude-large" {
		t.Fatalf("legacy change ignored: %+v", res)
	}
	if err := wsconfig.SaveCompanionWorkChoice(opts, "auto", nil); err != nil {
		t.Fatal(err)
	}
	if rt.resolveRole(mcp.CompanionRoleWork).Direct {
		t.Fatal("preset did not clear direct selection")
	}
}

func TestCompanionChoiceInactivePairWarns(t *testing.T) {
	for _, kind := range []string{"bare", "malformed", "absent", "mismatch", "invalid"} {
		t.Run(kind, func(t *testing.T) {
			rt, opts := companionTierRuntime(t, "claude")
			path, err := wsconfig.GlobalPath(opts)
			if err != nil {
				t.Fatal(err)
			}
			var cfg map[string]any
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(raw, &cfg); err != nil {
				t.Fatal(err)
			}
			marker := "companion.d-aaaaaaaaaaaaaa"
			if kind == "bare" {
				marker = "companion.d"
			} else if kind == "malformed" {
				marker = "companion.d-local-secret"
			}
			cfg["overrides"] = map[string]any{wsconfig.ItemCompanionWorkTier: marker}
			switch kind {
			case "mismatch":
				cfg["structured_overrides"] = map[string]any{wsconfig.ItemCompanionWorkBinding: map[string]any{
					"pair_id": "bbbbbbbbbbbbbb", "harness": "claude", "model": "direct"}}
			case "invalid":
				cfg["structured_overrides"] = map[string]any{wsconfig.ItemCompanionWorkBinding: map[string]any{
					"pair_id": "aaaaaaaaaaaaaa", "harness": "claude", "model": "bad model"}}
			}
			raw, err = json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			got := rt.resolveRole(mcp.CompanionRoleWork)
			if got.Direct || got.FallbackReason == "" || got.Model != "claude-medium" {
				t.Fatalf("invalid pair activated: %+v", got)
			}
			raw, err = json.Marshal(rt.AgentsReadback())
			if err != nil {
				t.Fatal(err)
			}
			if got.Configured != "" || strings.Contains(string(raw), marker) || strings.Contains(string(raw), "aaaaaaaaaaaaaa") || strings.Contains(string(raw), "bbbbbbbbbbbbbb") || strings.Contains(string(raw), "local-secret") {
				t.Fatalf("private direct identifier escaped fallback: %s", raw)
			}
		})
	}
}

func TestCompanionChoiceDirectMatchingDoesNotTreatOmissionAsWildcard(t *testing.T) {
	rec := wsagent.Record{Backend: "claude", Model: "direct", Effort: "high", Provider: "old"}
	direct := companionLaunchSpec{Backend: "claude", Model: "direct", Direct: true}
	if companionSpecMatches(rec, direct) {
		t.Fatal("direct omission retained old effort/provider")
	}
	direct.Direct = false
	if !companionSpecMatches(rec, direct) {
		t.Fatal("legacy defaults lost wildcard semantics")
	}
}

func TestCompanionChoiceRuntimeRejectsStaleTarget(t *testing.T) {
	rt, opts := companionTierRuntime(t, "claude")
	rt.workReplyID = "active"
	choice := wsconfig.CompanionModelChoice{Harness: "claude", Model: "direct"}
	called := false
	_, err := rt.WithCompanionWorkChoice("stale", func(func(string, *wsconfig.CompanionModelChoice) error) (wsagent.State, error) {
		called = true
		return wsagent.State{}, nil
	})
	if err == nil || called {
		t.Fatalf("stale target accepted: %v %v", called, err)
	}
	_, err = rt.WithCompanionWorkChoice("active", func(save func(string, *wsconfig.CompanionModelChoice) error) (wsagent.State, error) {
		return wsagent.State{}, save("", &choice)
	})
	if err != nil {
		t.Fatal(err)
	}
	_, got, active, err := wsconfig.CompanionWorkSelection(opts)
	if err != nil || !active || got != choice {
		t.Fatalf("choice = %+v %v %v", got, active, err)
	}
}

func companionChoiceLaunchRuntime(t *testing.T, harness string, backend wsagent.Backend) (*companionRuntime, wsconfig.Options) {
	t.Helper()
	root, dir := t.TempDir(), t.TempDir()
	opts := wsconfig.Options{RepoRoot: root, ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	t.Setenv("WS_CONFIG_HOME", opts.ConfigHome)
	t.Setenv("WS_CACHE_HOME", opts.CacheHome)
	regs := wsagent.BuiltinBackendRegistrations()
	reg := regs[harness]
	reg.Backend = backend
	regs = map[string]wsagent.BackendRegistration{harness: reg}
	store, err := wsmeta.Open(dir, wsmeta.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.Cutover(context.Background(), wsmeta.CutoverOptions{
		Validate: map[string]wsmeta.LegacyValidator{wsmeta.StoreAgentRecord: wsagent.ValidateLegacyRecord},
	}); err != nil {
		t.Fatal(err)
	}
	snap, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	holders := wsholder.New(wsholder.Options{Dir: filepath.Join(dir, "holders")})
	t.Cleanup(holders.Close)
	keys := mcp.NewAgentKeyStore()
	var runtimeRef atomic.Pointer[companionRuntime]
	runner := wsagent.NewRunner(wsagent.Options{
		Dir: dir, Config: opts, Backends: regs, Keys: keys, LeadKeys: keys, Log: io.Discard,
		OnCompanionClose: func(role, replyID, wsKey, reason string) {
			if rt := runtimeRef.Load(); rt != nil {
				rt.OnCompanionClose(role, replyID, wsKey, reason)
			}
		},
		Holders: wsagent.ManagerHost{Manager: holders},
		Trusted: func(*http.Request) (bool, bool) { return true, true },
		WSMCP: func(string) (wsagent.MCPCommand, error) {
			return wsagent.MCPCommand{Command: filepath.Join(dir, "unused-ws-mcp")}, nil
		},
	})
	t.Cleanup(runner.Close)
	runner.SetMeta(store, snap)
	runner.Start(nil)
	rt := newCompanionRuntime(dir, root, runner, nil, nil)
	rt.configOpts = opts
	runtimeRef.Store(rt)

	t.Cleanup(rt.Close)
	return rt, opts
}

// Exercise actual resolution and CreateLead, including reattachment after the
// runtime loses its in-memory reply ID. No model listing or process is needed.
func TestCompanionChoiceDirectEnsurePreservesExactDefaults(t *testing.T) {
	rt, opts := companionChoiceLaunchRuntime(t, wsagent.BackendWerk, wsagent.WerkBackend{})
	runner, root := rt.agents, rt.root
	regs := runner.BackendRegistrations()

	name := wsagent.LeadProfileFor(wsagent.BackendWerk, regs)
	profile, err := wsagent.ResolveProfile(opts, root, name, regs)
	if err != nil {
		t.Fatal(err)
	}
	def := profile.Definition
	def.Model, def.Provider, def.Effort = "profile-model", "openai", "high"
	raw, err := json.Marshal(def)
	if err != nil {
		t.Fatal(err)
	}
	setCompanionStructured(t, opts, wsagent.ProfilePrefix+name, string(raw))
	resolved, err := wsagent.ResolveProfile(opts, root, name, regs)
	if err != nil || resolved.Definition.Model != def.Model || resolved.Definition.Provider != def.Provider || resolved.Definition.Effort != def.Effort {
		t.Fatalf("profile fixture failed: %+v %v", resolved, err)
	}

	// Ordinary leads, legacy Work and other companions still inherit defaults,
	// even when the internal flag is accidentally supplied for a different role.
	for _, launch := range []wsagent.LeadOptions{
		{}, {CompanionRole: mcp.CompanionRoleWork},
		{CompanionRole: mcp.CompanionRoleBody, CompanionWorkDirect: true},
	} {
		st, err := runner.CreateLead(wsagent.BackendWerk, root, launch)
		if err != nil {
			t.Fatal(err)
		}
		rec, ok := runner.CompanionRecord(st.ID)
		if !ok || rec.Model != def.Model || rec.Provider != def.Provider || rec.Effort != def.Effort {
			t.Fatalf("legacy launch defaults changed: %+v %v", rec, ok)
		}
		if _, err := runner.CloseConversation(st.ID); err != nil {
			t.Fatal(err)
		}
	}

	choice := wsconfig.CompanionModelChoice{Harness: wsagent.BackendWerk, Model: "vendor/direct"}
	if err := wsconfig.SaveCompanionWorkChoice(opts, "", &choice); err != nil {
		t.Fatal(err)
	}
	ensure := func(model string) string {
		t.Helper()
		info, err := rt.EnsureBrainSession(nil)
		if err != nil || !info.Ready || info.ReplyID == "" || info.Model != model || info.Tier != "" {
			t.Fatalf("direct ensure: %+v %v", info, err)
		}
		rec, ok := runner.CompanionRecord(info.ReplyID)
		if !ok || rec.Model != model || rec.Effort != "" || rec.Provider != "" {
			t.Fatalf("direct inherited profile defaults: %+v %v", rec, ok)
		}
		return info.ReplyID
	}
	first := ensure(choice.Model)
	if next := ensure(choice.Model); next != first {
		t.Fatalf("unchanged direct choice handed off: %s -> %s", first, next)
	}
	rt.mu.Lock()
	rt.workReplyID, rt.workWSKey = "", ""
	rt.mu.Unlock()
	if next := ensure(choice.Model); next != first {
		t.Fatalf("reattached direct choice handed off: %s -> %s", first, next)
	}

	// A deliberate persisted choice change still replaces the Brain once.
	choice.Model = "vendor/changed"
	if err := wsconfig.SaveCompanionWorkChoice(opts, "", &choice); err != nil {
		t.Fatal(err)
	}
	changed := ensure(choice.Model)
	if changed == first {
		t.Fatal("durable direct choice change did not apply")
	}
	if next := ensure(choice.Model); next != changed {
		t.Fatalf("changed direct choice handed off again: %s -> %s", changed, next)
	}
}

type companionDefaultChoiceBackend struct{ companionTestBackend }

func (*companionDefaultChoiceBackend) Executable() string { return "" }
func (*companionDefaultChoiceBackend) Choices(context.Context) ([]wsagent.ModelChoice, []string, error) {
	return nil, []string{"low", "high"}, nil
}

func TestCompanionChoiceEmptyModelEnsureAndRelaunch(t *testing.T) {
	rt, opts := companionChoiceLaunchRuntime(t, wsagent.BackendClaude, &companionDefaultChoiceBackend{})
	runner, root := rt.agents, rt.root
	regs := runner.BackendRegistrations()
	name := wsagent.LeadProfileFor(wsagent.BackendClaude, regs)
	profile, err := wsagent.ResolveProfile(opts, root, name, regs)
	if err != nil {
		t.Fatal(err)
	}
	def := profile.Definition
	def.Model, def.Effort = "configured-model", "high"
	raw, err := json.Marshal(def)
	if err != nil {
		t.Fatal(err)
	}
	setCompanionStructured(t, opts, wsagent.ProfilePrefix+name, string(raw))
	resolved, err := wsagent.ResolveProfile(opts, root, name, regs)
	if err != nil || resolved.Definition.Model != def.Model || resolved.Definition.Effort != def.Effort {
		t.Fatalf("profile fixture: %+v %v", resolved, err)
	}
	support := wsagent.NewSupport(wsagent.SupportOptions{Runner: runner, Dir: rt.dir, DeferLoad: true})
	_ = support.Choices(context.Background())
	concrete := wsconfig.CompanionModelChoice{Harness: wsagent.BackendClaude, Model: "initial", Effort: "low"}
	if err := wsconfig.SaveCompanionWorkChoice(opts, "", &concrete); err != nil {
		t.Fatal(err)
	}
	first, err := rt.EnsureBrainSession(nil)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, wsagent.RoutePrefix+"/"+first.ReplyID+"/companion-choice", strings.NewReader(`{"harness":"claude","model":"","effort":"low"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	runner.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("direct default: %d %s", w.Code, w.Body.String())
	}
	ensure := func() string {
		t.Helper()
		info, err := rt.EnsureBrainSession(nil)
		rec, ok := runner.CompanionRecord(info.ReplyID)
		if err != nil || !info.Ready || info.Tier != "" || info.Model != "" || !ok || rec.Model != "" || rec.Effort != "low" || rec.Provider != "" {
			t.Fatalf("default ensure: info=%+v rec=%+v err=%v", info, rec, err)
		}
		read := rt.AgentsReadback().(companionAgentsReadback).Work
		if !read.Direct || read.Model != "" || read.Effort != "low" || read.Configured != "" {
			t.Fatalf("default readback: %+v", read)
		}
		return info.ReplyID
	}
	if id := ensure(); id != first.ReplyID {
		t.Fatalf("accepted default handed off: %s -> %s", first.ReplyID, id)
	}
	// Reattach without a capability cache, then reopen from the durable choice.
	_ = wsagent.NewSupport(wsagent.SupportOptions{Runner: runner, Dir: rt.dir, DeferLoad: true})
	rt.mu.Lock()
	rt.workReplyID, rt.workWSKey = "", ""
	rt.mu.Unlock()
	if id := ensure(); id != first.ReplyID {
		t.Fatalf("cold default reattachment handed off: %s -> %s", first.ReplyID, id)
	}
	if _, err := runner.CloseConversation(first.ReplyID); err != nil {
		t.Fatal(err)
	}
	reopened := ensure()
	if reopened == first.ReplyID {
		t.Fatal("closed Brain reused")
	}
	if id := ensure(); id != reopened {
		t.Fatalf("relaunched default handed off again: %s -> %s", reopened, id)
	}
}
