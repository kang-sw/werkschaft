package wsagent

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestDescendantIDsExcludesSelfMatchesSubtreeAndCycleSafe(t *testing.T) {
	t.Parallel()
	var nilRunner *Runner
	if got := nilRunner.DescendantIDs("leadA"); got != nil {
		t.Fatalf("nil runner DescendantIDs = %v, want nil", got)
	}
	if rev := nilRunner.DescendantRevision(); rev != 0 {
		t.Fatalf("nil runner DescendantRevision = %d, want 0", rev)
	}

	r := &Runner{convs: map[string]*conv{}}
	lead := &conv{r: r, rec: Record{ReplyID: "leadA", Label: "lead-a", Lead: true}}
	childB := &conv{r: r, rec: Record{ReplyID: "childB", Label: "b", Parent: &ParentRef{Kind: ParentLead, ReplyID: "leadA"}}}
	childA := &conv{r: r, rec: Record{ReplyID: "childA", Label: "a", Parent: &ParentRef{Kind: ParentLead, ReplyID: "leadA"}}}
	grand2 := &conv{r: r, rec: Record{ReplyID: "grand2", Label: "g2", Parent: &ParentRef{Kind: ParentConversation, ReplyID: "childA"}}}
	grand1 := &conv{r: r, rec: Record{ReplyID: "grand1", Label: "g1", Parent: &ParentRef{Kind: ParentConversation, ReplyID: "childB"}}}
	other := &conv{r: r, rec: Record{ReplyID: "leadB", Label: "lead-b", Lead: true}}
	r.convs["leadA"], r.convs["childB"], r.convs["childA"], r.convs["grand2"], r.convs["grand1"], r.convs["leadB"] =
		lead, childB, childA, grand2, grand1, other

	if got := r.DescendantIDs(""); got != nil {
		t.Fatalf("empty root DescendantIDs = %v, want nil", got)
	}
	if got := r.DescendantIDs("leadB"); len(got) != 0 {
		t.Fatalf("leaf DescendantIDs = %v, want empty", got)
	}

	got := r.DescendantIDs("leadA")
	want := []string{"childA", "childB", "grand2", "grand1"}
	if !slices.Equal(got, want) {
		t.Fatalf("DescendantIDs(leadA) = %v, want %v", got, want)
	}
	if slices.Contains(got, "leadA") {
		t.Fatalf("DescendantIDs(leadA) must exclude self: %v", got)
	}

	// Returned slice must not expose internal cache storage.
	got[0] = "mutated"
	if again := r.DescendantIDs("leadA"); !slices.Equal(again, want) {
		t.Fatalf("mutating returned slice corrupted cache: got %v, want %v", again, want)
	}

	// Subtree without depth 0 must match DescendantIDs in order.
	subNodes := r.Subtree("leadA")
	var subIDs []string
	for _, n := range subNodes {
		if n.Depth > 0 {
			subIDs = append(subIDs, n.ID)
		}
	}
	if !slices.Equal(r.DescendantIDs("leadA"), subIDs) {
		t.Fatalf("DescendantIDs = %v, Subtree[1:] = %v", r.DescendantIDs("leadA"), subIDs)
	}
	if childSub := r.DescendantIDs("childA"); !slices.Equal(childSub, []string{"grand2"}) {
		t.Fatalf("DescendantIDs(childA) = %v, want [grand2]", childSub)
	}

	// Artificial back-edges through indexChildLocked must bump revision and stay cycle-safe.
	revBeforeCycle := r.DescendantRevision()
	r.mu.Lock()
	r.indexChildLocked(Record{ReplyID: "leadA", Parent: &ParentRef{Kind: ParentConversation, ReplyID: "grand2"}})
	r.indexChildLocked(Record{ReplyID: "childA", Parent: &ParentRef{Kind: ParentConversation, ReplyID: "grand2"}})
	r.mu.Unlock()
	if r.DescendantRevision() <= revBeforeCycle {
		t.Fatalf("cycle edge additions did not advance revision: before=%d after=%d", revBeforeCycle, r.DescendantRevision())
	}
	cycled := r.DescendantIDs("leadA")
	if !slices.Equal(cycled, want) {
		t.Fatalf("cycled DescendantIDs(leadA) = %v, want %v", cycled, want)
	}
}

func TestDescendantRevisionKeyedOnEdgesAndSurvivesColdEviction(t *testing.T) {
	clk := newTestClock()
	r := NewRunner(Options{Dir: t.TempDir(), Now: clk.Now, closedColdCap: 2})
	t.Cleanup(r.Close)

	jobs := &fakeAgentExecJobs{fakeExecJobs: newFakeExecJobs(), agentCounts: map[string]int{}}
	r.BindExecJobs(jobs)

	old := clk.Now().Add(-3 * day)
	addClosed := func(id string, parent *ParentRef) {
		rec := retentionRecord(r, id, parent, old)
		r.mu.Lock()
		r.storeClosedLocked(rec, closedState(rec))
		r.indexChildLocked(rec)
		r.mu.Unlock()
		r.pruneClosedBase()
	}

	rev0 := r.DescendantRevision()
	addClosed("ancestor", &leadParent)
	rev1 := r.DescendantRevision()
	if rev1 <= rev0 {
		t.Fatalf("adding ancestor edge did not advance rev: %d -> %d", rev0, rev1)
	}

	bridgeParent := ParentRef{Kind: ParentConversation, ReplyID: "ancestor"}
	addClosed("bridge", &bridgeParent)
	leafParent := ParentRef{Kind: ParentConversation, ReplyID: "bridge"}
	addClosed("leaf", &leafParent)
	revEdges := r.DescendantRevision()
	if revEdges <= rev1 {
		t.Fatalf("adding child edges did not advance rev: %d -> %d", rev1, revEdges)
	}

	// Re-indexing an existing edge must not bump DescendantRevision.
	r.mu.Lock()
	r.indexChildLocked(retentionRecord(r, "leaf", &leafParent, old))
	r.mu.Unlock()
	if got := r.DescendantRevision(); got != revEdges {
		t.Fatalf("idempotent re-index bumped rev: %d -> %d", revEdges, got)
	}

	// Evict bridge from r.closed while retaining closedIndex + childrenIndex.
	for i := 0; i < 6; i++ {
		addClosed(fmt.Sprintf("filler-%d", i), nil)
	}
	r.pruneClosedCache()
	r.mu.Lock()
	_, bridgeResident := r.closed["bridge"]
	r.mu.Unlock()
	if bridgeResident {
		t.Fatal("bridge fixture was not cold-evicted")
	}
	if got := r.DescendantRevision(); got != revEdges {
		t.Fatalf("cold eviction bumped rev: %d -> %d", revEdges, got)
	}

	// Closed-metadata revision bumps must not bump DescendantRevision.
	r.mu.Lock()
	r.bumpClosedRevLocked("bridge")
	r.mu.Unlock()
	r.rememberClosedCommands("bridge", []wslive.SlashCommand{{Name: "retained"}})
	if got := r.DescendantRevision(); got != revEdges {
		t.Fatalf("closed metadata update bumped rev: %d -> %d", revEdges, got)
	}

	// Retained historical IDs preserve active job counts under closed/evicted parents.
	if got := r.DescendantIDs("ancestor"); !slices.Equal(got, []string{"bridge", "leaf"}) {
		t.Fatalf("DescendantIDs(ancestor) after cold eviction = %v", got)
	}
	jobs.setAgent("bridge", 2)
	jobs.setAgent("leaf", 3)
	r.ExecJobsChanged()
	if self, desc := r.BgExecCounts("ancestor"); self != 0 || desc != 5 {
		t.Fatalf("BgExecCounts(ancestor) with closed/evicted parents = (%d, %d), want (0, 5)", self, desc)
	}
	if self, desc := r.BgExecCounts("bridge"); self != 2 || desc != 3 {
		t.Fatalf("BgExecCounts(bridge) with active job under closed parent = (%d, %d), want (2, 3)", self, desc)
	}

	// Edge removal via ForgetClosed bumps DescendantRevision and updates DescendantIDs.
	if !r.ForgetClosed("leaf") {
		t.Fatal("ForgetClosed(leaf) = false, want true")
	}
	revAfterForget := r.DescendantRevision()
	if revAfterForget <= revEdges {
		t.Fatalf("ForgetClosed(leaf) did not advance rev: %d -> %d", revEdges, revAfterForget)
	}
	if got := r.DescendantIDs("ancestor"); !slices.Equal(got, []string{"bridge"}) {
		t.Fatalf("DescendantIDs(ancestor) after ForgetClosed(leaf) = %v, want [bridge]", got)
	}
	if self, desc := r.BgExecCounts("ancestor"); self != 0 || desc != 2 {
		t.Fatalf("BgExecCounts(ancestor) after ForgetClosed(leaf) = (%d, %d), want (0, 2)", self, desc)
	}

	// Forgetting an unknown ID is a no-op and must not bump DescendantRevision.
	r.ForgetClosed("does-not-exist")
	if got := r.DescendantRevision(); got != revAfterForget {
		t.Fatalf("forgetting unknown id bumped rev: %d -> %d", revAfterForget, got)
	}
}

func TestDescendantIDs1000HistoricalChildrenAndWarmAllocations(t *testing.T) {
	clk := newTestClock()
	r := NewRunner(Options{Dir: t.TempDir(), Now: clk.Now, closedColdCap: 8})
	t.Cleanup(r.Close)

	jobs := &fakeAgentExecJobs{fakeExecJobs: newFakeExecJobs(), agentCounts: map[string]int{}}
	r.BindExecJobs(jobs)

	const (
		leadID    = "hist-lead"
		totalKids = 1200
	)
	old := clk.Now().Add(-3 * day)
	leadRec := retentionRecord(r, leadID, nil, old)
	leadRec.Lead = true

	r.mu.Lock()
	r.storeClosedLocked(leadRec, closedState(leadRec))
	for i := 0; i < totalKids; i++ {
		id := fmt.Sprintf("hist-child-%04d", i)
		parent := ParentRef{Kind: ParentLead, ReplyID: leadID}
		if i >= 200 {
			parent = ParentRef{Kind: ParentConversation, ReplyID: fmt.Sprintf("hist-child-%04d", (i-200)/3)}
		}
		rec := retentionRecord(r, id, &parent, old)
		r.storeClosedLocked(rec, closedState(rec))
		r.indexChildLocked(rec)
	}
	// Add cycle back-edges from deep historical children to root and a sibling.
	r.indexChildLocked(Record{ReplyID: leadID, Parent: &ParentRef{Kind: ParentConversation, ReplyID: "hist-child-1199"}})
	r.indexChildLocked(Record{ReplyID: "hist-child-0000", Parent: &ParentRef{Kind: ParentConversation, ReplyID: "hist-child-1198"}})
	r.mu.Unlock()
	r.pruneClosedCache()

	beforeIO := wsstate.FileIOCounters()
	revBefore := r.DescendantRevision()

	ids := r.DescendantIDs(leadID)
	if len(ids) != totalKids {
		t.Fatalf("DescendantIDs len = %d, want %d", len(ids), totalKids)
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id == leadID {
			t.Fatalf("DescendantIDs included self %q", leadID)
		}
		if seen[id] {
			t.Fatalf("DescendantIDs contained duplicate %q", id)
		}
		seen[id] = true
	}
	for i := 0; i < totalKids; i++ {
		id := fmt.Sprintf("hist-child-%04d", i)
		if !seen[id] {
			t.Fatalf("missing historical child %q", id)
		}
	}

	// Deterministic across repeated calls and matches Subtree IDs excluding depth 0.
	ids2 := r.DescendantIDs(leadID)
	if !slices.Equal(ids, ids2) {
		t.Fatal("DescendantIDs was not deterministic across repeated calls")
	}
	sub := r.Subtree(leadID)
	if len(sub) != totalKids+1 {
		t.Fatalf("Subtree len = %d, want %d", len(sub), totalKids+1)
	}
	for i := 1; i < len(sub); i++ {
		if sub[i].ID != ids[i-1] {
			t.Fatalf("mismatch at index %d: DescendantIDs=%q Subtree=%q", i-1, ids[i-1], sub[i].ID)
		}
	}
	if r.DescendantRevision() != revBefore {
		t.Fatalf("read calls changed DescendantRevision: %d -> %d", revBefore, r.DescendantRevision())
	}

	// Active jobs under deep historical closed parents are still counted.
	jobs.setAgent("hist-child-1199", 2)
	jobs.setAgent("hist-child-0005", 1)
	r.ExecJobsChanged()
	if self, desc := r.BgExecCounts(leadID); self != 0 || desc != 3 {
		t.Fatalf("BgExecCounts(leadID) = (%d, %d), want (0, 3)", self, desc)
	}

	if afterIO := wsstate.FileIOCounters(); !reflect.DeepEqual(beforeIO, afterIO) {
		t.Fatalf("DescendantIDs/BgExecCounts touched files: before=%v after=%v", beforeIO, afterIO)
	}

	// Warm helper allocation regression: <= 2 allocations for DescendantIDs, 0 for DescendantRevision.
	var sink []string
	descAllocs := testing.AllocsPerRun(50, func() {
		sink = r.DescendantIDs(leadID)
	})
	if len(sink) != totalKids {
		t.Fatalf("warm sink len = %d, want %d", len(sink), totalKids)
	}
	if descAllocs > 2 {
		t.Fatalf("warm DescendantIDs allocations = %.1f, want <= 2", descAllocs)
	}

	var revSink uint64
	revAllocs := testing.AllocsPerRun(50, func() {
		revSink = r.DescendantRevision()
	})
	t.Logf("warm DescendantIDs allocs=%.1f DescendantRevision allocs=%.1f", descAllocs, revAllocs)
	if revSink != revBefore {
		t.Fatalf("warm rev = %d, want %d", revSink, revBefore)
	}
	if revAllocs != 0 {
		t.Fatalf("DescendantRevision allocations = %.1f, want 0", revAllocs)
	}
}
