package mcp

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wspackage"
)

func dashboardTierFixture(t *testing.T) (fs.FS, wsconfig.Options) {
	t.Helper()
	t.Setenv(wspackage.EnvDevCheckout, "")
	pkg, err := wspackage.Open("ws")
	if err != nil {
		t.Fatal(err)
	}
	rsrc, err := fs.Sub(pkg, "rsrc")
	if err != nil {
		t.Fatal(err)
	}
	return rsrc, wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
}

func tierViewNode(t *testing.T, view dashboardTierView, name string) dashboardTierNode {
	t.Helper()
	for _, n := range view.Nodes {
		if n.Name == name {
			return n
		}
	}
	t.Fatalf("no node %q in view", name)
	return dashboardTierNode{}
}

func tierViewRoute(t *testing.T, node dashboardTierNode, size string) dashboardTierRoute {
	t.Helper()
	for _, r := range node.Routes {
		if r.Size == size {
			return r
		}
	}
	t.Fatalf("node %s has no %s route", node.Name, size)
	return dashboardTierRoute{}
}

// The editor's graph is the daemon's: with no user config, a group has no
// pointer of its own and its only edge is the implicit fallthrough to the
// caller's harness, which the traces name for the requested caller.
func TestDashboardTierRoutingViewDefaultChainAndCallerFallthrough(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	view, err := dashboardTierRoutingView(rsrc, opts, nil, "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	if view.Error != "" || view.Harness != "codex" || view.MaxHops != wsconfig.TierRoutingMaxHops || !slices.Contains(view.Harnesses, "claude") {
		t.Fatalf("view header: harness %q, error %q, hops %d, harnesses %v", view.Harness, view.Error, view.MaxHops, view.Harnesses)
	}
	group := tierViewNode(t, view, "implement")
	if group.Kind != wsconfig.TierNodeGroup || group.Depth != 1 || len(group.Edges) != 1 {
		t.Fatalf("implement: %+v", group)
	}
	if e := group.Edges[0]; e.Kind != "caller" || e.To != "codex" || e.Selector != "*" || e.Target != "" {
		t.Fatalf("implement edge = %+v, want the implicit caller fallthrough", e)
	}
	r := tierViewRoute(t, group, "large")
	if !r.CallerFallthrough || r.Harness != "codex" || r.Resolved != "large" || r.Trace != "implement:large -> large -> codex.large" {
		t.Fatalf("implement:large = %+v", r)
	}
	if r.Hops[0].Via != "fallthrough" || r.Hops[1].Via != "caller" {
		t.Fatalf("hops = %+v", r.Hops)
	}
	role := tierViewNode(t, view, "ticket-worker")
	if role.Kind != wsconfig.TierNodeRole || role.Depth != 2 || role.Defaults["*"] != "implement:*" || role.Overrides != nil {
		t.Fatalf("ticket-worker: %+v", role)
	}
	if e := role.Edges[0]; e.Kind != "node" || e.To != "implement" || e.Size != "*" {
		t.Fatalf("ticket-worker edge = %+v", e)
	}
	if !slices.Contains(group.Inbound, "ticket-worker *") {
		t.Fatalf("implement inbound = %v", group.Inbound)
	}
	if r := tierViewRoute(t, role, "medium"); r.Trace != "ticket-worker:medium -> implement:medium -> medium -> codex.medium" {
		t.Fatalf("ticket-worker:medium = %+v", r)
	}

	triage := tierViewNode(t, view, "triage")
	if triage.Kind != wsconfig.TierNodeGroup || triage.Depth != 1 || !slices.Contains(triage.Inbound, "ticket-selector *") {
		t.Fatalf("triage: %+v", triage)
	}
	selector := tierViewNode(t, view, "ticket-selector")
	if e := selector.Edges[0]; e.Kind != "node" || e.To != "triage" || selector.Defaults["*"] != "triage:*" {
		t.Fatalf("ticket-selector parent: %+v", selector)
	}
	if r := tierViewRoute(t, selector, "small"); r.Trace != "ticket-selector:small -> triage:small -> small -> codex.small" || !r.CallerFallthrough {
		t.Fatalf("ticket-selector:small = %+v", r)
	}

	ops := tierViewNode(t, view, "ops")
	if ops.Kind != wsconfig.TierNodeGroup || ops.Depth != 1 || !slices.Equal(ops.Inbound, []string{"ops-runner *"}) {
		t.Fatalf("ops: %+v", ops)
	}
	runner := tierViewNode(t, view, "ops-runner")
	if runner.Defaults["*"] != "ops:*" || runner.Depth != 2 {
		t.Fatalf("ops-runner: %+v", runner)
	}
	if r := tierViewRoute(t, runner, "small"); r.Trace != "ops-runner:small -> ops:small -> small -> codex.small" || !r.CallerFallthrough {
		t.Fatalf("ops-runner:small = %+v", r)
	}

	// Unknown caller harness: the view picks claude and says so.
	if view, _ := dashboardTierRoutingView(rsrc, opts, nil, "nosuch", nil); view.Harness != "claude" {
		t.Fatalf("fallback caller = %q", view.Harness)
	}
}

// A draft is described before anything is saved: user nodes, bundles,
// pinned sizes, exceptions, and their inbound references, from the same
// validation and resolver a save and agent.spawn use.
func TestDashboardTierRoutingViewDraftReferencesAndPins(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	draft := json.RawMessage(`{"nodes":{"review":{"*":"codex.*","small":"claude.small"},"deep-review":{"*":"deep-design"},"ticket-reviewer-design":{"*":"deep-review:*"},"lead-explore":{}},"bundles":{"deep-design":{"harness":"claude","model":"opus-4-6","effort":"high"}}}`)
	view, err := dashboardTierRoutingView(rsrc, opts, draft, "claude", nil)
	if err != nil {
		t.Fatal(err)
	}
	if view.Error != "" {
		t.Fatalf("draft error: %s", view.Error)
	}
	if view.Revision != "" {
		t.Fatalf("a draft preview names no stored revision, got %q", view.Revision)
	}
	review := tierViewNode(t, view, "review")
	if review.Overrides["small"] != "claude.small" || review.Pointers["*"] != "codex.*" {
		t.Fatalf("review: %+v", review)
	}
	if r := tierViewRoute(t, review, "small"); r.Trace != "review:small -> claude.small" || r.CallerFallthrough {
		t.Fatalf("review:small exception = %+v", r)
	}
	if r := tierViewRoute(t, review, "large"); r.Trace != "review:large -> codex.large" {
		t.Fatalf("review:large = %+v", r)
	}
	design := tierViewNode(t, view, "ticket-reviewer-design")
	if design.Depth != 2 {
		t.Fatalf("ticket-reviewer-design depth = %d", design.Depth)
	}
	if r := tierViewRoute(t, design, "large"); r.Trace != "ticket-reviewer-design:large -> deep-review:large -> deep-design" || r.Model != "opus-4-6" || r.Effort != "high" {
		t.Fatalf("ticket-reviewer-design:large = %+v", r)
	}
	if b := view.Bundles; len(b) != 1 || b[0].Name != "deep-design" || !slices.Equal(b[0].Inbound, []string{"deep-review *"}) {
		t.Fatalf("bundles = %+v", b)
	}
	if n := tierViewNode(t, view, "deep-review"); n.Kind != wsconfig.TierNodeUser || !slices.Equal(n.Inbound, []string{"ticket-reviewer-design *"}) {
		t.Fatalf("deep-review = %+v", n)
	}
	user := tierViewNode(t, view, "lead-explore")
	if user.Overrides == nil || len(user.Edges) != 1 || user.Edges[0].Kind != "caller" || !tierViewRoute(t, user, "small").CallerFallthrough {
		t.Fatalf("empty user node = %+v", user)
	}
}

// A cycle or a ninth hop comes back as the draft's error, the text a save
// would be refused with, and the stored value is untouched.
func TestDashboardTierRoutingViewRefusesCyclesAndTheHopLimit(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	cycle := json.RawMessage(`{"nodes":{"a":{"*":"b:*"},"b":{"small":"a:large"}}}`)
	view, err := dashboardTierRoutingView(rsrc, opts, cycle, "claude", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(view.Error, "pointer cycle") || tierViewRoute(t, tierViewNode(t, view, "a"), "small").Error == "" {
		t.Fatalf("cycle: error %q", view.Error)
	}
	nodes := map[string]map[string]string{}
	for i := 1; i <= 8; i++ {
		nodes["n"+string(rune('0'+i))] = map[string]string{"*": "n" + string(rune('0'+i+1)) + ":*"}
	}
	nodes["n9"] = map[string]string{}
	raw, _ := json.Marshal(map[string]any{"nodes": nodes})
	view, err = dashboardTierRoutingView(rsrc, opts, raw, "claude", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(view.Error, "more than 8 hops") {
		t.Fatalf("hop limit: error %q", view.Error)
	}
	if stored, err := wsconfig.LoadTierRouting(opts); err != nil || stored.Nodes != nil {
		t.Fatalf("a preview wrote: %+v %v", stored, err)
	}
	// A dense draft where every node points at every other on each selector
	// is refused promptly; the depth walk stays bounded.
	dense := map[string]map[string]string{}
	for i := 0; i < 16; i++ {
		pointers := map[string]string{}
		for s, size := range append([]string{"*"}, wsconfig.TierSizes...) {
			pointers[size] = fmt.Sprintf("d%d", (i+s+1)%16)
		}
		dense[fmt.Sprintf("d%d", i)] = pointers
	}
	raw, _ = json.Marshal(map[string]any{"nodes": dense})
	start := time.Now()
	view, err = dashboardTierRoutingView(rsrc, opts, raw, "claude", nil)
	if err != nil || view.Error == "" {
		t.Fatalf("dense cyclic draft: %v %q", err, view.Error)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("dense draft took %v", elapsed)
	}
	for _, node := range view.Nodes {
		if node.Depth > wsconfig.TierRoutingMaxHops+1 {
			t.Fatalf("depth %d past the cap", node.Depth)
		}
	}
	if view, _ := dashboardTierRoutingView(rsrc, opts, json.RawMessage(`{"nodes":{"Bad Name":{}}}`), "claude", nil); view.Error == "" {
		t.Fatal("unparsable draft accepted")
	}
}

// The stored view names the revision of the value it read, the token a save
// carries back; it moves when the stored graph changes and returns when the
// graph is removed.
func TestDashboardTierRoutingViewNamesTheStoredRevision(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	revision := func() string {
		t.Helper()
		view, err := dashboardTierRoutingView(rsrc, opts, nil, "claude", nil)
		if err != nil {
			t.Fatal(err)
		}
		_, stored, err := wsconfig.LoadTierRoutingRevision(opts)
		if err != nil || view.Revision == "" || view.Revision != stored {
			t.Fatalf("view revision %q, stored %q (%v)", view.Revision, stored, err)
		}
		return view.Revision
	}
	empty := revision()
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(`{"nodes":{"review":{"*":"codex.*"}}}`), wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	saved := revision()
	if saved == empty {
		t.Fatal("the revision did not move with the stored graph")
	}
	if err := resolver.UnsetStructured(wsconfig.ItemAgentTierRouting, wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	if again := revision(); again != empty {
		t.Fatalf("revision after removal = %q, want %q", again, empty)
	}
}

// A project-scope routing replaces the global graph where agent.spawn runs, so
// the view flags it; the editor keeps showing, and saving against, the global
// value and its revision, and a global-only store never raises the flag.
func TestDashboardTierRoutingViewFlagsProjectOverride(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(`{"nodes":{"review":{"*":"codex.*"}}}`), wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	view, err := dashboardTierRoutingView(rsrc, opts, nil, "claude", nil)
	if err != nil || view.ProjectOverride {
		t.Fatalf("global-only view: override=%v err=%v", view.ProjectOverride, err)
	}
	globalRevision := view.Revision

	if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(`{"nodes":{"review":{"*":"claude.*"}}}`), wsconfig.ScopeProject); err != nil {
		t.Fatal(err)
	}
	view, err = dashboardTierRoutingView(rsrc, opts, nil, "claude", nil)
	if err != nil || !view.ProjectOverride {
		t.Fatalf("project value not flagged: override=%v err=%v", view.ProjectOverride, err)
	}
	if got := view.Routing.Nodes["review"]["*"]; got != "codex.*" || view.Revision != globalRevision {
		t.Fatalf("editor left the global value: pointer %q revision %q (was %q)", got, view.Revision, globalRevision)
	}

	if err := resolver.UnsetStructured(wsconfig.ItemAgentTierRouting, wsconfig.ScopeProject); err != nil {
		t.Fatal(err)
	}
	if view, err = dashboardTierRoutingView(rsrc, opts, nil, "claude", nil); err != nil || view.ProjectOverride {
		t.Fatalf("flag survived the project reset: override=%v err=%v", view.ProjectOverride, err)
	}
}

// The same supported ACP route is available from both Claude and AgY
// previews; availability still reflects installed backends without probing.
func TestDashboardTierRoutingViewAgyRouteAllowsEveryCaller(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	regs := wsagent.BuiltinBackendRegistrations()
	agy := regs[wsagent.BackendAgy]
	// A transport-only backend: no agy install is looked up or run.
	agy.Backend = &lifecycleBackend{}
	regs[wsagent.BackendAgy] = agy
	runner := wsagent.NewRunner(wsagent.Options{Backends: regs})
	const reason = ""
	if got := runner.SpawnableHarness(wsagent.BackendClaude, wsagent.BackendAgy); got != reason {
		t.Fatalf("agy reason for a Claude caller = %q", got)
	}
	draft := json.RawMessage(`{"nodes":{"review":{"*":"agy.*"}}}`)
	view, err := dashboardTierRoutingView(rsrc, opts, draft, "claude", runner.HarnessAvailability)
	if err != nil {
		t.Fatal(err)
	}
	if view.Error != "" {
		t.Fatalf("draft error: %s", view.Error)
	}
	r := tierViewRoute(t, tierViewNode(t, view, "review"), "large")
	if r.Trace != "review:large -> agy.large" || r.Unavailable != reason || r.BindingError != reason || r.Model == "" {
		t.Fatalf("review:large in a Claude preview = %+v", r)
	}
	if view.Unavailable["agy"] != reason {
		t.Fatalf("unavailable = %v", view.Unavailable)
	}
	view, err = dashboardTierRoutingView(rsrc, opts, draft, "agy", runner.HarnessAvailability)
	if err != nil {
		t.Fatal(err)
	}
	r = tierViewRoute(t, tierViewNode(t, view, "review"), "large")
	if r.Trace != "review:large -> agy.large" || r.Unavailable != "" || r.BindingError != "" || r.Model == "" {
		t.Fatalf("review:large in an agy preview = %+v", r)
	}
	if view.Unavailable["agy"] != "" {
		t.Fatalf("an agy preview lists agy unavailable: %v", view.Unavailable)
	}
	if r := tierViewRoute(t, tierViewNode(t, view, "implement"), "large"); !r.CallerFallthrough || r.Unavailable != "" || r.Model == "" {
		t.Fatalf("implement:large on an agy caller = %+v", r)
	}
}

// The view applies agent.spawn's harness availability check at each
// terminal: a route ending on a harness the runner cannot launch now (an
// explicit pointer, a bundle, or the caller fallthrough) has no binding and
// names why, as the spawn would refuse it, and the view lists the harness.
// Only harnesses some route ends on are checked, and a harness whose check
// cannot answer without a probe is reported unknown, never waited for.
func TestDashboardTierRoutingViewReportsHarnessAvailability(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	calls := map[string]int{}
	var callers []string
	available := func(caller, harness string) (string, bool) {
		calls[harness]++
		callers = append(callers, caller)
		switch harness {
		case "codex", "agy":
			return fmt.Sprintf("harness %q is not installed", harness), true
		case "werk":
			return "", false
		}
		return "", true
	}
	draft := json.RawMessage(`{"nodes":{"review":{"*":"codex.*"},"ticket-selector":{"*":"fast"}},"bundles":{"fast":{"harness":"agy","model":"gemini-flash","effort":"low"}}}`)
	view, err := dashboardTierRoutingView(rsrc, opts, draft, "claude", available)
	if err != nil {
		t.Fatal(err)
	}
	if view.Error != "" {
		t.Fatalf("draft error: %s", view.Error)
	}
	if view.Unavailable["codex"] != `harness "codex" is not installed` || view.Unavailable["agy"] == "" || view.Unavailable["claude"] != "" {
		t.Fatalf("unavailable = %v", view.Unavailable)
	}
	if want := map[string]int{"claude": 1, "codex": 1, "agy": 1}; !maps.Equal(calls, want) {
		t.Fatalf("checks = %v, want each harness a route ends on once (%v)", calls, want)
	}
	for _, caller := range callers {
		if caller != "claude" {
			t.Fatalf("checks ran for callers %v, want the view's caller harness", callers)
		}
	}
	r := tierViewRoute(t, tierViewNode(t, view, "review"), "large")
	if r.Trace != "review:large -> codex.large" || r.Unavailable != `harness "codex" is not installed` || r.BindingError != r.Unavailable || r.Model != "" {
		t.Fatalf("review:large = %+v", r)
	}
	if r := tierViewRoute(t, tierViewNode(t, view, "ticket-selector"), "small"); r.Bundle != "fast" || r.Unavailable == "" || r.Model != "" {
		t.Fatalf("ticket-selector:small = %+v", r)
	}
	if b := view.Bundles[0]; b.Name != "fast" || b.Route.Unavailable == "" {
		t.Fatalf("bundle route = %+v", b.Route)
	}
	if r := tierViewRoute(t, tierViewNode(t, view, "implement"), "large"); r.Unavailable != "" || r.BindingError != "" || r.Model == "" {
		t.Fatalf("implement:large on an available caller = %+v", r)
	}
	// The caller fallthrough is checked the same way.
	view, err = dashboardTierRoutingView(rsrc, opts, nil, "codex", available)
	if err != nil {
		t.Fatal(err)
	}
	if r := tierViewRoute(t, tierViewNode(t, view, "implement"), "large"); !r.CallerFallthrough || r.Unavailable != `harness "codex" is not installed` || r.Model != "" {
		t.Fatalf("implement:large on an unavailable caller = %+v", r)
	}
	// A harness whose check would need a probe is unknown: the route keeps
	// its binding answer and says so; nothing is refused.
	view, err = dashboardTierRoutingView(rsrc, opts, json.RawMessage(`{"nodes":{"review":{"*":"pi.*"}}}`), "claude", available)
	if err != nil {
		t.Fatal(err)
	}
	r = tierViewRoute(t, tierViewNode(t, view, "review"), "large")
	if r.Harness != "werk" || r.AvailabilityUnknown == "" || r.Unavailable != "" || view.AvailabilityUnknown["werk"] != r.AvailabilityUnknown || view.Unavailable["werk"] != "" {
		t.Fatalf("review:large on an unknown werk = %+v (view unknown %v, unavailable %v)", r, view.AvailabilityUnknown, view.Unavailable)
	}
	// Without a check, nothing is marked.
	view, err = dashboardTierRoutingView(rsrc, opts, draft, "claude", nil)
	if err != nil {
		t.Fatal(err)
	}
	if view.Unavailable != nil || tierViewRoute(t, tierViewNode(t, view, "review"), "large").Unavailable != "" {
		t.Fatalf("no check marked %v", view.Unavailable)
	}
}

func TestDashboardTierRoutingViewWerkTargetsAndBundleProvider(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	draft := json.RawMessage(`{
		"nodes": {"review": {"*": "werk.*"}, "implement": {"*": "fast-werk"}},
		"bundles": {"fast-werk": {"harness": "werk", "provider": "openai", "model": "gpt-5.4", "effort": "high"}}
	}`)
	view, err := dashboardTierRoutingView(rsrc, opts, draft, "claude", nil)
	if err != nil {
		t.Fatal(err)
	}
	if view.Error != "" {
		t.Fatalf("werk draft error = %q", view.Error)
	}
	r := tierViewRoute(t, tierViewNode(t, view, "implement"), "medium")
	if r.Harness != "werk" || r.Provider != "openai" || r.Model != "gpt-5.4" || r.Effort != "high" || r.Bundle != "fast-werk" {
		t.Fatalf("implement:medium = %+v", r)
	}
	if len(view.Bundles) != 1 || view.Bundles[0].Route.Provider != "openai" || view.Bundles[0].Route.Model != "gpt-5.4" {
		t.Fatalf("bundles = %+v", view.Bundles)
	}
	rev := tierViewRoute(t, tierViewNode(t, view, "review"), "large")
	if rev.Harness != "werk" || rev.Trace != "review:large -> werk.large" {
		t.Fatalf("review:large = %+v", rev)
	}
}

// The editor never offers the retired legacy pi harness (caller switcher,
// target and bundle selects), while a stored pi.* route or bundle still loads,
// validates, and resolves on werk, and a stale ?harness=pi caller falls back.
func TestDashboardTierRoutingViewHidesRetiredPiButKeepsStoredPi(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	view, err := dashboardTierRoutingView(rsrc, opts, nil, "pi", nil)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(view.Harnesses, wsagent.BackendPi) || !slices.Contains(view.Harnesses, wsagent.BackendPiRPC) {
		t.Fatalf("view harnesses = %v, want no pi and pi-rpc", view.Harnesses)
	}
	if n := countHarness(view.Harnesses, wsagent.BackendPiRPC); n != 1 {
		t.Fatalf("view harnesses = %v, pi-rpc appears %d times, want 1 canonical entry", view.Harnesses, n)
	}
	if view.Harness != view.Harnesses[0] || view.Harness == wsagent.BackendPi {
		t.Fatalf("?harness=pi caller = %q, want first shown harness %q", view.Harness, view.Harnesses[0])
	}
	if selectable := wsagent.TierSelectableHarnesses(); slices.Contains(selectable, wsagent.BackendPi) || countHarness(selectable, wsagent.BackendPiRPC) != 1 {
		t.Fatalf("selectable harnesses = %v, want pi-rpc once and no pi", selectable)
	}
	if all := wsagent.TierHarnesses(); !slices.Contains(all, wsagent.BackendPi) || countHarness(all, wsagent.BackendPi) != 1 || countHarness(all, wsagent.BackendPiRPC) != 1 {
		t.Fatalf("graph harnesses = %v, want stored pi once and canonical pi-rpc once", all)
	}
	draft := json.RawMessage(`{"nodes":{"review":{"*":"pi.*"}},"bundles":{"legacy":{"harness":"pi","model":"x/y"}}}`)
	view, err = dashboardTierRoutingView(rsrc, opts, draft, "pi", nil)
	if err != nil {
		t.Fatal(err)
	}
	if view.Error != "" {
		t.Fatalf("stored pi.* draft refused: %s", view.Error)
	}
	if slices.Contains(view.Harnesses, wsagent.BackendPi) {
		t.Fatalf("view harnesses = %v, still lists pi", view.Harnesses)
	}
	if r := tierViewRoute(t, tierViewNode(t, view, "review"), "large"); r.Harness != "werk" {
		t.Fatalf("stored pi.* route resolved to %+v, want werk", r)
	}
	if len(view.Bundles) != 1 || view.Bundles[0].Harness != wsagent.BackendPi {
		t.Fatalf("stored pi bundle = %+v, want preserved harness pi", view.Bundles)
	}
}

func countHarness(list []string, want string) int {
	count := 0
	for _, harness := range list {
		if harness == want {
			count++
		}
	}
	return count
}

func TestDashboardTierRoutingDescriptions(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	view, err := dashboardTierRoutingView(rsrc, opts, nil, "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range view.Nodes {
		// The daemon-only decision and prepare roles have no playbook description.
		synthetic := node.Name == wsconfig.DecisionTierRole || node.Name == wsconfig.PrepareTierRole
		if node.Kind == wsconfig.TierNodeRole && !synthetic && strings.TrimSpace(node.Description) == "" {
			t.Errorf("role %s has no description", node.Name)
		}
		if node.Kind != wsconfig.TierNodeRole && node.Description != "" {
			t.Errorf("non-role %s has description", node.Name)
		}
	}
	encoded, err := json.Marshal(tierViewNode(t, view, "ticket-worker"))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	if len(fields["description"]) == 0 {
		t.Fatalf("description missing from JSON: %s", encoded)
	}
}

// tierViewBundle is the view's bundle name.
func tierViewBundle(t *testing.T, view dashboardTierView, name string) dashboardTierBundle {
	t.Helper()
	for _, b := range view.Bundles {
		if b.Name == name {
			return b
		}
	}
	t.Fatalf("no bundle %q in view", name)
	return dashboardTierBundle{}
}

const dashboardTierBundleFirstDraft = `{
	"nodes": {"dyn": {"*": "@caller.*", "small": "@lead.small"}},
	"bundles": {
		"mix": {"slots": {"small": {"harness": "codex", "model": "mix-small"}, "large": {"harness": "claude", "model": "mix-large"}}},
		"solo": {"harness": "codex", "model": "solo-m", "effort": "high"}
	}
}`

// Every bundle carries a bundle-first preview for an agent launched from
// it: a multi-slot bundle stays on its defined slots and falls back to the
// harness for empty ones; a single-slot bundle stays on itself at every
// size. The preview is independent of the simulated launch bundles, and
// without them the main traces stay harness-only.
func TestDashboardTierRoutingViewBundleFirstPreview(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	view, err := dashboardTierRoutingView(rsrc, opts, json.RawMessage(dashboardTierBundleFirstDraft), "claude", nil)
	if err != nil || view.Error != "" {
		t.Fatalf("view: %v %q", err, view.Error)
	}
	if view.CallerBundle != "" || view.LeadBundle != "" {
		t.Fatalf("no simulated bundles expected: %q %q", view.CallerBundle, view.LeadBundle)
	}
	mix := tierViewBundle(t, view, "mix")
	if len(mix.Dynamic) != len(wsconfig.TierSizes) {
		t.Fatalf("mix dynamic = %+v", mix.Dynamic)
	}
	for i, size := range wsconfig.TierSizes {
		d := mix.Dynamic[i]
		hit := size == "small" || size == "large"
		if d.Size != size || d.BundleHit != hit || d.Route.Token != "@caller."+size || d.Route.Error != "" {
			t.Fatalf("mix %s = %+v", size, d)
		}
		if hit {
			if d.Route.Bundle != "mix" || d.Route.Model != "mix-"+size || d.Route.BundleFallback != "" || d.Route.Trace != "@caller."+size+" -> mix:"+size+" [@caller]" {
				t.Fatalf("mix %s hit route = %+v", size, d.Route)
			}
			continue
		}
		if d.Route.Bundle != "" || d.Route.Harness != "claude" || d.Route.Resolved != size || d.Route.BundleFallback != "mix" || d.Route.Trace != "@caller."+size+" -> claude."+size+" [@caller]" {
			t.Fatalf("mix %s fallback route = %+v", size, d.Route)
		}
	}
	solo := tierViewBundle(t, view, "solo")
	for i, size := range wsconfig.TierSizes {
		d := solo.Dynamic[i]
		if d.Size != size || !d.BundleHit || d.Route.Bundle != "solo" || d.Route.Model != "solo-m" || d.Route.Effort != "high" || d.Route.Trace != "@caller."+size+" -> solo [@caller]" {
			t.Fatalf("solo %s = %+v", size, d)
		}
	}
	// No simulated bundle: dynamic edges name the harness and every trace
	// is harness-only, with no bundle fallback recorded.
	dyn := tierViewNode(t, view, "dyn")
	for _, edge := range tierDynEdges(t, dyn) {
		if edge.To != "claude" {
			t.Fatalf("harness-only edge = %+v", edge)
		}
	}
	for _, r := range dyn.Routes {
		if r.Bundle != "" || r.BundleFallback != "" || r.Harness != "claude" {
			t.Fatalf("harness-only route = %+v", r)
		}
	}
	encoded, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), `"caller_bundle"`) || strings.Contains(string(encoded), `"lead_bundle"`) || strings.Contains(string(encoded), `"bundle_fallback":""`) {
		t.Fatalf("harness-only view must omit the simulation fields: %s", encoded)
	}
}

// Optional simulated launch bundles route the main traces bundle-first:
// @caller through the caller bundle, @lead through the lead bundle, each
// falling back to its harness where the bundle has no slot. A dynamic edge
// points at its bundle only when the bundle keeps every size it carries.
func TestDashboardTierRoutingViewSimulatedLaunchBundles(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	draft := json.RawMessage(dashboardTierBundleFirstDraft)
	view, err := dashboardTierRoutingScopedViewIn(rsrc, opts, wsconfig.ScopeGlobal, draft,
		wsconfig.TierContext{CallerHarness: "claude", LeadHarness: "codex", CallerBundle: " MIX ", LeadBundle: "solo"}, nil)
	if err != nil || view.Error != "" {
		t.Fatalf("view: %v %q", err, view.Error)
	}
	if view.CallerBundle != "mix" || view.LeadBundle != "solo" || view.Harness != "claude" || view.LeadHarness != "codex" {
		t.Fatalf("simulation context = %q %q %q %q", view.Harness, view.CallerBundle, view.LeadHarness, view.LeadBundle)
	}
	dyn := tierViewNode(t, view, "dyn")
	for _, edge := range tierDynEdges(t, dyn) {
		switch edge.Selector {
		case "*":
			if edge.Kind != "@caller" || edge.To != "claude" {
				t.Fatalf("partial multi-slot bundle keeps the harness edge: %+v", edge)
			}
		case "small":
			if edge.Kind != "@lead" || edge.To != "solo" {
				t.Fatalf("single-slot lead bundle edge: %+v", edge)
			}
		}
	}
	small := tierViewRoute(t, dyn, "small")
	if small.Bundle != "solo" || small.Model != "solo-m" || small.BundleFallback != "" || !strings.Contains(small.Trace, "solo [@lead]") {
		t.Fatalf("@lead.small via solo = %+v", small)
	}
	large := tierViewRoute(t, dyn, "large")
	if large.Bundle != "mix" || large.Model != "mix-large" || large.Resolved != "large" || !strings.Contains(large.Trace, "mix:large [@caller]") {
		t.Fatalf("@caller.large via mix = %+v", large)
	}
	medium := tierViewRoute(t, dyn, "medium")
	if medium.Bundle != "" || medium.Harness != "claude" || medium.BundleFallback != "mix" || !strings.Contains(medium.Trace, "claude.medium [@caller]") {
		t.Fatalf("@caller.medium falls back = %+v", medium)
	}

	// With no lead context the lead side is the caller side, bundle
	// included: @lead.small stays on a single-slot caller bundle, and every
	// dynamic edge points at it.
	view, err = dashboardTierRoutingScopedViewIn(rsrc, opts, wsconfig.ScopeGlobal, draft, wsconfig.TierContext{CallerHarness: "claude", CallerBundle: "solo"}, nil)
	if err != nil || view.Error != "" || view.LeadBundle != "solo" || view.LeadHarness != "claude" {
		t.Fatalf("mirrored lead: %v %q %+v", err, view.Error, view)
	}
	dyn = tierViewNode(t, view, "dyn")
	for _, edge := range tierDynEdges(t, dyn) {
		if edge.To != "solo" {
			t.Fatalf("single-slot bundle edge = %+v", edge)
		}
	}
	for _, r := range dyn.Routes {
		if r.Bundle != "solo" || r.Resolved != r.Size {
			t.Fatalf("stay-on-self route = %+v", r)
		}
	}

	// A deleted or renamed bundle is no error: routes fall back to the
	// harness and name the skipped bundle.
	view, err = dashboardTierRoutingScopedViewIn(rsrc, opts, wsconfig.ScopeGlobal, draft, wsconfig.TierContext{CallerHarness: "claude", CallerBundle: "gone", LeadBundle: "gone"}, nil)
	if err != nil || view.Error != "" || view.CallerBundle != "gone" {
		t.Fatalf("deleted bundle: %v %q %q", err, view.Error, view.CallerBundle)
	}
	dyn = tierViewNode(t, view, "dyn")
	for _, edge := range tierDynEdges(t, dyn) {
		if edge.To != "claude" {
			t.Fatalf("deleted bundle edge = %+v", edge)
		}
	}
	for _, r := range dyn.Routes {
		if r.Error != "" || r.Bundle != "" || r.Harness != "claude" || r.BundleFallback != "gone" {
			t.Fatalf("deleted bundle route = %+v", r)
		}
	}

	// Blank simulated bundles give the harness-only traces: @caller on the
	// caller harness, @lead on the lead harness, no bundle or fallback.
	view, err = dashboardTierRoutingScopedViewIn(rsrc, opts, wsconfig.ScopeGlobal, draft, wsconfig.TierContext{CallerHarness: "claude", LeadHarness: "codex"}, nil)
	if err != nil || view.Error != "" {
		t.Fatalf("blank bundles: %v %q", err, view.Error)
	}
	dyn = tierViewNode(t, view, "dyn")
	for selector, edge := range tierDynEdges(t, dyn) {
		if want := map[string]string{"*": "claude", "small": "codex"}[selector]; edge.To != want {
			t.Fatalf("blank bundle edge %s = %+v, want %s", selector, edge, want)
		}
	}
	for _, size := range wsconfig.TierSizes {
		want := "dyn:" + size + " -> claude." + size + " [@caller]"
		if size == "small" {
			want = "dyn:small -> codex.small [@lead]"
		}
		if r := tierViewRoute(t, dyn, size); r.Trace != want || r.Bundle != "" || r.BundleFallback != "" {
			t.Fatalf("blank bundle %s = %+v, want trace %q", size, r, want)
		}
	}
}

// tierDynEdges is the dashboardTierBundleFirstDraft dyn node's edges by
// selector, failing unless exactly its "*" and "small" pointers are drawn.
func tierDynEdges(t *testing.T, dyn dashboardTierNode) map[string]dashboardTierEdge {
	t.Helper()
	edges := map[string]dashboardTierEdge{}
	for _, edge := range dyn.Edges {
		edges[edge.Selector] = edge
	}
	if _, all := edges["*"]; !all || len(edges) != 2 || len(dyn.Edges) != 2 {
		t.Fatalf("dyn edges = %+v, want the * and small pointers", dyn.Edges)
	}
	if _, small := edges["small"]; !small {
		t.Fatalf("dyn edges = %+v, want the * and small pointers", dyn.Edges)
	}
	return edges
}
