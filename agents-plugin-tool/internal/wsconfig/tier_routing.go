package wsconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strings"

	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// ItemAgentTierRouting stores nodes and named harness/model/effort bundles in
// structured_overrides. Project routes replace Global routes and may use Global
// bundles unless shadowed. The builtin has no overrides.
//
// RegisterGlobalOnly excludes the flat overlay chain's repo/project layers;
// structured reads and writes use LoadTierRoutingScoped and config.tune.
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

// TierGroups are the built-in role parents; none has a pointer, so each
// falls through to the caller harness's bare size.
var TierGroups = []string{"explore", "triage", "implement", "orchestrate", "review", "critique", "design", "ops"}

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

// IsTierPin recognizes concrete model pins in either scope. Only these
// single-slot bundles can be authored locally in a Project. A prefixed
// multi-slot bundle remains an ordinary bundle, even with just one size.
func IsTierPin(name string, bundle TierBundle) bool {
	suffix, ok := strings.CutPrefix(name, "ws-pin-")
	if !ok || !tierSlugPattern.MatchString(suffix) || bundle.Slots != nil {
		return false
	}
	slot, _ := bundle.slot("")
	return normalizeTierSlot(&slot) == nil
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
// pointer target, and the size its playbook declares. Modes is in-memory
// workflow-mode metadata only (never persisted in TierRouting); empty
// defaults to ["wsflow"] for the role-kind graph node. Hidden is
// in-memory discovery metadata too: the node keeps resolving, validating
// and accepting stored overlays and pointers, while ListedNodes and
// RouteTokens omit it.
type TierRole struct {
	Name   string
	Parent string
	Size   string
	Modes  []string
	Hidden bool
}

// TierNodeKind classifies a graph node.
type TierNodeKind string

const (
	TierNodeGroup TierNodeKind = "group"
	TierNodeRole  TierNodeKind = "role"
	TierNodeUser  TierNodeKind = "user"
)

// TierNodeInfo describes one node for listings: its kind, the size its
// playbook declares (roles only), its effective pointers, and — for
// packaged role-kind nodes only — its effective workflow modes. Groups
// and user nodes carry no Modes (nil means unrestricted). Hidden marks a
// packaged role that discovery listings omit (ListedNodes); it is never
// serialized, since a hidden node never reaches a listing payload.
type TierNodeInfo struct {
	Name     string            `json:"name"`
	Kind     TierNodeKind      `json:"kind"`
	Size     string            `json:"size,omitempty"`
	Modes    []string          `json:"modes,omitempty"`
	Pointers map[string]string `json:"pointers,omitempty"`
	Hidden   bool              `json:"-"`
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
	modes    []string // effective modes for packaged role-kind nodes; nil for groups/user nodes
	hidden   bool     // packaged role omitted from discovery listings (TierRole.Hidden)
	pointers map[string]string
	packaged bool // pointers["*"] is the packaged role parent (packagedAt)
}

// effectiveTierRoleModes clones a packaged role's declared modes into the
// graph node's immutable effective set: empty defaults to ["wsflow"],
// and any entry that is not a known workflow mode reports ok=false.
func effectiveTierRoleModes(modes []string) (out []string, ok bool) {
	if len(modes) == 0 {
		return []string{string(wsflowmode.ModeWSFlow)}, true
	}
	out = make([]string, 0, len(modes))
	for _, mode := range modes {
		trimmed := strings.TrimSpace(mode)
		if trimmed == "" || !wsflowmode.IsValid(wsflowmode.ModeID(trimmed)) {
			return nil, false
		}
		out = append(out, trimmed)
	}
	return out, true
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
		node := &tierNode{kind: TierNodeRole, size: NormalizedTier(role.Size), pointers: map[string]string{}, hidden: role.Hidden}
		modes, valid := effectiveTierRoleModes(role.Modes)
		if !valid {
			errs = append(errs, fmt.Sprintf("packaged role %q declares unknown mode in %q", role.Name, role.Modes))
		} else {
			node.modes = modes
		}
		if p := strings.TrimSpace(role.Parent); p != "" {
			node.pointers[tierSelectorAll], node.packaged = p, true
		}
		g.nodes[role.Name] = node
	}
	for name, pointers := range routing.Nodes {
		node, builtin := g.nodes[name]
		if !builtin {
			node = &tierNode{kind: TierNodeUser, pointers: map[string]string{}}
			g.nodes[name] = node
		}
		// Before this role shipped, a stored node of its name had no
		// packaged parent. Keep its unspecified sizes falling through.
		if builtin && tierRolesAfterBundles[name] {
			delete(node.pointers, tierSelectorAll)
			node.packaged = false
		}
		for selector, target := range pointers {
			node.pointers[selector] = target
			node.packaged = node.packaged && selector != tierSelectorAll
		}
	}
	for name, bundle := range routing.Bundles {
		bundle.Slots = maps.Clone(bundle.Slots)
		g.bundles[name] = bundle
	}
	g.healLegacyGroupParents()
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
	return g == nil || g.harness == nil || g.harness[h]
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
		if err := g.validateBundleName(name); err != nil {
			return err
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
			if err := g.validateTarget(target, false, node.packagedAt(selector)); err != nil {
				return fmt.Errorf("%s: node %q selector %q: %w", ItemAgentTierRouting, name, selector, err)
			}
		}
	}
	if cycle := g.findCycle(names); cycle != nil {
		return fmt.Errorf("%s: pointer cycle %s; a node may not reach itself at any size", ItemAgentTierRouting, strings.Join(cycle, " -> "))
	}
	for _, name := range names {
		for _, size := range TierSizes {
			if _, err := g.walkMode(name, size, TierContext{}, tierWalkValidation); err != nil && !errors.Is(err, errTierTargetMissing) {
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
		if err := g.validateTarget(target, true, false); err != nil {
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
// on an invalid Bare refuses rather than launching on the wrong harness. An
// @caller/@lead route resolves in ctx (bundle-first); a bundle route's caller
// sink stays on ctx.CallerHarness.
func (g *TierGraph) resolveBare(raw, size string, ctx TierContext, runtime bool) (res TierResolution, ok bool, err error) {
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
		err := g.resolveDynamic(&res, raw, target, next, ctx, runtime)
		return res, true, err
	}
	if target.kind != tierTargetHarness {
		res.Hops = []TierHop{{From: raw, To: pointer, Via: via}}
		err := g.resolveBundle(&res, target, next, ctx.CallerHarness)
		return res, true, err
	}
	res.Hops = []TierHop{{From: raw, To: target.name + "." + next, Via: via}}
	res.Harness, res.Size = target.name, next
	return res, true, nil
}
