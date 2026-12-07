package holderhub

import "github.com/kang-sw/devenv/internal/wsholder"

// SetDomainSurvivors installs the hosted full-stop domain census. It runs after
// legacy and Go child stops, before irreversible generation shutdown, with both
// launch fences held. The callback is not installed on the nested legacy manager.
func (h *Hub) SetDomainSurvivors(probe func() []wsholder.StopFailure) {
	h.mu.Lock()
	h.domainSurvivors = probe
	h.mu.Unlock()
}
