package wsconfig

// FileLayers captures the raw config from each file scope once. A caller
// supplies the worktree root only when its inspection context is known.
// The returned Config maps are shared immutable views; editing boundaries copy them.
func FileLayers(opts Options) (map[Scope]Config, error) {
	layers := make(map[Scope]Config, 3)
	var err error
	layers[ScopeGlobal], err = loadGlobalConfig(opts)
	if err != nil {
		return nil, err
	}
	layers[ScopeProject], err = loadProjectConfig(opts)
	if err != nil {
		return nil, err
	}
	if _, ok := RepoPath(opts); ok {
		layers[ScopeRepo], err = loadRepoConfig(opts)
		if err != nil {
			return nil, err
		}
	}
	return layers, nil
}

// TierInspection preserves the resolver's bucket fallback and labels the
// legacy tier seed separately from a writable harness-specific leaf.
type TierInspection struct {
	Default, Value AgentTier
	Scope          Scope
	Bucket         string
	Layers         map[Scope]TierLayer
}

type TierLayer struct {
	Value    AgentTier
	Bucket   string
	Selected *AgentTier
	Legacy   bool
}

// effective, when supplied, is the revision-cached merged view for files.
func InspectTier(files map[Scope]Config, tier, harness string, effective ...Config) TierInspection {
	global, project := files[ScopeGlobal], files[ScopeProject]
	result := TierInspection{Scope: ScopeBuiltin, Layers: make(map[Scope]TierLayer, 2)}
	if harness == "werk" || harness == "pi-rpc" {
		// werk and pi-rpc have no builtin tier defaults and reject unconfigured
		// tiers rather than falling back to default/codex.
		for _, scope := range []Scope{ScopeProject, ScopeGlobal} {
			if own, ok := files[scope].Agents.ModelAliases[tier][harness]; ok {
				// Only the backend is healed: werk's missing provider stays
				// visible in the selected leaf so a save can fill it in.
				own = normalizeOwnSlot(harness, own)
				effective := own
				if harness == "werk" && (effective.Backend == "" || effective.Backend == "werk") && effective.Provider == "" {
					effective.Provider = WerkDefaultProvider
				}
				if harness == "pi-rpc" && effective.Backend == "" && effective.Model != "" {
					effective.Backend = "pi-rpc"
				}
				selected := own
				result.Layers[scope] = TierLayer{Value: effective, Bucket: harness, Selected: &selected}
				if result.Scope == ScopeBuiltin {
					result.Value, result.Bucket, result.Scope = effective, harness, scope
				}
			}
		}
		return result
	}
	result.Default, _, _ = resolveAliasMapping(builtinSnapshot(), tier, "", harness)
	var merged Config
	if len(effective) > 0 {
		merged = effective[0]
	} else {
		merged = effectiveAgentConfig(global, project)
	}
	result.Value, result.Bucket, _ = resolveAliasMapping(merged, tier, "", harness)
	scopes := []Scope{ScopeProject, ScopeGlobal}
	// A legacy-seeded codex bucket is the codex harness's own slot, which
	// config.resolve_agent already reports on codex; show it that way.
	result.Value = normalizeOwnSlot(harness, result.Value)
	seeded := result.Bucket == "default" || result.Bucket == "codex" || result.Bucket == "tiers"
	for _, scope := range scopes {
		stored := files[scope]
		aliases := stored.Agents.ModelAliases[tier]
		own, selected := aliases[harness]
		winner, explicit := aliases[result.Bucket]
		// Stored leaves that predate the own-slot backend rule read back
		// healed, matching result.Value (effectiveAgentConfig) and
		// config.resolve_agent; re-saving such a row then just works.
		own = normalizeOwnSlot(harness, own)
		winner = normalizeOwnSlot(result.Bucket, winner)
		switch {
		case selected:
			result.Layers[scope] = TierLayer{Value: own, Bucket: harness, Selected: &own}
		case explicit:
			result.Layers[scope] = TierLayer{Value: winner, Bucket: result.Bucket}
		case seeded:
			if legacy, ok := stored.Agents.Tiers[tier]; ok {
				result.Layers[scope] = TierLayer{Value: normalizeOwnSlot(harness, legacy), Bucket: "tiers", Legacy: true}
			}
		}
		if explicit && result.Scope == ScopeBuiltin {
			result.Scope = scope
		}
	}
	if result.Scope == ScopeBuiltin && seeded {
		for _, scope := range scopes {
			if _, ok := files[scope].Agents.Tiers[tier]; ok {
				result.Scope = scope
				break
			}
		}
	}
	return result
}
