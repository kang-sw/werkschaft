package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Keep the existing process fixture, but expose deterministic real Support
// admission. WrapDurableBackend intentionally does not forward ChoiceLister.
type pickerLifecycleBackend struct{ *companionTestBackend }

type pickerLifecycleProcess struct{ *companionTestProc }

func (*pickerLifecycleProcess) HolderInfo() (string, int, bool) { return "fixture-holder", 0, true }
func (*pickerLifecycleProcess) StopError() error                { return nil }
func (*pickerLifecycleProcess) HolderKilled() bool              { return false }
func (*pickerLifecycleProcess) ReplayUntil(uint64, uint64)      {}
func (*pickerLifecycleProcess) Detach() bool                    { return true }
func (b *pickerLifecycleBackend) Start(ctx context.Context, spec wsagent.StartSpec) (wsagent.Process, error) {
	proc, err := b.companionTestBackend.Start(ctx, spec)
	if err != nil {
		return nil, err
	}
	return &pickerLifecycleProcess{proc.(*companionTestProc)}, nil
}

func (*pickerLifecycleBackend) Executable() string { return "" }
func (*pickerLifecycleBackend) Choices(context.Context) ([]wsagent.ModelChoice, []string, error) {
	return []wsagent.ModelChoice{{ID: "initial", Efforts: []string{"low", "high"}}, {ID: "selected", Efforts: []string{"low", "high"}}}, []string{"low", "high"}, nil
}

type pickerLifecycleFixture struct {
	*companionFixture
	opts    wsconfig.Options
	holders *wsholder.Manager
	support *wsagent.Support
	log     bytes.Buffer
}

func newPickerLifecycleFixture(t *testing.T) *pickerLifecycleFixture {
	t.Helper()
	f := newCompanionFixture(t, "rules")
	// Reuse the loopback fixture's homes and fake process, replacing its
	// fixed-Claude resolver with production resolution and a durable runner.
	f.rt.Close()
	f.daemon.Close()
	f.agents.Close()
	p := &pickerLifecycleFixture{companionFixture: f, opts: wsconfig.Options{
		RepoRoot: f.root, ConfigHome: os.Getenv("WS_CONFIG_HOME"), CacheHome: os.Getenv("WS_CACHE_HOME"),
	}}
	for _, h := range []string{"claude", "codex"} {
		for _, size := range []string{"small", "medium", "large"} {
			if _, err := wsconfig.SetGlobalAgentsTierForHarness(p.opts, size, "", "initial", h, "low"); err != nil {
				t.Fatal(err)
			}
		}
	}
	setCompanionTier(t, p.opts, wsconfig.ScopeGlobal, "dashboard.companion_level", "messenger")
	p.open()
	t.Cleanup(p.close)
	return p
}

func (p *pickerLifecycleFixture) open() {
	t := p.t
	t.Helper()
	var err error
	p.holders = wsholder.New(wsholder.Options{Dir: filepath.Join(p.dir, "holders")})
	keys := mcp.NewAgentKeyStore()
	regs := map[string]wsagent.BackendRegistration{}
	for _, h := range []string{"claude", "codex"} {
		reg := wsagent.BuiltinBackendRegistrations()[h]
		reg.Backend = &pickerLifecycleBackend{p.backend}
		reg.ProcessKind = wsagent.ProcessExternal
		regs[h] = reg
	}
	p.agents = wsagent.NewRunner(wsagent.Options{
		Dir: p.dir, Config: p.opts, Backends: regs, Keys: keys, LeadKeys: keys, Log: io.Discard,
		Holders: wsagent.ManagerHost{Manager: p.holders},
		// Only this isolated fake runner is reachable behind these test daemons.
		Trusted: func(*http.Request) (bool, bool) { return true, true },
		WSMCP: func(string) (wsagent.MCPCommand, error) {
			return wsagent.MCPCommand{Command: filepath.Join(p.dir, "unused-ws-mcp")}, nil
		},
		OnCompanionClose: func(role, id, key, reason string) { p.rt.OnCompanionClose(role, id, key, reason) },
	})
	p.rt = newCompanionRuntime(p.dir, p.root, p.agents, func() *wsdashboard.Daemon { return p.daemon }, &p.log)
	p.rt.resolveLaunch = nil
	p.rt.configOpts = p.opts
	p.support = wsagent.NewSupport(wsagent.SupportOptions{Runner: p.agents, Dir: p.dir, Config: p.opts, DeferLoad: true})
	sessions := mcp.NewDashboardSessionSource(nil)
	config, err := mcp.DashboardConfigBackend("wsflow", p.opts, sessions, p.agents.RefreshAmbient, p.agents.HarnessAvailability, regs)
	if err != nil {
		t.Fatal(err)
	}
	config.Catalog.ValidateCompanionChoice = p.agents.ValidateCompanionModelChoice
	p.daemon, err = wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: p.dir, Home: t.TempDir(), Port: 0, Log: io.Discard, Version: version,
		Agents: p.agents, Support: p.support, Sessions: sessions, Config: config,
		Harnesses: p.agents.DashboardHarnesses(), AgentRecordValidator: wsagent.ValidateLegacyRecord,
	})
	if err != nil {
		t.Fatal(err)
	}
	p.daemon.SetCompanionAgents(p.rt.AgentsReadback)
	p.daemon.SetCompanionBrain(p.rt.BrainEndpoint)
	p.daemon.SetCompanionHolderAlive(p.rt.IsHolderAlive)
	p.daemon.SetCompanionWake(p.rt.OnUserWake)
	p.daemon.SetCompanionMessengerClosed(p.rt.OnMessengerClosed)
	p.agents.SetEndpoint(p.base())
	req, _ := http.NewRequest(http.MethodPost, p.base()+"/auth/cookie", nil)
	req.Header.Set("Authorization", "Bearer "+p.daemon.Endpoint().Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var cookie struct{ Name, Value string }
	if err := json.NewDecoder(resp.Body).Decode(&cookie); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || cookie.Name == "" || cookie.Value == "" {
		t.Fatal("test cookie admission failed")
	}
	p.authCookie = &http.Cookie{Name: cookie.Name, Value: cookie.Value}
}

func (p *pickerLifecycleFixture) base() string {
	return fmt.Sprintf("http://127.0.0.1:%d", p.daemon.Endpoint().Port)
}
func (p *pickerLifecycleFixture) close() {
	p.rt.Close()
	p.agents.Close()
	p.daemon.Close()
	p.holders.Close()
}

func (p *pickerLifecycleFixture) profile(harness, model, effort string) {
	p.t.Helper()
	regs := p.agents.BackendRegistrations()
	name := wsagent.LeadProfileFor(harness, regs)
	profile, err := wsagent.ResolveProfile(p.opts, p.root, name, regs)
	if err != nil {
		p.t.Fatal(err)
	}
	profile.Definition.Model, profile.Definition.Effort = model, effort
	raw, err := json.Marshal(profile.Definition)
	if err != nil {
		p.t.Fatal(err)
	}
	setCompanionStructured(p.t, p.opts, wsagent.ProfilePrefix+name, string(raw))
}

func (p *pickerLifecycleFixture) post(id, route, raw string, status int) wsagent.State {
	p.t.Helper()
	req := httptest.NewRequest(http.MethodPost, p.base()+wsagent.RoutePrefix+"/"+id+"/"+route, bytes.NewBufferString(raw))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", p.base())
	req.AddCookie(p.authCookie)
	w := httptest.NewRecorder()
	p.daemon.Handler().ServeHTTP(w, req)
	if w.Code != status {
		p.t.Fatalf("%s HTTP %d, want %d: %s", route, w.Code, status, w.Body.String())
	}
	var st wsagent.State
	if status == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
			p.t.Fatal(err)
		}
	}
	return st
}

func (p *pickerLifecycleFixture) ensure(want wsconfig.CompanionModelChoice) string {
	p.t.Helper()
	info, err := p.rt.EnsureBrainSession(p.daemon)
	if err != nil || !info.Ready || info.ReplyID == "" {
		p.t.Fatalf("Brain ensure ready=%v: %v", info.Ready, err)
	}
	p.assertChoice(info.ReplyID, want)
	return info.ReplyID
}

func (p *pickerLifecycleFixture) assertChoice(id string, want wsconfig.CompanionModelChoice) {
	p.t.Helper()
	_, choice, active, err := wsconfig.CompanionWorkSelection(p.opts)
	if err != nil || !active || choice != want {
		p.t.Fatalf("active pair %+v active=%v err=%v, want %+v", choice, active, err, want)
	}
	rec, ok := p.agents.CompanionRecord(id)
	got := wsconfig.CompanionModelChoice{Harness: rec.Backend, Model: rec.Model, Provider: rec.Provider, Effort: rec.Effort}
	if !ok || got != want {
		p.t.Fatalf("record choice %+v want %+v", got, want)
	}
	read := p.rt.AgentsReadback().(companionAgentsReadback).Work
	if !read.Direct || read.Configured != "" || read.Harness != want.Harness || read.Model != want.Model || read.Provider != want.Provider || read.Effort != want.Effort {
		p.t.Fatalf("readback %+v, want %+v", read, want)
	}
}

func (p *pickerLifecycleFixture) settleLaunch(id string, want wsconfig.CompanionModelChoice) {
	p.t.Helper()
	p.backend.mu.Lock()
	p.backend.handler = func(proc *companionTestProc, _ string) { proc.emitTurn("fixture reply", "") }
	prior := len(p.backend.procs)
	p.backend.mu.Unlock()
	if _, err := p.agents.Send(id, "fixture resume"); err != nil {
		p.t.Fatal(err)
	}
	wstestutil.Wait(p.t, "fake Brain launched and settled", func() (bool, string) {
		st, err := p.agents.Get(id)
		p.backend.mu.Lock()
		n := len(p.backend.procs)
		p.backend.mu.Unlock()
		return err == nil && n > prior && st.Status == "idle" && st.Held == 0, fmt.Sprintf("launch=%v status=%s held=%d process=%v error=%s err=%v", n > prior, st.Status, st.Held, st.Process, st.Error, err)
	})
	p.backend.mu.Lock()
	spec := p.backend.procs[len(p.backend.procs)-1].spec
	p.backend.mu.Unlock()
	got := wsconfig.CompanionModelChoice{Harness: spec.Profile.Backend, Model: spec.Model, Provider: spec.Provider, Effort: spec.Effort}
	if got != want {
		p.t.Fatalf("actual StartSpec choice %+v want %+v", got, want)
	}
}

type pickerLegacyCase struct {
	name, route, raw, initialModel, targetModel, targetProfileModel string
	harness, effort                                                 string
}

func pickerLegacyCases() []pickerLegacyCase {
	return []pickerLegacyCase{
		{name: "settings_clear", route: "settings", raw: `{"model":""}`, initialModel: "initial", harness: "claude", effort: "low", targetProfileModel: "profile-concrete"},
		{name: "permission_clear", route: "settings/permission", raw: `{"model":"","permission_level":"workdir-write"}`, initialModel: "initial", harness: "claude", effort: "low", targetProfileModel: "profile-concrete"},
		{name: "harness_default", route: "harness", raw: `{"harness":"codex"}`, initialModel: "initial", harness: "codex", effort: "high"},
		{name: "harness_concrete", route: "harness", raw: `{"harness":"codex"}`, initialModel: "initial", harness: "codex", targetModel: "profile-concrete", targetProfileModel: "profile-concrete", effort: "high"},
		{name: "effort_default", route: "settings", raw: `{"effort":"high"}`, harness: "claude", effort: "high", targetProfileModel: "profile-concrete"},
		{name: "effort_concrete", route: "settings", raw: `{"effort":"high"}`, initialModel: "initial", targetModel: "initial", harness: "claude", effort: "high", targetProfileModel: "profile-concrete"},
		{name: "direct_default", route: "companion-choice", raw: `{"harness":"claude","model":"","effort":"low"}`, initialModel: "initial", harness: "claude", effort: "low", targetProfileModel: "profile-concrete"},
		{name: "direct_cross_default", route: "companion-choice", raw: `{"harness":"codex","model":"","effort":"low"}`, initialModel: "initial", harness: "codex", effort: "low", targetProfileModel: "profile-concrete"},
		{name: "direct_omitted_optional", route: "companion-choice", raw: `{"harness":"codex","model":"selected"}`, initialModel: "initial", harness: "codex", targetModel: "selected", targetProfileModel: "profile-concrete"},
	}
}

func (p *pickerLifecycleFixture) accept(tc pickerLegacyCase) (string, wsconfig.CompanionModelChoice) {
	p.t.Helper()
	initial := wsconfig.CompanionModelChoice{Harness: "claude", Model: tc.initialModel, Effort: "low"}
	if err := wsconfig.SaveCompanionWorkChoice(p.opts, "", &initial); err != nil {
		p.t.Fatal(err)
	}
	id := p.ensure(initial)
	// The already admitted Brain predates a customized concrete profile.
	p.profile(tc.harness, tc.targetProfileModel, "high")
	st := p.post(id, tc.route, tc.raw, 200)
	want := wsconfig.CompanionModelChoice{Harness: tc.harness, Model: tc.targetModel, Effort: tc.effort}
	if st.Backend != want.Harness || st.Model != want.Model || st.Effort != want.Effort || st.Provider != want.Provider || st.CompanionRole != mcp.CompanionRoleWork {
		p.t.Fatalf("accepted response choice %s/%q/%s/%s want %+v", st.Backend, st.Model, st.Provider, st.Effort, want)
	}
	if tc.route == "settings/permission" && (st.PermissionLevel != wsagent.PermissionWorkdirWrite || st.PermissionSource != "explicit") {
		p.t.Fatal("permission handling did not remain independent")
	}
	p.assertChoice(id, want)
	return id, want
}

// Each form starts from its own admitted idle Brain. Assertions share only
// fixture code, never state or ordering between subtests.
func TestCompanionPickerLegacyLifecycle(t *testing.T) {
	for _, tc := range pickerLegacyCases() {
		t.Run(tc.name, func(t *testing.T) {
			p := newPickerLifecycleFixture(t)
			id, want := p.accept(tc)
			marker, _, _, _ := wsconfig.CompanionWorkSelection(p.opts)
			for range 2 {
				if p.ensure(want) != id {
					t.Fatal("accepted choice handed off")
				}
			}
			p.rt.OnMessengerClosed("fixture-messenger")
			reopened, err := p.rt.BrainEndpoint()
			if err != nil || reopened.ReplyID != id {
				t.Fatalf("Messenger reopen changed Brain: same=%v err=%v", reopened.ReplyID == id, err)
			}
			// Omitted model and effort still handle independent fields without
			// replacing the accepted pair or its identifier.
			p.post(id, "settings", `{"dashboard_control_access":true}`, 200)
			if now, _, _, _ := wsconfig.CompanionWorkSelection(p.opts); now != marker {
				t.Fatal("non-model settings replaced pair")
			}
			// Start/stop/resume uses actual fake process launch parameters.
			if _, err := p.agents.Stop(id); err != nil {
				t.Fatal(err)
			}
			p.settleLaunch(id, want)
			if p.ensure(want) != id {
				t.Fatal("resume caused handoff")
			}
			if _, err := p.agents.CloseConversation(id); err != nil {
				t.Fatal(err)
			}
			if _, err := p.agents.Reopen(id); err != nil {
				t.Fatal(err)
			}
			p.assertChoice(id, want)
			// An explicit conversation close retires its key for this
			// runtime. The reopened record keeps the pair; Messenger may
			// create a fresh Brain once, then must reuse it.
			closedID := id
			id = p.ensure(want)
			if id == closedID {
				t.Fatal("explicit close did not reset Brain identity")
			}
			if p.ensure(want) != id {
				t.Fatal("reopen caused repeated handoff")
			}
			if _, err := p.agents.Stop(id); err != nil {
				t.Fatal(err)
			}
			p.settleLaunch(id, want)
			// Close *all* owners, reopen the same disk with fresh runtime,
			// runner and Support. No warmed capabilities cross this boundary.
			p.close()
			p.open()
			if restarted := p.ensure(want); restarted != id {
				t.Fatal("cold restart caused a spurious handoff")
			}
			p.settleLaunch(id, want)
			for range 2 {
				if p.ensure(want) != id {
					t.Fatal("cold restart caused handoff loop")
				}
			}
			if now, _, _, _ := wsconfig.CompanionWorkSelection(p.opts); now != marker {
				t.Fatal("lifecycle changed retained pair")
			}
		})
	}
}

// An old binary can run auto while retaining the new direct pair. Simulate
// its different actual record through CreateLead, then use production Ensure
// to restore the retained choice exactly once.
func TestCompanionPickerReconcilesPriorAutoHandoff(t *testing.T) {
	p := newPickerLifecycleFixture(t)
	want := wsconfig.CompanionModelChoice{Harness: "claude", Model: "", Effort: "high"}
	if err := wsconfig.SaveCompanionWorkChoice(p.opts, "", &want); err != nil {
		t.Fatal(err)
	}
	marker, _, _, _ := wsconfig.CompanionWorkSelection(p.opts)
	p.profile("claude", "old-auto-model", "low")
	old, err := p.agents.CreateLead("claude", p.rt.launchRoot(), wsagent.LeadOptions{CompanionRole: mcp.CompanionRoleWork, Model: "old-auto-model", Effort: "low"})
	if err != nil {
		t.Fatal(err)
	}
	p.rt.mu.Lock()
	p.rt.workReplyID = old.ID
	p.rt.mu.Unlock()
	brainChat(t, p.companionFixture, old.ID, "retained-history", 2)
	id := p.ensure(want)
	if id == old.ID {
		t.Fatal("old concrete auto choice was treated as default wildcard")
	}
	if p.ensure(want) != id {
		t.Fatal("reconciliation launched twice")
	}
	if now, _, _, _ := wsconfig.CompanionWorkSelection(p.opts); now != marker {
		t.Fatal("reconciliation rewrote accepted pair")
	}
	if records := brainRecords(t, p.companionFixture, id); len(records) != 2 || records[0].Text != "retained-history-000" {
		t.Fatal("auto handoff lost history")
	}
	p.settleLaunch(id, want)
}

// This source wraps the real runtime lock, pausing after admission but before
// the real save. The competing Ensure starts while that lock is held.
type pickerSaveGate struct {
	*companionRuntime
	entered, release chan struct{}
}

func (g *pickerSaveGate) WithCompanionWorkChoice(id string, apply func(func(string, *wsconfig.CompanionModelChoice) error) (wsagent.State, error)) (wsagent.State, error) {
	return g.companionRuntime.WithCompanionWorkChoice(id, func(save func(string, *wsconfig.CompanionModelChoice) error) (wsagent.State, error) {
		return apply(func(preset string, choice *wsconfig.CompanionModelChoice) error {
			close(g.entered)
			<-g.release
			return save(preset, choice)
		})
	})
}

func TestCompanionPickerEnsureOverlappingSave(t *testing.T) {
	p := newPickerLifecycleFixture(t)
	want := wsconfig.CompanionModelChoice{Harness: "claude", Model: "initial", Effort: "low"}
	if err := wsconfig.SaveCompanionWorkChoice(p.opts, "", &want); err != nil {
		t.Fatal(err)
	}
	id := p.ensure(want)
	gate := &pickerSaveGate{companionRuntime: p.rt, entered: make(chan struct{}), release: make(chan struct{})}
	p.backend.mu.Lock()
	startsBefore := len(p.backend.procs)
	p.backend.mu.Unlock()
	p.agents.SetCompanionPromptSource(gate)
	writeDone, ensureEntered, ensureDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	t.Cleanup(func() {
		once.Do(func() { close(gate.release) })
		wstestutil.WaitSignal(t, "writer joined", writeDone)
		wstestutil.WaitSignal(t, "ensure joined", ensureDone)
	})
	var writeErr, ensureErr error
	var info wsdashboard.CompanionBrainInfo
	model, effort := "selected", "high"
	go func() { _, writeErr = p.agents.SetSettings(id, &model, &effort); close(writeDone) }()
	wstestutil.WaitSignal(t, "save holds lifecycle lock", gate.entered)
	// TryLock proves the established lock boundary, without negative timers.
	if p.rt.workLaunchMu.TryLock() {
		p.rt.workLaunchMu.Unlock()
		t.Fatal("save did not hold lifecycle lock")
	}
	go func() { close(ensureEntered); info, ensureErr = p.rt.EnsureBrainSession(p.daemon); close(ensureDone) }()
	wstestutil.WaitSignal(t, "overlapping ensure invoked", ensureEntered)
	once.Do(func() { close(gate.release) })
	wstestutil.WaitSignal(t, "choice accepted", writeDone)
	wstestutil.WaitSignal(t, "ensure completed", ensureDone)
	if writeErr != nil || ensureErr != nil || info.ReplyID != id {
		t.Fatalf("overlap write=%v ensure=%v same=%v", writeErr, ensureErr, info.ReplyID == id)
	}
	want.Model, want.Effort = model, effort
	if p.ensure(want) != id {
		t.Fatal("completed save caused redundant launch")
	}
	p.backend.mu.Lock()
	startsAfter := len(p.backend.procs)
	p.backend.mu.Unlock()
	if startsAfter != startsBefore {
		t.Fatal("overlapping ensure launched an extra process")
	}
}

func TestCompanionPickerPresetRemapAndDirectIsolation(t *testing.T) {
	rt, opts := companionTierRuntime(t, "claude", "codex")
	t.Cleanup(rt.agents.Close)
	t.Cleanup(rt.Close)
	remap := func(harness, model, effort string) {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"bundles": map[string]any{"quick": map[string]string{
			"harness": harness, "model": model, "effort": effort,
		}}})
		if err != nil {
			t.Fatal(err)
		}
		setCompanionStructured(t, opts, wsconfig.ItemAgentTierRouting, string(raw))
	}
	read := func() companionAgentsReadback { return rt.AgentsReadback().(companionAgentsReadback) }
	remap("claude", "first", "low")
	if err := wsconfig.SaveCompanionWorkChoice(opts, "quick", nil); err != nil {
		t.Fatal(err)
	}
	before := read()
	if before.Work.Direct || before.Work.Configured != "quick" || before.Work.Model != "first" {
		t.Fatalf("preset not resolved: %+v", before.Work)
	}
	remap("codex", "second", "high")
	after := read()
	if after.Work.Direct || after.Work.Configured != "quick" || after.Work.Harness != "codex" || after.Work.Model != "second" || after.Work.Effort != "high" {
		t.Fatalf("unchanged preset did not follow remap: %+v", after.Work)
	}
	if before.Body != after.Body {
		t.Fatal("work preset remap changed Body")
	}
	found := false
	for _, option := range after.Options {
		if option.Value == "quick" {
			found = option.Harness == "codex" && option.Model == "second" && option.Effort == "high"
		}
	}
	if !found {
		t.Fatal("preset listing did not follow remap")
	}
	graphBefore, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	namedBefore := rt.agents.ResolveCompanionTier(opts, "codex.medium", "medium")
	want := wsconfig.CompanionModelChoice{Harness: "codex", Model: "", Effort: "high"}
	if err := wsconfig.SaveCompanionWorkChoice(opts, "", &want); err != nil {
		t.Fatal(err)
	}
	graphAfter, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	direct := read()
	if !direct.Work.Direct || direct.Work.Harness != want.Harness || direct.Work.Model != want.Model || direct.Work.Effort != want.Effort || direct.Work.Provider != want.Provider {
		t.Fatalf("direct default was overridden: %+v", direct.Work)
	}
	// The direct save leaves both the named controls and the raw fallback
	// graph intact, including routes used outside Companion (e.g. research).
	if direct.Body != after.Body || !reflect.DeepEqual(direct.Options, after.Options) ||
		!bytes.Equal(graphBefore.StructuredOverrides[wsconfig.ItemAgentTierRouting], graphAfter.StructuredOverrides[wsconfig.ItemAgentTierRouting]) ||
		rt.agents.ResolveCompanionTier(opts, "codex.medium", "medium") != namedBefore {
		t.Fatal("direct save changed Body, named tier listings, or fallback graph")
	}
	remap("claude", "third", "low")
	if final := read(); final.Work != direct.Work || final.Body != direct.Body {
		t.Fatal("later preset remap changed the direct choice or Body")
	}
}
