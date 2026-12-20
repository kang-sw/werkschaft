package wsconfigservice

import (
	"github.com/kang-sw/devenv/internal/wsconfig"
)

// WriteHarnessTiers atomically applies exactly four harness-tier slot
// edits (set or reset for each of small, medium, large, xlarge) through
// the wsconfig transaction and reports each slot's stored and resolved
// leaves. Invalid scope, harness, or slot input wraps
// wsconfig.ErrHarnessTierEdit so HTTP layers can answer 400; load and
// save failures return the underlying error for a 500. Callers that need
// the canonical harness name for a response use
// wsconfig.NormalizeBuiltinHarness.
func WriteHarnessTiers(opts wsconfig.Options, scope wsconfig.Scope, harness string, slots map[string]wsconfig.HarnessTierEdit) (map[string]wsconfig.HarnessTierSlot, error) {
	return wsconfig.WriteHarnessTiers(opts, scope, harness, slots)
}
