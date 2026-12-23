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

// newAgyLeadCeilingFixture registers the shipped AGY registration (real
// agyPermissionPolicy) and the shipped Codex/Werk policies over the harness
// fake backend, then creates an AGY lead with no permission selection and
// no recorded native mode. The explore graph node routes explore:* to Werk
// workers; AGY tier slots are configured so @lead.medium resolves on AGY.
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
				// The fake backend cannot stand in for Werk's durable process;
				// the silent launch exercises admission, not the durable holder.
				reg.ProcessKind = ProcessExternal
			}
			o.Backends[name] = reg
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
	lead := h.runner.resident(st.ID).record()
	return &silentFixture{h, lead, got}
}

// TestAgyRouterCeilingPolicyShape pins the AGY registration shape behind
// decision (6712): AGY advertises no common lead permission controls and
// declares no native/legacy mode maps (its "plan"/"bypass" modes invent no
// level), so LegacyDefault is the derived ceiling for every unmapped mode.
// The hidden-companion and Rig Studio approval modes stay "default".
func TestAgyRouterCeilingPolicyShape(t *testing.T) {
	t.Parallel()
	regs := BuiltinBackendRegistrations()
	agy := regs[BackendAgy]
	if len(agy.PermissionLevels) != 0 {
		t.Fatalf("agy PermissionLevels = %v, want none advertised", agy.PermissionLevels)
	}
	p := agy.Permission
	if len(p.NativeModes) != 0 || len(p.LegacyModes) != 0 {
		t.Fatalf("agy NativeModes/LegacyModes = %v/%v, want both empty (no mode invention)", p.NativeModes, p.LegacyModes)
	}
	if p.LegacyDefault != PermissionWorkdirWrite {
		t.Fatalf("agy LegacyDefault = %q, want workdir-write", p.LegacyDefault)
	}
	if p.CompanionMode != "default" || p.RigStudioMode != "default" {
		t.Fatalf("agy CompanionMode/RigStudioMode = %q/%q, want default/default", p.CompanionMode, p.RigStudioMode)
	}
	for _, mode := range []string{"", "default", "accept-edits", "auto", "plan", "bypass", "invented-mode"} {
		if got := p.legacyLevel(mode); got != PermissionWorkdirWrite {
			t.Fatalf("agy legacyLevel(%q) = %q, want workdir-write (plan is not read-only, bypass is not full)", mode, got)
		}
	}
	for _, level := range LeadPermissionLevels() {
		if got := p.nativeMode(level); got != "" {
			t.Fatalf("agy nativeMode(%s) = %q, want none invented", level, got)
		}
	}
	// Claude/Codex/Werk keep enforced read-only native modes — the contrast
	// that makes their read-only lead ceilings resolvable where AGY's is
	// derived. (Full mapping tables: TestPermissionLeadMapping.)
	for _, tc := range []struct{ backend, readOnlyMode string }{
		{BackendClaude, "plan"},
		{BackendCodex, "read-only"},
		{BackendWerk, "read-only"},
	} {
		pol := regs[tc.backend].Permission
		if got := pol.nativeMode(PermissionReadOnly); got != tc.readOnlyMode {
			t.Fatalf("%s nativeMode(read-only) = %q, want %q", tc.backend, got, tc.readOnlyMode)
		}
		if got := pol.legacyLevel(tc.readOnlyMode); got != PermissionReadOnly {
			t.Fatalf("%s legacyLevel(%q) = %q, want read-only", tc.backend, tc.readOnlyMode, got)
		}
	}
	if got := regs[BackendCodex].Permission.legacyLevel(""); got != "" {
		t.Fatalf("codex legacyLevel(\"\") = %q, want unresolved", got)
	}
	if got := regs[BackendWerk].Permission.legacyLevel(""); got != PermissionWorkdirWrite {
		t.Fatalf("werk legacyLevel(\"\") = %q, want workdir-write fallback", got)
	}
}

// TestAgyLeadCeilingRouterSpecsAndGenericAdmission pins decision (6712) at
// spec construction and generic child admission: under a real AGY lead
// policy with no selection, the strict (detachedLeadFallback=false) router
// gates admit explore:small (routed to a Werk worker) and
// whiteboard-executor:medium (AGY worker, @lead.medium), generic children
// may take read-only/workdir-write but never full, and the historical
// detached-lead fallback is preserved unchanged rather than weakened into
// the strict path.
func TestAgyLeadCeilingRouterSpecsAndGenericAdmission(t *testing.T) {
	f := newAgyLeadCeilingFixture(t)
	r := f.runner
	leadID := f.lead.ReplyID
	dir := wsdashboard.SessionDir(f.dir, leadID)
	if _, explicit, err := r.refreshPermissionSelection(leadID, dir); err != nil || explicit {
		t.Fatalf("fixture AGY lead has an explicit selection: explicit=%v err=%v", explicit, err)
	}
	parent := ParentRef{Kind: ParentLead, ReplyID: leadID}
	ceiling, err := r.agentCeiling(parent, false)
	if err != nil || ceiling != PermissionWorkdirWrite {
		t.Fatalf("strict AGY lead ceiling = (%q, %v), want (workdir-write, nil)", ceiling, err)
	}

	// Spec construction: explore:small -> Werk worker, read-only.
	exploreSpec, err := r.routerExploreSpec(f.lead)
	if err != nil {
		t.Fatalf("routerExploreSpec under no-selection AGY lead: %v", err)
	}
	if exploreSpec.Profile != AgentWorkerProfile(BackendWerk) || exploreSpec.silent == nil || exploreSpec.silent.backend != BackendWerk {
		t.Fatalf("explore spec = profile %q backend %q, want Werk worker", exploreSpec.Profile, exploreSpec.silent.backend)
	}
	if exploreSpec.PermissionLevel != PermissionReadOnly || exploreSpec.Tier != "small" {
		t.Fatalf("explore spec level/tier = %q/%q, want read-only/small", exploreSpec.PermissionLevel, exploreSpec.Tier)
	}

	// Spec construction: whiteboard-executor:medium -> AGY worker (@lead.medium).
	boardSpec, err := r.boardWorkerSpec(f.lead)
	if err != nil {
		t.Fatalf("boardWorkerSpec under no-selection AGY lead: %v", err)
	}
	if boardSpec.Profile != AgentWorkerProfile(BackendAgy) || boardSpec.silent == nil || boardSpec.silent.backend != BackendAgy {
		t.Fatalf("board spec = profile %q backend %q, want AGY worker", boardSpec.Profile, boardSpec.silent.backend)
	}
	if boardSpec.PermissionLevel != PermissionReadOnly || boardSpec.Tier != "medium" || boardSpec.Playbook != "whiteboard-executor" {
		t.Fatalf("board spec level/tier/playbook = %q/%q/%q, want read-only/medium/whiteboard-executor", boardSpec.PermissionLevel, boardSpec.Tier, boardSpec.Playbook)
	}

	// Generic child admission against the derived ceiling, strict path.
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

	// The detached-lead fallback is untouched: a missing lead parent still
	// derives the historical workdir-write ceiling with fallback=true, the
	// strict path still refuses to guess, and full is refused either way.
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

	// Every unmapped AGY mode derives the same ceiling: recorded "plan"
	// must not lower it to read-only and recorded "bypass" must not raise
	// it to full — spec construction keeps admitting read-only workers.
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

	// Claude/Codex/Werk read-only leads keep their enforced read-only
	// ceilings: workers above read-only are refused, read-only admitted.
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

// TestAgyLeadCeilingSilentWorkerLaunch drives the full silent launch under
// the no-selection AGY lead: spec construction, launch re-admission
// (childAdmission in startConv), backend start and the prompted turn all
// succeed for the Werk-routed explore worker. (The shared explore() helper
// pins Claude token bindings, so this drives the same entry point directly.)
func TestAgyLeadCeilingSilentWorkerLaunch(t *testing.T) {
	f := newAgyLeadCeilingFixture(t)
	n := f.backend.startCount()
	id, ch, err := f.runner.runRouterExplore(f.lead.ReplyID, f.lead.OpenGen, "", "which file?")
	if err != nil {
		t.Fatal(err)
	}
	c := f.runner.resident(id)
	if c == nil {
		t.Fatal("missing resident explorer")
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var p *fakeProc
	wstestutil.Wait(t, "explorer launch or refusal", func() (bool, string) {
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
		if !strings.Contains(prompt, "id:"+f.lead.ReplyID) || !strings.Contains(prompt, "which file?") {
			t.Fatalf("wrong prompt %q", prompt)
		}
	case res := <-ch:
		t.Fatalf("settled before send: %+v", res)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if rec := c.record(); rec.Backend != BackendWerk {
		t.Fatalf("silent worker backend = %q, want Werk", rec.Backend)
	}
	var level PermissionLevel
	var source string
	wstestutil.Wait(t, "silent worker read-only admission", func() (bool, string) {
		c.mu.Lock()
		level, source = c.workerPermissionLevel, c.workerPermissionSource
		c.mu.Unlock()
		return level == PermissionReadOnly, "level=" + string(level) + " source=" + source
	})
	p.reply("agy-ceiling.go:42")
	silentReceipt(t, ch, id, TurnDone, "agy-ceiling.go:42")
	f.quiet(t)
}
