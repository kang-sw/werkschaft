package wsagent

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
)

// WebResearchTarget is shared by direct playbook spawns and internal research
// runners. Binding is concrete: no later resolver may redirect it to local Werk.
type WebResearchTarget struct {
	Harness, Size              string
	TierBundle, TierBundleTier string
	Binding                    wsconfig.AgentTier
}

func (r *Runner) webResearchCapable(caller AgentCaller, harness, provider string) bool {
	policy := r.webResearchPolicy(harness)
	if policy.Priority == 0 {
		return false
	}
	if !policy.ProviderSearch {
		return true
	}
	reader, _ := r.opts.Keys.(wsconfig.SessionReader)
	resolver := wsconfig.NewResolver(caller.Config, wsconfig.WerkWebSearchDefaults(), reader, nil)
	search := wsconfig.ResolveWerkWebSearch(&resolver, caller.PolicyKey)
	return wsconfig.WerkProviderSupportsWebSearch(wsconfig.EffectiveWerkProvider(provider), search)
}

func callerOwnerID(caller AgentCaller) string {
	if caller.holder != nil {
		return caller.holder.ReplyID
	}
	return caller.Parent.ReplyID
}

// webResearchAccountSlot returns the account slot ID and registry revision that
// web research execution on harness will inspect and use for ownerID.
func (r *Runner) webResearchAccountSlot(ownerID, harness string) (string, uint64) {
	if r == nil || r.opts.AccountSlots == nil || !wscred.SupportedSlotHarness(harness) {
		return "", 0
	}
	activeID, activeRev := r.opts.AccountSlots.ActiveSlotState(harness)
	if ownerID != "" {
		if owner, ok := r.memoryRecordOf(ownerID); ok && owner.Backend == harness {
			return owner.AccountSlotID, activeRev
		}
	}
	return activeID, activeRev
}

func (r *Runner) webResearchTargetReady(caller AgentCaller, harness string, binding wsconfig.AgentTier) bool {
	if !r.webResearchCapable(caller, harness, binding.Provider) || r.workerProviderGap(harness, binding.Provider) != "" {
		return false
	}
	if wscred.SupportedSlotHarness(harness) {
		slot, _ := r.webResearchAccountSlot(callerOwnerID(caller), harness)
		if _, err := r.ResolveEphemeralAccountSlot(harness, slot); err != nil {
			return false
		}
	}
	return true
}

func webResearchRouteError(tier, harness, provider string) error {
	return badRequest("web research anti-recursion: route %q (%s) selects searchless %s provider %q; point agent.tier_routing for %s to claude, codex, agy, or web-search-enabled OpenRouter/OpenAI werk", tier, WebResearchTierRole, harness, provider, WebResearchTierRole)
}

// ResolveWebResearchTarget respects explicit routing and fails closed on a
// searchless override. Only an unconfigured role gets deterministic fallback.
func (r *Runner) ResolveWebResearchTarget(caller AgentCaller, tier string, ref AgentPlaybookRef) (WebResearchTarget, error) {
	size := ref.Size
	if size == "" {
		_, suffix, ok := strings.Cut(tier, ":")
		if ok {
			size = wsconfig.NormalizedTier(suffix)
		}
	}
	if size == "" {
		size = "small"
	}
	if tier == "" {
		tier = WebResearchTierRole + ":" + size
	}
	graph, err := r.tierGraph(caller)
	if err != nil {
		return WebResearchTarget{}, err
	}
	if err := graph.Err(); err != nil {
		return WebResearchTarget{}, err
	}
	routing := graph.Routing()
	node := routing.Nodes[WebResearchTierRole]
	explicit := ref.Group != "" || node[size] != "" || node["*"] != ""
	aliases, err := tierAliases(caller.Config)
	if err != nil {
		return WebResearchTarget{}, err
	}
	raw := strings.ToLower(strings.TrimSpace(tier))
	_, alias := aliases[raw]
	_, bundle := routing.Bundles[raw]
	stem, _, _ := strings.Cut(raw, ":")
	_, stemBundle := routing.Bundles[stem]
	explicit = explicit || alias || bundle || stemBundle

	resolver := NewTierBindingResolver(caller.Config, r.opts.Backends)
	if explicit {
		// Inspect before provider admission, so even an unauthenticated local route
		// gets the actionable anti-recursion error rather than an unrelated gap.
		resolution, err := graph.Resolve(raw, caller.Harness, r.RootLeadHarness(caller))
		if err != nil {
			return WebResearchTarget{}, err
		}
		binding, err := resolver.Routed(resolution)
		if err != nil {
			return WebResearchTarget{}, err
		}
		h := TierRuntimeHarness(resolution.Harness)
		if !r.webResearchCapable(caller, h, binding.Provider) {
			return WebResearchTarget{}, webResearchRouteError(tier, h, binding.Provider)
		}
		h, rank, binding, tierBundle, err := r.resolveTierWithBundle(caller, tier)
		return WebResearchTarget{Harness: h, Size: rank, Binding: binding, TierBundle: tierBundle.slug, TierBundleTier: tierBundle.slot}, err
	}
	h, rank, binding, tierBundle, err := r.resolveTierWithBundle(caller, tier)
	if err == nil && r.webResearchTargetReady(caller, h, binding) {
		return WebResearchTarget{Harness: h, Size: rank, Binding: binding, TierBundle: tierBundle.slug, TierBundleTier: tierBundle.slot}, nil
	}

	candidate := func(h string) (WebResearchTarget, bool) {
		if r.spawnableHarness(caller.VerifiedBackend, h) != "" {
			return WebResearchTarget{}, false
		}
		usable := func(binding wsconfig.AgentTier) (WebResearchTarget, bool) {
			if binding.Model == "" || !r.webResearchTargetReady(caller, h, binding) {
				return WebResearchTarget{}, false
			}
			binding.Backend = h
			return WebResearchTarget{Harness: h, Size: size, Binding: binding}, true
		}
		if binding, err := resolver.harnessSlot(h, size); err == nil {
			if target, ok := usable(binding); ok {
				return target, true
			}
		}
		if r.webResearchPolicy(h).ProviderSearch {
			// Werk deliberately has no builtin model. A local slot cannot be reused
			// with a different provider: only explicitly configured cloud models qualify.
			names := make([]string, 0, len(routing.Bundles))
			for name := range routing.Bundles {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				bundle := routing.Bundles[name]
				slot := wsconfig.TierSlot{Harness: bundle.Harness, Provider: bundle.Provider, Model: bundle.Model, Effort: bundle.Effort}
				if bundle.Slots != nil {
					slot = bundle.Slots[size]
				}
				if slot.Harness != h {
					continue
				}
				if target, ok := usable(wsconfig.AgentTier{Backend: h, Provider: slot.Provider, Model: slot.Model, Effort: slot.Effort}); ok {
					target.TierBundle = name
					if bundle.Slots != nil {
						target.TierBundleTier = size
					}
					return target, true
				}
			}
		}
		return WebResearchTarget{}, false
	}

	// The caller's record names its immediate parent; walking memory also finds
	// the root provider, avoiding an accidental preference for a local Werk lead.
	var ancestry []Record
	rec, found := Record{}, false
	if caller.holder != nil {
		rec, found = *caller.holder, true
	} else {
		rec, found = r.memoryRecordOf(caller.Parent.ReplyID)
	}
	seen := map[string]bool{}
	for found && rec.Parent != nil && !seen[rec.ReplyID] {
		seen[rec.ReplyID] = true
		rec, found = r.memoryRecordOf(rec.Parent.ReplyID)
		if found {
			ancestry = append(ancestry, rec)
		}
	}
	if len(ancestry) > 0 {
		parent := ancestry[0]
		if r.webResearchCapable(caller, parent.Backend, parent.Provider) {
			if target, ok := candidate(parent.Backend); ok {
				return target, nil
			}
		}
	}
	lead := r.RootLeadHarness(caller)
	leadCapable := true
	if len(ancestry) > 0 {
		root := ancestry[len(ancestry)-1]
		if root.Backend == lead {
			leadCapable = r.webResearchCapable(caller, lead, root.Provider)
		}
	} else if found && rec.Lead && rec.Backend == lead {
		leadCapable = r.webResearchCapable(caller, lead, rec.Provider)
	}
	if leadCapable {
		if target, ok := candidate(lead); ok {
			return target, nil
		}
	}
	for _, h := range r.webResearchHarnesses() {
		if target, ok := candidate(h); ok {
			return target, nil
		}
	}
	return WebResearchTarget{}, badRequest("%s: no web-search-capable target at %s; configure agent.tier_routing for %s or authenticate claude, codex, agy, or OpenRouter/OpenAI werk", fmt.Sprintf("web research route %q", tier), size, WebResearchTierRole)
}
