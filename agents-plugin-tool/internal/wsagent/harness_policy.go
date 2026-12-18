package wsagent

import (
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func init() {
	wsconfig.RegisterSetCheck([]string{wsconfig.ItemAgentDisabledHarnesses}, func(overrides map[string]string) error {
		return ValidateDisabledHarnesses(overrides[wsconfig.ItemAgentDisabledHarnesses])
	})
	wsconfig.RegisterScalarWriteHook([]string{wsconfig.ItemAgentDisabledHarnesses}, invalidateHarnessPolicyCaches)
}

// ValidateDisabledHarnesses checks the machine-wide disabled harness list:
// canonical builtin names only (no aliases), no invalid names or duplicates,
// and at least one lead-capable harness left enabled. Empty clears the list.
func ValidateDisabledHarnesses(value string) error {
	_, err := disabledHarnessNames(value)
	return err
}

// NormalizeDisabledHarnesses returns the canonical comma-separated spelling of
// a validated disabled harness list. Empty clears it.
func NormalizeDisabledHarnesses(value string) (string, error) {
	names, err := disabledHarnessNames(value)
	if err != nil {
		return "", err
	}
	return strings.Join(names, ","), nil
}

func disabledHarnessNames(value string) ([]string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil, nil
	}
	allowed := map[string]bool{}
	for _, name := range BuiltinHarnessNames() {
		allowed[name] = true
	}
	seen := map[string]bool{}
	var names []string
	for _, raw := range strings.Split(trimmed, ",") {
		name := strings.TrimSpace(raw)
		if name == "" {
			return nil, fmt.Errorf("%s: empty harness name; use canonical names %s", wsconfig.ItemAgentDisabledHarnesses, strings.Join(BuiltinHarnessNames(), ", "))
		}
		if !allowed[name] {
			return nil, fmt.Errorf("%s: unknown or aliased harness %q; use canonical names %s", wsconfig.ItemAgentDisabledHarnesses, name, strings.Join(BuiltinHarnessNames(), ", "))
		}
		if seen[name] {
			return nil, fmt.Errorf("%s: duplicate harness %q", wsconfig.ItemAgentDisabledHarnesses, name)
		}
		seen[name] = true
		names = append(names, name)
	}
	leads := leadCapableHarnessNames()
	remaining := false
	for _, name := range leads {
		if !seen[name] {
			remaining = true
			break
		}
	}
	if !remaining {
		return nil, fmt.Errorf("%s: cannot disable every lead-capable harness (%s); at least one must remain enabled", wsconfig.ItemAgentDisabledHarnesses, strings.Join(leads, ", "))
	}
	return names, nil
}

func leadCapableHarnessNames() []string {
	var names []string
	for _, named := range builtinRegistrations() {
		if named.reg.LeadProfile != "" {
			names = append(names, named.name)
		}
	}
	return names
}

// DisabledHarnessNames returns the built-in harness names disabled by the
// global policy, in BuiltinHarnessNames order. It returns a non-nil empty
// slice when no harness is disabled.
func DisabledHarnessNames(cfg wsconfig.Options) []string {
	policy := wsconfig.LoadHarnessPolicy(cfg)
	names := make([]string, 0)
	for _, name := range BuiltinHarnessNames() {
		if policy.Disabled(name) {
			names = append(names, name)
		}
	}
	return names
}

// concretePolicyHarness resolves stored Pi spellings to their runtime target
// before a policy check. Fresh explicit pi arguments expand to pi-rpc at the
// call boundary; stored pi redirects run on werk.
func concretePolicyHarness(harness string) string {
	return TierRuntimeHarness(strings.ToLower(strings.TrimSpace(harness)))
}

// disabledHarnessError is the global policy refusal for concrete harness.
func disabledHarnessError(cfg wsconfig.Options, harness string) error {
	concrete := concretePolicyHarness(harness)
	if concrete == "" {
		return nil
	}
	return wsconfig.LoadHarnessPolicy(cfg).Check(concrete)
}

// CheckHarness refuses a concrete runtime harness disabled by the global
// policy. Callers resolve direct or stored aliases before calling.
func (r *TierBindingResolver) CheckHarness(harness string) error {
	return disabledHarnessError(r.config, harness)
}

// HarnessDisabled reports whether concrete harness is disabled now.
func (r *TierBindingResolver) HarnessDisabled(harness string) bool {
	concrete := concretePolicyHarness(harness)
	if concrete == "" {
		return false
	}
	return wsconfig.LoadHarnessPolicy(r.config).Disabled(concrete)
}

// DisabledHarnesses lists the built-in harnesses disabled by this resolver's
// global policy.
func (r *TierBindingResolver) DisabledHarnesses() []string {
	return DisabledHarnessNames(r.config)
}

// invalidateHarnessPolicyCaches makes pooled compaction targets and cached
// model listings re-read under the new policy without reloading harness
// binaries.
func invalidateHarnessPolicyCaches() {
	NotifyCompactionConfigChanged()
	binaryGeneration.Add(1)
	clearAgySessionChoices()
	clearCodexSessionChoices("")
	ClearPiRPCChoices("")
}
