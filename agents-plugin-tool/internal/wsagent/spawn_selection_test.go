package wsagent

import (
	"fmt"
	"io"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestSeedSpawnRowsOverCapSelectionAndWake(t *testing.T) {
	now := time.Unix(1000, 0)
	r := NewRunner(Options{Now: func() time.Time { return now }})
	parent := &conv{r: r, rec: Record{ReplyID: "parent"}, live: newLiveWriter(t.TempDir(), "parent-key", "pi", r.opts.Now, io.Discard)}
	r.convs["parent"] = parent
	add := func(id, parentID string) *conv {
		c := &conv{r: r, rec: Record{ReplyID: id, WSKey: id + "-key", CreatedAt: id, Parent: &ParentRef{Kind: ParentConversation, ReplyID: parentID}}}
		r.convs[id] = c
		r.indexChildLocked(c.rec)
		return c
	}
	want := []string{}
	// Each protected child has two old idle ancestors outside the newest idle
	// window. All must survive even though their own lifecycle is finished.
	for i, kind := range []string{"running", "holding", "background", "held"} {
		a, b, leaf := fmt.Sprintf("a%d", i), fmt.Sprintf("b%d", i), fmt.Sprintf("p%d", i)
		add(a, "parent")
		add(b, a)
		c := add(leaf, b)
		switch kind {
		case "running":
			c.turn = true
		case "holding":
			c.holding = true
		case "background":
			c.bgTasks = 1
		case "held":
			c.held = 1
		}
		want = append(want, "pi:"+a, "pi:"+b, "pi:"+leaf)
	}
	// evictedCap is private to wslive (256). Exceed it plus the finished cap,
	// so feeding all indexed children would exercise the eviction treadmill.
	total := wslive.FinishedAgentCap + 300
	for i := 0; i < total; i++ {
		add(fmt.Sprintf("z%04d", i), "parent")
	}
	for i := total - wslive.FinishedAgentCap; i < total; i++ {
		want = append(want, fmt.Sprintf("pi:z%04d", i))
	}
	assertRows := func() {
		t.Helper()
		got := []string{}
		for _, row := range parent.live.st.AgentRows() {
			got = append(got, row.ID)
		}
		sort.Strings(got)
		sort.Strings(want)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("selected identities = %v; want %v", got, want)
		}
	}
	seed := func() { parent.spawnDirty, parent.spawnNext = true, time.Time{}; parent.seedSpawnRows() }
	seed()
	assertRows()
	// Repeated passes must not rotate older omitted rows into the snapshot.
	for range 3 {
		seed()
		assertRows()
	}
	// A new idle child takes a slot even when the finished budget was full.
	now = now.Add(time.Second)
	add("z9999", "parent")
	for i, id := range want {
		if id == fmt.Sprintf("pi:z%04d", total-wslive.FinishedAgentCap) {
			want = append(want[:i], want[i+1:]...)
			break
		}
	}
	want = append(want, "pi:z9999")
	seed()
	assertRows()
	omitted := r.convs["z0000"]
	omitted.turn = true
	seed()
	want = append(want, "pi:z0000")
	assertRows()
	for _, row := range parent.live.st.AgentRows() {
		if row.ID == "pi:z0000" && row.Status != wslive.StatusRunning {
			t.Fatalf("awakened row status = %q", row.Status)
		}
	}
}

func TestSeedSpawnRowsKnownIntermediateProtectsOmittedAncestor(t *testing.T) {
	r := NewRunner(Options{})
	parent := &conv{r: r, rec: Record{ReplyID: "parent"}, live: newLiveWriter(t.TempDir(), "parent-key", "pi", r.opts.Now, io.Discard)}
	r.convs["parent"] = parent
	add := func(id, p string) *conv {
		c := &conv{r: r, rec: Record{ReplyID: id, WSKey: id + "-key", Parent: &ParentRef{Kind: ParentConversation, ReplyID: p}}}
		r.convs[id] = c
		r.indexChildLocked(c.rec)
		return c
	}
	add("ancestor", "parent")
	add("middle", "ancestor")
	leaf := add("leaf", "middle")
	leaf.turn = true
	for i := range 20 {
		add(fmt.Sprintf("z%02d", i), "parent")
	}
	parent.live.applyQuiet(SpawnAgentEvent(State{ID: "middle", Status: StatusIdle, Parent: &ParentRef{Kind: ParentConversation, ReplyID: "ancestor"}}, "middle-key"))
	parent.spawnDirty = true
	parent.seedSpawnRows()
	got := []string{}
	for _, row := range parent.live.st.AgentRows() {
		got = append(got, row.ID)
	}
	sort.Strings(got)
	want := []string{"pi:ancestor", "pi:leaf", "pi:middle"}
	for i := 20 - wslive.FinishedAgentCap; i < 20; i++ {
		want = append(want, fmt.Sprintf("pi:z%02d", i))
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("protected ancestry = %v, want %v", got, want)
	}
}

func TestSeedSpawnRowsEvictedParentReentersForDescendant(t *testing.T) {
	r := NewRunner(Options{})
	parent := &conv{r: r, rec: Record{ReplyID: "parent"}, live: newLiveWriter(t.TempDir(), "parent-key", "pi", r.opts.Now, io.Discard)}
	r.convs["parent"] = parent
	add := func(id, p, created string) *conv {
		c := &conv{r: r, rec: Record{ReplyID: id, WSKey: id + "-key", CreatedAt: created, Parent: &ParentRef{Kind: ParentConversation, ReplyID: p}}}
		r.convs[id] = c
		r.indexChildLocked(c.rec)
		return c
	}
	add("old", "parent", "a")
	seed := func() { parent.spawnDirty = true; parent.spawnNext = time.Time{}; parent.seedSpawnRows() }
	seed()
	for i := 0; i < wslive.FinishedAgentCap; i++ {
		add(fmt.Sprintf("s%02d", i), "parent", "b")
	}
	seed()
	if parent.live.st.HasAgent("pi:old") {
		t.Fatal("old parent not evicted")
	}
	leaf := add("leaf", "old", "c")
	leaf.turn = true
	seed()
	if !parent.live.st.HasAgent("pi:old") || !parent.live.st.HasAgent("pi:leaf") {
		t.Fatal("protected ancestry did not reenter")
	}
	seed()
	if !parent.live.st.HasAgent("pi:old") {
		t.Fatal("restored ancestor dropped on reseed")
	}
}

func TestSeedSpawnRowsGloballyNewestIdleGrandchild(t *testing.T) {
	r := NewRunner(Options{})
	parent := &conv{r: r, rec: Record{ReplyID: "parent"}, live: newLiveWriter(t.TempDir(), "parent-key", "pi", r.opts.Now, io.Discard)}
	r.convs["parent"] = parent
	add := func(id, p, created string) {
		c := &conv{r: r, rec: Record{ReplyID: id, WSKey: id + "-key", CreatedAt: created, Parent: &ParentRef{Kind: ParentConversation, ReplyID: p}}}
		r.convs[id] = c
		r.indexChildLocked(c.rec)
	}
	add("old", "parent", "a")
	add("newest", "old", "z")
	for i := 0; i < wslive.FinishedAgentCap; i++ {
		add(fmt.Sprintf("s%02d", i), "parent", "b")
	}
	parent.spawnDirty = true
	parent.seedSpawnRows()
	if !parent.live.st.HasAgent("pi:newest") {
		t.Fatal("globally newest idle grandchild omitted")
	}
	if parent.live.st.HasAgent("pi:s00") {
		t.Fatal("older sibling displaced newer grandchild")
	}
}

// The real seed writer keeps protected and known-closed rows, ignores
// unknown closed rows, and evicts a known idle row the newest window passed.
func TestSeedSpawnRowsSelectedVsIgnoredChildren(t *testing.T) {
	r, parent := seedTestTree(t, Options{})
	addSeedChild(r, "old", "parent", "a")
	seedNow(parent)
	if !parent.live.st.HasAgent("pi:old") {
		t.Fatal("oldest idle row not seeded")
	}

	running := addSeedChild(r, "run", "parent", "a1")
	running.turn = true
	knownClosed := addSeedChild(r, "kclosed", "parent", "a2")
	knownClosed.closed = true
	knownClosed.rec.ClosedAt = "2026-01-01T00:00:00Z"
	unknownClosed := addSeedChild(r, "uclosed", "parent", "a3")
	unknownClosed.closed = true
	unknownClosed.rec.ClosedAt = "2026-01-01T00:00:00Z"
	parent.live.applyQuietBatch(SpawnAgentEvents(closedState(knownClosed.rec), knownClosed.rec.WSKey))

	seedNow(parent)
	for _, id := range []string{"pi:run", "pi:kclosed"} {
		if !parent.live.st.HasAgent(id) {
			t.Fatalf("selected row %s missing", id)
		}
	}
	if parent.live.st.HasAgent("pi:uclosed") {
		t.Fatal("unknown closed row seeded")
	}

	// The newest idle window then pushes the known idle row out; the seed
	// writer evicts it ahead of the shared reducer's retention pass.
	for i := range wslive.FinishedAgentCap {
		addSeedChild(r, fmt.Sprintf("f%d", i), "parent", fmt.Sprintf("b%d", i))
	}
	seedNow(parent)
	if !parent.live.st.HasAgent("pi:run") {
		t.Fatal("protected running row lost")
	}
	for i := range wslive.FinishedAgentCap {
		if id := fmt.Sprintf("pi:f%d", i); !parent.live.st.HasAgent(id) {
			t.Fatalf("newest-window row %s missing", id)
		}
	}
	if parent.live.st.HasAgent("pi:old") {
		t.Fatal("known idle row outside the newest window not evicted")
	}
}

// A parked (nonresident) row with a surviving live exec job is protected:
// it stays selected and reports Alive even as the oldest idle row.
func TestSeedSpawnRowsParkedLiveExecSelected(t *testing.T) {
	r, parent := seedTestTree(t, Options{})
	pref := &ParentRef{Kind: ParentConversation, ReplyID: "parent"}
	if r.parked == nil {
		r.parked = map[string]bool{}
	}
	if r.closedIndex == nil {
		r.closedIndex = map[string]closedSummary{}
	}
	r.parked["parked"] = true
	r.closedIndex["parked"] = closedSummary{wsKey: "parked-key", state: State{
		ID: "parked", Backend: "pi", Status: StatusIdle, Label: "parked", CreatedAt: "a", Parent: pref}}
	r.indexChildLocked(Record{ReplyID: "parked", Parent: pref})
	counts := map[string]int{"parked": 1}
	r.exec.live.Store(&counts)
	for i := range wslive.FinishedAgentCap {
		addSeedChild(r, fmt.Sprintf("f%d", i), "parent", fmt.Sprintf("b%d", i))
	}

	seedNow(parent)
	row, ok := seedRow(parent, "pi:parked")
	if !ok {
		t.Fatal("parked LiveExec row omitted")
	}
	if !row.Alive {
		t.Fatalf("parked LiveExec row not alive: %+v", row)
	}
	for i := range wslive.FinishedAgentCap {
		if id := fmt.Sprintf("pi:f%d", i); !parent.live.st.HasAgent(id) {
			t.Fatalf("newest-window row %s missing", id)
		}
	}
}
