package wsagent

import (
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// validLeadTierBundle treats browser provenance as a hint. An invalid or stale
// claim must never prevent a lead from launching with its chosen settings.
func (r *Runner) validLeadTierBundle(req leadRequest) string {
	if req.TierBundle == "" {
		return ""
	}
	cfg := r.opts.Config
	// Both anchors belong to the requested worktree, never the daemon's root.
	cfg.RepoRoot = filepath.Clean(strings.TrimSpace(req.Root))
	cfg.ProjectRoot = cfg.RepoRoot
	graph, err := r.tierGraph(AgentCaller{Config: cfg})
	if err != nil || graph.Err() != nil {
		return ""
	}
	bundle, ok := graph.Routing().Bundles[req.TierBundle]
	if !ok {
		return ""
	}
	matches := func(slot wsconfig.TierSlot) bool {
		return TierRuntimeHarness(slot.Harness) == strings.TrimSpace(req.Harness) &&
			slot.Model == req.Model && slot.Effort == req.Effort &&
			(slot.Provider == "" || slot.Provider == req.Provider)
	}
	if bundle.Slots == nil {
		if matches(wsconfig.TierSlot{Harness: bundle.Harness, Model: bundle.Model, Effort: bundle.Effort, Provider: bundle.Provider}) {
			return req.TierBundle
		}
	} else {
		for _, slot := range bundle.Slots {
			if matches(slot) {
				return req.TierBundle
			}
		}
	}
	return ""
}
