package wsagent

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// budgetBundleRouting is a multi-slot bundle whose large slot is on claude
// and medium slot on codex, with small left empty.
const budgetBundleRouting = `"bundles":{"budget":{"slots":{` +
	`"large":{"harness":"claude","model":"budget-large","effort":"high"},` +
	`"medium":{"harness":"codex","model":"budget-medium","effort":"low"}}}}`

type bundleSpawn struct{ Backend, Model, Tier, Bundle, Slot string }

func (h *harness) bundleSpawn(caller AgentCaller, tier string) bundleSpawn {
	h.t.Helper()
	rec := h.record(h.agentSpawn(caller, AgentSpawnRequest{Prompt: "x", Tier: tier, Authority: "read-only"}))
	return bundleSpawn{rec.Backend, rec.Model, rec.Tier, rec.TierBundle, rec.TierBundleTier}
}

func routeEntry(t *testing.T, h *harness, caller AgentCaller, token string) AgentRouteEntry {
	t.Helper()
	list, err := h.runner.AgentTiers(caller)
	if err != nil || list.Routing == nil {
		t.Fatalf("tiers = %+v, %v", list, err)
	}
	for _, route := range list.Routing.Routes {
		if route.Tier == token {
			return route
		}
	}
	t.Fatalf("route %q not listed in %+v", token, list.Routing.Routes)
	return AgentRouteEntry{}
}

// A worker launched from a multi-slot bundle resolves @caller.<size> to the
// bundle's slot, and the child records the bundle; an empty slot falls back
// to the caller's harness.
func TestTierBundleCallerMultiSlotSpawn(t *testing.T) {
	t.Parallel()
	h := routingHarness(t)
	setTierRouting(t, h.config.Config, `{"nodes":{"implement":{"*":"@caller.*"}},`+budgetBundleRouting+`}`)
	id, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "budget:large", Authority: "read-only"})
	if rec := h.record(id); rec.TierBundle != "budget" || rec.TierBundleTier != "large" || rec.Backend != BackendClaude || rec.Model != "budget-large" {
		t.Fatalf("bundle-launched worker = %+v", rec)
	}
	holder := h.holderOf(id)
	if holder.TierBundle != "budget" {
		t.Fatalf("holder caller bundle = %q", holder.TierBundle)
	}
	if got, want := h.bundleSpawn(holder, "ticket-worker:medium"), (bundleSpawn{BackendCodex, "budget-medium", "medium", "budget", "medium"}); got != want {
		t.Fatalf("@caller.medium = %+v, want %+v", got, want)
	}
	if got, want := h.bundleSpawn(holder, "ticket-worker:small"), (bundleSpawn{BackendClaude, "claude-small", "small", "", ""}); got != want {
		t.Fatalf("empty slot = %+v, want %+v", got, want)
	}
	if route := routeEntry(t, h, holder, "implement:medium"); route.Harness != BackendCodex || route.Model != "budget-medium" || route.Error != "" {
		t.Fatalf("agent.tiers preview = %+v", route)
	}
	// The external lead carries no bundle: harness-only as before.
	if got, want := h.bundleSpawn(h.leadCaller(), "ticket-worker:medium"), (bundleSpawn{BackendClaude, "claude-medium", "medium", "", ""}); got != want {
		t.Fatalf("bundle-less lead = %+v, want %+v", got, want)
	}
}

// A single-slot bundle stays on itself for @caller.* and an explicit size.
func TestTierBundleCallerSingleSlotStaysOnSelf(t *testing.T) {
	t.Parallel()
	h := routingHarness(t)
	setTierRouting(t, h.config.Config, `{"nodes":{"implement":{"*":"@caller.*"},"review":{"*":"@caller.small"}},`+
		`"bundles":{"single":{"harness":"claude","model":"single-model","effort":"high"}}}`)
	id, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "single", Authority: "read-only"})
	holder := h.holderOf(id)
	if got, want := h.bundleSpawn(holder, "ticket-worker:medium"), (bundleSpawn{BackendClaude, "single-model", "medium", "single", ""}); got != want {
		t.Fatalf("@caller.* = %+v, want %+v", got, want)
	}
	if got, want := h.bundleSpawn(holder, "ticket-reviewer-design:large"), (bundleSpawn{BackendClaude, "single-model", "small", "single", ""}); got != want {
		t.Fatalf("@caller.small = %+v, want %+v", got, want)
	}
}

// A manual model override clears the binding and a bundle deleted from
// config after launch is ignored: both fall back to the caller's harness
// without an error.
func TestTierBundleCallerFallbackAfterOverrideAndDelete(t *testing.T) {
	t.Parallel()
	h := routingHarness(t)
	setTierRouting(t, h.config.Config, `{"nodes":{"implement":{"*":"@caller.*"}},`+budgetBundleRouting+`}`)
	fallback := bundleSpawn{BackendClaude, "claude-medium", "medium", "", ""}

	overridden, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "a", Tier: "budget:large", Authority: "read-only"})
	model := "manual-model"
	if _, err := h.runner.SetSettings(overridden, &model, nil); err != nil {
		t.Fatal(err)
	}
	holder := h.holderOf(overridden)
	if holder.TierBundle != "" || h.runner.CallerTierBundle(holder) != "" {
		t.Fatalf("override kept bundle %q", holder.TierBundle)
	}
	if got := h.bundleSpawn(holder, "ticket-worker:medium"); got != fallback {
		t.Fatalf("overridden @caller.medium = %+v, want %+v", got, fallback)
	}

	deleted, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "b", Tier: "budget:large", Authority: "read-only"})
	setTierRouting(t, h.config.Config, `{"nodes":{"implement":{"*":"@caller.*"}}}`)
	holder = h.holderOf(deleted)
	if holder.TierBundle != "budget" {
		t.Fatalf("deleted-bundle holder = %q, want the stale slug", holder.TierBundle)
	}
	if got := h.bundleSpawn(holder, "ticket-worker:medium"); got != fallback {
		t.Fatalf("deleted bundle @caller.medium = %+v, want %+v", got, fallback)
	}
}

func setClosedRecord(r *Runner, rec Record) {
	r.mu.Lock()
	r.closed[rec.ReplyID] = rec
	r.mu.Unlock()
}

func dropClosedRecord(r *Runner, id string) {
	r.mu.Lock()
	delete(r.closed, id)
	r.mu.Unlock()
}

// @lead reads the root lead's live bundle: clearing it reaches a descendant
// at once despite the descendant's stale stamp, a detached descendant uses
// its stamp, and a direct @lead.<size> spawn agrees with agent.tiers.
func TestTierBundleRootLeadLiveFirst(t *testing.T) {
	t.Parallel()
	h := routingHarness(t)
	setTierRouting(t, h.config.Config, `{"nodes":{"implement":{"*":"@lead.*"}},`+budgetBundleRouting+`}`)
	root := Record{ReplyID: "bundleroot", Lead: true, Backend: BackendClaude, Root: h.root, TierBundle: "budget", TierBundleTier: "large"}
	mid := Record{ReplyID: "bundlemid", Backend: BackendCodex, Root: h.root, Tier: "large",
		Parent: &ParentRef{Kind: ParentLead, ReplyID: root.ReplyID}, RootLeadHarness: BackendClaude, RootLeadTierBundle: "budget"}
	setClosedRecord(h.runner, root)
	setClosedRecord(h.runner, mid)
	caller := h.runner.holderCaller(mid)
	resolve := func(tier string) bundleSpawn {
		t.Helper()
		harness, size, binding, bundle, err := h.runner.resolveTierWithBundle(caller, tier)
		if err != nil {
			t.Fatalf("resolve %q: %v", tier, err)
		}
		return bundleSpawn{harness, binding.Model, size, bundle.slug, bundle.slot}
	}

	if got, want := h.runner.TierContext(caller), (wsconfig.TierContext{CallerHarness: BackendCodex, LeadHarness: BackendClaude, LeadBundle: "budget"}); got != want {
		t.Fatalf("context = %+v, want %+v", got, want)
	}
	if c, l := h.runner.TierBundles(caller); c != "" || l != "budget" {
		t.Fatalf("bundles = %q, %q", c, l)
	}
	live := bundleSpawn{BackendCodex, "budget-medium", "medium", "budget", "medium"}
	if got := resolve("ticket-worker:medium"); got != live {
		t.Fatalf("@lead.* = %+v, want %+v", got, live)
	}
	if got := resolve("@lead.medium"); got != live {
		t.Fatalf("direct @lead.medium = %+v, want %+v", got, live)
	}
	if route := routeEntry(t, h, caller, "implement:medium"); route.Harness != live.Backend || route.Model != live.Model || route.Error != "" {
		t.Fatalf("agent.tiers preview = %+v, direct %+v", route, live)
	}

	// The root clears its binding; the descendant still carries "budget".
	root.TierBundle, root.TierBundleTier = "", ""
	setClosedRecord(h.runner, root)
	cleared := bundleSpawn{BackendClaude, "claude-large", "large", "", ""}
	if got := resolve("ticket-worker:large"); got != cleared {
		t.Fatalf("cleared root @lead.* = %+v, want %+v", got, cleared)
	}
	if got := resolve("@lead.large"); got != cleared {
		t.Fatalf("cleared root direct @lead.large = %+v, want %+v", got, cleared)
	}
	if route := routeEntry(t, h, caller, "implement:large"); route.Harness != cleared.Backend || route.Model != cleared.Model {
		t.Fatalf("cleared agent.tiers preview = %+v", route)
	}

	// Detached ancestry (no root record in memory) reads the stamp.
	dropClosedRecord(h.runner, root.ReplyID)
	if got := h.runner.RootLeadTierBundle(caller); got != "budget" {
		t.Fatalf("detached root bundle = %q", got)
	}
	if got, want := resolve("@lead.large"), (bundleSpawn{BackendClaude, "budget-large", "large", "budget", "large"}); got != want {
		t.Fatalf("detached direct @lead.large = %+v, want %+v", got, want)
	}
}

// A real spawn chain stamps the root's live bundle on each descendant, and
// clearing the root's binding by a manual model change reaches the
// grandchild's @lead at once although its stamp still names the bundle.
func TestTierBundleRootLeadSpawnStampAndClear(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, func(o *Options) {
		reg := o.Backends[BackendClaude]
		reg.LeadProfile = "lead-claude"
		reg.PermissionModes = []string{"auto", "default"}
		o.Backends[BackendClaude] = reg
		o.Backends[BackendCodex] = BackendRegistration{Backend: reg.Backend, WorkerCapable: true, WorkerProfile: AgentWorkerProfile(BackendCodex)}
		o.TierRoles = func() ([]wsconfig.TierRole, error) { return testPackagedRoles, nil }
		o.Holders = newFakeHolders(t)
		o.LeadKeys = &fakeLeadKeys{}
	})
	setTierRouting(t, h.config.Config, `{"nodes":{"implement":{"*":"@lead.*"}},`+budgetBundleRouting+`}`)
	root, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{TierBundle: "budget", TierBundleTier: "large"})
	if err != nil {
		t.Fatal(err)
	}
	lead := LeadCaller(root.ID, h.root, BackendClaude, h.config.Config)
	lead.VerifiedBackend = BackendClaude
	mid := h.agentSpawn(lead, AgentSpawnRequest{Prompt: "mid", Tier: "claude.large", Authority: "read-only"})
	if rec := h.record(mid); rec.RootLeadTierBundle != "budget" || rec.TierBundle != "" {
		t.Fatalf("mid = %+v", rec)
	}
	holder := h.holderOf(mid)
	if got, want := h.bundleSpawn(holder, "@lead.medium"), (bundleSpawn{BackendCodex, "budget-medium", "medium", "budget", "medium"}); got != want {
		t.Fatalf("live @lead.medium = %+v, want %+v", got, want)
	}
	model := "manual-model"
	if _, err := h.runner.SetSettings(root.ID, &model, nil); err != nil {
		t.Fatal(err)
	}
	holder = h.holderOf(mid)
	if holder.RootLeadTierBundle != "budget" {
		t.Fatalf("stale stamp = %q", holder.RootLeadTierBundle)
	}
	if got, want := h.bundleSpawn(holder, "ticket-worker:medium"), (bundleSpawn{BackendClaude, "claude-medium", "medium", "", ""}); got != want {
		t.Fatalf("cleared root @lead.* = %+v, want %+v", got, want)
	}
}

// Records with no bundle fields resolve exactly as the harness-only graph.
func TestTierBundleLegacyRecordsResolveHarnessOnly(t *testing.T) {
	t.Parallel()
	h := routingHarness(t)
	setTierRouting(t, h.config.Config, `{"nodes":{"implement":{"*":"@lead.*"},"review":{"*":"@caller.*"}},`+budgetBundleRouting+`}`)
	var root, mid Record
	if err := json.Unmarshal([]byte(`{"reply_id":"legacyroot","backend":"claude","lead":true}`), &root); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"reply_id":"legacymid","backend":"codex","tier":"large","parent":{"kind":"lead","reply_id":"legacyroot"}}`), &mid); err != nil {
		t.Fatal(err)
	}
	root.Root, mid.Root = h.root, h.root
	setClosedRecord(h.runner, root)
	setClosedRecord(h.runner, mid)
	caller := h.runner.holderCaller(mid)
	ctx := h.runner.TierContext(caller)
	if ctx.CallerBundle != "" || ctx.LeadBundle != "" {
		t.Fatalf("legacy context = %+v", ctx)
	}
	graph, err := h.runner.tierGraph(caller)
	if err != nil {
		t.Fatal(err)
	}
	for _, tier := range []string{"ticket-worker:large", "ticket-reviewer-design:small", "@lead.small"} {
		got, err := graph.ResolveIn(tier, ctx)
		if err != nil {
			t.Fatal(err)
		}
		want, err := graph.Resolve(tier, caller.Harness, h.runner.RootLeadHarness(caller))
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: bundle-first %+v, harness-only %+v (%v)", tier, got, want, err)
		}
		if got.Bundle != "" {
			t.Fatalf("%s: legacy record routed to bundle %q", tier, got.Bundle)
		}
	}
}

// CallerTierBundle pairs a record's bundle only with the harness it
// launched, and RootLeadTierBundle falls back through record and caller
// stamps when ancestry is detached or cyclic, all without file I/O. Not
// parallel: the file-operation counters are process-wide.
func TestTierBundleCallerAndRootLeadReaders(t *testing.T) {
	r := NewRunner(Options{})
	r.closed["self"] = Record{ReplyID: "self", Lead: true, Backend: BackendClaude, TierBundle: "budget"}
	r.closed["cycle"] = Record{ReplyID: "cycle", Backend: BackendCodex, RootLeadTierBundle: "cycle-stamp", Parent: &ParentRef{ReplyID: "cycle"}}
	for _, tc := range []struct {
		name               string
		caller             AgentCaller
		wantCaller, wantLd string
	}{
		{"own record", LeadCaller("self", "", BackendClaude, wsconfig.Options{}), "budget", "budget"},
		{"harness mismatch", LeadCaller("self", "", BackendCodex, wsconfig.Options{}), "", "budget"},
		{"explicit caller bundle", AgentCaller{Parent: ParentRef{ReplyID: "self"}, Harness: BackendCodex, TierBundle: "other"}, "other", "budget"},
		{"no record", AgentCaller{Parent: ParentRef{ReplyID: "gone"}, Harness: BackendClaude, RootLeadTierBundle: "caller-stamp"}, "", "caller-stamp"},
		{"cycle", AgentCaller{Parent: ParentRef{ReplyID: "cycle"}, Harness: BackendCodex}, "", "cycle-stamp"},
		{"detached holder without stamp", AgentCaller{holder: &Record{Backend: BackendCodex, Parent: &ParentRef{ReplyID: "loop"}}, Harness: BackendCodex, RootLeadTierBundle: "caller-stamp"}, "", "caller-stamp"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := r.CallerTierBundle(tc.caller); got != tc.wantCaller {
				t.Fatalf("caller bundle = %q, want %q", got, tc.wantCaller)
			}
			before := wsstate.FileIOCounters()
			for range 100 {
				if got := r.RootLeadTierBundle(tc.caller); got != tc.wantLd {
					t.Fatalf("root bundle = %q, want %q", got, tc.wantLd)
				}
				if c, l := r.TierBundles(tc.caller); c != tc.wantCaller || l != tc.wantLd {
					t.Fatalf("bundles = %q, %q", c, l)
				}
			}
			if after := wsstate.FileIOCounters(); !reflect.DeepEqual(before, after) {
				t.Fatalf("bundle lookup added file operations: before=%v after=%v", before, after)
			}
		})
	}
}

// root_lead_tier_bundle is additive: it round-trips beside unknown members
// and survives the closed-cache summary.
func TestRecordRootLeadTierBundleT0RoundTrip(t *testing.T) {
	t.Parallel()
	raw := `{"reply_id":"child","backend":"codex","root_lead_tier_bundle":"budget","future_flag":"preserve-me"}`
	var rec Record
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		t.Fatal(err)
	}
	if rec.RootLeadTierBundle != "budget" {
		t.Fatalf("decoded stamp = %q", rec.RootLeadTierBundle)
	}
	out, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(out, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["root_lead_tier_bundle"] != "budget" || decoded["future_flag"] != "preserve-me" {
		t.Fatalf("round trip = %s", out)
	}
	rec.RootLeadTierBundle = ""
	if out, err = json.Marshal(rec); err != nil {
		t.Fatal(err)
	}
	decoded = nil
	if err := json.Unmarshal(out, &decoded); err != nil {
		t.Fatal(err)
	}
	if _, ok := decoded["root_lead_tier_bundle"]; ok || decoded["future_flag"] != "preserve-me" {
		t.Fatalf("empty stamp not omitted: %s", out)
	}

	r := NewRunner(Options{})
	closed := Record{ReplyID: "parked", Backend: BackendCodex, RootLeadHarness: BackendClaude, RootLeadTierBundle: "budget", ClosedAt: "2026-12-24T00:00:00Z"}
	r.mu.Lock()
	r.indexClosedLocked(closed, closedState(closed))
	r.mu.Unlock()
	if got, ok := r.memoryRecordOf("parked"); !ok || got.RootLeadTierBundle != "budget" || got.RootLeadHarness != BackendClaude {
		t.Fatalf("closed summary = %+v, %v", got, ok)
	}
}
