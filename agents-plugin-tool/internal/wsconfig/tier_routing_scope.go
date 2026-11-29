package wsconfig

import "fmt"

// TierRoutingStored is what one scope's own file stores for agent.tier_routing,
// read from that file alone: the dashboard's graph editor edits it whole and
// saves it back at Revision. Stored is false when the file holds no value (a
// project that then inherits the global graph); Routing is then zero.
type TierRoutingStored struct {
	Routing  TierRouting
	Revision string
	Stored   bool
}

// LoadTierRoutingStored reads scope's stored agent.tier_routing (global or
// project, never the merged effective value LoadTierRoutingScoped returns) and
// the revision of that file's value (TierRoutingRevision), which is set
// whenever the file was read, even when the stored value does not parse. A
// value the scope may not store (a global "bare") is returned as the error, as
// LoadTierRoutingRevision does for the global file.
func LoadTierRoutingStored(opts Options, scope Scope) (TierRoutingStored, error) {
	var cfg Config
	var err error
	switch scope {
	case ScopeGlobal:
		cfg, err = loadGlobalConfig(opts)
	case ScopeProject:
		cfg, err = loadProjectConfig(opts)
	default:
		return TierRoutingStored{}, fmt.Errorf("%s is stored in project or global scope only; got scope %s", ItemAgentTierRouting, scope)
	}
	if err != nil {
		return TierRoutingStored{}, err
	}
	out := TierRoutingStored{Revision: TierRoutingRevision(cfg)}
	raw, ok := cfg.StructuredOverrides[ItemAgentTierRouting]
	if !ok {
		return out, nil
	}
	out.Stored = true
	out.Routing, err = ParseTierRouting(raw)
	if err == nil {
		err = ValidateTierRoutingScope(out.Routing, scope)
	}
	return out, err
}
