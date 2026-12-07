package wsagent

import "context"

// SetMiniManager binds the daemon's lifecycle owner once before requests.
func (r *Runner) SetMiniManager(m *MiniManager) { r.mini = m }

// Call outside resumeMu: closing the separate mini also takes that lock.
// A failed mini close must keep its owner record available for a retry.
func (r *Runner) closeOwnedMini(id string) error {
	if r.mini == nil {
		return nil
	}
	rec, ok := r.memoryRecordOf(id)
	if !ok || !rec.Lead || rec.Parent != nil || rec.CompanionRole != "" {
		return nil
	}
	return r.mini.CloseForLead(context.Background(), rec.ReplyID)
}

// MiniHarnessAvailability is called only while refreshing the resident catalog,
// never while reading mini State. It uses companion lead admission.
func (r *Runner) MiniHarnessAvailability(harness string) string {
	return r.companionHarnessGap(harness)
}
