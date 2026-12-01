package wsagent

import (
	"errors"
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
)

// ResolveEphemeralAccountSlot authenticates an explicit pool slot during startup.
// The default slot retains the harness's normal home and credential environment.
func (r *Runner) ResolveEphemeralAccountSlot(harness, slot string) (string, error) {
	harness = strings.TrimSpace(harness)
	if !wscred.SupportedSlotHarness(harness) {
		return "", errors.New("account_slot_unsupported")
	}
	normalized := wscred.NormalizeAccountSlotID(slot)
	if normalized != wscred.DefaultAccountSlotID {
		if r == nil || r.opts.AccountSlots == nil {
			return "", errors.New("account_slot_not_found")
		}
		named, ok := r.opts.AccountSlots.ResolveSlot(harness, normalized)
		if !ok {
			return "", errors.New("account_slot_not_found")
		}
		if strings.TrimSpace(named.ConfigDir) == "" {
			return "", errors.New("slot_unauthenticated")
		}
	}
	if err := r.slotTargetAuthPreflight(Record{Backend: harness}, normalized); err != nil {
		return "", err
	}
	return r.resolveAccountSlotConfigDir(harness, normalized), nil
}
