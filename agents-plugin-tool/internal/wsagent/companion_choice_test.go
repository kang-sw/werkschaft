package wsagent

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// A provider lead can be admitted while worker-only permission is narrower.
type choiceProviderBackend struct {
	admittingSwitchBackend
	revision uint64
}

func (*choiceProviderBackend) workerProviderGap(string) string                    { return "worker permission refused" }
func (*choiceProviderBackend) workerCredentialGap() string                        { return "" }
func (*choiceProviderBackend) workerTierGap(map[string]wsconfig.AgentTier) string { return "" }
func (b *choiceProviderBackend) choiceRevision() uint64                           { return b.revision }

func TestCompanionChoiceProviderPickerCapabilities(t *testing.T) {
	backend := &choiceProviderBackend{}
	backend.admitFn = func(provider, model string) error {
		if provider != "local/lab" || model == "forbidden" {
			return errors.New("lead admission refused")
		}
		return nil
	}
	env := newSwitchTestEnv(t, func(regs map[string]BackendRegistration) {
		reg := regs[BackendWerk]
		reg.Backend, reg.ProcessKind = backend, ProcessExternal
		regs[BackendWerk] = reg
	})
	support := NewSupport(SupportOptions{Runner: env.runner, Dir: env.dir, DeferLoad: true})
	thinking := false
	support.pickerCache = map[string]cachedChoices{BackendWerk: {
		models: []ModelChoice{
			{ID: "reason", Provider: "local/lab", Efforts: []string{"high"}},
			{ID: "plain", Provider: "local/lab", Thinking: &thinking},
		}, efforts: []string{"low", "high"}, binaryGeneration: binaryGeneration.Load(),
	}}
	choice := wsconfig.CompanionModelChoice{Harness: BackendWerk, Provider: "local/lab", Model: "reason", Effort: "high"}
	if err := env.runner.ValidateCompanionModelChoice(choice); err != nil {
		t.Fatal(err)
	}
	choice.Effort = "low"
	if err := env.runner.ValidateCompanionModelChoice(choice); err == nil {
		t.Fatal("ignored model effort override")
	}
	choice.Model, choice.Effort = "plain", "high"
	if err := env.runner.ValidateCompanionModelChoice(choice); err == nil {
		t.Fatal("thinking=false accepted effort")
	}
	choice.Effort = ""
	if err := env.runner.ValidateCompanionModelChoice(choice); err != nil {
		t.Fatal(err)
	}
	choice.Model = "forbidden"
	if err := env.runner.ValidateCompanionModelChoice(choice); err == nil {
		t.Fatal("lead admission ignored")
	}
	choice.Model, choice.Effort = "reason", "high"
	backend.revision++
	if err := env.runner.ValidateCompanionModelChoice(choice); err == nil {
		t.Fatal("stale provider capability admitted")
	}
}

func TestCompanionChoiceOmittedUnsupportedEffort(t *testing.T) {
	env, st, _ := newChoiceTest(t)
	support := env.runner.companionChoices.Load()
	thinking := false
	entry := support.cache[BackendClaude]
	entry.models = []ModelChoice{{ID: "plain", Thinking: &thinking}}
	support.cache[BackendClaude] = entry
	w := choicePost(t, env, st.ID, "settings", `{"model":"plain"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	assertChoice(t, env, "plain", "")
	w = choicePost(t, env, st.ID, "settings", `{"effort":"high"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestCompanionChoiceRejectsAmbiguousJSON(t *testing.T) {
	env, st, src := newChoiceTest(t)
	for _, raw := range []string{
		`{"harness":"claude","model":"one","model":"two"}`,
		`{"harness":"claude","Model":"one"}`,
		`{"harness":"claude","model":"one","effort":null}`,
		`{"harness":"claude","model":null}`,
		`{"harness":"claude","model":"","model":""}`,
		`{"preset":"auto","effort":""}`,
		`{"harness":"claude"}`,
		`{"preset":"companion.d-aaaaaaaaaaaaaa"}`,
	} {
		w := choicePost(t, env, st.ID, "companion-choice", raw)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", raw, w.Code, w.Body.String())
		}
	}
	if src.saves != 0 {
		t.Fatal("invalid input mutated choice")
	}
}

func TestCompanionChoiceHarnessOmitsUnsupportedProfileEffort(t *testing.T) {
	env, st, _ := newChoiceTest(t)
	setChoiceProfileDefault(t, env, BackendCodex, "plain", "high")
	support := NewSupport(SupportOptions{Runner: env.runner, Dir: env.dir, DeferLoad: true})
	thinking := false
	support.cache[BackendCodex] = cachedChoices{models: []ModelChoice{{ID: "plain", Thinking: &thinking}}, efforts: []string{"high"}, binaryGeneration: binaryGeneration.Load()}
	w := choicePost(t, env, st.ID, "harness", `{"harness":"codex","model":"plain"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	assertChoice(t, env, "plain", "")
	if rec := env.diskRecord(st.ID); rec.Effort != "" {
		t.Fatalf("profile effort restored: %+v", rec)
	}
}

func TestCompanionChoiceDirectLaunchAdmissionUsesExactProvider(t *testing.T) {
	backend := &choiceProviderBackend{}
	env := newSwitchTestEnv(t, func(regs map[string]BackendRegistration) {
		reg := regs[BackendWerk]
		reg.Backend, reg.ProcessKind = backend, ProcessExternal
		regs[BackendWerk] = reg
	})
	name := LeadProfileFor(BackendWerk, env.runner.opts.Backends)
	rp, err := env.runner.resolve(name, env.root)
	if err != nil {
		t.Fatal(err)
	}
	def := rp.Definition
	def.Model, def.Provider, def.Effort = "profile-model", "openai", "high"
	raw, err := json.Marshal(def)
	if err != nil {
		t.Fatal(err)
	}
	resolver := wsconfig.NewResolver(env.runner.opts.Config, nil, nil, nil)
	if err := resolver.SetStructured(ProfilePrefix+name, raw, wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	rp, err = env.runner.resolve(name, env.root)
	if err != nil || rp.Definition.Provider != "openai" || rp.Definition.Effort != "high" {
		t.Fatalf("profile fixture: %+v %v", rp, err)
	}
	var calls [][2]string
	denyImplicit := false
	backend.admitFn = func(provider, model string) error {
		calls = append(calls, [2]string{provider, model})
		if denyImplicit && provider == "" {
			return errors.New("implicit provider refused")
		}
		return nil
	}
	direct := LeadOptions{CompanionRole: companionRoleWork, CompanionWorkDirect: true, Model: "direct"}
	st, err := env.runner.CreateLead(BackendWerk, env.root, direct)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0] != [2]string{"", "direct"} {
		t.Fatalf("admitted profile provider instead of direct choice: %v", calls)
	}
	if rec := env.diskRecord(st.ID); rec.Provider != "" || rec.Effort != "" || rec.Model != "direct" {
		t.Fatalf("direct record inherited defaults: %+v", rec)
	}
	denyImplicit = true
	before := len(env.runner.List())
	if _, err := env.runner.CreateLead(BackendWerk, env.root, direct); err == nil {
		t.Fatal("profile provider bypassed implicit provider refusal")
	}
	if len(env.runner.List()) != before {
		t.Fatal("refused direct admission created a record")
	}
	// Ordinary omission still admits and persists the profile's provider.
	ordinary, err := env.runner.CreateLead(BackendWerk, env.root, LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if last := calls[len(calls)-1]; last != [2]string{"openai", "profile-model"} {
		t.Fatalf("ordinary admission changed: %v", calls)
	}
	if rec := env.diskRecord(ordinary.ID); rec.Provider != "openai" || rec.Effort != "high" || rec.Model != "profile-model" {
		t.Fatalf("ordinary defaults changed: %+v", rec)
	}
}

func TestCompanionChoiceProviderRequiresConcreteModel(t *testing.T) {
	env := newSwitchTestEnv(t, func(regs map[string]BackendRegistration) {
		reg := regs[BackendWerk]
		reg.Backend = WerkBackend{}
		regs[BackendWerk] = reg
	})
	st := env.createLead(BackendClaude, LeadOptions{CompanionRole: companionRoleWork, Model: "before"})
	src := &choiceTestSource{id: st.ID, opts: env.runner.opts.Config}
	env.runner.SetCompanionPromptSource(src)
	if _, err := env.runner.SetSettings(st.ID, ptr("before"), nil); err != nil {
		t.Fatal(err)
	}
	setChoiceProfileDefault(t, env, BackendWerk, "configured-model", "high")
	selector, prior, _, err := wsconfig.CompanionWorkSelection(src.opts)
	if err != nil {
		t.Fatal(err)
	}
	w := choicePost(t, env, st.ID, "companion-choice", `{"harness":"werk","provider":"openrouter","model":""}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("provider accepted no model: %d %s", w.Code, w.Body.String())
	}
	current, chosen, active, err := wsconfig.CompanionWorkSelection(src.opts)
	if err != nil || !active || current != selector || chosen != prior {
		t.Fatalf("provider refusal changed choice: %+v %v", chosen, err)
	}
	if rec := env.diskRecord(st.ID); rec.Backend != BackendClaude || rec.Model != "before" {
		t.Fatalf("provider refusal changed record: %+v", rec)
	}
}
