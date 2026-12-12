package wsagent

import (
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
	env := newSwitchTestEnv(t, func(regs map[string]BackendRegistration) {
		reg := regs[BackendCodex]
		for i := range reg.Profiles {
			if reg.Profiles[i].Name == reg.LeadProfile {
				reg.Profiles[i].Definition.Model, reg.Profiles[i].Definition.Effort = "plain", "high"
			}
		}
		regs[BackendCodex] = reg
	})
	st := env.createLead(BackendClaude, LeadOptions{CompanionRole: companionRoleWork, Model: "before", Effort: "low"})
	src := &choiceTestSource{id: st.ID, opts: env.runner.opts.Config}
	env.runner.SetCompanionPromptSource(src)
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
