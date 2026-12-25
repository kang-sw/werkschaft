package wsagent

import (
	"errors"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// newAgyLeadCeilingFixture registers shipped registrations over the fake
// backend and creates a no-selection AGY lead. explore:* routes to Werk
// workers; the whiteboard-executor role resolves via @lead.medium to AGY.
func newAgyLeadCeilingFixture(t *testing.T) *silentFixture {
	t.Helper()
	store := admissionStore(t)
	h, got := agentHarness(t, func(o *Options) {
		fake := o.Backends[BackendClaude].Backend
		claude := o.Backends[BackendClaude]
		claude.LeadProfile = "lead-claude"
		claude.PermissionModes = []string{"auto", "default", "plan"}
		o.Backends[BackendClaude] = claude
		o.Backends[BackendAgy] = shippedAgyRegistration(fake)
		for _, name := range []string{BackendCodex, BackendWerk} {
			reg := BuiltinBackendRegistrations()[name]
			reg.Backend = fake
			if name == BackendWerk {
				// The fake backend cannot stand in for Werk's durable process.
				reg.ProcessKind = ProcessExternal
			}
			o.Backends[name] = reg
		}
		o.TierRoles = func() ([]wsconfig.TierRole, error) {
			return []wsconfig.TierRole{{Name: "whiteboard-executor", Parent: "@lead.medium", Size: "medium"}}, nil
		}
		o.Holders = newFakeHolders(t)
		o.LeadKeys = &fakeLeadKeys{}
		o.WorkerDirectTools = func(string, string, string, []string, PermissionLevel, bool, WorkerToolExposure) ([]string, error) {
			return nil, errors.New("ordinary discovery requires a registered session")
		}
		o.ChildMailStore = func() wsmailbox.Store { return store }
	})
	for _, size := range []string{"small", "medium"} {
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.config.Config, size, "", "agy-"+size, BackendAgy, "high"); err != nil {
			t.Fatal(err)
		}
	}
	setTierRouting(t, h.config.Config, `{"nodes":{"explore":{"*":"werk.*"}}}`)
	st, err := h.runner.CreateLead(BackendAgy, h.root, LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return &silentFixture{h, h.runner.resident(st.ID).record(), got}
}

func silentBackend(spec SpawnSpec) string {
	if spec.silent == nil {
		return "<nil>"
	}
	return spec.silent.backend
}

// waitSilentPrompt waits for the fake backend start after n and asserts the
// prompted turn reached the process.
func waitSilentPrompt(t *testing.T, f *silentFixture, n int, ch <-chan TurnResult, want string) *fakeProc {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var p *fakeProc
	wstestutil.Wait(t, "silent worker launch or refusal", func() (bool, string) {
		if f.backend.startCount() > n {
			p = f.backend.proc(n)
			return true, ""
		}
		return len(ch) > 0, "waiting for backend or settlement"
	})
	if p == nil {
		t.Fatalf("launch failed: %+v", <-ch)
	}
	select {
	case prompt := <-p.sent:
		if !strings.Contains(prompt, want) {
			t.Fatalf("wrong prompt %q, want containing %q", prompt, want)
		}
	case res := <-ch:
		t.Fatalf("settled before send: %+v", res)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	return p
}

func waitReadOnlyLevel(t *testing.T, c *conv) {
	t.Helper()
	wstestutil.Wait(t, "silent worker read-only admission", func() (bool, string) {
		c.mu.Lock()
		level, source := c.workerPermissionLevel, c.workerPermissionSource
		c.mu.Unlock()
		return level == PermissionReadOnly, "level=" + string(level) + " source=" + source
	})
}

// TestAgyRouterCeilingPolicyShape pins decision (6712): AGY advertises no
// lead permission controls and declares no NativeModes/LegacyModes, so
// LegacyDefault derives workdir-write for every unmapped mode — plan is
// not read-only and bypass is not full. Companion/RigStudio modes stay
// "default" (their safeguards: TestCompanionModesCap*,
// TestCompanionSwitchSelectsApprovalMode, TestRigStudioAgy*).
func TestAgyRouterCeilingPolicyShape(t *testing.T) {
	t.Parallel()
	regs := BuiltinBackendRegistrations()
	agy := regs[BackendAgy]
	p := agy.Permission
	if len(agy.PermissionLevels) != 0 || len(p.NativeModes) != 0 || len(p.LegacyModes) != 0 {
		t.Fatalf("agy advertises levels/modes: %v %v %v, want all empty", agy.PermissionLevels, p.NativeModes, p.LegacyModes)
	}
	if p.LegacyDefault != PermissionWorkdirWrite || p.CompanionMode != "default" || p.RigStudioMode != "default" {
		t.Fatalf("agy policy = default %q companion %q studio %q, want workdir-write/default/default", p.LegacyDefault, p.CompanionMode, p.RigStudioMode)
	}
	for _, mode := range []string{"", "default", "accept-edits", "auto", "plan", "bypass", "invented-mode"} {
		if got := p.legacyLevel(mode); got != PermissionWorkdirWrite {
			t.Fatalf("agy legacyLevel(%q) = %q, want workdir-write", mode, got)
		}
	}
	for _, level := range LeadPermissionLevels() {
		if got := p.nativeMode(level); got != "" {
			t.Fatalf("agy nativeMode(%s) = %q, want none invented", level, got)
		}
	}
	if got := regs[BackendCodex].Permission.legacyLevel(""); got != "" {
		t.Fatalf("codex legacyLevel(\"\") = %q, want unresolved", got)
	}
}

// TestAgyLeadCeilingRouterSpecsAndGenericAdmission: under a no-selection
// AGY lead, strict (detachedLeadFallback=false) router spec construction
// admits explore:small (Werk) and whiteboard-executor:medium (AGY), generic
// admission admits read-only/workdir-write and refuses full, the detached
// fallback is unchanged, recorded plan/bypass derive workdir-write, and
// Claude/Codex/Werk read-only leads keep read-only ceilings.
func TestAgyLeadCeilingRouterSpecsAndGenericAdmission(t *testing.T) {
	f := newAgyLeadCeilingFixture(t)
	r := f.runner
	leadID := f.lead.ReplyID
	if _, explicit, err := r.refreshPermissionSelection(leadID, wsdashboard.SessionDir(f.dir, leadID)); err != nil || explicit {
		t.Fatalf("fixture AGY lead has an explicit selection: explicit=%v err=%v", explicit, err)
	}
	parent := ParentRef{Kind: ParentLead, ReplyID: leadID}
	if ceiling, err := r.agentCeiling(parent, false); err != nil || ceiling != PermissionWorkdirWrite {
		t.Fatalf("strict AGY lead ceiling = (%q, %v), want (workdir-write, nil)", ceiling, err)
	}

	exploreSpec, err := r.routerExploreSpec(f.lead)
	if err != nil {
		t.Fatalf("routerExploreSpec under no-selection AGY lead: %v", err)
	}
	if exploreSpec.Profile != AgentWorkerProfile(BackendWerk) || silentBackend(exploreSpec) != BackendWerk || exploreSpec.Tier != "small" {
		t.Fatalf("explore spec = profile %q backend %q tier %q, want Werk/small", exploreSpec.Profile, silentBackend(exploreSpec), exploreSpec.Tier)
	}
	boardSpec, err := r.boardWorkerSpec(f.lead)
	if err != nil {
		t.Fatalf("boardWorkerSpec under no-selection AGY lead: %v", err)
	}
	if boardSpec.Profile != AgentWorkerProfile(BackendAgy) || silentBackend(boardSpec) != BackendAgy || boardSpec.Tier != "medium" || boardSpec.Playbook != "whiteboard-executor" {
		t.Fatalf("board spec = profile %q backend %q tier/playbook %q/%q, want AGY/medium/whiteboard-executor", boardSpec.Profile, silentBackend(boardSpec), boardSpec.Tier, boardSpec.Playbook)
	}
	for _, spec := range []SpawnSpec{exploreSpec, boardSpec} {
		if spec.PermissionLevel != PermissionReadOnly {
			t.Fatalf("router spec level = %q, want read-only", spec.PermissionLevel)
		}
	}

	for _, tc := range []struct {
		level PermissionLevel
		want  string // "" admits; otherwise error must contain it
	}{
		{PermissionReadOnly, ""},
		{PermissionWorkdirWrite, ""},
		{PermissionFull, "workdir-write"},
		{"", "unresolved"},
	} {
		err := r.admitWorkerLevel(&parent, tc.level, false)
		if tc.want == "" && err != nil {
			t.Fatalf("admitWorkerLevel(%q, strict) = %v, want admitted", tc.level, err)
		}
		if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Fatalf("admitWorkerLevel(%q, strict) = %v, want refusal containing %q", tc.level, err, tc.want)
		}
	}

	missing := ParentRef{Kind: ParentLead, ReplyID: "id:agy-ceiling-missing"}
	if got, err := r.agentCeiling(missing, true); err != nil || got != PermissionWorkdirWrite {
		t.Fatalf("detached fallback ceiling = (%q, %v), want (workdir-write, nil)", got, err)
	}
	if _, err := r.agentCeiling(missing, false); err == nil {
		t.Fatal("strict ceiling for missing lead parent admitted, want error")
	}
	if err := r.admitWorkerLevel(&missing, PermissionFull, true); err == nil {
		t.Fatal("detached fallback admitted full, want refusal")
	}

	leadConv := r.resident(leadID)
	origMode := f.lead.PermissionMode
	defer func() {
		leadConv.do(func() { leadConv.update(func(rec *Record) { rec.PermissionMode = origMode }) })
	}()
	for _, mode := range []string{"plan", "bypass"} {
		leadConv.do(func() { leadConv.update(func(rec *Record) { rec.PermissionMode = mode }) })
		if got, err := r.agentCeiling(parent, false); err != nil || got != PermissionWorkdirWrite {
			t.Fatalf("AGY mode %q strict ceiling = (%q, %v), want (workdir-write, nil)", mode, got, err)
		}
		if _, err := r.routerExploreSpec(leadConv.record()); err != nil {
			t.Fatalf("routerExploreSpec under AGY mode %q: %v", mode, err)
		}
	}

	for _, tc := range []struct{ backend, mode string }{
		{BackendClaude, "plan"},
		{BackendCodex, "read-only"},
		{BackendWerk, "read-only"},
	} {
		st, err := r.CreateLead(tc.backend, f.root, LeadOptions{PermissionMode: tc.mode})
		if err != nil {
			t.Fatalf("CreateLead(%s): %v", tc.backend, err)
		}
		p := ParentRef{Kind: ParentLead, ReplyID: st.ID}
		if got, err := r.agentCeiling(p, false); err != nil || got != PermissionReadOnly {
			t.Fatalf("%s (%q) ceiling = (%q, %v), want (read-only, nil)", tc.backend, tc.mode, got, err)
		}
		if err := r.admitWorkerLevel(&p, PermissionReadOnly, false); err != nil {
			t.Fatalf("%s read-only lead refused read-only worker: %v", tc.backend, err)
		}
		if err := r.admitWorkerLevel(&p, PermissionWorkdirWrite, false); err == nil {
			t.Fatalf("%s read-only lead admitted workdir-write worker, want refusal", tc.backend)
		}
	}
}

// TestAgyLeadCeilingSilentWorkerLaunch drives the full silent explore
// launch under the no-selection AGY lead (the shared explore() helper pins
// Claude token bindings, so this drives runRouterExplore directly).
func TestAgyLeadCeilingSilentWorkerLaunch(t *testing.T) {
	f := newAgyLeadCeilingFixture(t)
	n := f.backend.startCount()
	id, ch, err := f.runner.runRouterExplore(f.lead.ReplyID, f.lead.OpenGen, "", "", "which file?")
	if err != nil {
		t.Fatal(err)
	}
	c := f.runner.resident(id)
	if c == nil {
		t.Fatal("missing resident explorer")
	}
	p := waitSilentPrompt(t, f, n, ch, "which file?")
	if rec := c.record(); rec.Backend != BackendWerk {
		t.Fatalf("silent worker backend = %q, want Werk", rec.Backend)
	}
	waitReadOnlyLevel(t, c)
	p.reply("agy-ceiling.go:42")
	silentReceipt(t, ch, id, TurnDone, "agy-ceiling.go:42")
	f.quiet(t)
}

// TestAgyLeadCeilingBoardWorkerLaunch binds a live boardRoute to the AGY
// lead and spawns the actual whiteboard-executor:medium spec (role graph,
// not the @lead.medium fallback) on the AGY fake backend: strict silent
// re-admission, prompt delivery, settlement, and clean teardown.
func TestAgyLeadCeilingBoardWorkerLaunch(t *testing.T) {
	f := newAgyLeadCeilingFixture(t)
	r := f.runner
	leadConv := r.resident(f.lead.ReplyID)
	if leadConv == nil {
		t.Fatal("missing resident AGY lead")
	}
	const sidecarKey = "agy-ceiling-sidecar"
	leadConv.do(func() {
		leadConv.update(func(rec *Record) {
			rec.BoardSidecarEnabled = true
			rec.BoardSidecarKey = sidecarKey
		})
	})
	lead := leadConv.record()
	b := &boardRoute{lead: leadConv, gen: lead.OpenGen, boardKey: lead.WSKey, sidecarKey: sidecarKey, execution: &boardRouterSpy{report: "verified"}, done: make(chan struct{})}
	b.bound.Store(true)
	leadConv.boardRoute.Store(b)
	if !b.matches(lead) || !b.owns(lead) {
		t.Fatalf("boardRoute does not bind lead: matches=%v owns=%v", b.matches(lead), b.owns(lead))
	}

	spec, err := r.boardWorkerSpec(lead)
	if err != nil {
		t.Fatalf("boardWorkerSpec: %v", err)
	}
	if spec.Profile != AgentWorkerProfile(BackendAgy) || silentBackend(spec) != BackendAgy || spec.Tier != "medium" || spec.Playbook != "whiteboard-executor" || spec.PermissionLevel != PermissionReadOnly {
		t.Fatalf("board spec = profile %q backend %q tier/playbook/level %q/%q/%q, want AGY/medium/whiteboard-executor/read-only", spec.Profile, silentBackend(spec), spec.Tier, spec.Playbook, spec.PermissionLevel)
	}
	spec.silent.board = b

	n := f.backend.startCount()
	receipt := make(chan TurnResult, 1)
	id, ch, err := r.spawnRouterWorker(spec, "board prompt", receipt)
	if err != nil {
		t.Fatalf("spawnRouterWorker: %v", err)
	}
	c := r.resident(id)
	if c == nil {
		t.Fatal("missing resident board worker")
	}
	workerKey := c.record().WSKey
	p := waitSilentPrompt(t, f, n, ch, "board prompt")
	if rec := c.record(); rec.Backend != BackendAgy || rec.Playbook != "whiteboard-executor" {
		t.Fatalf("board worker = backend %q playbook %q, want AGY/whiteboard-executor", rec.Backend, rec.Playbook)
	}
	waitReadOnlyLevel(t, c)

	p.reply("board answer")
	silentReceipt(t, ch, id, TurnDone, "board answer")

	r.closeRouterExplore(id)
	wstestutil.Wait(t, "board worker teardown", func() (bool, string) {
		return r.resident(id) == nil, "resident board worker remains"
	})
	if r.IsRouterExplore(id) {
		t.Fatal("board worker still a router explore after teardown")
	}
	if _, ok := r.RouterBoardOwner(id, workerKey); ok {
		t.Fatal("board worker still owns board route after teardown")
	}
	f.quiet(t)
}
