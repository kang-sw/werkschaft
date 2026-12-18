package wsagent

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// CompanionTierAuto is the companion tier setting's explicit auto spelling;
// the empty value means the same.
const CompanionTierAuto = "auto"

// companionTierValue is the dashboard.companion_*_tier manifest pattern for
// a non-empty value; an option outside it could not be saved.
var companionTierValue = regexp.MustCompile(`^[a-z0-9][a-z0-9_:-]{0,63}(\.[a-z0-9][a-z0-9_-]{0,15})?$`)

// Companion tier option kinds.
const (
	CompanionTierKindAuto    = "auto"
	CompanionTierKindHarness = "harness"
	CompanionTierKindAlias   = "alias"
	CompanionTierKindBundle  = "bundle"
)

// CompanionTierResolution is where one companion role's configured tier
// lands: the harness and agents.tier binding its lead launches with. Model
// empty means the harness's own default model. Available is false only
// when no harness can host a companion lead at all. FallbackReason says why
// a configured value was not honored and auto was used instead.
type CompanionTierResolution struct {
	Direct         bool   `json:"direct,omitempty"`
	Configured     string `json:"configured"`
	Harness        string `json:"harness,omitempty"`
	Tier           string `json:"tier,omitempty"`
	Bundle         string `json:"bundle,omitempty"`
	Model          string `json:"model,omitempty"`
	Effort         string `json:"effort,omitempty"`
	Provider       string `json:"provider,omitempty"`
	Available      bool   `json:"available"`
	FallbackReason string `json:"fallback_reason,omitempty"`
}

// CompanionTierOption is one value the companion tier selectors offer, with
// the binding it launches now. Target is an alias's <harness>.<tier>.
type CompanionTierOption struct {
	Provider string `json:"provider,omitempty"`
	Value    string `json:"value"`
	Kind     string `json:"kind"`
	Harness  string `json:"harness,omitempty"`
	Tier     string `json:"tier,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
	Target   string `json:"target,omitempty"`
}

// companionAutoHarnesses excludes explicit-only companion backends so auto
// never spends their quota unasked, even when only that harness is installed.
func (r *Runner) companionAutoHarnesses(all []string) []string {
	return r.companionAutoHarnessesFor(r.opts.Config, all)
}

// companionAutoHarnessesFor excludes disabled and explicit-only candidates
// from automatic companion selection.
func (r *Runner) companionAutoHarnessesFor(cfg wsconfig.Options, all []string) []string {
	policy := wsconfig.LoadHarnessPolicy(cfg)
	var out []string
	for _, name := range all {
		if policy.Disabled(concretePolicyHarness(name)) {
			continue
		}
		if !r.opts.Backends[name].ManualCompanionOnly && r.opts.Backends[name].crossHarnessRefusal == "" {
			out = append(out, name)
		}
	}
	return out
}

// companionHarnesses are the registered harnesses that can host a
// companion lead now (a lead profile, the worker role and an available
// backend), in the launch preference order: the built-in harness order, then
// the rest by name. Disabled harnesses are excluded; auto launches only
// companionAutoHarnesses of them.
func (r *Runner) companionHarnesses() []string {
	return r.companionHarnessesFor(r.opts.Config)
}

func (r *Runner) companionHarnessesFor(cfg wsconfig.Options) []string {
	policy := wsconfig.LoadHarnessPolicy(cfg)
	var usable []string
	for name := range r.opts.Backends {
		if policy.Disabled(concretePolicyHarness(name)) {
			continue
		}
		if r.companionHarnessGap(name) == "" {
			usable = append(usable, name)
		}
	}
	sort.Strings(usable)
	out := make([]string, 0, len(usable))
	for _, preferred := range BuiltinHarnessNames() {
		if slices.Contains(usable, preferred) {
			out = append(out, preferred)
		}
	}
	for _, name := range usable {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// companionHarnessGap says why harness cannot host a companion lead now,
// "" when it can. A companion is a daemon-created lead, so the worker-only
// cross-harness admission (admitWorker) does not apply; only the lead
// profile, the worker role and the executable do.
func (r *Runner) companionHarnessGap(harness string) string {
	if harness == "" {
		return "no harness is eligible for auto to host it; name one as <harness>.<tier>"
	}
	reg, ok := r.opts.Backends[harness]
	if !ok || reg.Backend == nil {
		return fmt.Sprintf("harness %q is not registered in this daemon", harness)
	}
	if LeadProfileFor(harness, r.opts.Backends) == "" {
		return fmt.Sprintf("harness %q cannot host a lead session", harness)
	}
	return r.workerRoleGap(harness, reg)
}

// ResolveCompanionTier resolves a companion role's configured tier with cfg
// for agents.tier, agent.tier_aliases and agent.tier_routing. Empty or
// "auto" is the role's autoSize on the first auto companion harness, with
// that harness's default model when its slot is unset. An explicit value pins
// the harness it names (<harness>.<tier>, an alias, or a routing token; a
// bare tier uses the first auto companion harness) and must have a slot
// there; any value that cannot launch falls back to auto with
// FallbackReason. A ManualCompanionOnly harness is explicit-only.
func (r *Runner) ResolveCompanionTier(cfg wsconfig.Options, configured, autoSize string) CompanionTierResolution {
	raw := strings.ToLower(strings.TrimSpace(configured))
	harnesses := r.companionHarnessesFor(cfg)
	autos := r.companionAutoHarnessesFor(cfg, harnesses)
	auto := func(reason string) CompanionTierResolution {
		out := CompanionTierResolution{Configured: raw, Tier: autoSize, FallbackReason: reason}
		if len(autos) == 0 {
			if out.FallbackReason == "" {
				out.FallbackReason = "no harness can host a companion session now"
			}
			return out
		}
		out.Harness, out.Available = autos[0], true
		if tiers, err := wsconfig.HarnessTiers(cfg, out.Harness); err == nil {
			if slot, ok := tiers[autoSize]; ok && slot.Model != "" {
				out.Model, out.Effort, out.Provider = slot.Model, slot.Effort, slot.Provider
			}
		}
		return out
	}
	if raw == "" || raw == CompanionTierAuto {
		return auto("")
	}
	if len(harnesses) == 0 {
		return auto(fmt.Sprintf("%q: no harness can host a companion session now", raw))
	}
	res, err := r.companionExplicitTier(cfg, raw, firstOf(autos), NewTierBindingResolver(cfg, r.opts.Backends))
	if err != nil {
		return auto(fmt.Sprintf("%q: %v; using auto", raw, err))
	}
	res.Configured = raw
	return res
}

// ResolveCompanionWork reads selector and private binding from one cached
// global snapshot. No direct choice is exposed unless its exact pair is active.
// Cold capability caches do not undo a previously validated persisted choice.
func (r *Runner) ResolveCompanionWork(cfg wsconfig.Options, autoSize string) CompanionTierResolution {
	selector, choice, active, err := wsconfig.CompanionWorkSelection(cfg)
	if err == nil && active {
		if err = r.validateCompanionChoiceFor(cfg, choice, false); err == nil {
			return CompanionTierResolution{Direct: true, Harness: choice.Harness, Model: choice.Model,
				Effort: choice.Effort, Provider: choice.Provider, Available: true}
		}
	}
	if !active && wsconfig.IsCompanionWorkMarker(selector) {
		out := r.ResolveCompanionTier(cfg, CompanionTierAuto, autoSize)
		out.Configured = ""
		out.FallbackReason = "companion choice unavailable: invalid or unpaired direct selection; using auto"
		return out
	}
	out := r.ResolveCompanionTier(cfg, selector, autoSize)
	if err != nil {
		out = r.ResolveCompanionTier(cfg, CompanionTierAuto, autoSize)
		out.FallbackReason = fmt.Sprintf("companion choice unavailable: %v; using auto", err)
	}
	return out
}

// firstOf is the first harness of an ordered list, "" for none.
func firstOf(harnesses []string) string {
	if len(harnesses) == 0 {
		return ""
	}
	return harnesses[0]
}

// companionExplicitTier resolves a non-auto value the way agent.spawn reads
// a tier, with first as the bare tier's harness, then checks the terminal
// harness can host a companion lead.
func (r *Runner) companionExplicitTier(cfg wsconfig.Options, raw, first string, resolver *TierBindingResolver) (CompanionTierResolution, error) {
	if err := wsconfig.RefuseDynamicTierToken(raw); err != nil {
		return CompanionTierResolution{}, err
	}
	caller := AgentCaller{Config: cfg, Harness: first}
	var harness, size string
	switch h, t, dotted := strings.Cut(raw, "."); {
	case dotted:
		// A stored selector keeps its legacy fallback; fresh explicit
		// companion selections canonicalize before persistence or save.
		if IsRetiredDirectTierHarness(h) {
			return CompanionTierResolution{}, fmt.Errorf("harness %q is retired", h)
		}
		harness, size = h, wsconfig.NormalizedTier(t)
		if harness == "" || size == "" {
			return CompanionTierResolution{}, errors.New("names no tier (small, medium, large, xlarge)")
		}
	case wsconfig.NormalizedTier(raw) != "":
		harness, size = first, wsconfig.NormalizedTier(raw)
		// A project routing's "bare" map re-points the size like agent.spawn.
		routed, graph, err := r.routeBare(caller, raw)
		if err != nil {
			return CompanionTierResolution{}, err
		}
		if graph != nil {
			if routed.Bundle != "" {
				return r.companionBundle(routed, resolver)
			}
			harness, size = routed.Harness, routed.Size
		}
	default:
		aliases, err := tierAliases(cfg)
		if err != nil {
			return CompanionTierResolution{}, err
		}
		if target, ok := aliases[raw]; ok {
			if err := wsconfig.RefuseDynamicTierToken(target); err != nil {
				return CompanionTierResolution{}, err
			}
			harness, size, _ = strings.Cut(target, ".")
			break
		}
		graph, err := r.tierGraph(AgentCaller{Config: cfg})
		if err != nil {
			return CompanionTierResolution{}, err
		}
		routed, err := graph.Resolve(raw, first, r.RootLeadHarness(caller))
		if err != nil {
			return CompanionTierResolution{}, err
		}
		if routed.Bundle == "" {
			harness, size = routed.Harness, routed.Size
			break
		}
		return r.companionBundle(routed, resolver)
	}
	harness = TierRuntimeHarness(harness)
	if err := resolver.CheckHarness(harness); err != nil {
		return CompanionTierResolution{}, err
	}
	if why := r.companionHarnessGap(harness); why != "" {
		return CompanionTierResolution{}, errors.New(why)
	}
	slot, err := resolver.harnessSlot(harness, size)
	if err != nil {
		return CompanionTierResolution{}, err
	}
	if why := r.workerProviderGap(harness, slot.Provider); why != "" {
		return CompanionTierResolution{}, errors.New(why)
	}
	return CompanionTierResolution{Harness: harness, Tier: size, Model: slot.Model, Effort: slot.Effort,
		Provider: slot.Provider, Available: true}, nil
}

// companionBundle is the companion binding of a routing-graph bundle terminal,
// after the companion harness and provider checks.
func (r *Runner) companionBundle(routed wsconfig.TierResolution, resolver *TierBindingResolver) (CompanionTierResolution, error) {
	harness := TierRuntimeHarness(routed.Harness)
	if err := resolver.CheckHarness(harness); err != nil {
		return CompanionTierResolution{}, err
	}
	if why := r.companionHarnessGap(harness); why != "" {
		return CompanionTierResolution{}, errors.New(why)
	}
	binding, err := resolver.Routed(routed)
	if err != nil {
		return CompanionTierResolution{}, err
	}
	if why := r.workerProviderGap(harness, binding.Provider); why != "" {
		return CompanionTierResolution{}, errors.New(why)
	}
	return CompanionTierResolution{Harness: harness, Tier: routed.Size, Bundle: routed.Bundle,
		Model: binding.Model, Effort: binding.Effort, Provider: binding.Provider, Available: true}, nil
}

// CompanionTierOptions lists what the companion tier selectors offer: auto,
// every companion harness's set agents.tier slot as <harness>.<tier>, then
// each agent.tier_aliases name and agent.tier_routing bundle that resolves
// to a launchable binding now. Harness slots read agents.tier directly;
// alias and bundle names resolve as agent.spawn does, which can read a
// cached model catalog for a harness with no slot of its own. A name the
// tier keys' manifest pattern rejects is left out, since saving it would fail.
func (r *Runner) CompanionTierOptions(cfg wsconfig.Options) []CompanionTierOption {
	out := []CompanionTierOption{{Value: CompanionTierAuto, Kind: CompanionTierKindAuto}}
	harnesses := r.companionHarnessesFor(cfg)
	for _, h := range harnesses {
		tiers, err := wsconfig.HarnessTiers(cfg, h)
		if err != nil {
			continue
		}
		for _, size := range wsconfig.TierSizes {
			if slot, ok := tiers[size]; ok && slot.Model != "" {
				out = append(out, CompanionTierOption{Value: h + "." + size, Kind: CompanionTierKindHarness,
					Harness: h, Tier: size, Model: slot.Model, Effort: slot.Effort, Provider: slot.Provider})
			}
		}
	}
	if len(harnesses) == 0 {
		return out
	}
	resolver := NewTierBindingResolver(cfg, r.opts.Backends)
	first := firstOf(r.companionAutoHarnessesFor(cfg, harnesses))
	aliases, _ := tierAliases(cfg)
	names := make([]string, 0, len(aliases))
	for name := range aliases {
		if companionTierValue.MatchString(name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		if res, err := r.companionExplicitTier(cfg, name, first, resolver); err == nil {
			out = append(out, CompanionTierOption{Value: name, Kind: CompanionTierKindAlias, Harness: res.Harness,
				Tier: res.Tier, Model: res.Model, Effort: res.Effort, Provider: res.Provider, Target: aliases[name]})
		}
	}
	graph, err := r.tierGraph(AgentCaller{Config: cfg})
	if err != nil || graph.Err() != nil {
		return out
	}
	for _, name := range graph.BundleTokens() {
		if _, shadowed := aliases[name]; shadowed || !companionTierValue.MatchString(name) {
			continue
		}
		if res, err := r.companionExplicitTier(cfg, name, first, resolver); err == nil {
			out = append(out, CompanionTierOption{Value: name, Kind: CompanionTierKindBundle, Harness: res.Harness,
				Tier: res.Tier, Model: res.Model, Effort: res.Effort, Provider: res.Provider})
		}
	}
	return out
}
