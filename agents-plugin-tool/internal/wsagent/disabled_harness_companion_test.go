package wsagent

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func disabledHarnessCompanionEnv(t *testing.T) (*switchTestEnv, wsconfig.Options, []string) {
	t.Helper()
	env := newSwitchTestEnv(t, nil)
	cfg := env.runner.opts.Config
	harnesses := env.runner.companionHarnessesFor(cfg)
	if len(harnesses) < 2 {
		t.Fatalf("companion harnesses = %v, want at least two", harnesses)
	}
	for _, h := range harnesses {
		for _, size := range []string{"small", "medium", "large"} {
			if _, err := wsconfig.SetGlobalAgentsTierForHarness(cfg, size, "", h+"-"+size, h, "low"); err != nil {
				t.Fatal(err)
			}
		}
	}
	return env, cfg, harnesses
}

// TestDisabledHarnessCompanionTiers covers automatic and explicit companion
// tier selection, explicit choice refusal, and restoration on re-enable.
func TestDisabledHarnessCompanionTiers(t *testing.T) {
	env, cfg, harnesses := disabledHarnessCompanionEnv(t)
	r := env.runner
	first := harnesses[0]
	second := harnesses[1]

	auto := r.ResolveCompanionTier(cfg, "", "medium")
	if !auto.Available || auto.Harness != first {
		t.Fatalf("baseline auto companion = %+v, want %s", auto, first)
	}
	configured := first + ".large"
	explicit := r.ResolveCompanionTier(cfg, configured, "medium")
	if !explicit.Available || explicit.Harness != first || explicit.FallbackReason != "" {
		t.Fatalf("baseline explicit companion = %+v, want %s", explicit, first)
	}

	setDisabledHarnessPolicy(t, cfg, first)
	auto = r.ResolveCompanionTier(cfg, "", "medium")
	if !auto.Available || auto.Harness == first || auto.Harness != second {
		t.Fatalf("auto companion with %s disabled = %+v, want %s", first, auto, second)
	}
	explicit = r.ResolveCompanionTier(cfg, configured, "medium")
	if !explicit.Available || explicit.Harness == first || explicit.Harness != second ||
		!strings.Contains(explicit.FallbackReason, configured) || !strings.Contains(explicit.FallbackReason, "disabled_harness") {
		t.Fatalf("explicit companion with %s disabled = %+v", first, explicit)
	}
	err := r.ValidateCompanionModelChoice(wsconfig.CompanionModelChoice{Harness: first, Model: first + "-large"})
	disabledHarnessRefused(t, err, first)

	clearDisabledHarnessPolicy(t, cfg)
	auto = r.ResolveCompanionTier(cfg, "", "medium")
	if !auto.Available || auto.Harness != first {
		t.Fatalf("restored auto companion = %+v, want %s", auto, first)
	}
	explicit = r.ResolveCompanionTier(cfg, configured, "medium")
	if !explicit.Available || explicit.Harness != first || explicit.FallbackReason != "" {
		t.Fatalf("restored explicit companion = %+v, want %s", explicit, first)
	}
	if err := r.ValidateCompanionModelChoice(wsconfig.CompanionModelChoice{Harness: first, Model: first + "-large"}); err != nil {
		t.Fatalf("restored ValidateCompanionModelChoice: %v", err)
	}
}

// TestDisabledHarnessCompanionSelectors covers selector hiding of disabled
// harness slots, aliases, and bundles, and their restoration on re-enable.
func TestDisabledHarnessCompanionSelectors(t *testing.T) {
	env, cfg, harnesses := disabledHarnessCompanionEnv(t)
	r := env.runner
	first := harnesses[0]
	second := harnesses[1]
	firstAlias := first + "alias"
	secondAlias := second + "alias"
	firstBundle := first + "-bundle"
	secondBundle := second + "-bundle"
	setTierAliases(t, cfg, firstAlias+"="+first+".large "+secondAlias+"="+second+".medium")
	setTierRouting(t, cfg, `{"bundles":{"`+firstBundle+`":{"harness":"`+first+`","model":"bundle-first"},"`+secondBundle+`":{"harness":"`+second+`","model":"bundle-second"}}}`)

	hasOption := func(options []CompanionTierOption, value string) bool {
		for _, option := range options {
			if option.Value == value {
				return true
			}
		}
		return false
	}
	baseline := r.CompanionTierOptions(cfg)
	for _, want := range []string{CompanionTierAuto, first + ".large", second + ".large", firstAlias, secondAlias, firstBundle, secondBundle} {
		if !hasOption(baseline, want) {
			t.Fatalf("baseline selectors missing %q: %+v", want, baseline)
		}
	}

	setDisabledHarnessPolicy(t, cfg, first)
	hidden := r.CompanionTierOptions(cfg)
	for _, banned := range []string{first + ".small", first + ".medium", first + ".large", firstAlias, firstBundle} {
		if hasOption(hidden, banned) {
			t.Fatalf("disabled selector retained %q: %+v", banned, hidden)
		}
	}
	for _, want := range []string{CompanionTierAuto, second + ".large", secondAlias, secondBundle} {
		if !hasOption(hidden, want) {
			t.Fatalf("enabled selector missing %q while %s disabled: %+v", want, first, hidden)
		}
	}
	for _, option := range hidden {
		if option.Harness == first {
			t.Fatalf("disabled harness option survived: %+v", option)
		}
	}

	clearDisabledHarnessPolicy(t, cfg)
	restored := r.CompanionTierOptions(cfg)
	for _, want := range []string{CompanionTierAuto, first + ".large", second + ".large", firstAlias, secondAlias, firstBundle, secondBundle} {
		if !hasOption(restored, want) {
			t.Fatalf("restored selectors missing %q: %+v", want, restored)
		}
	}
}

// TestDisabledHarnessCompanionSavedChoice covers a saved direct companion
// choice falling back without launching the disabled harness, then restoring.
func TestDisabledHarnessCompanionSavedChoice(t *testing.T) {
	env, cfg, harnesses := disabledHarnessCompanionEnv(t)
	r := env.runner
	first := harnesses[0]
	second := harnesses[1]
	choice := wsconfig.CompanionModelChoice{Harness: first, Model: first + "-large"}
	if err := wsconfig.SaveCompanionWorkChoice(cfg, "", &choice); err != nil {
		t.Fatal(err)
	}
	baseline := r.ResolveCompanionWork(cfg, "medium")
	if !baseline.Direct || !baseline.Available || baseline.Harness != first {
		t.Fatalf("baseline saved companion choice = %+v, want direct %s", baseline, first)
	}
	setDisabledHarnessPolicy(t, cfg, first)
	disabled := r.ResolveCompanionWork(cfg, "medium")
	if disabled.Direct || !disabled.Available || disabled.Harness == first || disabled.Harness != second ||
		!strings.Contains(disabled.FallbackReason, "companion choice unavailable") || !strings.Contains(disabled.FallbackReason, "disabled_harness") {
		t.Fatalf("saved companion choice with %s disabled = %+v, want fallback %s", first, disabled, second)
	}
	clearDisabledHarnessPolicy(t, cfg)
	restored := r.ResolveCompanionWork(cfg, "medium")
	if !restored.Direct || !restored.Available || restored.Harness != first {
		t.Fatalf("restored saved companion choice = %+v, want direct %s", restored, first)
	}
}
