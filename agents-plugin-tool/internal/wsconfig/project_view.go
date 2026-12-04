package wsconfig

func Show(opts Options) (View, error) {
	path, err := projectDisplayPath(opts)
	if err != nil {
		return View{}, err
	}
	cfg, err := Load(opts)
	if err != nil {
		return View{}, err
	}
	return View{Path: path, Config: presentationAgentConfig(cfg)}, nil
}

// ShowResolved is Show's display-layer sibling: it composes the agents.tier
// model_aliases the same builtin<global<project way LoadAgentTierConfig
// already resolves them (the same precedence the MCP config.list tuning
// catalog surfaces via currentAgentTierMappings), instead of Show's
// project-only Load. Path and Overrides stay project-scoped, matching Show;
// only the agent-tier mapping gains global-scope visibility. Intended for CLI
// display callers that want the MCP-consistent resolved view without
// reimplementing precedence.
func ShowResolved(opts Options) (View, error) {
	path, err := projectDisplayPath(opts)
	if err != nil {
		return View{}, err
	}
	tierCfg, err := LoadAgentTierConfig(opts)
	if err != nil {
		return View{}, err
	}
	projectCfg, err := loadProjectConfig(opts)
	if err != nil {
		return View{}, err
	}
	cfg := presentationAgentConfig(tierCfg)
	cfg.Overrides = projectCfg.Overrides
	return View{Path: path, Config: cfg}, nil
}
