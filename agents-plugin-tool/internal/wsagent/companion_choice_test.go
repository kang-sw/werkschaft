package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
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

// choiceListing is a controllable listing shared by normal and provider fixtures.
type choiceListing struct {
	calls   atomic.Int32
	models  []ModelChoice
	efforts []string
	err     error
	entered chan struct{}
	release chan struct{}
	before  func(context.Context)
}

func (l *choiceListing) list(ctx context.Context) ([]ModelChoice, []string, error) {
	l.calls.Add(1)
	if l.entered != nil {
		close(l.entered)
	}
	if l.before != nil {
		l.before(ctx)
	}
	if l.release != nil {
		select {
		case <-l.release:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
	return l.models, l.efforts, l.err
}

type choiceColdBackend struct {
	*switchTestBackend
	listing *choiceListing
}

var _ ChoiceLister = (*choiceColdBackend)(nil)

func (*choiceColdBackend) Executable() string { return "" }
func (b *choiceColdBackend) Choices(ctx context.Context) ([]ModelChoice, []string, error) {
	return b.listing.list(ctx)
}

type choiceColdProvider struct {
	choiceProviderBackend
	listing                 *choiceListing
	refreshCalls, refreshed int
}

func (b *choiceColdProvider) Choices(ctx context.Context) ([]ModelChoice, []string, error) {
	return b.listing.list(ctx)
}
func (b *choiceColdProvider) refreshModelEfforts(models []ModelChoice) []ModelChoice {
	b.refreshCalls++
	b.refreshed += len(models)
	return models
}

type choiceReportedBackend struct {
	choiceColdBackend
	models  []ModelChoice
	efforts []string
}

func (b *choiceReportedBackend) sessionChoices() ([]ModelChoice, []string) {
	return b.models, b.efforts
}

func TestCompanionChoiceFreshPiPresetCanonicalizesAndResolves(t *testing.T) {
	customize := func(regs map[string]BackendRegistration) {
		reg := BuiltinBackendRegistrations()[BackendPiRPC]
		reg.Backend = &switchTestBackend{}
		regs[BackendPiRPC] = reg
	}
	setPiTiers := func(t *testing.T, cfg wsconfig.Options) {
		t.Helper()
		for _, size := range wsconfig.TierSizes {
			if _, err := wsconfig.SetGlobalAgentsTierForHarness(cfg, size, "", "pi-rpc-"+size, BackendPiRPC, "low"); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, size := range wsconfig.TierSizes {
		t.Run(size, func(t *testing.T) {
			env, st, src := newChoiceTestWith(t, customize)
			setPiTiers(t, env.runner.opts.Config)
			w := choicePost(t, env, st.ID, "companion-choice", fmt.Sprintf(`{"preset":"pi.%s"}`, size))
			if w.Code != http.StatusOK {
				t.Fatalf("fresh pi.%s preset = %d %s", size, w.Code, w.Body.String())
			}
			var got State
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.Model != "pi-rpc-"+size || got.Effort != "low" || got.Backend != BackendPiRPC {
				t.Fatalf("fresh pi.%s preset state = %+v, want canonical pi-rpc.%s binding", size, got, size)
			}
			selector, _, active, err := wsconfig.CompanionWorkSelection(src.opts)
			if err != nil || selector != "pi-rpc."+size || active || src.saves != 1 {
				t.Fatalf("selector=%q active=%v saves=%d err=%v, want canonical pi-rpc.%s preset", selector, active, src.saves, err, size)
			}
		})
	}
	t.Run("explicit-harness-pi", func(t *testing.T) {
		env, st, src := newChoiceTestWith(t, customize)
		setPiTiers(t, env.runner.opts.Config)
		w := choicePost(t, env, st.ID, "companion-choice", `{"harness":"pi","model":"pi-rpc-large"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("fresh explicit pi harness = %d %s", w.Code, w.Body.String())
		}
		var got State
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.Backend != BackendPiRPC || got.Model != "pi-rpc-large" {
			t.Fatalf("fresh explicit pi harness state = %+v, want canonical pi-rpc", got)
		}
		selector, choice, active, err := wsconfig.CompanionWorkSelection(src.opts)
		if err != nil || !active || !wsconfig.IsCompanionWorkMarker(selector) || choice.Harness != BackendPiRPC || choice.Model != "pi-rpc-large" || src.saves != 1 {
			t.Fatalf("selector=%q choice=%+v active=%v saves=%d err=%v, want canonical direct pi-rpc choice", selector, choice, active, src.saves, err)
		}
	})
}

func TestCompanionChoiceMalformedPiPresetRejected(t *testing.T) {
	env, st, src := newChoiceTest(t)
	before, _, _, err := wsconfig.CompanionWorkSelection(src.opts)
	if err != nil {
		t.Fatal(err)
	}
	w := choicePost(t, env, st.ID, "companion-choice", `{"preset":"pi. small"}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid companion preset") {
		t.Fatalf("malformed pi. small preset = %d %s, want invalid companion preset", w.Code, w.Body.String())
	}
	if src.saves != 0 {
		t.Fatalf("malformed preset saved %d times", src.saves)
	}
	after, _, _, err := wsconfig.CompanionWorkSelection(src.opts)
	if err != nil || after != before {
		t.Fatalf("malformed preset changed selector %q -> %q (%v)", before, after, err)
	}
}

func TestCompanionChoiceUnknownReadKeepsAdmittedChoice(t *testing.T) {
	for _, kind := range []string{"absent", "failed", "empty", "usable_error", "restricted", "reported_efforts", "unknown_model_efforts"} {
		t.Run(kind, func(t *testing.T) {
			listing := &choiceListing{}
			backend := &choiceReportedBackend{}
			backend.listing = listing
			env, _, _ := newChoiceTestWith(t, func(regs map[string]BackendRegistration) {
				reg := regs[BackendCodex]
				backend.switchTestBackend = reg.Backend.(*switchTestBackend)
				reg.Backend = backend
				regs[BackendCodex] = reg
			})
			support := env.runner.companionChoices.Load()
			delete(support.cache, BackendCodex)
			choice := wsconfig.CompanionModelChoice{Harness: BackendCodex, Model: "accepted", Effort: "high"}
			if err := wsconfig.SaveCompanionWorkChoice(env.runner.opts.Config, "", &choice); err != nil {
				t.Fatal(err)
			}
			entry := cachedChoices{slotContext: support.choiceContext(BackendCodex, backend), binaryGeneration: binaryGeneration.Load()}
			switch kind {
			case "failed":
				entry.err = "listing failed"
			case "usable_error":
				entry.err, entry.efforts = "partial listing", []string{"high"}
			case "restricted":
				entry.efforts = []string{"low"}
			case "reported_efforts":
				backend.efforts = []string{"high"}
			}
			if kind != "absent" {
				support.cache[BackendCodex] = entry
			}
			got := env.runner.ResolveCompanionWork(env.runner.opts.Config, "medium")
			if kind == "restricted" {
				if got.Direct || got.FallbackReason == "" {
					t.Fatalf("restriction lost: %+v", got)
				}
			} else if !got.Direct || got.Model != "accepted" || got.Effort != "high" || got.FallbackReason != "" {
				t.Fatalf("unknown invalidated admitted choice: %+v", got)
			}
			// Locked import validation never starts discovery, even on a miss.
			_ = env.runner.ValidateCompanionModelChoice(choice)
			if listing.calls.Load() != 0 {
				t.Fatal("read/import discovered models")
			}
			assertChoice(t, env, "accepted", "high")
		})
	}
}

func TestCompanionChoiceProviderImplicitCapabilitiesAndLookupCost(t *testing.T) {
	for _, rowProvider := range []string{"", "openrouter"} {
		for _, restriction := range []string{"thinking", "efforts"} {
			t.Run(fmt.Sprintf("%q/%s", rowProvider, restriction), func(t *testing.T) {
				backend := &choiceColdProvider{}
				env := newSwitchTestEnv(t, func(regs map[string]BackendRegistration) {
					reg := regs[BackendWerk]
					reg.Backend, reg.ProcessKind = backend, ProcessExternal
					regs[BackendWerk] = reg
				})
				support := NewSupport(SupportOptions{Runner: env.runner, Dir: env.dir, DeferLoad: true})
				thinking := false
				models := make([]ModelChoice, 1024)
				for i := range models {
					models[i] = ModelChoice{ID: fmt.Sprintf("other-%d", i)}
				}
				models[1022] = ModelChoice{ID: "shared", Provider: rowProvider, Efforts: []string{"low"}}
				if restriction == "thinking" {
					models[1022].Thinking = &thinking
				}
				models[1023] = ModelChoice{ID: "shared", Provider: "local/lab", Efforts: []string{"high"}}
				support.pickerCache = map[string]cachedChoices{BackendWerk: {models: models, efforts: []string{"low", "high"}, binaryGeneration: binaryGeneration.Load()}}
				for _, provider := range []string{"", "openrouter", "local/lab"} {
					choice := wsconfig.CompanionModelChoice{Harness: BackendWerk, Model: "shared", Provider: provider, Effort: "high"}
					err := env.runner.ValidateCompanionModelChoice(choice)
					if (err == nil) != (provider == "local/lab") {
						t.Fatalf("provider %q: %v", provider, err)
					}
				}
				if backend.refreshCalls != 3 || backend.refreshed != 3 {
					t.Fatalf("refreshed entire catalog: %d calls, %d rows", backend.refreshCalls, backend.refreshed)
				}
				choice := wsconfig.CompanionModelChoice{Harness: BackendWerk, Model: "shared", Provider: "openrouter"}
				if err := wsconfig.SaveCompanionWorkChoice(env.runner.opts.Config, "", &choice); err != nil {
					t.Fatal(err)
				}
				backend.refreshCalls, backend.refreshed = 0, 0
				for i := 0; i < 100; i++ {
					if got := env.runner.ResolveCompanionWork(env.runner.opts.Config, "medium"); !got.Direct || got.Provider != "openrouter" {
						t.Fatalf("%+v", got)
					}
				}
				if backend.refreshCalls != 0 {
					t.Fatal("empty effort scanned capability rows")
				}
			})
		}
	}
}

type choiceLearnedProvider struct {
	choiceProviderBackend
	werk WerkBackend
}

func (b *choiceLearnedProvider) refreshModelEfforts(models []ModelChoice) []ModelChoice {
	return b.werk.refreshModelEfforts(models)
}

func TestCompanionChoiceProviderRetainsMissingRowCapabilities(t *testing.T) {
	backend := &choiceLearnedProvider{werk: WerkBackend{efforts: newWerkEffortCache()}}
	env := newSwitchTestEnv(t, func(regs map[string]BackendRegistration) {
		reg := regs[BackendWerk]
		reg.Backend, reg.ProcessKind = backend, ProcessExternal
		regs[BackendWerk] = reg
	})
	support := NewSupport(SupportOptions{Runner: env.runner, Dir: env.dir, DeferLoad: true})
	backend.werk.learnEfforts("openrouter", "chosen", []string{"low"})
	for _, kind := range []string{"matching", "failed", "other_model", "other_provider", "unknown_listing", "thinking_false"} {
		t.Run(kind, func(t *testing.T) {
			entry := cachedChoices{efforts: werkEfforts, binaryGeneration: binaryGeneration.Load()}
			noThinking := false
			switch kind {
			case "matching":
				entry.models = []ModelChoice{{ID: "chosen", Provider: "openrouter"}}
			case "failed":
				entry.err = "provider temporarily unavailable"
			case "other_model":
				entry.models = []ModelChoice{{ID: "other"}}
			case "other_provider":
				entry.models = []ModelChoice{{ID: "chosen", Provider: "local/lab", Efforts: []string{"high"}}}
			case "unknown_listing":
				entry.efforts = nil
			case "thinking_false":
				entry.models = []ModelChoice{{ID: "chosen", Thinking: &noThinking}}
			}
			support.pickerCache = map[string]cachedChoices{BackendWerk: entry}
			for _, provider := range []string{"", "openrouter"} {
				choice := wsconfig.CompanionModelChoice{Harness: BackendWerk, Provider: provider, Model: "chosen", Effort: "high"}
				if err := env.runner.ValidateCompanionModelChoice(choice); err == nil {
					t.Fatalf("incompatible high admitted for %q; actual %q", provider, backend.werk.normalizeEffort(provider, "chosen", "high"))
				}
				choice.Effort = "low"
				err := env.runner.ValidateCompanionModelChoice(choice)
				if kind == "thinking_false" {
					if err == nil {
						t.Fatal("thinking=false ignored")
					}
				} else if err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestCompanionChoiceReportedEffortsAvailableOutsideCache(t *testing.T) {
	listing := &choiceListing{models: []ModelChoice{{ID: "ordinary-listed"}}, efforts: []string{"high"}}
	backend := &choiceReportedBackend{efforts: []string{"high"}}
	backend.listing = listing
	env, st, _ := newChoiceTestWith(t, func(regs map[string]BackendRegistration) {
		reg := regs[BackendClaude]
		backend.switchTestBackend = reg.Backend.(*switchTestBackend)
		reg.Backend = backend
		regs[BackendClaude] = reg
	})
	support := env.runner.companionChoices.Load()
	delete(support.cache, BackendClaude)
	if _, err := env.runner.SetSettings(st.ID, ptr("reported"), ptr("high")); err != nil {
		t.Fatal(err)
	}
	if listing.calls.Load() != 0 {
		t.Fatal("reported capabilities triggered discovery")
	}
	assertChoice(t, env, "reported", "high")
	if rec := env.diskRecord(st.ID); rec.Model != "reported" || rec.Effort != "high" {
		t.Fatalf("Companion report not persisted: %+v", rec)
	}
	// Ordinary selectors still discover models when only efforts were reported.
	entry, valid := support.harnessChoices(context.Background(), BackendClaude, backend, backend, true)
	if !valid || len(entry.models) != 1 || entry.models[0].ID != "ordinary-listed" || listing.calls.Load() != 1 {
		t.Fatalf("ordinary listing skipped: %+v valid=%v calls=%d", entry, valid, listing.calls.Load())
	}
}

// Provider routing must precede session reports as well as the generic cache.
type choiceReportedProvider struct {
	choiceColdProvider
	reported []ModelChoice
}

func (b *choiceReportedProvider) sessionChoices() ([]ModelChoice, []string) {
	if b.reported == nil {
		return nil, nil
	}
	return b.reported, []string{"low", "high"}
}

func TestCompanionChoiceProviderCacheAuthority(t *testing.T) {
	for _, genericEffort := range []string{"low", "high"} {
		for _, provider := range []string{"", "openrouter"} {
			for _, current := range []string{"absent", "old_revision", "old_generation", "low", "high"} {
				t.Run(fmt.Sprintf("generic_%s/provider_%q/current_%s", genericEffort, provider, current), func(t *testing.T) {
					listing := &choiceListing{models: []ModelChoice{{ID: "shared", Efforts: []string{genericEffort}}}, efforts: []string{"low", "high"}}
					backend := &choiceReportedProvider{choiceColdProvider: choiceColdProvider{listing: listing}}
					env, _, _ := newChoiceTestWith(t, func(regs map[string]BackendRegistration) {
						backend.switchTestBackend = regs[BackendClaude].Backend.(*switchTestBackend)
						reg := regs[BackendWerk]
						reg.Backend, reg.ProcessKind = backend, ProcessExternal
						regs[BackendWerk] = reg
					})
					support := env.runner.companionChoices.Load()
					// Use the real refresh path to create a generic listing with
					// its account revision, distinct from provider authority.
					support.RefreshChoices(BackendWerk)
					if listing.calls.Load() != 1 {
						t.Fatalf("generic warm calls=%d", listing.calls.Load())
					}
					generic := support.cache[BackendWerk]
					if len(generic.models) != 1 || generic.models[0].Efforts[0] != genericEffort {
						t.Fatal("generic fixture not warm")
					}
					listing.models = []ModelChoice{{ID: "shared", Efforts: []string{"high"}}}
					support.waitPickerListing(context.Background(), BackendWerk, backend)
					choice := wsconfig.CompanionModelChoice{Harness: BackendWerk, Provider: provider, Model: "shared", Effort: "high"}
					if err := env.runner.ValidateCompanionModelChoice(choice); err != nil {
						t.Fatalf("current preview refused: %v", err)
					}
					if err := wsconfig.SaveCompanionWorkChoice(env.runner.opts.Config, "", &choice); err != nil {
						t.Fatal(err)
					}

					backend.revision++
					backend.reported = []ModelChoice{{ID: "shared", Efforts: []string{"high"}}}
					switch current {
					case "absent":
						delete(support.pickerCache, BackendWerk)
					case "old_generation":
						entry := support.pickerCache[BackendWerk]
						entry.revision, entry.binaryGeneration = backend.revision, binaryGeneration.Load()+1
						support.pickerCache[BackendWerk] = entry
					case "low", "high":
						listing.models = []ModelChoice{{ID: "shared", Efforts: []string{current}}}
						support.waitPickerListing(context.Background(), BackendWerk, backend)
					}
					calls := listing.calls.Load()
					err := env.runner.ValidateCompanionModelChoice(choice)
					var miss *companionEffortMiss
					if current == "high" {
						if err != nil {
							t.Fatal(err)
						}
					} else if current == "low" {
						if err == nil || errors.As(err, &miss) {
							t.Fatalf("known restriction lost: %v", err)
						}
					} else if !errors.As(err, &miss) {
						t.Fatalf("stale generic/report supplied import authority: %v", err)
					}
					res := env.runner.ResolveCompanionWork(env.runner.opts.Config, "medium")
					if current == "low" {
						if res.Direct || res.FallbackReason == "" {
							t.Fatalf("known unsupported selection applied: %+v", res)
						}
					} else if !res.Direct || res.Provider != provider || res.Model != "shared" || res.Effort != "high" || res.FallbackReason != "" {
						t.Fatalf("unknown/current read changed admitted choice: %+v", res)
					}
					_, saved, active, err := wsconfig.CompanionWorkSelection(env.runner.opts.Config)
					if err != nil || !active || saved != choice {
						t.Fatalf("read/import changed pair: %+v %v", saved, err)
					}
					if listing.calls.Load() != calls {
						t.Fatal("read/import discovered provider models")
					}
				})
			}
		}
	}
}

func TestCompanionChoiceEffortReportKeepsMatchingModelEvidence(t *testing.T) {
	for _, kind := range []string{
		"limited", "explicit_empty", "thinking_false", "partial", "thinking_true",
		"wrong_id", "wrong_provider", "model_report", "stale_generation", "stale_revision",
		"no_cache", "no_report", "unknown", "registered_implicit_provider",
	} {
		t.Run(kind, func(t *testing.T) {
			listing := &choiceListing{}
			backend := &choiceReportedBackend{efforts: []string{"low", "high"}}
			backend.listing = listing
			env, st, src := newChoiceTestWith(t, func(regs map[string]BackendRegistration) {
				reg := regs[BackendClaude]
				backend.switchTestBackend = reg.Backend.(*switchTestBackend)
				reg.Backend = backend
				if kind == "registered_implicit_provider" {
					reg.capabilityDefaultProvider = "fake-default"
				}
				regs[BackendClaude] = reg
			})
			if _, err := env.runner.SetSettings(st.ID, ptr("prior"), ptr("low")); err != nil {
				t.Fatal(err)
			}
			beforeRecord := env.diskRecord(st.ID)
			support := env.runner.companionChoices.Load()
			row := ModelChoice{ID: "limited", Efforts: []string{"low"}}
			entry := cachedChoices{
				at: support.opts.Now(), slotContext: support.choiceContext(BackendClaude, backend),
				binaryGeneration: binaryGeneration.Load(), revision: support.choiceRev[BackendClaude],
				efforts: []string{"low"}, // a partial row still uses reported fallback
			}
			supported, unknown := false, false
			switch kind {
			case "explicit_empty":
				row.Efforts = []string{}
			case "thinking_false":
				row.Thinking = new(bool)
				row.Efforts = []string{"high"}
			case "partial":
				row.Efforts = nil
				supported = true
			case "thinking_true":
				row.Thinking = new(bool)
				*row.Thinking = true
				row.Efforts = nil
				supported = true
			case "wrong_id":
				row.ID = "other"
				supported = true
			case "wrong_provider":
				row.Provider = wsconfig.WerkDefaultProvider
				supported = true
			case "model_report":
				backend.models = []ModelChoice{{ID: "limited", Efforts: []string{"high"}}}
				supported = true
			case "stale_generation":
				entry.binaryGeneration++
				supported = true
			case "stale_revision":
				entry.revision++
				supported = true
			case "no_cache":
				supported = true
			case "no_report":
				backend.efforts = nil
			case "unknown":
				backend.efforts = nil
				row.Efforts = nil
				entry.efforts = nil
				unknown = true
			case "registered_implicit_provider":
				row.Provider = "fake-default"
				if got := env.runner.BackendRegistrations()[BackendClaude].capabilityDefaultProvider; got != "fake-default" {
					t.Fatalf("registration clone lost capability provider %q", got)
				}
			}
			entry.models = []ModelChoice{row}
			support.cache[BackendClaude] = entry
			if kind == "no_cache" {
				delete(support.cache, BackendClaude)
			}
			choice := wsconfig.CompanionModelChoice{Harness: BackendClaude, Model: "limited", Effort: "high"}
			err := env.runner.ValidateCompanionModelChoice(choice)
			if (err == nil) != supported {
				t.Fatalf("import validation: %v want supported=%v", err, supported)
			}
			var miss *companionEffortMiss
			if errors.As(err, &miss) != unknown {
				t.Fatalf("unknown classification: %v", err)
			}
			// Resolve models persisted by earlier valid admission without discovering.
			if err := wsconfig.SaveCompanionWorkChoice(src.opts, "", &choice); err != nil {
				t.Fatal(err)
			}
			got := env.runner.ResolveCompanionWork(src.opts, "medium")
			if supported || unknown {
				if !got.Direct || got.Model != "limited" || got.Effort != "high" || got.Provider != "" || got.FallbackReason != "" {
					t.Fatalf("direct read %+v", got)
				}
			} else if got.Direct || got.FallbackReason == "" {
				t.Fatalf("restricted read %+v", got)
			}
			assertChoice(t, env, "limited", "high")
			if listing.calls.Load() != 0 {
				t.Fatal("read/import discovered models")
			}

			prior := wsconfig.CompanionModelChoice{Harness: BackendClaude, Model: "prior", Effort: "low"}
			if err := wsconfig.SaveCompanionWorkChoice(src.opts, "", &prior); err != nil {
				t.Fatal(err)
			}
			beforeSelector, beforeChoice, beforeActive, err := wsconfig.CompanionWorkSelection(src.opts)
			if err != nil {
				t.Fatal(err)
			}
			w := choicePost(t, env, st.ID, "companion-choice", "{\"harness\":\"claude\",\"model\":\"limited\",\"effort\":\"high\"}")
			if supported {
				if w.Code != http.StatusOK {
					t.Fatalf("%d %s", w.Code, w.Body.String())
				}
				assertChoice(t, env, "limited", "high")
				if rec := env.diskRecord(st.ID); rec.Model != "limited" || rec.Effort != "high" || rec.Provider != "" {
					t.Fatalf("raw selection changed: %+v", rec)
				}
			} else {
				if w.Code != http.StatusBadRequest {
					t.Fatalf("%d %s", w.Code, w.Body.String())
				}
				afterSelector, afterChoice, afterActive, err := wsconfig.CompanionWorkSelection(src.opts)
				if err != nil || afterSelector != beforeSelector || afterChoice != beforeChoice || afterActive != beforeActive {
					t.Fatalf("rejection changed pair: %+v %v", afterChoice, err)
				}
				rec := env.diskRecord(st.ID)
				if rec.Model != beforeRecord.Model || rec.Effort != beforeRecord.Effort || rec.Provider != beforeRecord.Provider || rec.Backend != beforeRecord.Backend {
					t.Fatalf("rejection changed record: %+v", rec)
				}
			}
			if listing.calls.Load() != 0 {
				t.Fatal("usable or fresh negative evidence started a redundant listing")
			}
		})
	}
}
