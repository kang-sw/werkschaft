package wsagent

import (
	"errors"
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
)

// ResolveEphemeralAccountSlot authenticates a pool slot at startup. An empty
// slot denotes an inherited default, never a request to look up the active slot.
func (r *Runner) ResolveEphemeralAccountSlot(harness, slot string) (string, error) {
	harness = strings.TrimSpace(harness)
	if !wscred.SupportedSlotHarness(harness) {
		return "", errors.New("account_slot_unsupported")
	}
	normalized := wscred.NormalizeAccountSlotID(slot)
	if strings.TrimSpace(slot) == "" && r.strictSlotAdmission(harness) && r.opts.SlotAuthPreflight == nil {
		return "", nil // The CLI can authenticate from the environment.
	}
	if normalized != wscred.DefaultAccountSlotID && (r == nil || r.opts.AccountSlots == nil) {
		return "", errors.New("account_slot_not_found")
	}
	admitted, err := r.admitSlotTarget(Record{Backend: harness}, normalized)
	if err != nil || normalized == wscred.DefaultAccountSlotID {
		return "", err // Keep the default home out of the launch environment.
	}
	return admitted.configDir, nil
}
