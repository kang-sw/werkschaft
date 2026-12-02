package mcp

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

// packagedTierRoles converts a resource tree's tier-role declarations into
// the routing graph's packaged role nodes.
func packagedTierRoles(root fs.FS) ([]wsconfig.TierRole, error) {
	declared, err := wsrsrc.TierRoles(root)
	if err != nil {
		return nil, err
	}
	return tierRolesFromDeclarations(declared), nil
}

func tierRolesFromDeclarations(declared []wsrsrc.PlaybookTierRole) []wsconfig.TierRole {
	roles := make([]wsconfig.TierRole, 0, len(declared))
	for _, d := range declared {
		roles = append(roles, wsconfig.TierRole{Name: d.Role, Parent: d.Parent, Size: wsconfig.NormalizedTier(d.Size)})
	}
	return roles
}

// PackagedTierRoles is the daemon runner's Options.TierRoles: the role nodes
// of the ws package's playbooks, the package whose sessions delegate
// through agent.spawn.
func PackagedTierRoles() ([]wsconfig.TierRole, error) {
	root, err := wsrsrc.PackageResources("ws")
	if err != nil {
		return nil, err
	}
	return packagedTierRoles(root)
}

// tierGraph is the effective agent.tier_routing graph this server's
// playbooks and agent backends define, with the user's overrides and
// aliases from configOpts. It is the graph agent.spawn resolves through.
func (s *Server) tierGraph(configOpts wsconfig.Options) (*wsconfig.TierGraph, error) {
	root, err := s.rsrcRoot()
	if err != nil {
		return nil, err
	}
	roles, err := packagedTierRoles(root)
	if err != nil {
		return nil, fmt.Errorf("read packaged tier roles: %w", err)
	}
	return wsconfig.LoadTierGraph(configOpts, roles, wsagent.TierHarnesses(s.agentBackends()...))
}

// renderTierBinding is the binding a playbook.render recommendation carries:
// the model and effort the recommended tier resolves to. A bare size
// resolves through the config fallback chain for bareHarness as it always
// has. A role tier walks the routing graph for walkHarness (the caller
// harness agent.spawn uses). When the walk ends at the caller fallthrough
// (the bare size on the caller's harness), that bare size resolves exactly
// as the bare token does, for bareHarness and with its fallback chain, so
// with no user config a role tier carries its bare size's binding byte for
// byte. Any other terminal takes the binding agent.spawn launches
// (routedBinding). ok is false when the tier does not resolve or, past the
// fallthrough, the spawn could not launch it.
func (s *Server) renderTierBinding(walkHarness, bareHarness, tier string, configOpts wsconfig.Options) (model, effort string, ok bool) {
	resolver := wsagent.NewTierBindingResolver(configOpts, s.agentBackends()...)
	model, effort, _, ok = s.renderTierBindingCompat(walkHarness, bareHarness, tier, configOpts, resolver)
	return model, effort, ok
}

// bareRouted reports whether the project's agent.tier_routing "bare" map
// re-points tier, a bare size, off the caller's harness: such a size resolves
// through the graph (routedBinding) like a role tier, not the config fallback
// chain. A stored value that does not parse leaves bare sizes on the caller's
// harness, as every legacy token does.
func bareRouted(tier string, configOpts wsconfig.Options) bool {
	routing, _, _, err := wsconfig.LoadTierRoutingScoped(configOpts)
	return err == nil && routing.RoutesBare(strings.ToLower(strings.TrimSpace(tier)))
}

func isProviderTier(tier string, resolver *wsagent.TierBindingResolver) bool {
	harness, _, dotted := strings.Cut(strings.ToLower(strings.TrimSpace(tier)), ".")
	return dotted && resolver.RequiresOwnBinding(harness)
}

// renderTierBindingCompat is renderTierBinding plus the recommendation a
// v0.51.0 daemon's agent.spawn also accepts for the same target. v0.51.0
// reads only a bare size (the caller's harness), <harness>.<size>, or an
// exact legacy alias, and launches that harness's own agents.tier slot, the
// slot TierBindingResolver.Routed reads; it refuses a role tier. So a walk whose
// terminal is a slot has an equivalent old-readable form: the bare size when
// the walk fell through to the caller's harness, else <harness>.<size>. A
// bundle terminal (its own model and effort) has none, and compat is "" for
// it, for a token that is not routed, and when the binding does not resolve.
func (s *Server) renderTierBindingCompat(walkHarness, bareHarness, tier string, configOpts wsconfig.Options, resolver *wsagent.TierBindingResolver, leadHarnesses ...string) (model, effort, compat string, ok bool) {
	tier = strings.TrimSpace(tier)
	if err := refuseDirectDynamicTier(configOpts, tier); err != nil {
		return "", "", "", false
	}
	if h, t, dotted := strings.Cut(strings.ToLower(tier), "."); dotted && wsconfig.NormalizedTier(t) != "" && wsagent.IsRetiredDirectTierHarness(h) {
		return "", "", "", false
	}
	bare := bareRouted(tier, configOpts)
	if size := wsconfig.NormalizedTier(tier); size != "" && !bare && resolver.RequiresOwnBinding(bareHarness) {
		tier = bareHarness + "." + size
	}
	if !bare && !wsconfig.IsRoutedTierToken(tier) && !isProviderTier(tier, resolver) {
		_, model, effort, err := wsconfig.ResolveAgentForHarnessConfig(configOpts, tier, "", "", bareHarness)
		return model, effort, "", err == nil
	}
	res, binding, err := s.routedBinding(tier, walkHarness, configOpts, resolver, leadHarnesses...)
	if res.CallerFallthrough && !res.CallerSink && !resolver.RequiresOwnBinding(res.Harness) && !errors.Is(err, errCallerRefused) {
		_, model, effort, err := wsconfig.ResolveAgentForHarnessConfig(configOpts, res.Size, "", "", bareHarness)
		return model, effort, res.Size, err == nil
	}
	if err != nil {
		return "", "", "", false
	}
	if res.Bundle != "" {
		return binding.Model, binding.Effort, "", true
	}
	return binding.Model, binding.Effort, wsagent.TierRuntimeHarness(res.Harness) + "." + res.Size, true
}

// harnessAvailability is the runner's per-harness spawn check
// (*wsagent.Runner) for a caller verified on callerBackend; a server without
// a runner of its own (a forwarding spawned agent) skips it, and agent.tiers
// stays the availability source.
type harnessAvailability interface {
	SpawnableHarness(callerBackend, harness string) string
}

// CallerBindingReader is the daemon runner's read-only, memory-only caller
// check (*wsagent.Runner), given to every daemon-hosted connection, a
// token-forwarding worker's too, without the lead runner handle:
// CallerBackend resolves the conversation a connection is authenticated as
// (agentAdmissionBackend), and CallerRefusal is a harness's cross-harness
// refusal of that caller (routedBinding).
type CallerBindingReader interface {
	CallerBackend(conversation, capability string) string
	CallerRefusal(callerBackend, harness string) string
}

var (
	_ harnessAvailability = (*wsagent.Runner)(nil)
	_ CallerBindingReader = (*wsagent.Runner)(nil)
)

// errCallerRefused marks a routedBinding whose terminal harness refuses this
// server's caller (its verified backend, agentAdmissionBackend) across
// harnesses (wsagent Runner.CallerRefusal). A caller fallthrough must not
// turn it into its bare size's binding: the spawn refuses it too.
var errCallerRefused = errors.New("the terminal harness refuses this caller")

// callerRefusal is a refused terminal's error: why, matching errCallerRefused.
type callerRefusal struct{ msg string }

func (e callerRefusal) Error() string        { return e.msg }
func (e callerRefusal) Is(target error) bool { return target == errCallerRefused }

// routedBinding resolves a routed agent.spawn tier the way the spawn does:
// the graph walk, the terminal harness's own agents.tier slot with no
// cross-harness fallback (wsagent.TierBindingResolver.Routed), and the terminal's
// refusal of this server's verified caller backend (agentAdmissionBackend;
// harness, the walk's caller, only selects the fallthrough) on every
// daemon-hosted connection, forwarding workers included, plus, where this
// server hosts the runner, the full harness availability check. A
// cross-harness refusal, checked first, matches errCallerRefused. The resolution is returned whenever the walk succeeded,
// even when the binding fails, so a caller can tell a caller-fallthrough
// terminal apart.
func (s *Server) routedBinding(tier, harness string, configOpts wsconfig.Options, resolver *wsagent.TierBindingResolver, leadHarnesses ...string) (wsconfig.TierResolution, wsconfig.AgentTier, error) {
	graph, err := s.tierGraph(configOpts)
	if err != nil {
		return wsconfig.TierResolution{}, wsconfig.AgentTier{}, err
	}
	res, err := graph.Resolve(tier, harness, s.tierLeadHarness(harness, leadHarnesses...))
	if err != nil {
		return wsconfig.TierResolution{}, wsconfig.AgentTier{}, err
	}
	caller := s.agentAdmissionBackend()
	runtimeHarness := wsagent.TierRuntimeHarness(res.Harness)
	if s.callerBinding != nil {
		if why := s.callerBinding.CallerRefusal(caller, runtimeHarness); why != "" {
			return res, wsconfig.AgentTier{}, callerRefusal{fmt.Sprintf("tier %q (%s): %s", tier, res.Trace(), why)}
		}
	}
	if check, hosted := s.agents.(harnessAvailability); hosted {
		if why := check.SpawnableHarness(caller, runtimeHarness); why != "" {
			return res, wsconfig.AgentTier{}, fmt.Errorf("tier %q (%s): %s", tier, res.Trace(), why)
		}
	}
	binding, err := resolver.Routed(res)
	if err != nil {
		return res, wsconfig.AgentTier{}, fmt.Errorf("tier %q (%s): %w", tier, res.Trace(), err)
	}
	if why := resolver.ProviderGap(runtimeHarness, binding.Provider); why != "" {
		return res, wsconfig.AgentTier{}, fmt.Errorf("tier %q (%s): %s", tier, res.Trace(), why)
	}
	return res, binding, nil
}

// withRecommendedRenderBindingFor is withRecommendedRenderBinding for a
// tier that may be a role tier (see renderTierBinding). A role tier is
// walked for the caller harness agent.spawn uses (playbookHarness), so a
// mapped recommendation names the binding the spawn launches; a walk that
// falls through to the bare size resolves it as a bare recommendation for
// harness would. A slot terminal is recommended as the bare size or
// <harness>.<size> that a v0.51.0 spawn also accepts.
func (s *Server) withRecommendedRenderBindingFor(payload, harness, tier string, configOpts wsconfig.Options, leadHarnesses ...string) string {
	resolver := wsagent.NewTierBindingResolver(configOpts, s.agentBackends()...)
	if !wsconfig.IsRoutedTierToken(tier) && !isProviderTier(tier, resolver) && !resolver.RequiresOwnBinding(harness) && !bareRouted(tier, configOpts) {
		return withRecommendedRenderBinding(payload, harness, tier, configOpts)
	}
	model, effort, compat, ok := s.renderTierBindingCompat(s.playbookHarness(), harness, tier, configOpts, resolver, leadHarnesses...)
	if !ok {
		return withRecommendedTier(payload, tier)
	}
	// The render's caller is told to pass the tier as returned, and a daemon
	// replaced by v0.51.0 before that spawn refuses a role tier (it reads
	// only a bare size, <harness>.<size>, or an alias). A slot terminal is
	// recommended in the form both daemons resolve to the same slot; only a
	// bundle terminal keeps the role form (see renderTierBindingCompat).
	if compat != "" {
		tier = compat
	}
	payload = withRecommendedTier(payload, tier)
	if model = strings.TrimSpace(model); model != "" {
		payload += "\nrecommended-model: " + model
	}
	if effort = strings.TrimSpace(effort); effort != "" {
		payload += "\nrecommended-reasoning-effort: " + formatEffortForText(effort)
	}
	return payload
}

// resolveAgentTier is config.resolve_agent: a bare size resolves through the
// config fallback chain exactly as before; any other agent.spawn tier (a
// role tier, alias, explicit <harness>.<size>, or bundle) resolves as
// agent.spawn resolves it (routedBinding): the terminal harness's own slot,
// resolved_from that harness, or a bundle's fields, resolved_from "bundle".
// A walk that ends at the caller fallthrough resolves its bare size as the
// bare token does (the fallback chain for harness, the default bucket when
// harness is empty), so an unmapped role tier answers what its bare size
// answers, plus the trace.
func (s *Server) resolveAgentTier(tier, harness string, leadHarnesses ...string) (resolveAgentTierResult, error) {
	opts := s.configOptions()
	resolver := wsagent.NewTierBindingResolver(opts, s.agentBackends()...)
	harness = strings.ToLower(strings.TrimSpace(harness))
	if err := refuseDirectDynamicTier(opts, tier); err != nil {
		return resolveAgentTierResult{}, err
	}
	if h, t, dotted := strings.Cut(strings.ToLower(strings.TrimSpace(tier)), "."); dotted && wsconfig.NormalizedTier(t) != "" && wsagent.IsRetiredDirectTierHarness(h) {
		return resolveAgentTierResult{}, fmt.Errorf("tier must be small, medium, large, or xlarge, or a tier agent.spawn accepts: tier %q: harness %q is not registered in this daemon", tier, h)
	}
	bare := bareRouted(tier, opts)
	if size := wsconfig.NormalizedTier(tier); size != "" && !bare && resolver.RequiresOwnBinding(harness) {
		tier = harness + "." + size
	}
	if !bare && wsconfig.NormalizedTier(tier) != "" {
		backend, model, effort, from, err := wsconfig.ResolveAgentTierForHarness(opts, tier, harness)
		return resolveAgentTierResult{Backend: backend, Model: model, Effort: effort, ResolvedFrom: from}, err
	}
	if strings.TrimSpace(tier) == "" {
		_, _, _, _, err := wsconfig.ResolveAgentTierForHarness(opts, tier, harness)
		return resolveAgentTierResult{}, err
	}
	walk := harness
	if walk == "" {
		// Only a caller fallthrough uses the walk's harness, and that
		// terminal resolves for harness below; the placeholder keeps the
		// trace readable, as config.tune's traces show it.
		walk = "<caller>"
	}
	res, binding, err := s.routedBinding(tier, walk, opts, resolver, leadHarnesses...)
	if res.CallerSink && harness == "" && s.playbookHarness() != "" {
		res, binding, err = s.routedBinding(tier, s.playbookHarness(), opts, resolver, leadHarnesses...)
	}
	if harness == "" && (res.Harness == "@caller" || res.Harness == "@lead") {
		// An adapter without a detected harness is a symbolic preview. Keep
		// the dynamic trace, and resolve its size through the default bucket
		// as an unmapped role does, without re-entering project bare routing.
		backend, model, effort, from, err := wsconfig.ResolveAgentTierForHarness(opts, res.Size, "")
		return resolveAgentTierResult{Backend: backend, Model: model, Effort: effort, ResolvedFrom: from, Trace: res.Trace()}, err
	}
	if res.CallerFallthrough && !res.CallerSink && !resolver.RequiresOwnBinding(res.Harness) && !errors.Is(err, errCallerRefused) {
		backend, model, effort, from, err := wsconfig.ResolveAgentTierForHarness(opts, res.Size, harness)
		if err != nil {
			return resolveAgentTierResult{}, err
		}
		return resolveAgentTierResult{Backend: backend, Model: model, Effort: effort, ResolvedFrom: from, Trace: res.Trace()}, nil
	}
	if err != nil {
		return resolveAgentTierResult{}, fmt.Errorf("tier must be small, medium, large, or xlarge, or a tier agent.spawn accepts: %w", err)
	}
	from := binding.Backend
	if res.Bundle != "" {
		from = "bundle"
	}
	return resolveAgentTierResult{Backend: binding.Backend, Provider: binding.Provider, Model: binding.Model, Effort: binding.Effort, ResolvedFrom: from, Trace: res.Trace()}, nil
}

// roleRecommendedTier is the tier a render recommends: <role>:<size> when
// the caller delegates through daemon-owned agent.spawn and the playbook
// declares a tier role, else the bare size unchanged. Native callers keep
// the bare size, so their bindings and in-body text are unchanged.
func roleRecommendedTier(daemonAgents bool, role, size string) string {
	role, size = strings.TrimSpace(role), strings.TrimSpace(size)
	if !daemonAgents || role == "" || size == "" {
		return size
	}
	return role + ":" + size
}
