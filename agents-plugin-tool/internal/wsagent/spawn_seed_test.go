package wsagent

import (
	"encoding/json"
	"io"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// seedTestTree builds a bare runner with a resident parent conv whose live
// writer seeds spawn rows, mirroring the spawn_selection_test fixtures.
func seedTestTree(t *testing.T, opts Options) (*Runner, *conv) {
	t.Helper()
	r := NewRunner(opts)
	parent := &conv{r: r, rec: Record{ReplyID: "parent"}, live: newLiveWriter(t.TempDir(), "parent-key", "pi", r.opts.Now, io.Discard)}
	r.convs["parent"] = parent
	return r, parent
}

func addSeedChild(r *Runner, id, parentID, createdAt string) *conv {
	c := &conv{r: r, rec: Record{ReplyID: id, WSKey: id + "-key", CreatedAt: createdAt,
		Parent: &ParentRef{Kind: ParentConversation, ReplyID: parentID}}}
	r.convs[id] = c
	r.indexChildLocked(c.rec)
	return c
}

func seedNow(parent *conv) {
	parent.spawnDirty = true
	parent.spawnNext = time.Time{}
	parent.seedSpawnRows()
}

func seedRow(parent *conv, id string) (wslive.Agent, bool) {
	for _, a := range parent.live.st.Snapshot(1_000_000).Agents {
		if a.ID == id {
			return a, true
		}
	}
	return wslive.Agent{}, false
}

// An eligible identical pass must not re-apply (writer revision frozen),
// while a changed projection must go through again.
func TestSeedSpawnRowsIdenticalBatchSkipsApply(t *testing.T) {
	r, parent := seedTestTree(t, Options{})
	child := addSeedChild(r, "kid", "parent", "a")
	child.rec.Label = "original"

	seedNow(parent)
	rev := parent.live.stateRev
	if !parent.live.seedPrevValid {
		t.Fatal("first seed did not retain its projection")
	}
	seedNow(parent)
	seedNow(parent)
	if parent.live.stateRev != rev {
		t.Fatalf("identical seeds re-applied: rev %d -> %d", rev, parent.live.stateRev)
	}
	if row, ok := seedRow(parent, "pi:kid"); !ok || row.Label != "original" {
		t.Fatalf("seeded row = %+v ok=%v", row, ok)
	}

	child.rec.Label = "renamed"
	seedNow(parent)
	if parent.live.stateRev == rev {
		t.Fatal("changed projection was skipped")
	}
	if row, ok := seedRow(parent, "pi:kid"); !ok || row.Label != "renamed" {
		t.Fatalf("changed row = %+v ok=%v", row, ok)
	}
}

// External divergence (a changed row, then an evicted row) must defeat the
// identical-batch skip even when the seed projection itself is unchanged:
// the row re-enters and the writer revision advances.
func TestSeedSpawnRowsExternalEvictionAndChangeReenter(t *testing.T) {
	r, parent := seedTestTree(t, Options{})
	child := addSeedChild(r, "kid", "parent", "a")
	child.rec.Label = "original"
	seedNow(parent)
	if row, ok := seedRow(parent, "pi:kid"); !ok || row.Label != "original" {
		t.Fatalf("seeded row = %+v ok=%v", row, ok)
	}

	// External writer changes the row in place (same seed projection).
	parent.live.applyQuiet(wslive.Event{Kind: wslive.KindAgent, AgentID: "pi:kid",
		AgentKind: wslive.AgentKindPi, Status: wslive.StatusDone, Label: "external"})
	rev := parent.live.stateRev
	seedNow(parent)
	if parent.live.stateRev == rev {
		t.Fatal("externally changed row kept the identical-batch skip")
	}
	if row, ok := seedRow(parent, "pi:kid"); !ok || row.Label != "original" {
		t.Fatalf("row after external change = %+v ok=%v", row, ok)
	}

	// External eviction drops the row entirely; the next seed restores it.
	if !parent.live.st.EvictSpawnRows([]string{"pi:kid"}) {
		t.Fatal("external eviction did not drop the row")
	}
	rev = parent.live.stateRev
	seedNow(parent)
	if parent.live.stateRev == rev {
		t.Fatal("externally evicted row kept the identical-batch skip")
	}
	if _, ok := seedRow(parent, "pi:kid"); !ok {
		t.Fatal("evicted row did not re-enter on reseed")
	}
}

// Compaction seeding runs before the identical-batch check: a rewound child
// counter is restored from the held row even on a skipped pass.
func TestSeedSpawnRowsIdenticalSkipStillSeedsCompactions(t *testing.T) {
	r, parent := seedTestTree(t, Options{})
	child := addSeedChild(r, "kid", "parent", "a")
	child.cmpCount, child.cmpLast = 2, wslive.CompactOriginAuto

	seedNow(parent)
	if row, ok := seedRow(parent, "pi:kid"); !ok || row.Compactions != 2 {
		t.Fatalf("seeded row = %+v ok=%v", row, ok)
	}
	rev := parent.live.stateRev

	child.mu.Lock()
	child.cmpCount, child.cmpLast = 0, ""
	child.mu.Unlock()
	seedNow(parent)
	if parent.live.stateRev != rev {
		t.Fatalf("identical projection re-applied: rev %d -> %d", rev, parent.live.stateRev)
	}
	if n, origin := child.compactionCount(); n != 2 || origin != wslive.CompactOriginAuto {
		t.Fatalf("compaction seeding lost on skipped pass: %d %q", n, origin)
	}
}

// Known-closed hydration is scheduled on every seed pass, independent of the
// identical-batch skip, and coalesces while a read is in flight.
func TestClosedHydrationIdenticalSkipReschedules(t *testing.T) {
	entered := make(chan struct{}, 4)
	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	var reads atomic.Int64
	r, parent := seedTestTree(t, Options{Dir: t.TempDir(), closedSnapshotRead: func(string) {
		if reads.Add(1) == 1 {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-release
			return
		}
		select {
		case entered <- struct{}{}:
		default:
		}
	}})

	rec := Record{ReplyID: "closedkid", WSKey: "closedkid-key", Backend: BackendPi, Root: r.opts.Dir,
		CreatedAt: "a", ClosedAt: "2026-01-01T00:00:00Z",
		Parent: &ParentRef{Kind: ParentConversation, ReplyID: "parent"}}
	r.mu.Lock()
	if r.closedIndex == nil {
		r.closedIndex = map[string]closedSummary{}
	}
	r.storeClosedLocked(rec, closedState(rec))
	r.indexChildLocked(rec)
	r.mu.Unlock()
	// The row is already displayed, so the closed child is known.
	parent.live.applyQuietBatch(SpawnAgentEvents(closedState(rec), rec.WSKey))

	seedNow(parent)
	rev := parent.live.stateRev
	wstestutil.WaitSignal(t, "first hydration read", entered)

	// Identical pass: apply is skipped, hydration stays coalesced in flight.
	seedNow(parent)
	if parent.live.stateRev != rev {
		t.Fatalf("identical closed seed re-applied: rev %d -> %d", rev, parent.live.stateRev)
	}
	if got := reads.Load(); got != 1 {
		t.Fatalf("in-flight hydration duplicated: reads=%d", got)
	}

	once.Do(func() { close(release) })
	wstestutil.Wait(t, "hydration completes", func() (bool, string) {
		r.mu.Lock()
		defer r.mu.Unlock()
		return !r.closedHydrationPending["closedkid"] && !r.closedHydrationRunning, "worker still running"
	})

	// Rewind the summary to cold: the next identical seed must schedule a
	// fresh hydration even though its apply is skipped.
	r.mu.Lock()
	s := r.closedIndex["closedkid"]
	s.hydrated = false
	r.closedIndex["closedkid"] = s
	r.mu.Unlock()
	seedNow(parent)
	wstestutil.WaitSignal(t, "second hydration read", entered)
	if got := reads.Load(); got != 2 {
		t.Fatalf("identical seed did not reschedule hydration: reads=%d", got)
	}
	wstestutil.Wait(t, "second hydration completes", func() (bool, string) {
		r.mu.Lock()
		defer r.mu.Unlock()
		return !r.closedHydrationPending["closedkid"] && !r.closedHydrationRunning, "worker still running"
	})
	if _, ok := seedRow(parent, "pi:closedkid"); !ok {
		t.Fatal("known closed row lost")
	}
}

// The lifecycle row event carries a non-nil empty Batches (clear), while
// observation events carry nil Batches (keep): a child batch survives its
// observation events in the same pass and clears when the child drops it.
func TestSeedSpawnRowsBatchesEmptyClearsNilKeeps(t *testing.T) {
	r, parent := seedTestTree(t, Options{})
	child := addSeedChild(r, "kid", "parent", "a")
	child.batches = []wslive.BatchView{{Epoch: "ep", Seq: 1, ToolNames: []string{"do"}, CallCount: 1, StartedAt: 1, EndedAt: 2}}
	child.observations = []wslive.ModelObservation{{ID: "o1", Model: "m", Source: "pi.assistant", At: 9}}

	seedNow(parent)
	row, ok := seedRow(parent, "pi:kid")
	if !ok || len(row.Batches) != 1 {
		t.Fatalf("seeded batches = %+v ok=%v", row.Batches, ok)
	}
	rev := parent.live.stateRev

	child.batches = nil
	seedNow(parent)
	if parent.live.stateRev == rev {
		t.Fatal("batch-clearing projection was skipped")
	}
	row, ok = seedRow(parent, "pi:kid")
	if !ok || len(row.Batches) != 0 {
		t.Fatalf("batches after clear = %+v ok=%v", row.Batches, ok)
	}
}

// Projection-cache parity on a nontrivial batch (observations, batches,
// pointers, compaction): a stored projection compares unchanged, any
// evidence/revision/row divergence defeats it, nil-vs-empty Batches differ,
// and an over-budget batch is never retained.
func TestSpawnSeedProjectionCacheBudgetAndParity(t *testing.T) {
	clock := time.UnixMilli(1_000_000)
	now := func() time.Time { return clock }
	tokens, tps, obsTps := 1234.0, 5.5, 6.5
	st := State{ID: "kid", Backend: "pi", Status: StatusRunning, Label: "kid-label",
		Model: "m1", Effort: "high", ContextTokens: &tokens, OutputTps: &tps,
		ContextWindow: 200_000, ContextCompaction: &wslive.UsageCompaction{Soft: 10, Hard: 20, Milestones: []int64{1, 2}},
		Compactions: 2, CompactOrigin: wslive.CompactOriginAuto, CompactionWarnings: 1,
		ActivityStartedAt: 3, ActiveMs: 4, TurnStartedAt: 5, LastTurnStartedAt: 6,
		BackgroundTasks: 2, Holding: true, Process: true,
		Batches:      []wslive.BatchView{{Epoch: "ep", Seq: 7, ToolNames: []string{"do"}, CallCount: 1, StartedAt: 5, EndedAt: 6}},
		Observations: []wslive.ModelObservation{{ID: "o1", Model: "m1", Source: "pi.assistant", At: 9, OutputTps: &obsTps}},
		Parent:       &ParentRef{Kind: ParentConversation, ReplyID: "parent"}}
	events := SpawnAgentEvents(st, "kid-key")
	if len(events) != 2 || events[0].Batches == nil || events[1].Batches != nil {
		t.Fatalf("projection shape: %d events, batches nil=%v/%v", len(events), events[0].Batches == nil, events[1].Batches == nil)
	}

	rowsOf := func(w *liveWriter) map[string]wslive.AgentRow {
		out := map[string]wslive.AgentRow{}
		for _, row := range w.st.AgentRows() {
			out[row.ID] = row
		}
		return out
	}

	// Parity: one writer applies once; another applies, stores, and skips —
	// both snapshots are identical.
	a := newLiveWriter(t.TempDir(), "lead-key", "pi", now, io.Discard)
	b := newLiveWriter(t.TempDir(), "lead-key", "pi", now, io.Discard)
	a.applyQuietBatch(events)
	b.applyQuietBatch(events)
	b.storeSeedProjection(events)
	if !b.seedPrevValid {
		t.Fatal("nontrivial projection not retained")
	}
	if !b.seedProjectionUnchanged(events, false, rowsOf(b), false) {
		t.Fatal("stored nontrivial projection not unchanged")
	}
	if got, want := b.st.Snapshot(clock.UnixMilli()), a.st.Snapshot(clock.UnixMilli()); !reflect.DeepEqual(got, want) {
		t.Fatalf("skip parity snapshot differs:\n got %+v\nwant %+v", got, want)
	}

	// Evidence divergence: pointer value, then nil-vs-empty Batches on the
	// observation event, then eviction/restore fences and revision drift.
	mut := append([]wslive.Event(nil), events...)
	tok := tokens + 1
	mut[0] = events[0]
	mut[0].ContextTokens = &tok
	if b.seedProjectionUnchanged(mut, false, rowsOf(b), false) {
		t.Fatal("changed context tokens compared unchanged")
	}
	mut[0] = events[0]
	mut[1] = events[1]
	mut[1].Batches = []json.RawMessage{}
	if b.seedProjectionUnchanged(mut, false, rowsOf(b), false) {
		t.Fatal("nil Batches compared equal to empty Batches")
	}
	if b.seedProjectionUnchanged(events, true, rowsOf(b), false) {
		t.Fatal("evicted pass compared unchanged")
	}
	if b.seedProjectionUnchanged(events, false, rowsOf(b), true) {
		t.Fatal("restore-miss pass compared unchanged")
	}
	b.stateRev++
	if b.seedProjectionUnchanged(events, false, rowsOf(b), false) {
		t.Fatal("revision drift compared unchanged")
	}
	b.stateRev--

	// Row divergence: the held rows no longer match the writer's rows.
	rows := rowsOf(b)
	for id, row := range rows {
		row.Compactions++
		rows[id] = row
	}
	if b.seedProjectionUnchanged(events, false, rows, false) {
		t.Fatal("diverged AgentRows compared unchanged")
	}

	// Budget: an over-budget batch is not retained, so nothing can skip.
	big := append([]wslive.Event(nil), events...)
	big[0] = events[0]
	big[0].Batches = []json.RawMessage{json.RawMessage(strings.Repeat("x", seedEvidenceBudget+1))}
	b.storeSeedProjection(big)
	if b.seedPrevValid {
		t.Fatal("over-budget projection retained")
	}
	if b.seedProjectionUnchanged(events, false, rowsOf(b), false) {
		t.Fatal("unchanged reported without a retained projection")
	}
}
