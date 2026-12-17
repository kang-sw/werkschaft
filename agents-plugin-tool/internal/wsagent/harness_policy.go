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
