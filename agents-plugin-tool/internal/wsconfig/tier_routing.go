package wsconfig

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"sort"
	"strings"
)

// ItemAgentTierRouting is the tier pointer graph: one structured
// (JSON-object) value in a config file's structured_overrides member. Its
// "nodes" map re-points tier nodes; its "bundles" map defines named
// {harness, model, effort} terminals. It is stored in the global file or in
// the project file (TierRoutingScope). Project routes replace Global routes
// and can use Global bundles unless a Project name shadows them.
// Builtin default: no overrides.
//
// The key stays registered global-only (RegisterGlobalOnly): that governs the
// flat session/project/repo overlay chain, which a structured value never
// uses, and keeps the key out of the repo scope and out of the dashboard
// catalog's project layer. Only the structured path (LoadTierRoutingScoped,
// config.tune) reads and writes the project file.
const ItemAgentTierRouting = "agent.tier_routing"

func init() {
	RegisterGlobalOnly(ItemAgentTierRouting)
}

// TierRoutingScope reports whether agent.tier_routing may be stored in scope:
// project or global. Session and builtin hold no structured values, and the
// committed repo scope is not offered for routing.
func TierRoutingScope(scope Scope) bool {
	return scope == ScopeProject || scope == ScopeGlobal
}

// TierRoutingMaxHops bounds one resolution: each pointer, alias, or implicit
// fallthrough transition is one hop, and a path may end after this many.
const TierRoutingMaxHops = 8

// TierSizes are the four canonical tier sizes, in rank order.
var TierSizes = []string{"small", "medium", "large", "xlarge"}

// TierGroups are the built-in default parent nodes a playbook role points
// to by its primary work. Each has no pointer of its own, so it falls
// through to the bare size on the caller's harness.
var TierGroups = []string{"explore", "implement", "review"}

// tierSelectorAll is the default-pointer selector of a node.
const tierSelectorAll = "*"

// legacyTierSpellings are every spelling NormalizedTier accepts; a user
// node or bundle may not take one.
var legacyTierSpellings = []string{"small", "light", "haiku", "medium", "core", "sonnet", "large", "deep", "opus", "xlarge"}

var tierSlugPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// LaunchModelPattern and LaunchEffortPattern are the model and effort
// shapes a spawn accepts (wsagent Runner.Spawn uses them); a bundle is
// checked against them before it is stored, so a saved bundle can launch.
var (
	LaunchModelPattern  = regexp.MustCompile(`^[A-Za-z0-9._:/\[\]~-]{1,128}$`)
	LaunchEffortPattern = regexp.MustCompile(`^[a-z]{1,16}$`)
)

// TierSlot selects a concrete model on a harness.
type TierSlot struct {
	Harness  string `json:"harness"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model"`
	Effort   string `json:"effort,omitempty"`
}

// TierBundle is either a legacy single slot or a set of slots keyed by size.
type TierBundle struct {
	Harness  string              `json:"harness,omitempty"`
	Provider string              `json:"provider,omitempty"`
	Model    string              `json:"model,omitempty"`
	Effort   string              `json:"effort,omitempty"`
	Slots    map[string]TierSlot `json:"slots,omitempty"`
}

func (b TierBundle) slot(size string) (TierSlot, bool) {
	if b.Slots != nil {
		slot, ok := b.Slots[size]
		return slot, ok
	}
	return TierSlot{Harness: b.Harness, Provider: b.Provider, Model: b.Model, Effort: b.Effort}, true
}

// TierRouting is agent.tier_routing's value. Nodes maps a node name to its
// pointer overrides, keyed by "*" (the default pointer) or a canonical size
// (a per-size exception). An entry for a built-in node overlays its
// packaged default per selector; any other entry defines a user node, and
// an empty object makes one that falls through to the caller's harness.
type TierRouting struct {
	Nodes   map[string]map[string]string `json:"nodes,omitempty"`
	Bundles map[string]TierBundle        `json:"bundles,omitempty"`
	// Bare re-points a bare size (a spawn's "large", never <harness>.<size>) off
	// the caller's harness: keyed by a canonical size or "*" (every size not
	// listed), valued <harness>.<size|*> or a bundle name. It cannot name a
	// node, so it adds no cycle. It is project-scope only (ValidateTierRoutingScope):
	// an older binary rejects an unknown member of the global value and never
	// reads the project one.
	Bare map[string]string `json:"bare,omitempty"`
}

// ValidateTierRoutingScope refuses a routing value that scope may not store: a
// non-empty Bare outside project scope.
func ValidateTierRoutingScope(routing TierRouting, scope Scope) error {
	if len(routing.Bare) > 0 && scope != ScopeProject {
		return fmt.Errorf("%s: \"bare\" re-points bare sizes for one project and is stored in project scope only; remove it or write the value with scope project", ItemAgentTierRouting)
	}
	return nil
}

// RoutesBare reports whether Bare re-points token, a bare size in any
// spelling NormalizedTier accepts.
func (r TierRouting) RoutesBare(token string) bool {
	size := NormalizedTier(token)
	if size == "" || strings.Contains(token, ".") || len(r.Bare) == 0 {
		return false
	}
	_, exact := r.Bare[size]
	_, wild := r.Bare[tierSelectorAll]
	return exact || wild
}

// ParseTierRouting strictly decodes an agent.tier_routing value and checks
// its syntax: selectors, target shapes, name slugs, and bundle fields.
// Whether targets exist, reserved names, cycles, and hop limits need the
// packaged roles and are checked by TierGraph.Validate.
func ParseTierRouting(raw json.RawMessage) (TierRouting, error) {
	var routing TierRouting
	if len(bytes.TrimSpace(raw)) == 0 {
		return routing, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&routing); err != nil {
		return TierRouting{}, fmt.Errorf("%s: %w", ItemAgentTierRouting, err)
	}
	if dec.More() {
		return TierRouting{}, fmt.Errorf("%s: trailing data after the object", ItemAgentTierRouting)
	}
	normalized := TierRouting{}
	if len(routing.Nodes) > 0 {
		normalized.Nodes = map[string]map[string]string{}
	}
	for name, pointers := range routing.Nodes {
		if !tierSlugPattern.MatchString(name) {
			return TierRouting{}, fmt.Errorf("%s: node %q must be a lowercase slug of letters, digits, and hyphens", ItemAgentTierRouting, name)
		}
		if pointers == nil {
			return TierRouting{}, fmt.Errorf("%s: node %q must be an object of pointers ({} for none)", ItemAgentTierRouting, name)
		}
		out := map[string]string{}
		for selector, target := range pointers {
			if selector != tierSelectorAll && !isTierSize(selector) {
				return TierRouting{}, fmt.Errorf("%s: node %q selector %q must be * or one of %s", ItemAgentTierRouting, name, selector, strings.Join(TierSizes, ", "))
			}
			target = strings.TrimSpace(target)
			if _, err := parseTierTarget(target); err != nil {
				return TierRouting{}, fmt.Errorf("%s: node %q selector %q: %w", ItemAgentTierRouting, name, selector, err)
			}
			out[selector] = target
		}
		normalized.Nodes[name] = out
	}
	var fields struct {
		Bundles map[string]map[string]json.RawMessage `json:"bundles"`
	}
	if len(routing.Bundles) > 0 {
		if err := json.Unmarshal(raw, &fields); err != nil {
			return TierRouting{}, fmt.Errorf("%s: %w", ItemAgentTierRouting, err)
		}
		normalized.Bundles = map[string]TierBundle{}
	}
	for name, bundle := range routing.Bundles {
		if !tierSlugPattern.MatchString(name) {
			return TierRouting{}, fmt.Errorf("%s: bundle %q must be a lowercase slug of letters, digits, and hyphens", ItemAgentTierRouting, name)
		}
		if _, isNode := normalized.Nodes[name]; isNode {
			return TierRouting{}, fmt.Errorf("%s: %q is both a node and a bundle", ItemAgentTierRouting, name)
		}
		for field := range fields.Bundles[name] {
			if strings.EqualFold(field, "slots") && (len(fields.Bundles[name]) != 1 || len(bundle.Slots) == 0) {
				return TierRouting{}, fmt.Errorf("%s: bundle %q slots must be non-empty and cannot be combined with legacy slot fields", ItemAgentTierRouting, name)
			}
		}
		if bundle.Slots == nil {
			slot, _ := bundle.slot("")
			if err := normalizeTierSlot(&slot); err != nil {
				return TierRouting{}, fmt.Errorf("%s: bundle %q: %w", ItemAgentTierRouting, name, err)
			}
			bundle.Harness, bundle.Provider, bundle.Model, bundle.Effort = slot.Harness, slot.Provider, slot.Model, slot.Effort
		}
		for _, size := range sortedKeys(bundle.Slots) {
			if !isTierSize(size) {
				return TierRouting{}, fmt.Errorf("%s: bundle %q has unknown slot size %q", ItemAgentTierRouting, name, size)
			}
			slot := bundle.Slots[size]
			if err := normalizeTierSlot(&slot); err != nil {
				return TierRouting{}, fmt.Errorf("%s: bundle %q slot %s: %w", ItemAgentTierRouting, name, size, err)
			}
			bundle.Slots[size] = slot
		}
		normalized.Bundles[name] = bundle
	}
	if len(routing.Bare) > 0 {
		normalized.Bare = map[string]string{}
	}
	for selector, target := range routing.Bare {
		if selector != tierSelectorAll && !isTierSize(selector) {
			return TierRouting{}, fmt.Errorf("%s: bare selector %q must be * or one of %s", ItemAgentTierRouting, selector, strings.Join(TierSizes, ", "))
		}
		target = strings.TrimSpace(target)
		if _, err := parseTierTarget(target); err != nil {
			return TierRouting{}, fmt.Errorf("%s: bare selector %q: %w", ItemAgentTierRouting, selector, err)
		}
		normalized.Bare[selector] = target
	}
	return normalized, nil
}

func normalizeTierSlot(slot *TierSlot) error {
	slot.Harness = strings.TrimSpace(slot.Harness)
	slot.Provider = strings.TrimSpace(slot.Provider)
	slot.Model = strings.TrimSpace(slot.Model)
	slot.Effort = strings.TrimSpace(slot.Effort)
	if !tierSlugPattern.MatchString(slot.Harness) {
		return fmt.Errorf("needs a harness (a lowercase name such as claude or codex)")
	}
	if err := ValidateTierProvider(slot.Harness, slot.Provider); err != nil {
		return err
	}
	if slot.Model == "" {
		return fmt.Errorf("needs a model")
	}
	if !LaunchModelPattern.MatchString(slot.Model) {
		return fmt.Errorf("model %q must match %s", slot.Model, LaunchModelPattern)
	}
	if slot.Effort != "" && !LaunchEffortPattern.MatchString(slot.Effort) {
		return fmt.Errorf("effort %q must be a lowercase word", slot.Effort)
	}
	return nil
}

// tierTargetKind is the shape of a pointer target.
type tierTargetKind int

const (
	tierTargetNode    tierTargetKind = iota // <node>:<size|*>
	tierTargetHarness                       // <harness>.<size|*>
	tierTargetBundle                        // <bundle>
	tierTargetDynamic                       // @caller.<size|*> or @lead.<size|*>
)

// tierTarget is one parsed pointer target. Size is "*" (carry the requested
// size through) or a canonical size (pin it).
type tierTarget struct {
	kind tierTargetKind
	name string
	size string
}

func parseTierTarget(target string) (tierTarget, error) {
	if strings.HasPrefix(target, "@") {
		name, size, dotted := strings.Cut(target, ".")
		if !dotted || (name != "@caller" && name != "@lead") || (size != tierSelectorAll && !isTierSize(size)) {
			return tierTarget{}, fmt.Errorf("target %q must be @caller.<size|*> or @lead.<size|*> with size small, medium, large, or xlarge", target)
		}
		return tierTarget{kind: tierTargetDynamic, name: name, size: size}, nil
	}
	if name, size, ok := strings.Cut(target, ":"); ok {
		if !tierSlugPattern.MatchString(name) || (size != tierSelectorAll && !isTierSize(size)) {
			return tierTarget{}, fmt.Errorf("target %q must be <node-or-bundle>:<size|*> with size small, medium, large, or xlarge", target)
		}
		return tierTarget{kind: tierTargetNode, name: name, size: size}, nil
	}
	if harness, size, ok := strings.Cut(target, "."); ok {
		if !tierSlugPattern.MatchString(harness) || (size != tierSelectorAll && !isTierSize(size)) {
			return tierTarget{}, fmt.Errorf("target %q must be <harness>.<size|*> with size small, medium, large, or xlarge", target)
		}
		return tierTarget{kind: tierTargetHarness, name: harness, size: size}, nil
	}
	if !tierSlugPattern.MatchString(target) {
		return tierTarget{}, fmt.Errorf("target %q must be <node>:<size|*>, <harness>.<size|*>, or a bundle name", target)
	}
	return tierTarget{kind: tierTargetBundle, name: target}, nil
}

func isTierSize(s string) bool {
	for _, size := range TierSizes {
		if s == size {
			return true
		}
	}
	return false
}

// TierRole is one packaged playbook role node: its name, its default
// pointer target, and the size its playbook declares.
type TierRole struct {
	Name   string
	Parent string
	Size   string
}

// TierNodeKind classifies a graph node.
type TierNodeKind string

const (
	TierNodeGroup TierNodeKind = "group"
	TierNodeRole  TierNodeKind = "role"
	TierNodeUser  TierNodeKind = "user"
)

// TierNodeInfo describes one node for listings: its kind, the size its
// playbook declares (roles only), and its effective pointers.
type TierNodeInfo struct {
	Name     string            `json:"name"`
	Kind     TierNodeKind      `json:"kind"`
	Size     string            `json:"size,omitempty"`
	Pointers map[string]string `json:"pointers,omitempty"`
}

// TierGraph is the effective pointer graph: packaged groups and roles with
// user overrides overlaid per selector, user nodes, bundles, and the legacy
// agent.tier_aliases entries, which keep exact-name precedence.
type TierGraph struct {
	nodes     map[string]*tierNode
	bundles   map[string]TierBundle
	aliases   map[string]string
	harness   map[string]bool // known harness names; nil accepts any
	routing   TierRouting
	invalid   error
	parseErr  error
	project   bool
	globalErr error
	bareErr   error // routing.Bare failed validation; a re-pointed bare size refuses with it
}

type tierNode struct {
	kind     TierNodeKind
	size     string
	pointers map[string]string
}

// NewTierGraph overlays routing on the packaged groups and roles. aliases
// is ParseTierAliases's result. knownHarnesses, when non-empty, limits
// harness names in targets and bundles; an unavailable-but-known harness
// stays valid here and reports at resolution. The graph is validated once;
// Err reports the result.
func NewTierGraph(roles []TierRole, routing TierRouting, aliases map[string]string, knownHarnesses []string) *TierGraph {
	return newTierGraph(roles, routing, aliases, knownHarnesses, false, nil)
}

func newTierGraph(roles []TierRole, routing TierRouting, aliases map[string]string, knownHarnesses []string, project bool, globalErr error) *TierGraph {
	g := &TierGraph{nodes: map[string]*tierNode{}, bundles: map[string]TierBundle{}, aliases: aliases, routing: routing, project: project, globalErr: globalErr}
	if len(knownHarnesses) > 0 {
		g.harness = map[string]bool{}
		for _, h := range knownHarnesses {
			g.harness[strings.ToLower(strings.TrimSpace(h))] = true
		}
	}
	for _, name := range TierGroups {
		g.nodes[name] = &tierNode{kind: TierNodeGroup, pointers: map[string]string{}}
	}
	var errs []string
	for _, role := range roles {
		if _, taken := g.nodes[role.Name]; taken {
			errs = append(errs, fmt.Sprintf("packaged role %q repeats a node name", role.Name))
			continue
		}
		node := &tierNode{kind: TierNodeRole, size: NormalizedTier(role.Size), pointers: map[string]string{}}
		if p := strings.TrimSpace(role.Parent); p != "" {
			node.pointers[tierSelectorAll] = p
		}
		g.nodes[role.Name] = node
	}
	for name, pointers := range routing.Nodes {
		node, builtin := g.nodes[name]
		if !builtin {
			node = &tierNode{kind: TierNodeUser, pointers: map[string]string{}}
			g.nodes[name] = node
		}
		for selector, target := range pointers {
			node.pointers[selector] = target
		}
	}
	for name, bundle := range routing.Bundles {
		bundle.Slots = maps.Clone(bundle.Slots)
		g.bundles[name] = bundle
	}
	g.bareErr = g.validateBare()
	if len(errs) > 0 {
		g.invalid = fmt.Errorf("%s: %s", ItemAgentTierRouting, strings.Join(errs, "; "))
	} else {
		g.invalid = g.validate()
	}
	return g
}

// newTierGraphParseError is a graph whose stored value failed to parse:
// role and bundle tokens refuse with err, legacy tokens still resolve.
func newTierGraphParseError(roles []TierRole, aliases map[string]string, knownHarnesses []string, err error) *TierGraph {
	g := NewTierGraph(roles, TierRouting{}, aliases, knownHarnesses)
	g.parseErr = err
	return g
}

// Err reports why the graph is unusable: a stored value that does not
// parse, or one that fails validation. Legacy tokens resolve regardless.
func (g *TierGraph) Err() error {
	if g.parseErr != nil {
		return g.parseErr
	}
	return g.invalid
}

// Routing is the user overrides the graph overlays.
func (g *TierGraph) Routing() TierRouting { return g.routing }

func (g *TierGraph) reserved(name string) (string, bool) {
	for _, s := range legacyTierSpellings {
		if name == s {
			return "a tier spelling", true
		}
	}
	if node, ok := g.nodes[name]; ok && node.kind != TierNodeUser {
		return "a built-in node", true
	}
	return "", false
}

func (g *TierGraph) knownHarness(h string) bool {
	return g.harness == nil || g.harness[h]
}

func (g *TierGraph) validateStoredHarness(harness string) error {
	if !g.knownHarness(harness) {
		return fmt.Errorf("unknown harness %q", harness)
	}
	return nil
}

// validate checks names, targets, acyclicity over every pointer edge of any
// selector, and the hop limit at all four sizes from every node. Legacy
// aliases are ignored: they only shorten a path, and the graph must stay
// valid after any alias is reset.
func (g *TierGraph) validate() error {
	for name := range g.routing.Nodes {
		if g.nodes[name].kind == TierNodeUser {
			if why, bad := g.reserved(name); bad {
				return fmt.Errorf("%s: node %q is %s; pick another name", ItemAgentTierRouting, name, why)
			}
		}
	}
	for _, name := range sortedKeys(g.bundles) {
		if why, bad := g.reserved(name); bad {
			return fmt.Errorf("%s: bundle %q is %s; pick another name", ItemAgentTierRouting, name, why)
		}
		if _, isNode := g.nodes[name]; isNode {
			return fmt.Errorf("%s: bundle %q has a node's name", ItemAgentTierRouting, name)
		}
		bundle := g.bundles[name]
		sizes := sortedKeys(bundle.Slots)
		if bundle.Slots == nil {
			sizes = []string{""}
		}
		for _, size := range sizes {
			slot, _ := bundle.slot(size)
			if err := g.validateStoredHarness(slot.Harness); err != nil {
				return fmt.Errorf("%s: bundle %q: %w", ItemAgentTierRouting, name, err)
			}
			if err := ValidateTierProvider(slot.Harness, slot.Provider); err != nil {
				return fmt.Errorf("%s: bundle %q: %w", ItemAgentTierRouting, name, err)
			}
		}
	}
	if g.bareErr != nil {
		return g.bareErr
	}
	names := sortedKeys(g.nodes)
	for _, name := range names {
		node := g.nodes[name]
		for _, selector := range sortedKeys(node.pointers) {
			target, err := parseTierTarget(node.pointers[selector])
			if err != nil {
				return fmt.Errorf("%s: node %q selector %q: %w", ItemAgentTierRouting, name, selector, err)
			}
			if err := g.validateTarget(target, false); err != nil {
				return fmt.Errorf("%s: node %q selector %q: %w", ItemAgentTierRouting, name, selector, err)
			}
		}
	}
	if cycle := g.findCycle(names); cycle != nil {
		return fmt.Errorf("%s: pointer cycle %s; a node may not reach itself at any size", ItemAgentTierRouting, strings.Join(cycle, " -> "))
	}
	for _, name := range names {
		for _, size := range TierSizes {
			if _, err := g.walk(name, size, "", "", false); err != nil && !errors.Is(err, errTierTargetMissing) {
				return err
			}
		}
	}
	return nil
}

// validateBare checks every bare pointer: a known harness or a declared
// bundle (never a node, so a bare pointer cannot close a cycle).
func (g *TierGraph) validateBare() error {
	for _, selector := range sortedKeys(g.routing.Bare) {
		target, err := parseTierTarget(g.routing.Bare[selector])
		if err != nil {
			return fmt.Errorf("%s: bare selector %q: %w", ItemAgentTierRouting, selector, err)
		}
		if err := g.validateTarget(target, true); err != nil {
			return fmt.Errorf("%s: bare selector %q: %w", ItemAgentTierRouting, selector, err)
		}
	}
	return nil
}

var errTierTargetMissing = errors.New("target missing")

func (g *TierGraph) missingTarget(target tierTarget) error {
	if g.globalErr != nil {
		return fmt.Errorf("%w: %q: Global tier routing: %w", errTierTargetMissing, target.name, g.globalErr)
	}
	kind := "bundle"
	if target.kind == tierTargetNode {
		kind = "node or bundle"
	}
	return fmt.Errorf("%w: unknown %s %q", errTierTargetMissing, kind, target.name)
}

func (g *TierGraph) validateTarget(target tierTarget, bare bool) error {
	if target.kind == tierTargetDynamic {
		return nil
	}
	if target.kind == tierTargetHarness {
		return g.validateStoredHarness(target.name)
	}
	if _, ok := g.bundles[target.name]; ok {
		return nil
	}
	if _, ok := g.nodes[target.name]; ok {
		if bare {
			return fmt.Errorf("target %q may not point to a node", target.name)
		}
		if target.kind == tierTargetBundle {
			return fmt.Errorf("target %q needs a bundle or a node with a size selector", target.name)
		}
		return nil
	}
	if g.project {
		return nil
	}
	return g.missingTarget(target)
}

// BareTokens lists the bare sizes Bare re-points, in size order: all four
// under a "*" pointer, else the listed sizes.
func (g *TierGraph) BareTokens() []string {
	var out []string
	_, wild := g.routing.Bare[tierSelectorAll]
	for _, size := range TierSizes {
		if _, ok := g.routing.Bare[size]; ok || wild {
			out = append(out, size)
		}
	}
	return out
}

// resolveBare follows Bare for a bare size: ok is false when nothing
// re-points it (the caller falls through to its own harness). A re-pointed size
// on an invalid Bare refuses rather than launching on the wrong harness.
func (g *TierGraph) resolveBare(raw, size, callerHarness, leadHarness string, runtime bool) (res TierResolution, ok bool, err error) {
	pointer, via := g.routing.Bare[size], "exact"
	if pointer == "" {
		pointer, via = g.routing.Bare[tierSelectorAll], "default"
	}
	if pointer == "" {
		return res, false, nil
	}
	res.Token = raw
	if g.bareErr != nil {
		return res, true, g.bareErr
	}
	target, perr := parseTierTarget(pointer)
	if perr != nil {
		return res, true, fmt.Errorf("%s: bare: %w", ItemAgentTierRouting, perr)
	}
	next := size
	if target.size != "" && target.size != tierSelectorAll {
		next = target.size
	}
	if target.kind == tierTargetDynamic {
		err := g.resolveDynamic(&res, raw, target, next, callerHarness, leadHarness, runtime)
		return res, true, err
	}
	if target.kind != tierTargetHarness {
		res.Hops = []TierHop{{From: raw, To: pointer, Via: via}}
		err := g.resolveBundle(&res, target, next, callerHarness)
		return res, true, err
	}
	res.Hops = []TierHop{{From: raw, To: target.name + "." + next, Via: via}}
	res.Harness, res.Size = target.name, next
	return res, true, nil
}

// findCycle runs a depth-first search over node edges of every selector and
// returns the first cycle found as a closed node list, or nil.
func (g *TierGraph) findCycle(names []string) []string {
	const (
		unvisited = iota
		active
		done
	)
	state := map[string]int{}
	var stack []string
	var visit func(string) []string
	visit = func(name string) []string {
		state[name] = active
		stack = append(stack, name)
		node := g.nodes[name]
		for _, selector := range sortedKeys(node.pointers) {
			target, err := parseTierTarget(node.pointers[selector])
			if err != nil || target.kind != tierTargetNode || g.nodes[target.name] == nil {
				continue
			}
			switch state[target.name] {
			case active:
				for i, n := range stack {
					if n == target.name {
						return append(append([]string{}, stack[i:]...), target.name)
					}
				}
			case unvisited:
				if c := visit(target.name); c != nil {
					return c
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[name] = done
		return nil
	}
	for _, name := range names {
		if state[name] == unvisited {
			if c := visit(name); c != nil {
				return c
			}
		}
	}
	return nil
}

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
// dynamic terminals for listings. Order: an explicit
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
		walked, err := g.walk(name, canonical, callerHarness, leadHarness, true)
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

// walk follows pointers from node at size. useAliases applies exact legacy
// aliases at each node (resolution); validation walks without them.
func (g *TierGraph) walk(name, size, callerHarness, leadHarness string, useAliases bool) (TierResolution, error) {
	res := TierResolution{Token: name + ":" + size}
	hop := res.addHop
	for {
		here := name + ":" + size
		if useAliases {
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
		pointer, via := node.pointers[size], "exact"
		if pointer == "" {
			pointer, via = node.pointers[tierSelectorAll], "default"
		}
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
		_, bundle := g.bundles[target.name]
		if target.kind == tierTargetBundle || (target.kind == tierTargetNode && bundle) {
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

// Nodes lists every node, sorted: groups, then roles, then user nodes.
func (g *TierGraph) Nodes() []TierNodeInfo {
	order := map[TierNodeKind]int{TierNodeGroup: 0, TierNodeRole: 1, TierNodeUser: 2}
	out := make([]TierNodeInfo, 0, len(g.nodes))
	for name, node := range g.nodes {
		info := TierNodeInfo{Name: name, Kind: node.kind, Size: node.size}
		if len(node.pointers) > 0 {
			info.Pointers = map[string]string{}
			for k, v := range node.pointers {
				info.Pointers[k] = v
			}
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool {
		if order[out[i].Kind] != order[out[j].Kind] {
			return order[out[i].Kind] < order[out[j].Kind]
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Bundles lists the named bundles by name.
func (g *TierGraph) Bundles() map[string]TierBundle {
	out := make(map[string]TierBundle, len(g.bundles))
	for k, v := range g.bundles {
		v.Slots = maps.Clone(v.Slots)
		out[k] = v
	}
	return out
}

// RouteTokens is the routed tier set the resolution traces list, in
// Nodes order: each role at the size its playbook declares (all four when
// it declares none) and each group and user node at all four sizes.
// Bundles are listed by Bundles.
func (g *TierGraph) RouteTokens() []string {
	var out []string
	for _, node := range g.Nodes() {
		if node.Kind == TierNodeRole && node.Size != "" {
			out = append(out, node.Name+":"+node.Size)
			continue
		}
		for _, size := range TierSizes {
			out = append(out, node.Name+":"+size)
		}
	}
	return out
}

// Collisions names each legacy alias that shadows a graph name: an alias
// equal to a bundle or user-node name wins over it as a token, and an
// alias named <node>:<size> wins at that node and size.
func (g *TierGraph) Collisions() []string {
	var out []string
	for _, alias := range sortedKeys(g.aliases) {
		target := g.aliases[alias]
		if _, ok := g.bundles[alias]; ok {
			out = append(out, fmt.Sprintf("alias %s -> %s shadows bundle %s", alias, target, alias))
		}
		if _, ok := g.nodes[alias]; ok {
			out = append(out, fmt.Sprintf("alias %s -> %s shares node %s's name", alias, target, alias))
		}
		if name, size, ok := strings.Cut(alias, ":"); ok {
			if _, known := g.nodes[name]; known && isTierSize(size) {
				out = append(out, fmt.Sprintf("alias %s -> %s takes precedence over node %s's pointers at size %s", alias, target, name, size))
			}
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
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

// TierRoutingRevision identifies the agent.tier_routing value stored in cfg
// (the global file's layer): a hash of its compacted bytes, or of nothing
// when no value is stored. A whole-graph writer that edited a value read at
// one revision compares it with the current one before it writes, so an
// edit made from a stale copy cannot silently replace a newer graph.
func TierRoutingRevision(cfg Config) string {
	var compacted bytes.Buffer
	if raw, ok := cfg.StructuredOverrides[ItemAgentTierRouting]; ok {
		compacted.WriteByte('=')
		if json.Compact(&compacted, raw) != nil {
			compacted.Write(raw)
		}
	}
	sum := sha256.Sum256(compacted.Bytes())
	return hex.EncodeToString(sum[:16])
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
	global, _, globalErr := LoadTierRoutingRevision(opts)
	graph := NewProjectTierGraph(roles, routing, global, nil, harnesses, globalErr)
	if err := graph.Err(); err != nil {
		return err
	}
	prior, _ := ParseTierRouting(current.StructuredOverrides[ItemAgentTierRouting])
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

func (g *TierGraph) checkChangedPointers(pointers, prior map[string]string) error {
	for _, selector := range sortedKeys(pointers) {
		pointer := pointers[selector]
		if pointer == prior[selector] {
			continue
		}
		target, err := parseTierTarget(pointer)
		if err != nil {
			return err
		}
		if target.kind == tierTargetHarness || target.kind == tierTargetDynamic {
			continue
		}
		_, node := g.nodes[target.name]
		_, bundle := g.bundles[target.name]
		if !node && !bundle {
			return g.missingTarget(target)
		}
	}
	return nil
}
