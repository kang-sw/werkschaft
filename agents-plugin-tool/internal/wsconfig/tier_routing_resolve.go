package wsconfig

import (
	"errors"
	"fmt"
	"maps"
	"strings"
)

// TierHop is one transition of a resolution. Via says what decided it:
// "alias" (an exact agent.tier_aliases entry), "exact" (a per-size
// pointer), "default" (the "*" pointer), "fallthrough" (no pointer: the
// bare size), "caller" (implicit caller slot), or "@caller"/"@lead"
// (an explicit dynamic harness terminal).
type TierHop struct {
	From string `json:"from"`
	To   string `json:"to"`
	Via  string `json:"via"`
}

// TierResolution is where a tier token lands. A slot terminal sets Harness
// and Size; a bundle terminal sets Bundle, Harness, optional Provider, Model,
// and Effort, with Size the routed size ("" for a bare bundle name).
type TierResolution struct {
	Token    string    `json:"token"`
	Harness  string    `json:"harness"`
	Provider string    `json:"provider,omitempty"`
	Size     string    `json:"size,omitempty"`
	Bundle   string    `json:"bundle,omitempty"`
	Model    string    `json:"model,omitempty"`
	Effort   string    `json:"effort,omitempty"`
	Hops     []TierHop `json:"hops,omitempty"`
	// CallerFallthrough is set when the terminal slot came from the bare
	// size on the caller's harness.
	CallerSink        bool `json:"caller_sink,omitempty"`
	CallerFallthrough bool `json:"caller_fallthrough,omitempty"`
}

// Rank is the size spawn admission and the child's recorded tier use: the
// resolved size, or xlarge for a bare bundle name, which supplies none.
func (r TierResolution) Rank() string {
	if r.Size == "" {
		return "xlarge"
	}
	return r.Size
}

// Terminal is the resolution's end as written in a trace.
func (r TierResolution) Terminal() string {
	if r.Bundle != "" {
		return r.Bundle
	}
	return r.Harness + "." + r.Size
}

// Trace renders the path as "a -> b -> c", marking an alias hop.
func (r TierResolution) Trace() string {
	parts := []string{r.Token}
	for _, hop := range r.Hops {
		step := hop.To
		switch hop.Via {
		case "alias":
			step += " [alias " + hop.From + "]"
		case "@caller", "@lead":
			step += " [" + hop.Via + "]"
		case "caller_sink":
			step += " [caller_sink]"
		}
		parts = append(parts, step)
	}
	return strings.Join(parts, " -> ")
}

// IsRoutedTierToken reports whether token is a routing-graph token rather
// than a bare size or an explicit <harness>.<size>: a <node>:<size> role
// tier or a bundle-shaped name. An alias may share that shape; resolution
// checks aliases first.
func IsRoutedTierToken(token string) bool {
	token = strings.ToLower(strings.TrimSpace(token))
	if token == "" || strings.Contains(token, ".") || NormalizedTier(token) != "" {
		return false
	}
	return true
}

// RefuseDynamicTierToken keeps dynamic targets confined to routing pointers.
// Legacy aliases are checked when resolved so an unrelated alias still works.
func RefuseDynamicTierToken(token string) error {
	if strings.HasPrefix(strings.TrimSpace(token), "@") {
		return fmt.Errorf("tier %q: @ targets are valid only as agent.tier_routing pointer targets", token)
	}
	return nil
}

// ParseDirectLeadTier accepts only canonical concrete sizes on the root lead.
func ParseDirectLeadTier(token string) (size string, ok bool) {
	token = strings.ToLower(strings.TrimSpace(token))
	size, prefixed := strings.CutPrefix(token, "@lead.")
	if prefixed && isTierSize(size) {
		return size, true
	}
	return "", false
}

// RefuseDirectDynamicTierToken permits concrete direct lead tiers while keeping
// all other dynamic tokens confined to routing pointers.
func RefuseDirectDynamicTierToken(token string) error {
	if _, ok := ParseDirectLeadTier(token); ok {
		return nil
	}
	return RefuseDynamicTierToken(token)
}

// resolveDynamic ends explicitly on a harness slot, bypassing project bare.
// Validation and listing placeholders retain a symbolic terminal.
func (g *TierGraph) resolveDynamic(res *TierResolution, from string, target tierTarget, size, callerHarness, leadHarness string, runtime bool) error {
	harness := callerHarness
	if target.name == "@lead" && leadHarness != "" {
		harness = leadHarness
	}
	if !runtime || strings.HasPrefix(harness, "<") {
		harness = target.name
	} else if harness == "" || !g.knownHarness(harness) {
		return fmt.Errorf("target %s.%s: missing or unknown harness context %q", target.name, size, harness)
	}
	res.Harness, res.Size = harness, size
	return res.addHop(from, harness+"."+size, target.name)
}

// Resolve resolves token for a caller on callerHarness. The optional lead
// harness defaults to the caller; a <caller> placeholder preserves symbolic
// dynamic terminals for listings. Order: a concrete @lead.<size>; an explicit
// <harness>.<size>; a bare size on the caller's harness; an exact legacy
// alias; then a <node>:<size> role tier walked through the graph, or a
// bundle name. A role or bundle token on an unusable graph fails with the
// graph's error.
func (g *TierGraph) Resolve(token, callerHarness string, leadHarnesses ...string) (TierResolution, error) {
	leadHarness := ""
	if len(leadHarnesses) > 0 {
		leadHarness = leadHarnesses[0]
	}
	raw := strings.ToLower(strings.TrimSpace(token))
	res := TierResolution{Token: raw}
	if size, ok := ParseDirectLeadTier(raw); ok {
		err := g.resolveDynamic(&res, raw, tierTarget{kind: tierTargetDynamic, name: "@lead"}, size, callerHarness, leadHarness, true)
		return res, err
	}
	if err := RefuseDynamicTierToken(raw); err != nil {
		return res, err
	}
	if raw == "" {
		return res, fmt.Errorf("tier is required")
	}
	if h, t, dotted := strings.Cut(raw, "."); dotted {
		size := NormalizedTier(t)
		if h == "" || size == "" {
			return res, fmt.Errorf("tier %q names no tier (small, medium, large, xlarge)", token)
		}
		res.Harness, res.Size = h, size
		return res, nil
	}
	if size := NormalizedTier(raw); size != "" {
		if routed, ok, err := g.resolveBare(raw, size, callerHarness, leadHarness, true); ok || err != nil {
			return routed, err
		}
		res.Harness, res.Size, res.CallerFallthrough = callerHarness, size, true
		res.Hops = []TierHop{{From: raw, To: callerHarness + "." + size, Via: "caller"}}
		return res, nil
	}
	if target, ok := g.aliases[raw]; ok {
		if err := RefuseDynamicTierToken(target); err != nil {
			return res, err
		}
		h, t, _ := strings.Cut(target, ".")
		res.Harness, res.Size = h, t
		res.Hops = []TierHop{{From: raw, To: target, Via: "alias"}}
		return res, nil
	}
	if err := g.Err(); err != nil {
		return res, err
	}
	name, requested, pinned := strings.Cut(raw, ":")
	if bundle, ok := g.bundles[name]; ok {
		if bundle.Slots != nil && !isTierSize(requested) {
			return res, fmt.Errorf("tier %q requires a concrete bundle size: %s", token, strings.Join(bundleSizedTokens(name), ", "))
		}
		if pinned && requested != "*" && !isTierSize(requested) {
			return res, fmt.Errorf("tier %q has unknown size %q", token, requested)
		}
		if requested == "*" {
			requested = ""
		}
		err := g.resolveBundle(&res, tierTarget{name: name}, requested, callerHarness)
		return res, err
	}
	if name, size, ok := strings.Cut(raw, ":"); ok {
		if _, known := g.nodes[name]; !known {
			return res, fmt.Errorf("tier %q: %q is not a tier node or bundle: %w", token, name, g.missingTarget(tierTarget{kind: tierTargetNode, name: name}))
		}
		canonical := NormalizedTier(size)
		if canonical == "" {
			return res, fmt.Errorf("tier %q: %q is not a size (small, medium, large, xlarge)", token, size)
		}
		walked, err := g.walk(name, canonical, callerHarness, leadHarness)
		if err != nil {
			return res, err
		}
		walked.Token = raw
		return walked, nil
	}
	if g.globalErr != nil {
		return res, g.missingTarget(tierTarget{kind: tierTargetBundle, name: raw})
	}
	return res, fmt.Errorf("tier %q is neither a tier, <harness>.<tier>, nor an alias in %s, and no bundle in %s", token, ItemAgentTierAliases, ItemAgentTierRouting)
}

func bundleSizedTokens(name string) []string {
	tokens := make([]string, 0, len(TierSizes))
	for _, size := range TierSizes {
		tokens = append(tokens, name+":"+size)
	}
	return tokens
}

// BundleTokens gives the direct names available for explicit selection.
func (g *TierGraph) BundleTokens() []string {
	var tokens []string
	for _, name := range sortedKeys(g.bundles) {
		bundle := g.bundles[name]
		if bundle.Slots == nil {
			tokens = append(tokens, name)
			continue
		}
		for _, size := range TierSizes {
			if _, ok := bundle.Slots[size]; ok {
				tokens = append(tokens, name+":"+size)
			}
		}
	}
	return tokens
}

func (g *TierGraph) resolveBundle(res *TierResolution, target tierTarget, size, callerHarness string) error {
	bundle, known := g.bundles[target.name]
	if !known {
		return g.missingTarget(target)
	}
	res.Size = size
	slot, defined := bundle.slot(size)
	if defined {
		res.Bundle, res.Harness, res.Provider, res.Model, res.Effort = target.name, slot.Harness, slot.Provider, slot.Model, slot.Effort
		return nil
	}
	res.Harness, res.CallerFallthrough, res.CallerSink = callerHarness, true, true
	from := res.Token
	if len(res.Hops) != 0 {
		from = res.Hops[len(res.Hops)-1].To
	}
	return res.addHop(from, callerHarness+"."+size, "caller_sink")
}

func (r *TierResolution) addHop(from, to, via string) error {
	r.Hops = append(r.Hops, TierHop{From: from, To: to, Via: via})
	if len(r.Hops) > TierRoutingMaxHops {
		return fmt.Errorf("%s: %s needs more than %d hops (%s); shorten the pointer chain", ItemAgentTierRouting, r.Token, TierRoutingMaxHops, r.Trace())
	}
	return nil
}

// tierWalkMode selects walkMode's traversal contract. The mode alone
// determines alias and single-slot selector handling; no boolean
// combination is valid.
type tierWalkMode int

const (
	// tierWalkRuntime is resolution: aliases apply at every node, and a
	// packaged single-slot node uses only its "*" pointer.
	tierWalkRuntime tierWalkMode = iota
	// tierWalkValidation respects every stored selector with no aliases,
	// so legacy values keep validating for rollback.
	tierWalkValidation
	// tierWalkDecisionEntry enters the first node through its "*" pointer
	// alone and without its alias; later nodes resolve as runtime.
	tierWalkDecisionEntry
)

// walk resolves node at size as agent.spawn does (tierWalkRuntime).
func (g *TierGraph) walk(name, size, callerHarness, leadHarness string) (TierResolution, error) {
	return g.walkMode(name, size, callerHarness, leadHarness, tierWalkRuntime)
}

func (g *TierGraph) walkMode(name, size, callerHarness, leadHarness string, mode tierWalkMode) (TierResolution, error) {
	useAliases := mode != tierWalkValidation
	decisionEntry := mode == tierWalkDecisionEntry
	res := TierResolution{Token: name + ":" + size}
	hop := res.addHop
	first := true
	for {
		here := name + ":" + size
		if useAliases && !(decisionEntry && first) {
			if target, ok := g.aliases[here]; ok {
				if err := RefuseDynamicTierToken(target); err != nil {
					return res, err
				}
				if err := hop(here, target, "alias"); err != nil {
					return res, err
				}
				h, t, _ := strings.Cut(target, ".")
				res.Harness, res.Size = h, t
				return res, nil
			}
		}
		node := g.nodes[name]
		if node == nil {
			return res, fmt.Errorf("%s: node %q: %w", ItemAgentTierRouting, name, g.missingTarget(tierTarget{kind: tierTargetNode, name: name}))
		}
		var pointer, via string
		if (decisionEntry && first) || (mode != tierWalkValidation && node.packagedSingleSlot(name)) {
			pointer, via = node.pointers[tierSelectorAll], "default"
		} else {
			pointer, via = node.pointers[size], "exact"
			if pointer == "" {
				pointer, via = node.pointers[tierSelectorAll], "default"
			}
		}
		first = false
		if pointer == "" {
			if err := hop(here, size, "fallthrough"); err != nil {
				return res, err
			}
			// The fallthrough ends at the bare size, so a project's "bare"
			// route for that size applies to role tiers as it does to the
			// bare token itself.
			routed, ok, err := g.resolveBare(size, size, callerHarness, leadHarness, useAliases)
			if err != nil {
				return res, err
			}
			if ok {
				for _, h := range routed.Hops {
					if err := hop(h.From, h.To, h.Via); err != nil {
						return res, err
					}
				}
				res.Bundle, res.Harness, res.Provider, res.Model, res.Effort, res.Size = routed.Bundle, routed.Harness, routed.Provider, routed.Model, routed.Effort, routed.Size
				res.CallerFallthrough, res.CallerSink = routed.CallerFallthrough, routed.CallerSink
				return res, nil
			}
			if err := hop(size, callerHarness+"."+size, "caller"); err != nil {
				return res, err
			}
			res.Harness, res.Size, res.CallerFallthrough = callerHarness, size, true
			return res, nil
		}
		target, err := parseTierTarget(pointer)
		if err != nil {
			return res, fmt.Errorf("%s: node %q: %w", ItemAgentTierRouting, name, err)
		}
		next := size
		if target.size != "" && target.size != tierSelectorAll {
			next = target.size
		}
		if g.targetsBundle(target, via == "default" && node.packagedAt(tierSelectorAll)) {
			to := target.name
			if target.size != "" {
				to += ":" + next
			}
			if err := hop(here, to, via); err != nil {
				return res, err
			}
			err := g.resolveBundle(&res, target, next, callerHarness)
			return res, err
		}
		switch target.kind {
		case tierTargetDynamic:
			err := g.resolveDynamic(&res, here, target, next, callerHarness, leadHarness, useAliases)
			return res, err
		case tierTargetHarness:
			if err := hop(here, target.name+"."+next, via); err != nil {
				return res, err
			}
			res.Harness, res.Size = target.name, next
			return res, nil
		default:
			if err := hop(here, target.name+":"+next, via); err != nil {
				return res, err
			}
			if _, ok := g.nodes[target.name]; !ok {
				return res, fmt.Errorf("%s: node %q: %w", ItemAgentTierRouting, name, g.missingTarget(target))
			}
			name, size = target.name, next
		}
	}
}

// LoadTierRouting reads the effective agent.tier_routing for opts: the project
// file's value when it stores one, else the global file's. The repo file never
// supplies it. Absent is the zero value.
func LoadTierRouting(opts Options) (TierRouting, error) {
	routing, _, _, err := LoadTierRoutingScoped(opts)
	return routing, err
}

// LoadTierRoutingScoped is LoadTierRouting plus where the value came from:
// ScopeProject, ScopeGlobal, or ScopeBuiltin when neither file stores one.
// shadowed is set when the project value wins over a value the global file
// also stores. A stored value that does not parse is returned as the error,
// with the scope that stores it.
func LoadTierRoutingScoped(opts Options) (routing TierRouting, scope Scope, shadowed bool, err error) {
	project, projectErr := LoadTierRoutingStored(opts, ScopeProject)
	global, globalErr := LoadTierRoutingStored(opts, ScopeGlobal)
	if project.Stored {
		return project.Routing, ScopeProject, global.Stored, projectErr
	}
	if projectErr != nil {
		return TierRouting{}, "", false, projectErr
	}
	if global.Stored || globalErr != nil {
		return global.Routing, ScopeGlobal, false, globalErr
	}
	return TierRouting{}, ScopeBuiltin, false, nil
}

// LoadTierRoutingRevision reads the global file's stored agent.tier_routing
// (never the project's) plus its revision (TierRoutingRevision) from the same
// read: the value the dashboard's graph editor edits. The revision is set
// whenever the file was read, even when the stored value does not parse.
func LoadTierRoutingRevision(opts Options) (TierRouting, string, error) {
	cfg, err := loadGlobalConfig(opts)
	if err != nil {
		return TierRouting{}, "", err
	}
	revision := TierRoutingRevision(cfg)
	raw, ok := cfg.StructuredOverrides[ItemAgentTierRouting]
	if !ok {
		return TierRouting{}, revision, nil
	}
	routing, err := ParseTierRouting(raw)
	if err == nil {
		err = ValidateTierRoutingScope(routing, ScopeGlobal)
	}
	return routing, revision, err
}

// ErrTierRoutingWrite means the requested graph edit is forbidden.
var ErrTierRoutingWrite = errors.New("invalid tier routing write")

// ErrTierRoutingStale refuses a whole-graph write whose base revision no
// longer names the stored agent.tier_routing value.
var ErrTierRoutingStale = errors.New("agent.tier_routing changed since the edited copy was read")

// TierRoutingAt is the precondition a whole-graph writer passes to
// SetStructuredIf / UnsetStructuredIf: the global file, read under its lock,
// must still hold the value at revision, or the write is refused with
// ErrTierRoutingStale.
func TierRoutingAt(revision string) StructuredPrecondition {
	return func(current Config) error {
		if TierRoutingRevision(current) != revision {
			return ErrTierRoutingStale
		}
		return nil
	}
}

// LoadTierAliases reads agent.tier_aliases (global-only) for opts.
func LoadTierAliases(opts Options) (map[string]string, error) {
	resolver := NewResolver(opts, map[string]string{ItemAgentTierAliases: ""}, nil, nil)
	raw, err := resolver.Get("", ItemAgentTierAliases)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", ItemAgentTierAliases, err)
	}
	return ParseTierAliases(raw.Value)
}

// LoadTierGraph builds the effective graph for opts. An alias read failure
// is an error; a routing value that fails to parse yields a graph whose Err
// reports it, so legacy tokens keep resolving.
func LoadTierGraph(opts Options, roles []TierRole, knownHarnesses []string) (*TierGraph, error) {
	aliases, err := LoadTierAliases(opts)
	if err != nil {
		return nil, err
	}
	project, err := LoadTierRoutingStored(opts, ScopeProject)
	if err != nil {
		return newTierGraphParseError(roles, aliases, knownHarnesses, err), nil
	}
	global, err := LoadTierRoutingStored(opts, ScopeGlobal)
	if project.Stored {
		return NewProjectTierGraph(roles, project.Routing, global.Routing, aliases, knownHarnesses, err), nil
	}
	if err != nil {
		return newTierGraphParseError(roles, aliases, knownHarnesses, err), nil
	}
	return NewTierGraph(roles, global.Routing, aliases, knownHarnesses), nil
}

// NewProjectTierGraph overlays Global bundles onto the Project routes and
// isolates a bad Global value from routes that resolve within the Project.
func NewProjectTierGraph(roles []TierRole, project, global TierRouting, aliases map[string]string, harnesses []string, globalErr error) *TierGraph {
	if globalErr == nil {
		globalErr = NewTierGraph(roles, global, nil, harnesses).Err()
	}
	if globalErr == nil && len(global.Bundles) != 0 {
		bundles := make(map[string]TierBundle, len(global.Bundles)+len(project.Bundles))
		for name, bundle := range global.Bundles {
			if _, shadowed := project.Nodes[name]; !shadowed {
				bundles[name] = bundle
			}
		}
		maps.Copy(bundles, project.Bundles)
		project.Bundles = bundles
	}
	return newTierGraph(roles, project, aliases, harnesses, true, globalErr)
}

// CheckProjectTierRoutingWrite validates a candidate against the exact Project value
// read under the config lock. Existing dangling targets can survive a save,
// while any pointer added or edited by the save must resolve by name.
func CheckProjectTierRoutingWrite(opts Options, routing TierRouting, roles []TierRole, harnesses []string, current Config) error {
	path, pathErr := GlobalPath(opts)
	if pathErr != nil {
		return pathErr
	}
	fresh, globalErr := readConfigFresh(path)
	var global TierRouting
	if globalErr == nil {
		global, globalErr = ParseTierRouting(fresh.StructuredOverrides[ItemAgentTierRouting])
		if globalErr == nil {
			globalErr = ValidateTierRoutingScope(global, ScopeGlobal)
		}
	}
	graph := NewProjectTierGraph(roles, routing, global, nil, harnesses, globalErr)
	if err := graph.Err(); err != nil {
		return err
	}
	prior, _ := ParseTierRouting(current.StructuredOverrides[ItemAgentTierRouting])
	// Removing a stored target can strand an otherwise unchanged pointer.
	// The effective graph includes inherited Global bundles.
	for _, guard := range tierRolesAfterBundleMissingTargetGuards {
		role := guard.role
		if prior.ShadowsBundle(role) && !graph.routing.ShadowsBundle(role) &&
			len(routing.BundleReferences(ScopeProject, role)) != 0 {
			return missingGuardedTargetError(role)
		}
	}
	// Single-slot roles author only "*"; unchanged legacy per-size selectors
	// survive. A first Project edit copies the inherited Global value, so
	// its effective prior is Global when Project stores nothing yet.
	effectivePrior := prior
	if _, stored := current.StructuredOverrides[ItemAgentTierRouting]; !stored {
		effectivePrior = global
	}
	if err := ValidateSingleSlotPointers(routing, effectivePrior); err != nil {
		return err
	}
	for _, name := range sortedKeys(routing.Nodes) {
		if err := graph.checkChangedPointers(routing.Nodes[name], prior.Nodes[name]); err != nil {
			return fmt.Errorf("%s: node %q: %w", ItemAgentTierRouting, name, err)
		}
	}
	if err := graph.checkChangedPointers(routing.Bare, prior.Bare); err != nil {
		return fmt.Errorf("%s: bare: %w", ItemAgentTierRouting, err)
	}
	return nil
}
