package wsagent

import (
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
)

// A reset-only callback can contain a near-saturation post-429 heuristic;
// never use it as an admission fallback when strict evidence is unavailable.
func (r *Runner) quotaAdmission(backend, slotID, model string) wslive.QuotaAdmission {
	if r == nil || backend == "" || r.opts.QuotaAdmissionForSlot == nil {
		return wslive.QuotaAdmission{}
	}
	return r.opts.QuotaAdmissionForSlot(backend, wscred.NormalizeAccountSlotID(slotID), model)
}
