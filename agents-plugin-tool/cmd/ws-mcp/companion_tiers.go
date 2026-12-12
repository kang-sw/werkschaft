package main

import (
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// companionAgentsReadback is the Settings readback of the companion tier
// selectors: each role's resolution (the same one the next launch uses) and
// the values the selectors offer.
type companionAgentsReadback struct {
	Body    wsagent.CompanionTierResolution `json:"body"`
	Work    wsagent.CompanionTierResolution `json:"work"`
	Options []wsagent.CompanionTierOption   `json:"options"`
}

// companionRoleTier is a role's config key and its auto tier size.
func companionRoleTier(role string) (key, autoSize string) {
	if role == mcp.CompanionRoleBody {
		return wsdashboard.CompanionBodyTierKey, companionTierBody
	}
	return wsdashboard.CompanionWorkTierKey, companionTierWork
}

// companionTierSetting reads key with no repository or session: the global
// value, "" when it is unset or the read fails. The tier keys are global-only
// (internal/mcp registers them), so the resolver skips a project-layer entry
// an older or hand-edited file may still hold.
func companionTierSetting(opts wsconfig.Options, key string) string {
	resolver := wsconfig.NewResolver(opts, map[string]string{key: ""}, nil, nil)
	value, err := resolver.Get("", key)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(value.Value)
}

// resolveRole is role's launch resolution from the current settings.
func (r *companionRuntime) resolveRole(role string) wsagent.CompanionTierResolution {
	key, autoSize := companionRoleTier(role)
	if role == mcp.CompanionRoleWork {
		return r.agents.ResolveCompanionWork(r.configOpts, autoSize)
	}
	return r.agents.ResolveCompanionTier(r.configOpts, companionTierSetting(r.configOpts, key), autoSize)
}

// AgentsReadback serves /api/companion/agents.
func (r *companionRuntime) AgentsReadback() any {
	if r.agents == nil {
		return companionAgentsReadback{Options: []wsagent.CompanionTierOption{}}
	}
	options := r.agents.CompanionTierOptions(r.configOpts)
	// The auto preset's staged confirmation needs its current target, while
	// Body keeps its existing independent launch resolution.
	auto := r.agents.ResolveCompanionTier(r.configOpts, wsagent.CompanionTierAuto, companionTierWork)
	if len(options) != 0 {
		options[0].Harness, options[0].Tier, options[0].Model = auto.Harness, auto.Tier, auto.Model
		options[0].Effort, options[0].Provider = auto.Effort, auto.Provider
	}
	return companionAgentsReadback{
		Body:    r.resolveRole(mcp.CompanionRoleBody),
		Work:    r.resolveRole(mcp.CompanionRoleWork),
		Options: options,
	}
}

// pickLaunchSpec is role's launch binding: the configured tier, or auto
// (the role's legacy size on the first companion harness). A configured
// value that cannot launch falls back to auto and logs why.
func (r *companionRuntime) pickLaunchSpec(role string) (companionLaunchSpec, bool) {
	spec, _, ok := r.pickLaunchResolution(role)
	return spec, ok
}

func (r *companionRuntime) pickLaunchResolution(role string) (companionLaunchSpec, wsagent.CompanionTierResolution, bool) {
	if r.resolveLaunch != nil {
		spec, ok := r.resolveLaunch(role)
		return spec, wsagent.CompanionTierResolution{}, ok
	}
	if r.agents == nil {
		return companionLaunchSpec{}, wsagent.CompanionTierResolution{}, false
	}
	res := r.resolveRole(role)
	if res.FallbackReason != "" {
		fmt.Fprintf(r.logw, "companion: %s tier: %s\n", role, res.FallbackReason)
	}
	if !res.Available {
		return companionLaunchSpec{}, wsagent.CompanionTierResolution{}, false
	}
	return companionLaunchSpec{Backend: res.Harness, Model: res.Model, Effort: res.Effort, Provider: res.Provider, Direct: res.Direct}, res, true
}

// PuppeteerTier resolves dashboard.companion_body_tier (default small) for the
// lightweight cosmetic Puppeteer event bus in internal/wsdashboard without
// introducing an import cycle with internal/wsagent.
func (r *companionRuntime) PuppeteerTier() (wsdashboard.CompanionPuppeteerTier, error) {
	spec, ok := r.pickLaunchSpec(mcp.CompanionRoleBody)
	if !ok {
		return wsdashboard.CompanionPuppeteerTier{}, fmt.Errorf("no available harness backend for companion puppeteer")
	}
	return wsdashboard.CompanionPuppeteerTier{
		Harness:  spec.Backend,
		Model:    spec.Model,
		Effort:   spec.Effort,
		Provider: spec.Provider,
	}, nil
}
