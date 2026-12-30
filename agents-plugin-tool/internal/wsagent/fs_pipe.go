package wsagent

import (
	"fmt"
	"slices"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// FSPipeTool is conditionally admitted; the static worker and child-safe lists
// deliberately keep their disabled shape.
const FSPipeTool = "fs.pipe"

// ResolveFSPipeEnabled reads live config for a trusted connection identity.
// Callers must supply that identity's config roots and session key, never a
// request-supplied key or a remote host's fallback config. Errors deny admission
// and remain available to MCP for a visible pre-execution diagnostic.
func ResolveFSPipeEnabled(cfg wsconfig.Options, reader wsconfig.SessionReader, trustedKey string) (bool, error) {
	resolver := wsconfig.NewResolver(cfg, map[string]string{wsconfig.ItemFSPipeEnabled: "false"}, reader, nil)
	value, err := resolver.Get(trustedKey, wsconfig.ItemFSPipeEnabled)
	if err != nil {
		return false, fmt.Errorf("%s: %w", wsconfig.ItemFSPipeEnabled, err)
	}
	switch value.Value {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, fmt.Errorf("%s: expected true or false", wsconfig.ItemFSPipeEnabled)
	}
}

func (c *conv) fsPipeEnabled() (bool, error) {
	provider := c.sessionConfigProvider()
	if provider == nil {
		// Private fixed-profile runners do not consult ambient config.
		return false, nil
	}
	cfg, reader, key := provider()
	// A runner may carry a different project anchor. Both file scopes here
	// belong to the trusted session's root, as does its session override.
	cfg.ProjectRoot = cfg.RepoRoot
	return ResolveFSPipeEnabled(cfg, reader, key)
}

// fsPipeWorkerTools extends only the complete ordinary worker ceiling. Apply
// this before playbook/role narrowing and parent-mode filtering; those later
// denials must win. Explicit smaller lists gain nothing, even when enabled.
func fsPipeWorkerTools(tools []string, enabled bool, baseline []string) []string {
	if !enabled {
		if !slices.Contains(tools, FSPipeTool) {
			return tools
		}
		return slices.DeleteFunc(slices.Clone(tools), func(name string) bool { return name == FSPipeTool })
	}
	if len(baseline) > 0 && slices.Equal(tools, baseline) {
		return append(slices.Clone(tools), FSPipeTool)
	}
	return tools
}

func fsPipeDefaultTools(backend string) []string {
	reg := builtinRegistration(backend)
	for _, profile := range reg.Profiles {
		if profile.Name == reg.WorkerProfile {
			tools := profile.Definition.WSTools
			// Match create's launch decoration without mutating the registry.
			if !slices.Contains(tools, "compact") {
				tools = append(slices.Clone(tools), "compact")
			}
			return tools
		}
	}
	return nil
}

func (c *conv) fsPipeLaunchTools(rec Record, tools []string, enabled bool) []string {
	var baseline []string
	reg := builtinRegistration(rec.Backend)
	if enabled && c.r.fixedProfile == nil && reg.WorkerProfile != "" && rec.Profile == reg.WorkerProfile {
		// Profile names can be overridden whole at higher scopes. A copied
		// default list alone is not proof that this is the builtin profile.
		rp, err := ResolveProfile(c.r.opts.Config, rec.Root, rec.Profile, c.r.opts.Backends)
		if err == nil && rp.Scope == wsconfig.ScopeBuiltin && rp.Definition.Backend == rec.Backend {
			baseline = fsPipeDefaultTools(rec.Backend)
		}
	}
	return fsPipeWorkerTools(tools, enabled, baseline)
}

func childSafeWSToolsForStart(spec StartSpec) []string {
	tools := childSafeWSToolsFor(spec.Profile)
	if spec.fsPipeEnabled && slices.Contains(spec.Profile.WSTools, FSPipeTool) {
		tools = append(tools, FSPipeTool)
	}
	return filterWSToolsForParentMode(tools, spec.parentWorkflowMode)
}
