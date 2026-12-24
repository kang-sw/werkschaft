package wsagent

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// Agent statuses: a turn runs; turn ended with background work running; the
// first message waits for the process; a process waits for input; asleep (no
// process, no turn); closed.
const (
	AgentRunning    = "running"
	AgentBackground = "background"
	AgentStarting   = "starting"
	AgentIdle       = "idle"
	AgentWaiting    = "waiting"
	AgentClosed     = "closed"
)

// AgentStatus is st's agent.* status.
func AgentStatus(st State) string {
	switch {
	case st.Status == StatusClosed || st.Status == StatusHandedOff:
		return AgentClosed
	case st.Status == StatusRunning || st.Compacting:
		return AgentRunning
	case st.BackgroundTasks > 0:
		return AgentBackground
	case st.Process:
		return AgentIdle
	case st.Held > 0 && st.Error == "":
		return AgentStarting
	}
	return AgentWaiting
}

// AgentAddress is conversation id's mailbox address.
func AgentAddress(id string) string { return "id:" + id }

func agentID(address string) string {
	return strings.TrimPrefix(strings.TrimSpace(address), "id:")
}

// spawnableHarness reports why harness has no spawnable tier now for a
// caller verified on callerBackend: not registered, refused across
// harnesses, or not installed. "" is spawnable.
func (r *Runner) spawnableHarness(callerBackend, harness string) string {
	why, _ := r.registeredWorkerClassified(callerBackend, harness)
	return why
}

// registeredWorker is spawnableHarness before the child check: registration,
// the caller admission, the worker role, and the executable on PATH. It runs
// no subprocess.
func (r *Runner) registeredWorker(callerBackend, harness string) string {
	why, _ := r.registeredWorkerClassified(callerBackend, harness)
	return why
}

// registeredWorkerClassified splits registeredWorker's single pass by its
// originating gate: unregistered harness, cross-harness admission refusal,
// worker-role gap, then backend availability. Only the router consumes the
// sub-reason; the why text is byte-identical to registeredWorker's.
func (r *Runner) registeredWorkerClassified(callerBackend, harness string) (string, string) {
	reg, ok := r.opts.Backends[harness]
	if !ok {
		return fmt.Sprintf("harness %q is not registered in this daemon", harness), routerSubWorkerUnavailable
	}
	if reg.Backend == nil {
		return fmt.Sprintf("harness %q is not registered in this daemon", harness), routerSubBackendUnavailable
	}
	if err := r.admitWorker(harness, callerBackend); err != nil {
		return err.Error(), routerSubCrossHarnessRefused
	}
	return r.workerRoleGapClassified(harness, reg)
}

// workerRoleGap is registeredWorker's caller-independent part: the worker
// role and the executable. A daemon-created lead (companion) reuses it
// without the cross-harness caller admission, which guards workers only.
func (r *Runner) workerRoleGap(harness string, reg BackendRegistration) string {
	why, _ := r.workerRoleGapClassified(harness, reg)
	return why
}

// workerRoleGapClassified is workerRoleGap with its gate sub-reason: a
// missing worker role/profile is a worker-availability gap, while
// supportBackendAvailability (executable/credentials) is a backend gap.
func (r *Runner) workerRoleGapClassified(harness string, reg BackendRegistration) (string, string) {
	if !reg.WorkerCapable || reg.WorkerProfile == "" {
		return fmt.Sprintf("harness %q is registered for hosted leads only, not for spawned workers", harness), routerSubWorkerUnavailable
	}
	if ok, why := r.supportBackendAvailability(harness, reg.Backend); !ok {
		return why, routerSubBackendUnavailable
	}
	return "", ""
}

// admitWorker is the one cross-harness worker admission, for both the
// decision and its text: a worker on backend for a caller verified on
// callerBackend ("" is none). Every worker entry passes it:
//   - agent.spawn's tier resolution (spawnableHarness, registeredWorker);
//   - a profile create (create), whose spawner is its spawn's caller and
//     none for a dashboard or REST creation;
//   - every launch or wake of an existing worker record (admitWorkerRecord);
//   - a rejoin (reattach, checkReattach).
//
// The tier listing and the dashboard trace quote it too (registeredWorker,
// unusableHarnessError). It refuses only a backend registered with a
// cross-harness refusal, and only for a caller not verified on that same
// backend; the record itself is kept.
func (r *Runner) admitWorker(backend, callerBackend string) error {
	if reason := r.opts.Backends[backend].crossHarnessRefusal; reason != "" && callerBackend != backend {
		return &admissionRefusal{reason: reason}
	}
	return nil
}

// admitWorkerRecord is admitWorker for an existing record. It decides from
// the record's immutable backend, lead flag, and spawner stamp (a legacy
// record's is derived from its parent's record at startup,
// resolveSpawnerBackends), before any profile resolution, so an edited or
// removed profile cannot mask the refusal. A lead is never refused.
func (r *Runner) admitWorkerRecord(rec Record) error {
	if rec.Lead {
		return nil
	}
	return r.admitWorker(rec.Backend, rec.SpawnerBackend)
}

// workerHarnesses are the registered worker-role backends, sorted.
func (r *Runner) workerHarnesses() []string {
	var out []string
	for name, reg := range r.opts.Backends {
		if reg.WorkerCapable && reg.WorkerProfile != "" {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// unusableHarnessError is an alias or route entry's error for a harness with
// no usable tiers for a caller verified on callerBackend: admitWorker's
// refusal text, else the generic text.
func (r *Runner) unusableHarnessError(callerBackend, harness string) string {
	if err := r.admitWorker(harness, callerBackend); err != nil {
		return err.Error()
	}
	if why := r.registeredWorker(callerBackend, harness); why != "" {
		return why
	}
	return fmt.Sprintf("harness %q has no spawnable tier now", harness)
}

func tierEntries(prefix string, tiers map[string]wsconfig.AgentTier) []AgentTierEntry {
	var out []AgentTierEntry
	for _, t := range []string{"small", "medium", "large", "xlarge"} {
		if m, ok := tiers[t]; ok {
			out = append(out, AgentTierEntry{Tier: prefix + t, Model: m.Model, Effort: m.Effort, Provider: m.Provider})
		}
	}
	return out
}

// AgentTiers lists what caller may pass as agent.spawn's tier.
func (r *Runner) AgentTiers(caller AgentCaller) (AgentTiers, error) {
	return r.agentTiers(caller, NewTierBindingResolver(caller.Config, r.opts.Backends))
}

func (r *Runner) agentTiers(caller AgentCaller, resolver *TierBindingResolver) (AgentTiers, error) {
	out := AgentTiers{Harness: caller.Harness, Native: []AgentTierEntry{}, Ext: []AgentTierEntry{}, Aliases: []AgentAliasEntry{}}
	usable := map[string]map[string]wsconfig.AgentTier{}
	for _, h := range r.workerHarnesses() {
		if resolver.HarnessDisabled(h) {
			continue
		}
		if why := r.spawnableHarness(caller.VerifiedBackend, h); why != "" {
			out.Unavailable = append(out.Unavailable, h+": "+why)
			continue
		}
		tiers, err := resolver.tierBindings(h, "")
		if err != nil {
			return AgentTiers{}, fmt.Errorf("read agents.tier: %w", err)
		}
		if setup, ok := r.opts.Backends[h].Backend.(workerSetup); ok {
			if why := setup.workerTierGap(tiers); why != "" {
				out.Unavailable = append(out.Unavailable, h+": "+why)
			}
			gaps := make(map[string]string)
			for _, tier := range []string{"small", "medium", "large", "xlarge"} {
				if mapping, set := tiers[tier]; set {
					why, checked := gaps[mapping.Provider]
					if !checked {
						why = setup.workerProviderGap(mapping.Provider)
						gaps[mapping.Provider] = why
					}
					if why != "" {
						out.Unavailable = append(out.Unavailable, h+"."+tier+": "+why)
						delete(tiers, tier)
					}
				}
			}
		}
		usable[h] = tiers
		if h == TierRuntimeHarness(caller.Harness) {
			out.Native = tierEntries("", tiers)
		}
		out.Ext = append(out.Ext, tierEntries(h+".", tiers)...)
	}
	aliases, err := tierAliases(caller.Config)
	if err != nil {
		return AgentTiers{}, err
	}
	names := make([]string, 0, len(aliases))
	for name := range aliases {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		target := aliases[name]
		entry := AgentAliasEntry{Alias: name, Target: target}
		if err := wsconfig.RefuseDynamicTierToken(target); err != nil {
			entry.Error = err.Error()
			out.Aliases = append(out.Aliases, entry)
			continue
		}
		h, t, _ := strings.Cut(target, ".")
		h = TierRuntimeHarness(h)
		if resolver.HarnessDisabled(h) {
			continue
		}
		if tiers, ok := usable[h]; !ok {
			entry.Error = r.unusableHarnessError(caller.VerifiedBackend, h)
		} else if m, ok := tiers[t]; !ok {
			entry.Error = fmt.Sprintf("tier %q is not set for %s", t, h)
		} else {
			entry.Model, entry.Effort = m.Model, m.Effort
		}
		out.Aliases = append(out.Aliases, entry)
	}
	routing, err := r.agentRouting(caller, usable, resolver)
	if err != nil {
		return AgentTiers{}, err
	}
	out.Routing = routing
	out.Native = nativeThroughBare(out.Native, routing)
	return out, nil
}

// nativeThroughBare makes the bare sizes agent.spawn accepts follow a project
// routing's "bare" map: a re-pointed size lists the binding it routes to (and
// is left out when that route does not resolve), the rest keep the caller
// harness's own slot.
func nativeThroughBare(native []AgentTierEntry, routing *AgentRouting) []AgentTierEntry {
	if routing == nil {
		return native
	}
	routed := map[string]AgentRouteEntry{}
	for _, route := range routing.Bare {
		routed[route.Tier] = route
	}
	if len(routed) == 0 && len(routing.hiddenBare) == 0 {
		return native
	}
	own := map[string]AgentTierEntry{}
	for _, e := range native {
		own[e.Tier] = e
	}
	out := []AgentTierEntry{}
	for _, size := range wsconfig.TierSizes {
		if routing.hiddenBare[size] {
			continue
		}
		if route, ok := routed[size]; ok {
			if route.Error == "" {
				out = append(out, AgentTierEntry{Tier: size, Model: route.Model, Effort: route.Effort, Provider: route.Provider})
			}
		} else if e, ok := own[size]; ok {
			out = append(out, e)
		}
	}
	return out
}

// agentRouting lists the routing graph for caller: each bundle, each role
// at the size its playbook declares, and each group and user node at all
// four sizes, with the binding each spawns with given usable (the
// spawnable harnesses' tiers).
func (r *Runner) agentRouting(caller AgentCaller, usable map[string]map[string]wsconfig.AgentTier, resolver *TierBindingResolver) (*AgentRouting, error) {
	graph, err := r.tierGraph(caller)
	if err != nil {
		return &AgentRouting{Supported: true, Error: err.Error(), Bundles: []AgentRouteEntry{}, Routes: []AgentRouteEntry{}}, nil
	}
	out := &AgentRouting{Supported: true, Bundles: []AgentRouteEntry{}, Routes: []AgentRouteEntry{}, Collisions: graph.Collisions(), hiddenBare: map[string]bool{}}
	if gerr := graph.Err(); gerr != nil {
		out.Error = gerr.Error()
		return out, nil
	}
	// One bundle-first context for every listed token, read from memory.
	tierCtx := r.TierContext(caller)
	entry := func(token string) (AgentRouteEntry, bool) {
		res, err := graph.ResolveIn(token, tierCtx)
		if err != nil {
			return AgentRouteEntry{Tier: token, Error: err.Error()}, true
		}
		harness := TierRuntimeHarness(res.Harness)
		if resolver.HarnessDisabled(harness) {
			return AgentRouteEntry{Tier: token}, false
		}
		e := AgentRouteEntry{Tier: token, Trace: res.Trace(), Harness: harness}
		tiers, ok := usable[harness]
		switch {
		case !ok:
			e.Error = r.unusableHarnessError(caller.VerifiedBackend, harness)
		case res.Bundle != "":
			binding, err := resolver.Routed(res)
			if err != nil {
				e.Error = err.Error()
			} else if why := r.workerProviderGap(harness, binding.Provider); why != "" {
				e.Error = why
			} else {
				e.Provider, e.Model, e.Effort = binding.Provider, binding.Model, binding.Effort
			}
		default:
			if m, ok := tiers[res.Size]; ok {
				e.Provider, e.Model, e.Effort = m.Provider, m.Model, m.Effort
			} else {
				e.Error = fmt.Sprintf("tier %q is not set for %s", res.Size, harness)
			}
		}
		return e, true
	}
	for _, name := range graph.BundleTokens() {
		if e, ok := entry(name); ok {
			out.Bundles = append(out.Bundles, e)
		}
	}
	for _, token := range graph.BareTokens() {
		if e, ok := entry(token); ok {
			out.Bare = append(out.Bare, e)
		} else {
			out.hiddenBare[token] = true
		}
	}
	// Discovery is mode-filtered, resolution is not: a packaged-role
	// offer whose effective modes exclude the caller's workflow mode is
	// left out of Routes (with its Modes metadata on the offers that
	// stay), while bundles, bare sizes, groups and user nodes stay
	// unrestricted and the graph itself keeps every node — an explicit
	// tier, a stored alias/bundle/node reference, or an unrelated write
	// naming a filtered role still resolves exactly as before.
	mode := r.callerWorkflowMode(caller)
	nodeModes := map[string][]string{}
	for _, info := range graph.Nodes() {
		if info.Kind == wsconfig.TierNodeRole && len(info.Modes) > 0 {
			nodeModes[info.Name] = append([]string(nil), info.Modes...)
		}
	}
	for _, token := range graph.RouteTokens() {
		name, _, _ := strings.Cut(token, ":")
		modes := nodeModes[name]
		if !routeVisibleInMode(modes, mode) {
			continue
		}
		if e, ok := entry(token); ok {
			e.Modes = modes
			out.Routes = append(out.Routes, e)
		}
	}
	return out, nil
}

// tierAliases reads agent.tier_aliases (global-only) for cfg.
func tierAliases(cfg wsconfig.Options) (map[string]string, error) {
	resolver := wsconfig.NewResolver(cfg, map[string]string{wsconfig.ItemAgentTierAliases: ""}, nil, nil)
	raw, err := resolver.Get("", wsconfig.ItemAgentTierAliases)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", wsconfig.ItemAgentTierAliases, err)
	}
	return wsconfig.ParseTierAliases(raw.Value)
}

// resolveTier resolves agent.spawn's tier for caller: a bare tier on the
// caller's harness, <harness>.<tier>, an alias, or, through the
// agent.tier_routing graph, a <node>:<size> role tier or a bundle name. A
// tier no spawnable harness sets fails with the valid list. bare is the
// tier rank the child records: the routed size, or xlarge for a bare bundle
// name, which supplies its model and effort directly.
func (r *Runner) resolveTier(caller AgentCaller, tier string) (harness, bare string, mapping wsconfig.AgentTier, err error) {
	harness, bare, mapping, _, err = r.resolveTierWithBundle(caller, tier)
	return
}

// bundleOrigin keeps the chosen bundle and optional concrete slot together.
// The spawn rank can be set even when the bundle has no slots.
type bundleOrigin struct {
	slug, slot string
}

// resolveTierWithBundle is resolveTierClassified for generic callers: the
// router sub-reason tag (if any) is stripped, so generic resolution keeps
// its exact error values, status and text.
func (r *Runner) resolveTierWithBundle(caller AgentCaller, tier string) (harness, bare string, mapping wsconfig.AgentTier, bundle bundleOrigin, err error) {
	harness, bare, mapping, bundle, err = r.resolveTierClassified(caller, tier)
	if tagged, ok := err.(*routerCauseError); ok {
		err = tagged.cause
	}
	return harness, bare, mapping, bundle, err
}

// resolveTierClassified additionally tags originating-gate refusals with
// their closed-enum router sub-reason for the router's diagnostic
// projections: the registered-worker gate (cross-harness / worker / backend
// availability) and the disabled-harness and provider-readiness gates
// (backend_unavailable). Every other failure stays untagged here; the
// router defaults only genuine route problems to tier_resolution.
func (r *Runner) resolveTierClassified(caller AgentCaller, tier string) (harness, bare string, mapping wsconfig.AgentTier, bundle bundleOrigin, err error) {
	resolver := NewTierBindingResolver(caller.Config, r.opts.Backends)
	raw := strings.ToLower(strings.TrimSpace(tier))
	if raw == "" {
		return "", "", mapping, bundle, r.tierRefusal(caller, resolver, "tier is required")
	}
	// Expand a fresh explicit dotted call before any inference or synthesis.
	raw = wsconfig.DirectTierToken(raw)
	size, directLead := wsconfig.ParseDirectLeadTier(raw)
	if !directLead {
		if err := wsconfig.RefuseDynamicTierToken(raw); err != nil {
			return "", "", mapping, bundle, r.tierRefusal(caller, resolver, err.Error())
		}
	}
	switch h, t, dotted := strings.Cut(raw, "."); {
	case directLead:
		// A root lead launched from a live bundle routes @lead.<size> through
		// the graph, like agent.tiers and config.resolve_agent (7332). A graph
		// error or a harness fallback keeps the direct harness path below.
		if r.RootLeadTierBundle(caller) != "" {
			if graph, gerr := r.tierGraph(caller); gerr == nil {
				if res, rerr := graph.ResolveIn(raw, r.TierContext(caller)); rerr == nil && res.Bundle != "" {
					return r.routedBundle(caller, resolver, tier, res, graph)
				}
			}
		}
		harness, bare = r.RootLeadHarness(caller), size
		if harness == "" {
			return "", "", mapping, bundle, r.tierRefusal(caller, resolver, fmt.Sprintf("tier %q: missing root lead harness context", tier))
		}
	case dotted:
		harness, bare = h, wsconfig.NormalizedTier(t)
	case wsconfig.NormalizedTier(raw) != "":
		harness, bare = caller.Harness, wsconfig.NormalizedTier(raw)
		// A project routing's "bare" map can re-point the size off the caller's
		// harness; the rest of the resolution is the routed tier's.
		res, graph, rerr := r.routeBare(caller, raw)
		if rerr != nil {
			return "", "", mapping, bundle, r.tierRefusal(caller, resolver, rerr.Error())
		}
		if graph != nil {
			if res.Bundle != "" {
				return r.routedBundle(caller, resolver, tier, res, graph)
			}
			harness, bare = res.Harness, res.Size
		}
	default:
		aliases, aerr := tierAliases(caller.Config)
		if aerr != nil {
			return "", "", mapping, bundle, aerr
		}
		target, ok := aliases[raw]
		if !ok {
			// Not a legacy token: resolve it through the routing graph.
			// Exact aliases already won above, so the graph's own alias
			// checks only apply at the nodes a walk passes.
			graph, gerr := r.tierGraph(caller)
			if gerr != nil {
				return "", "", mapping, bundle, gerr
			}
			res, rerr := graph.ResolveIn(raw, r.TierContext(caller))
			if rerr != nil {
				return "", "", mapping, bundle, r.tierRefusal(caller, resolver, rerr.Error())
			}
			if res.Bundle != "" {
				return r.routedBundle(caller, resolver, tier, res, graph)
			}
			harness, bare = res.Harness, res.Size
			break
		}
		if err := wsconfig.RefuseDynamicTierToken(target); err != nil {
			return "", "", mapping, bundle, r.tierRefusal(caller, resolver, err.Error())
		}
		h, t, _ := strings.Cut(target, ".")
		harness, bare = h, t
	}
	if bare == "" {
		return "", "", mapping, bundle, r.tierRefusal(caller, resolver, fmt.Sprintf("tier %q names no tier (small, medium, large, xlarge)", tier))
	}
	harness = TierRuntimeHarness(harness)
	if err := resolver.CheckHarness(harness); err != nil {
		return "", "", mapping, bundle, routerCause(routerSubBackendUnavailable, fmt.Errorf("tier %q: %w", tier, err))
	}
	if why, subReason := r.registeredWorkerClassified(caller.VerifiedBackend, harness); why != "" {
		return "", "", mapping, bundle, routerCause(subReason, r.tierRefusal(caller, resolver, fmt.Sprintf("tier %q: %s", tier, why)))
	}
	mapping, err = resolver.harnessSlot(harness, bare)
	var noSlot noTierSlotError
	if errors.As(err, &noSlot) {
		return "", "", mapping, bundle, r.tierRefusal(caller, resolver, fmt.Sprintf("tier %q: %v", tier, err))
	}
	if err != nil {
		return "", "", mapping, bundle, err
	}
	if why := r.workerStartProviderGap(harness, mapping.Provider); why != "" {
		return "", "", mapping, bundle, routerCause(routerSubBackendUnavailable, r.tierRefusal(caller, resolver, fmt.Sprintf("tier %q: %s", tier, why)))
	}
	return harness, bare, mapping, bundle, nil
}

// routeBare resolves raw, a bare size, through the project routing's "bare"
// map for caller. graph is nil when nothing re-points the size (the common
// case: no file beyond the routing value is read) or the stored routing does
// not parse, which leaves bare sizes on the caller's harness like every legacy
// token. A re-pointed size whose routing is invalid is an error.
func (r *Runner) routeBare(caller AgentCaller, raw string) (res wsconfig.TierResolution, graph *wsconfig.TierGraph, err error) {
	routing, lerr := wsconfig.LoadTierRouting(caller.Config)
	if lerr != nil || !routing.RoutesBare(raw) {
		return res, nil, nil
	}
	graph, err = r.tierGraph(caller)
	if err != nil {
		return res, nil, err
	}
	res, err = graph.ResolveIn(raw, r.TierContext(caller))
	if err != nil {
		return res, nil, err
	}
	return res, graph, nil
}

// routedBundle is resolveTier's result for a routing-graph bundle terminal:
// its own model and effort on its harness, after the spawn's availability and
// provider checks. The returned rank is the resolution's size, or xlarge for a
// bare bundle name.
func (r *Runner) routedBundle(caller AgentCaller, resolver *TierBindingResolver, tier string, res wsconfig.TierResolution, graph *wsconfig.TierGraph) (harness, rank string, binding wsconfig.AgentTier, bundle bundleOrigin, err error) {
	harness = TierRuntimeHarness(res.Harness)
	if err := resolver.CheckHarness(harness); err != nil {
		return "", "", binding, bundle, routerCause(routerSubBackendUnavailable, fmt.Errorf("tier %q (%s): %w", tier, res.Trace(), err))
	}
	if why, subReason := r.registeredWorkerClassified(caller.VerifiedBackend, harness); why != "" {
		return "", "", binding, bundle, routerCause(subReason, r.tierRefusal(caller, resolver, fmt.Sprintf("tier %q (%s): %s", tier, res.Trace(), why)))
	}
	binding, err = resolver.Routed(res)
	if err != nil {
		return "", "", binding, bundle, badRequest("tier %q (%s): %v", tier, res.Trace(), err)
	}
	if why := r.workerStartProviderGap(harness, binding.Provider); why != "" {
		return "", "", binding, bundle, routerCause(routerSubBackendUnavailable, r.tierRefusal(caller, resolver, fmt.Sprintf("tier %q (%s): %s", tier, res.Trace(), why)))
	}
	var slot string
	if graph != nil && graph.Routing().Bundles[res.Bundle].Slots != nil {
		slot = res.Size
	}
	return harness, res.Rank(), binding, bundleOrigin{slug: res.Bundle, slot: slot}, nil
}
