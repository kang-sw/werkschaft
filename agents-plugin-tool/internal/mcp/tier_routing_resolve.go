package mcp

import (
	"errors"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

// resolveAgentTier is config.resolve_agent: a bare size resolves through the
// config fallback chain exactly as before; any other agent.spawn tier (a
// role tier, alias, explicit <harness>.<size>, or bundle) resolves as
// agent.spawn resolves it (routedBinding): the terminal harness's own slot,
// resolved_from that harness, or a bundle's fields, resolved_from "bundle".
// A walk that ends at the caller fallthrough resolves its bare size as the
// bare token does (the fallback chain for harness, the default bucket when
// harness is empty), so an unmapped role tier answers what its bare size
// answers, plus the trace.
func (s *Server) resolveAgentTier(tier, harness, sessionKey string, leadHarnesses ...string) (resolveAgentTierResult, error) {
	harness = strings.ToLower(strings.TrimSpace(harness))
	walk := harness
	if walk == "" {
		walk = "<caller>"
	}
	tierCtx := s.routedTierContext(walk, leadHarnesses...)
	tierCtx.CallerHarness = harness
	return s.resolveAgentTierIn(tier, tierCtx, sessionKey)
}

// resolveAgentTierIn is resolveAgentTier walking routed tiers in tierCtx
// (tierCtx.CallerHarness is the caller harness; blank walks the <caller>
// placeholder). A @caller/@lead terminal that hits its side's bundle slot
// resolves to that slot, resolved_from "bundle"; a blank bundle resolves
// harness-only exactly as resolveAgentTier always has.
func (s *Server) resolveAgentTierIn(tier string, tierCtx wsconfig.TierContext, sessionKey string) (resolveAgentTierResult, error) {
	opts := s.sessionConfigOptions(sessionKey)
	resolver := wsagent.NewTierBindingResolver(opts, s.agentBackends()...)
	harness := strings.ToLower(strings.TrimSpace(tierCtx.CallerHarness))
	tier = wsconfig.DirectTierToken(tier)
	if err := refuseDirectDynamicTier(opts, tier); err != nil {
		return resolveAgentTierResult{}, err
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
	walkCtx := tierCtx
	walkCtx.CallerHarness = walk
	res, binding, err := s.routedBindingIn(tier, walkCtx, opts, resolver)
	if errors.Is(err, wsconfig.ErrDisabledHarness) {
		return resolveAgentTierResult{}, fmt.Errorf("tier must be small, medium, large, or xlarge, or a tier agent.spawn accepts: %w", err)
	}
	if res.CallerSink && harness == "" && s.playbookHarness() != "" {
		walkCtx.CallerHarness = s.playbookHarness()
		res, binding, err = s.routedBindingIn(tier, walkCtx, opts, resolver)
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
