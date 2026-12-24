package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

// dashboardTierView is the settings editor's picture of the
// agent.tier_routing graph, for the stored value or a draft. Every edge,
// depth, inbound reference, and trace comes from the daemon's graph and
// resolver, so the page lays out and explains what agent.spawn resolves and
// never re-implements resolution.
type dashboardTierView struct {
	Badges     wsconfig.TierRoutingBadges     `json:"badges,omitempty"`
	TierBadges wsconfig.TierRoutingTierBadges `json:"tier_badges,omitempty"`
	// Scope is the layer this view edits: global, or project (the project
	// layer's own file). The field is additive: a view that predates scopes
	// carries none and means global.
	Scope wsconfig.Scope `json:"scope"`
	Path  string         `json:"path"`
	// Stored is the value this scope's own file stores (absent: none stored). A
	// project with none Inherits the global graph, which Routing then describes.
	Stored   *wsconfig.TierRouting `json:"stored,omitempty"`
	Inherits bool                  `json:"inherits,omitempty"`
	// Bare lists the four bare sizes' pointers and resolutions (project scope).
	Bare []dashboardTierBare `json:"bare,omitempty"`
	// Harness is the caller harness the traces resolve for: the slot a node
	// with no pointer of its own falls through to.
	LeadHarness string `json:"lead_harness"`
	Harness     string `json:"harness"`
	// CallerBundle and LeadBundle are the optional simulated launch bundles
	// the traces' explicit @caller and @lead targets try first (bundle-first
	// routing); blank means harness-only traces. A name no longer defined in
	// the graph is kept here and its routes fall back to the harness.
	CallerBundle      string   `json:"caller_bundle,omitempty"`
	LeadBundle        string   `json:"lead_bundle,omitempty"`
	Harnesses         []string `json:"harnesses"`
	DisabledHarnesses []string `json:"disabled_harnesses"`
	Sizes             []string `json:"sizes"`
	MaxHops           int      `json:"max_hops"`
	// Routing is the value the view describes: the stored overrides, or the
	// draft as parsed (canonical) when it parses.
	Routing wsconfig.TierRouting `json:"routing"`
	// Revision identifies the stored value this view read
	// (wsconfig.TierRoutingRevision); a save carries it back so the daemon
	// refuses a graph built from a copy that has since changed. Empty for a
	// draft preview.
	Revision string `json:"revision,omitempty"`
	// ProjectOverride is set when the project file this daemon reads stores
	// its own tier routing: that value replaces this global graph where
	// agent.spawn runs, so the page warns instead of editing it silently.
	ProjectOverride bool `json:"project_override,omitempty"`
	// Error is why the value does not parse or validate; a draft with an
	// error is refused on save. Empty when the graph is usable.
	Error string `json:"error,omitempty"`
	// Unavailable names each harness a route ends on that agent.spawn
	// cannot launch on now, with why (the runner's availability check); a
	// route ending there carries the same reason. Empty without a runner to
	// ask. AvailabilityUnknown names each such harness whose check would
	// need a probe that has not run yet (Pi's version): the view never
	// waits for one.
	Unavailable         map[string]string     `json:"unavailable,omitempty"`
	AvailabilityUnknown map[string]string     `json:"availability_unknown,omitempty"`
	Collisions          []string              `json:"collisions"`
	Nodes               []dashboardTierNode   `json:"nodes"`
	GlobalBundles       []dashboardTierBundle `json:"global_bundles"`
	BundlesReadOnly     bool                  `json:"bundles_read_only"`
	GlobalError         string                `json:"global_error,omitempty"`
	Bundles             []dashboardTierBundle `json:"bundles"`
}

// dashboardTierNode is one routing node. Pointers are effective (packaged
// default overlaid with Overrides); Defaults are the packaged pointers;
// Overrides are the user's own selectors (nil: none stored for the node).
type dashboardTierNode struct {
	SingleSlot          bool                  `json:"single_slot"`
	NominalTier         string                `json:"nominal_tier,omitempty"`
	SingleRoute         *dashboardTierRoute   `json:"single_route,omitempty"`
	Description         string                `json:"description,omitempty"`
	ShadowsGlobalBundle bool                  `json:"shadows_global_bundle,omitempty"`
	Name                string                `json:"name"`
	Kind                wsconfig.TierNodeKind `json:"kind"`
	Size                string                `json:"size,omitempty"`
	// Modes is the node's effective workflow-mode visibility, packaged
	// roles only (nil for groups and user nodes: unrestricted). Additive
	// JSON: older clients ignore it, and the dashboard never mode-filters
	// nodes — every node stays listed so mode-filter chips can be built
	// from the full graph.
	Modes     []string            `json:"modes,omitempty"`
	Pointers  map[string]string   `json:"pointers"`
	Defaults  map[string]string   `json:"defaults"`
	Overrides map[string]string   `json:"overrides,omitempty"`
	Edges     []dashboardTierEdge `json:"edges"`
	// Depth is the longest edge path to a terminal: 1 for a node whose
	// every edge ends at a harness slot, a bundle, or the caller fallthrough.
	Depth int `json:"depth"`
	// Inbound names each pointer that targets this node, as "<node> <selector>".
	Inbound []string             `json:"inbound"`
	Routes  []dashboardTierRoute `json:"routes"`
}

// dashboardTierEdge is one outgoing pointer. Kind "caller" is the implicit
// fallthrough a node without a "*" pointer takes: its requested size, as the
// bare size, on the caller's harness (To).
type dashboardTierEdge struct {
	Dangling bool   `json:"dangling,omitempty"`
	Selector string `json:"selector"`
	Target   string `json:"target,omitempty"`
	Kind     string `json:"kind"`
	To       string `json:"to"`
	Size     string `json:"size,omitempty"`
}

// dashboardTierRoute is one resolution: Size is the requested size ("" for
// a bare bundle name), Resolved the routed size, and Model and Effort the
// binding agent.spawn launches (BindingError when it has none). Unavailable
// is why agent.spawn cannot launch the terminal harness now; the route then
// has no binding and BindingError says the same. AvailabilityUnknown says
// the harness's availability is not known yet; the binding is still shown.
type dashboardTierRoute struct {
	Token               string             `json:"token"`
	Size                string             `json:"size,omitempty"`
	Trace               string             `json:"trace,omitempty"`
	Hops                []wsconfig.TierHop `json:"hops,omitempty"`
	Harness             string             `json:"harness,omitempty"`
	Provider            string             `json:"provider,omitempty"`
	Resolved            string             `json:"resolved,omitempty"`
	Bundle              string             `json:"bundle,omitempty"`
	Model               string             `json:"model,omitempty"`
	Effort              string             `json:"effort,omitempty"`
	CallerSink          bool               `json:"caller_sink,omitempty"`
	CallerFallthrough   bool               `json:"caller_fallthrough,omitempty"`
	BundleFallback      string             `json:"bundle_fallback,omitempty"`
	BindingError        string             `json:"binding_error,omitempty"`
	Unavailable         string             `json:"unavailable,omitempty"`
	AvailabilityUnknown string             `json:"availability_unknown,omitempty"`
	Error               string             `json:"error,omitempty"`
}

// dashboardTierBare is one bare size of a project: Pointer is its own entry
// ("" when only a "*" entry or nothing re-points it), Effective the pointer
// that applies, and Route where the bare size resolves for the view's caller.
type dashboardTierBare struct {
	Dangling  bool               `json:"dangling,omitempty"`
	Size      string             `json:"size"`
	Pointer   string             `json:"pointer"`
	Effective string             `json:"effective"`
	Route     dashboardTierRoute `json:"route"`
}

type dashboardTierBundle struct {
	Name string `json:"name"`
	wsconfig.TierBundle
	Mode                string                         `json:"mode"`
	LegacyProject       bool                           `json:"legacy_project,omitempty"`
	ShadowsGlobalBundle bool                           `json:"shadows_global_bundle,omitempty"`
	ReadOnly            bool                           `json:"read_only,omitempty"`
	Refs                int                            `json:"refs"`
	References          []wsconfig.TierBundleReference `json:"references"`
	Routes              []dashboardTierRoute           `json:"routes"`
	Inbound             []string                       `json:"inbound"`
	Route               dashboardTierRoute             `json:"route"`
	// Dynamic previews bundle-first routing for an agent launched from this
	// bundle: per size, whether its explicit @caller/@lead targets stay on
	// the bundle (a multi-slot bundle's defined slot, or a single-slot
	// bundle at every size) or fall back to the harness. @lead resolves the
	// same way for a root lead launched from the bundle.
	Dynamic []dashboardTierDynamic `json:"dynamic,omitempty"`
}

// dashboardTierDynamic is one size of a bundle's bundle-first preview:
// Route is @caller.<size> resolved with the bundle as the caller's launch
// bundle, BundleHit whether it stayed on the bundle (else Route is the
// harness fallback and carries BundleFallback).
type dashboardTierDynamic struct {
	Size      string             `json:"size"`
	BundleHit bool               `json:"bundle_hit"`
	Route     dashboardTierRoute `json:"route"`
}

// dashboardTierRoutingView builds the view for draft (nil: the stored value)
// with traces for harness (empty or unknown: claude, else the first known
// harness). Validation matches the dashboard write rule: packaged roles and
// the built-in harnesses; legacy aliases apply at resolution as they do for
// agent.spawn. available is the spawn's harness availability check for an
// interactive view (wsagent Runner.HarnessAvailability: why a harness
// cannot launch now for a caller, "" when it can, known false while that
// would need a probe); it runs once per harness a route ends on, never for
// one no route reaches, with the view's caller harness as the caller (a
// harness that admits only same-harness callers is available in its own
// preview alone), and marks every route ending on an unavailable harness,
// as agent.spawn would refuse it. Nil skips it.
func dashboardTierRoutingView(rsrc fs.FS, opts wsconfig.Options, draft json.RawMessage, harness string, available func(caller, harness string) (string, bool), registries ...map[string]wsagent.BackendRegistration) (dashboardTierView, error) {
	return dashboardTierRoutingScopedView(rsrc, opts, wsconfig.ScopeGlobal, draft, harness, available, registries...)
}

// dashboardTierRoutingScopedView is dashboardTierRoutingView for the graph the
// editor edits in scope (global, or project for the project file opts names).
// A project with no stored value describes the global graph it inherits
// (Inherits); a draft of JSON null previews exactly that, or the empty graph
// in global scope. A project view also carries Bare, the four bare sizes'
// pointers and resolutions.
func dashboardTierRoutingScopedView(rsrc fs.FS, opts wsconfig.Options, scope wsconfig.Scope, draft json.RawMessage, harness string, available func(caller, harness string) (string, bool), registries ...map[string]wsagent.BackendRegistration) (dashboardTierView, error) {
	return dashboardTierRoutingScopedViewForLead(rsrc, opts, scope, draft, harness, "", available, registries...)
}

// dashboardTierRoutingScopedViewForLead also simulates a distinct root harness.
func dashboardTierRoutingScopedViewForLead(rsrc fs.FS, opts wsconfig.Options, scope wsconfig.Scope, draft json.RawMessage, harness, leadHarness string, available func(caller, harness string) (string, bool), registries ...map[string]wsagent.BackendRegistration) (dashboardTierView, error) {
	return dashboardTierRoutingScopedViewIn(rsrc, opts, scope, draft, wsconfig.TierContext{CallerHarness: harness, LeadHarness: leadHarness}, available, registries...)
}

// dashboardTierRoutingScopedViewIn is the view whose traces resolve in sim:
// its caller harness (normalized as above), an optional root harness, and
// optional caller and lead launch bundles that explicit @caller/@lead
// targets try first (wsconfig.TierGraph.ResolveIn). Blank bundles give the
// harness-only traces. With neither a lead harness nor a lead bundle, the
// lead side is the caller side, bundle included, as TierContext defines it.
func dashboardTierRoutingScopedViewIn(rsrc fs.FS, opts wsconfig.Options, scope wsconfig.Scope, draft json.RawMessage, sim wsconfig.TierContext, available func(caller, harness string) (string, bool), registries ...map[string]wsagent.BackendRegistration) (dashboardTierView, error) {
	harness, leadHarness := sim.CallerHarness, sim.LeadHarness
	callerBundle, leadBundle := dashboardTierBundleSlug(sim.CallerBundle), dashboardTierBundleSlug(sim.LeadBundle)
	path, err := dashboardTierRoutingPath(opts, scope)
	if err != nil {
		return dashboardTierView{}, err
	}
	declared, err := wsrsrc.TierRoles(rsrc)
	if err != nil {
		return dashboardTierView{}, err
	}
	roles := tierRolesFromDeclarations(declared)
	descriptions := make(map[string]string, len(declared))
	for _, d := range declared {
		descriptions[d.Role] = d.Description
	}
	// harnesses validates the graph, so stored retired-harness routes keep
	// loading; shown is what the editor offers for new callers, targets, and
	// bundles.
	harnesses := wsagent.TierHarnesses()
	shown := wsagent.TierSelectableHarnesses()
	disabled := wsagent.DisabledHarnessNames(opts)
	disabledSet := make(map[string]bool, len(disabled))
	for _, name := range disabled {
		disabledSet[name] = true
	}
	shown = slices.DeleteFunc(shown, func(name string) bool { return disabledSet[name] })
	if !slices.Contains(shown, harness) {
		harness = ""
		// The first harness is the first built-in registration, which the
		// registration floor keeps first (TestBuiltinBackendRegistrationDefaults).
		if len(shown) > 0 {
			harness = shown[0]
		}
	}
	if leadHarness == "" {
		leadHarness = harness
		if leadBundle == "" {
			leadBundle = callerBundle
		}
	}
	ctx := wsconfig.TierContext{CallerHarness: harness, LeadHarness: leadHarness, CallerBundle: callerBundle, LeadBundle: leadBundle}
	view := dashboardTierView{CallerBundle: callerBundle, LeadBundle: leadBundle, LeadHarness: leadHarness, Scope: scope, Path: path, Harness: harness, Harnesses: shown, DisabledHarnesses: disabled, Sizes: wsconfig.TierSizes, MaxHops: wsconfig.TierRoutingMaxHops, Collisions: []string{}, Nodes: []dashboardTierNode{}, Bundles: []dashboardTierBundle{}}
	policy := wsconfig.LoadHarnessPolicy(opts)
	type availability struct {
		why   string
		known bool
	}
	checked := map[string]availability{}
	check := func(h string) (string, bool) {
		if h == "" {
			return "", true
		}
		if policy.Disabled(h) {
			why := policy.Check(h).Error()
			if view.Unavailable == nil {
				view.Unavailable = map[string]string{}
			}
			view.Unavailable[h] = why
			return why, true
		}
		if available == nil {
			return "", true
		}
		a, ok := checked[h]
		if !ok {
			// view.Harness is passed as caller context into available /
			// admitWorker (wsagent/agent_tools.go), which is currently
			// caller-independent because no production backend sets
			// crossHarnessRefusal; dynamic routes ignore shown[0] availability
			// in the UI regardless.
			a.why, a.known = available(view.Harness, h)
			checked[h] = a
			switch {
			case !a.known:
				if view.AvailabilityUnknown == nil {
					view.AvailabilityUnknown = map[string]string{}
				}
				view.AvailabilityUnknown[h] = fmt.Sprintf("%s availability is not known yet: this daemon has not checked it", h)
			case a.why != "":
				if view.Unavailable == nil {
					view.Unavailable = map[string]string{}
				}
				view.Unavailable[h] = a.why
			}
		}
		return a.why, a.known
	}
	unknown := func(h string) string { return view.AvailabilityUnknown[h] }
	var routing wsconfig.TierRouting
	var parseErr error
	project, projectErr := wsconfig.LoadTierRoutingStored(opts, wsconfig.ScopeProject)
	global, globalErr := wsconfig.LoadTierRoutingStored(opts, wsconfig.ScopeGlobal)
	view.Badges = global.Badges
	view.TierBadges = global.TierBadges
	view.ProjectOverride = project.Stored
	view.BundlesReadOnly = scope == wsconfig.ScopeProject
	view.GlobalBundles = []dashboardTierBundle{}
	null := draft != nil && string(bytes.TrimSpace(draft)) == "null"
	switch {
	case draft == nil:
		stored := global
		parseErr = globalErr
		if scope == wsconfig.ScopeProject {
			stored, parseErr = project, projectErr
		}
		routing, view.Revision = stored.Routing, stored.Revision
		if stored.Stored {
			copied := routing
			view.Stored = &copied
		}
	case null:
		// The scope's value cleared: the global graph (project) or none.
	default:
		// A global value may not carry "bare"; a project one may.
		if routing, parseErr = wsconfig.ParseTierRouting(draft); parseErr == nil {
			parseErr = wsconfig.ValidateTierRoutingScope(routing, scope)
		}
	}
	if scope == wsconfig.ScopeProject && parseErr == nil && ((draft == nil && view.Stored == nil) || null) {
		// No project value: agent.spawn routes by the global graph.
		view.Inherits = true
		routing, parseErr = global.Routing, globalErr
	}
	if parseErr != nil {
		view.Error = parseErr.Error()
		routing = wsconfig.TierRouting{}
	}
	view.Routing = routing
	aliases, _ := wsconfig.LoadTierAliases(opts)
	graph := wsconfig.NewTierGraph(roles, routing, aliases, harnesses)
	globalGraph := graph
	if scope == wsconfig.ScopeProject && !view.Inherits {
		globalGraph = wsconfig.NewTierGraph(roles, global.Routing, aliases, harnesses)
		if globalErr == nil {
			globalErr = globalGraph.Err()
		}
		if globalErr != nil {
			view.GlobalError = globalErr.Error()
		}
		graph = wsconfig.NewProjectTierGraph(roles, routing, global.Routing, aliases, harnesses, globalErr)
	}
	if view.Error == "" && graph.Err() != nil {
		view.Error = graph.Err().Error()
	}
	// A draft preview carries the save's authoring rule: a newly authored
	// per-size selector on a single-slot role is an error here too, while
	// an unchanged selector against the stored prior (for a first Project
	// edit, the inherited Global value) is retained. Stored values (no
	// draft) are never re-judged, so legacy selectors keep rendering.
	if draft != nil && !null && parseErr == nil && view.Error == "" {
		prior := global.Routing
		if scope == wsconfig.ScopeProject && project.Stored {
			prior = project.Routing
		}
		if err := wsconfig.ValidateSingleSlotPointers(routing, prior); err != nil {
			view.Error = err.Error()
		}
	}
	if c := graph.Collisions(); c != nil {
		view.Collisions = c
	}
	defaults := map[string]map[string]string{}
	for _, role := range roles {
		if role.Parent != "" {
			defaults[role.Name] = map[string]string{"*": role.Parent}
		}
	}
	bundles := graph.Bundles()
	nodes := graph.Nodes()
	knownNodes := map[string]bool{}
	for _, info := range nodes {
		knownNodes[info.Name] = true
	}
	// A legacy bundle may share a built-in group or role name (wsconfig
	// tierGroupsAfterBundles and tierRolesAfterBundles), so node and bundle inbound references are kept
	// apart: a packaged parent edge reaches the group, a stored pointer the
	// bundle.
	inbound, bundleInbound := map[string][]string{}, map[string][]string{}
	index := map[string]int{}
	for i, info := range nodes {
		index[info.Name] = i
		node := dashboardTierNode{Description: descriptions[info.Name], Name: info.Name, Kind: info.Kind, Size: info.Size, Pointers: info.Pointers, Defaults: defaults[info.Name], Overrides: routing.Nodes[info.Name], Edges: []dashboardTierEdge{}, Inbound: []string{}, Routes: []dashboardTierRoute{}}
		if info.Kind == wsconfig.TierNodeRole {
			node.NominalTier = wsconfig.SingleSlotNominalTier(info.Name)
			node.SingleSlot = node.NominalTier != ""
			// Effective modes come from the graph (declared modes cloned and
			// defaulted there); groups and user nodes carry none.
			node.Modes = info.Modes
		}
		// Only a stored project node drops a same-named global bundle
		// (wsconfig.NewProjectTierGraph); a built-in group beside a legacy
		// global bundle of its name shadows nothing.
		_, node.ShadowsGlobalBundle = global.Routing.Bundles[info.Name]
		_, storedNode := routing.Nodes[info.Name]
		node.ShadowsGlobalBundle = node.ShadowsGlobalBundle && storedNode && scope == wsconfig.ScopeProject && !view.Inherits
		if node.Pointers == nil {
			node.Pointers = map[string]string{}
		}
		if node.Defaults == nil {
			node.Defaults = map[string]string{}
		}
		for _, selector := range append([]string{"*"}, wsconfig.TierSizes...) {
			target, ok := node.Pointers[selector]
			if !ok {
				if selector == "*" {
					node.Edges = append(node.Edges, dashboardTierEdge{Selector: "*", Kind: "caller", To: harness, Size: "*"})
				}
				continue
			}
			edge := dashboardTierEdge{Selector: selector, Target: target}
			edge.Kind, edge.To, edge.Size = tierTargetShape(target)
			// A dynamic edge names its side's harness, or the side's launch
			// bundle when bundle-first routing keeps every size it carries
			// on that bundle.
			if edge.Kind == "@caller" {
				edge.To = harness
				if dashboardTierBundleKeeps(bundles, callerBundle, edge.Size) {
					edge.To = callerBundle
				}
			}
			if edge.Kind == "@lead" {
				edge.To = leadHarness
				if dashboardTierBundleKeeps(bundles, leadBundle, edge.Size) {
					edge.To = leadBundle
				}
			}
			// The graph's own target selection classifies the edge: a packaged
			// parent edge stays on its group node even beside a same-named
			// legacy bundle, and a stored pointer keeps bundle precedence.
			bundle := graph.PointerSelectsBundle(info.Name, selector)
			if (edge.Kind == "node" || edge.Kind == "bundle") && bundle {
				edge.Kind = "bundle"
			}
			edge.Dangling = scope == wsconfig.ScopeProject && !view.Inherits && globalErr == nil &&
				(edge.Kind == "node" || edge.Kind == "bundle") && (!knownNodes[edge.To] || wsconfig.MissingGuardedTierTarget(edge.To, routing)) && !bundle
			if edge.Kind == "node" {
				inbound[edge.To] = append(inbound[edge.To], info.Name+" "+selector)
			} else if edge.Kind == "bundle" {
				bundleInbound[edge.To] = append(bundleInbound[edge.To], info.Name+" "+selector)
			}
			node.Edges = append(node.Edges, edge)
		}
		view.Nodes = append(view.Nodes, node)
	}
	resolver := wsagent.NewTierBindingResolver(opts, registries...)
	depths := map[int]int{}
	for i := range view.Nodes {
		if refs := inbound[view.Nodes[i].Name]; refs != nil {
			view.Nodes[i].Inbound = refs
		}
		view.Nodes[i].Depth = tierNodeDepth(view.Nodes, index, i, map[int]bool{}, depths)
		if node := &view.Nodes[i]; node.SingleSlot {
			size := node.NominalTier
			if _, suffix, ok := strings.Cut(size, "."); ok {
				size = suffix
			}
			if parseErr != nil {
				// The value did not parse, so routing above is the zero
				// graph kept for legacy rendering. Do not resolve or look
				// up a binding from it: single_route carries the parse
				// error instead of a misleading default model.
				route := dashboardTierRoute{Token: node.Name + ":" + size, Size: size, Error: parseErr.Error()}
				node.SingleRoute = &route
			} else {
				var res wsconfig.TierResolution
				var err error
				if node.Name == wsconfig.DecisionTierRole {
					res, err = graph.ResolveDecisionIn(ctx)
				} else {
					res, err = graph.ResolveNodeIn(node.Name, size, ctx)
				}
				route := dashboardTierRouteOf(res, err, resolver, node.Name+":"+size, size, check, unknown)
				node.SingleRoute = &route
			}
		}
		for _, size := range wsconfig.TierSizes {
			// A node card resolves the node itself: the token name:size would
			// select a legacy bundle that shares a group's name.
			res, err := graph.ResolveNodeIn(view.Nodes[i].Name, size, ctx)
			view.Nodes[i].Routes = append(view.Nodes[i].Routes, dashboardTierRouteOf(res, err, resolver, view.Nodes[i].Name+":"+size, size, check, unknown))
		}
	}
	makeBundle := func(g *wsconfig.TierGraph, name string, bundle wsconfig.TierBundle, legacyProject bool) dashboardTierBundle {
		b := dashboardTierBundle{Name: name, TierBundle: bundle, Mode: "legacy", LegacyProject: legacyProject,
			ReadOnly: view.BundlesReadOnly, Inbound: []string{}, References: []wsconfig.TierBundleReference{}}
		if bundle.Slots != nil {
			b.Mode = "multi"
		} else {
			b.Route = dashboardTierResolve(g, resolver, name, "", ctx, check, unknown)
		}
		for _, size := range wsconfig.TierSizes {
			b.Routes = append(b.Routes, dashboardTierResolve(g, resolver, name+":"+size, size, ctx, check, unknown))
			b.Dynamic = append(b.Dynamic, dashboardTierDynamicOf(g, resolver, name, size, harness, check, unknown))
		}
		return b
	}
	globalValue, projectValue := global.Routing, project.Routing
	if scope == wsconfig.ScopeGlobal {
		globalValue = routing
	}
	if scope == wsconfig.ScopeProject && !view.Inherits {
		projectValue = routing
	}
	globalBundlesByName := make(map[string]dashboardTierBundle, len(globalValue.Bundles))
	for _, name := range sortedKeys(globalValue.Bundles) {
		b := makeBundle(globalGraph, name, globalValue.Bundles[name], false)
		b.References = append(b.References, globalValue.BundleReferences(wsconfig.ScopeGlobal, name)...)
		if !projectValue.ShadowsBundle(name) {
			b.References = append(b.References, projectValue.BundleReferences(wsconfig.ScopeProject, name)...)
		}
		b.Refs = len(b.References)
		for _, ref := range b.References {
			source := ref.Node
			if source == "" {
				source = "bare"
			}
			b.Inbound = append(b.Inbound, source+" "+ref.Selector)
		}
		view.GlobalBundles = append(view.GlobalBundles, b)
		globalBundlesByName[name] = b
	}
	for _, name := range sortedKeys(bundles) {
		_, legacyProject := projectValue.Bundles[name]
		if scope != wsconfig.ScopeProject || view.Inherits || !legacyProject {
			if b, ok := globalBundlesByName[name]; ok {
				view.Bundles = append(view.Bundles, b)
			}
			continue
		}
		b := makeBundle(graph, name, bundles[name], true)
		_, b.ShadowsGlobalBundle = globalValue.Bundles[name]
		b.References = append(b.References, projectValue.BundleReferences(wsconfig.ScopeProject, name)...)
		b.Refs = len(b.References)
		if refs := bundleInbound[name]; refs != nil {
			b.Inbound = refs
		}
		view.Bundles = append(view.Bundles, b)
	}
	if scope == wsconfig.ScopeProject {
		for _, size := range wsconfig.TierSizes {
			row := dashboardTierBare{Size: size, Pointer: routing.Bare[size]}
			if row.Effective = row.Pointer; row.Effective == "" {
				row.Effective = routing.Bare["*"]
			}
			if row.Effective != "" && globalErr == nil {
				kind, name, _ := tierTargetShape(row.Effective)
				_, bundle := bundles[name]
				row.Dangling = (kind == "node" || kind == "bundle") && !bundle && (!knownNodes[name] || wsconfig.MissingGuardedTierTarget(name, routing))
			}
			row.Route = dashboardTierResolve(graph, resolver, size, size, ctx, check, unknown)
			view.Bare = append(view.Bare, row)
		}
	}
	return view, nil
}

// tierTargetShape classifies a pointer target the way wsconfig parses it:
// <node>:<size|*>, <harness>.<size|*>, or a bundle name.
func tierTargetShape(target string) (kind, to, size string) {
	if len(target) > 0 && target[0] == '@' {
		name, size, _ := strings.Cut(target, ".")
		return name, name, size
	}
	for i := 0; i < len(target); i++ {
		switch target[i] {
		case ':':
			return "node", target[:i], target[i+1:]
		case '.':
			return "harness", target[:i], target[i+1:]
		}
	}
	return "bundle", target, ""
}

// tierNodeDepth is the longest edge path from node i to a terminal, capped
// one past the hop limit. A cycle (an invalid draft) stops at the repeated
// node. depths memoizes each node, so the walk is linear in the edges even
// for a densely cross-pointing draft; in a cyclic draft the memo may record
// a depth cut at whichever node closed the cycle first, which only affects
// the column an invalid draft would be drawn in.
func tierNodeDepth(nodes []dashboardTierNode, index map[string]int, i int, seen map[int]bool, depths map[int]int) int {
	if d, ok := depths[i]; ok {
		return d
	}
	if seen[i] {
		return 0
	}
	seen[i] = true
	defer delete(seen, i)
	depth := 1
	for _, edge := range nodes[i].Edges {
		if edge.Kind != "node" {
			continue
		}
		if j, ok := index[edge.To]; ok {
			if d := tierNodeDepth(nodes, index, j, seen, depths) + 1; d > depth {
				depth = d
			}
		}
	}
	if limit := wsconfig.TierRoutingMaxHops + 1; depth > limit {
		depth = limit
	}
	depths[i] = depth
	return depth
}

// dashboardTierResolve resolves token as agent.spawn does for a caller in
// ctx, with the binding it would launch: none when check reports that
// the terminal harness cannot launch now, which agent.spawn checks before
// the harness's tier slot. A harness check cannot answer yet keeps its
// binding and carries unknown's note.
func dashboardTierResolve(graph *wsconfig.TierGraph, resolver *wsagent.TierBindingResolver, token, size string, ctx wsconfig.TierContext, check func(string) (string, bool), unknown func(string) string) dashboardTierRoute {
	res, err := graph.ResolveIn(token, ctx)
	return dashboardTierRouteOf(res, err, resolver, token, size, check, unknown)
}

// dashboardTierDynamicOf is bundle's bundle-first preview at size: an
// explicit @caller.<size> terminal for a caller on harness launched from
// bundle. The resolver accepts only the direct @lead.<size> token, which
// with no lead context resolves the caller side, so the route is relabelled
// as the @caller terminal it is; @lead with the bundle as the root lead's
// launch bundle resolves identically.
func dashboardTierDynamicOf(graph *wsconfig.TierGraph, resolver *wsagent.TierBindingResolver, bundle, size, harness string, check func(string) (string, bool), unknown func(string) string) dashboardTierDynamic {
	token := "@caller." + size
	res, err := graph.ResolveIn("@lead."+size, wsconfig.TierContext{CallerHarness: harness, CallerBundle: bundle})
	res.Token = token
	if len(res.Hops) > 0 {
		res.Hops[0].From, res.Hops[0].Via = token, "@caller"
	}
	route := dashboardTierRouteOf(res, err, resolver, token, size, check, unknown)
	return dashboardTierDynamic{Size: size, BundleHit: err == nil && res.Bundle != "", Route: route}
}

// dashboardTierBundleSlug normalizes a simulated launch bundle the way
// bundle-first resolution looks it up.
func dashboardTierBundleSlug(bundle string) string {
	return strings.ToLower(strings.TrimSpace(bundle))
}

// dashboardTierBundleKeeps reports whether bundle-first routing keeps every
// size a dynamic target of size carries on bundle: a single-slot bundle at
// any size, a multi-slot bundle when its slot for size (each slot for "*")
// is defined. A blank or undefined bundle keeps none.
func dashboardTierBundleKeeps(bundles map[string]wsconfig.TierBundle, bundle, size string) bool {
	def, ok := bundles[bundle]
	if bundle == "" || !ok {
		return false
	}
	if def.Slots == nil {
		return true
	}
	sizes := []string{size}
	if size == "*" {
		sizes = wsconfig.TierSizes
	}
	for _, s := range sizes {
		if _, defined := def.Slots[s]; !defined {
			return false
		}
	}
	return true
}

// dashboardTierRouteOf is dashboardTierResolve's route for a resolution
// already made (Resolve, or ResolveNode for a node card).
func dashboardTierRouteOf(res wsconfig.TierResolution, err error, resolver *wsagent.TierBindingResolver, token, size string, check func(string) (string, bool), unknown func(string) string) dashboardTierRoute {
	route := dashboardTierRoute{Token: token, Size: size}
	if err != nil {
		route.Error = err.Error()
		return route
	}
	route.Trace, route.Hops, route.Harness, route.Resolved, route.Bundle = res.Trace(), res.Hops, wsagent.TierRuntimeHarness(res.Harness), res.Size, res.Bundle
	route.CallerFallthrough, route.CallerSink, route.BundleFallback = res.CallerFallthrough, res.CallerSink, res.BundleFallback
	why, known := check(route.Harness)
	if why != "" {
		route.Unavailable, route.BindingError = why, why
		return route
	}
	if !known {
		route.AvailabilityUnknown = unknown(route.Harness)
	}
	binding, err := resolver.Routed(res)
	if err != nil {
		route.BindingError = err.Error()
	} else if why := resolver.ProviderGap(route.Harness, binding.Provider); why != "" {
		route.Unavailable, route.BindingError = why, why
	} else {
		route.Provider, route.Model, route.Effort = binding.Provider, binding.Model, binding.Effort
	}
	return route
}
