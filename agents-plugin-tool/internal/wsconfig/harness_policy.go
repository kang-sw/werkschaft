package wsconfig

import (
	"errors"
	"fmt"
	"strings"
)

// ErrDisabledHarness distinguishes a policy conflict from an unavailable binary.
var ErrDisabledHarness = errors.New("disabled_harness")

// HarnessPolicy is an immutable view for one admission or listing. Callers
// resolve direct aliases and stored legacy redirects before checking a target.
type HarnessPolicy struct {
	disabled string
	err      error
}

// LoadHarnessPolicy reads only the global snapshot. A missing override allows
// every harness. An unreadable snapshot cannot authorize new work.
func LoadHarnessPolicy(opts Options) HarnessPolicy {
	values, err := GlobalOverrides(opts)
	return HarnessPolicy{disabled: values[ItemAgentDisabledHarnesses], err: err}
}

// Disabled filters concrete candidates without changing the stored vocabulary.
func (p HarnessPolicy) Disabled(harness string) bool {
	if p.err != nil {
		return true
	}
	harness = strings.TrimSpace(harness)
	for rest := p.disabled; rest != ""; {
		name, tail, _ := strings.Cut(rest, ",")
		if harness != "" && strings.EqualFold(strings.TrimSpace(name), harness) {
			return true
		}
		rest = tail
	}
	return false
}

// Check retains the reason for an explicit refusal through wrapped errors.
func (p HarnessPolicy) Check(harness string) error {
	if p.err != nil {
		return fmt.Errorf("read harness policy: %w", p.err)
	}
	if p.Disabled(harness) {
		return fmt.Errorf("%w: harness %q is disabled in Harness adapters settings", ErrDisabledHarness, strings.ToLower(strings.TrimSpace(harness)))
	}
	return nil
}
