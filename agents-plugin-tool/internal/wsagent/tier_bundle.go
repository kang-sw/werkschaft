package wsagent

import (
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func (r *Runner) leadTierConfig(root string) wsconfig.Options {
	cfg := r.opts.Config
	// Both anchors belong to the requested worktree, never the daemon's root.
	cfg.RepoRoot = canonicalWorktreePath(root)
	cfg.ProjectRoot = cfg.RepoRoot
	return cfg
}

// validLeadTierBundle treats browser provenance as a hint. An invalid or stale
// claim must never prevent a lead from launching with its chosen settings.
func (r *Runner) validLeadTierBundle(req leadRequest) string {
	slug, _ := r.validLeadTierSlot(req)
	return slug
}

// validLeadTierSlot validates claimed bundle and optional slot provenance against
// the requested worktree's routing graph, preserving bare slug provenance when
// an absent, unknown, or mismatched slot falls back to another matching slot.
func (r *Runner) validLeadTierSlot(req leadRequest) (slug, size string) {
	if req.TierBundle == "" {
		return "", ""
	}
	cfg := r.leadTierConfig(req.Root)
	graph, err := r.tierGraph(AgentCaller{Config: cfg})
	if err != nil || graph.Err() != nil {
		return "", ""
	}
	bundle, ok := graph.Routing().Bundles[req.TierBundle]
	if !ok {
		return "", ""
	}
	matches := func(slot wsconfig.TierSlot) bool {
		return TierRuntimeHarness(slot.Harness) == strings.TrimSpace(req.Harness) &&
			slot.Model == req.Model && slot.Effort == req.Effort &&
			(slot.Provider == "" || slot.Provider == req.Provider)
	}
	if bundle.Slots == nil {
		if matches(wsconfig.TierSlot{Harness: bundle.Harness, Model: bundle.Model, Effort: bundle.Effort, Provider: bundle.Provider}) {
			return req.TierBundle, ""
		}
		return "", ""
	}
	if claimed := strings.TrimSpace(req.TierBundleTier); claimed != "" {
		if slot, ok := bundle.Slots[claimed]; ok && matches(slot) {
			return req.TierBundle, claimed
		}
	}
	for _, slot := range bundle.Slots {
		if matches(slot) {
			return req.TierBundle, ""
		}
	}
	return "", ""
}
