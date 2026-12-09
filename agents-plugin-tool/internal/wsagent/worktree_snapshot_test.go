package wsagent

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWorktreeChildrenSnapshotKeepsRealChildParked(t *testing.T) {
	h, _ := agentHarness(t, func(o *Options) { o.ParkIdleChildren = true })
	id, proc := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "finish", Tier: "small", Authority: "read-only"})
	proc.reply("done")
	wstestutil.Wait(t, "child settled", func() (bool, string) {
		rec := h.record(id)
		return rec.LastTurn != nil && !rec.TurnOpen, "waiting for final turn record"
	})
	h.asleep(id)
	wstestutil.Wait(t, "child parked", func() (bool, string) {
		return h.runner.isParked(id) && !h.runner.residentConv(id), "waiting for loop retirement"
	})
	check := func() {
		t.Helper()
		r := h.runner
		r.mu.Lock()
		gen := r.convGen[id]
		summary := r.closedIndex[id]
		watch := r.parkStop[id]
		cursor := r.parkedSlotCursor[id]
		r.mu.Unlock()
		target := canonicalWorktreePath(h.root)
		before := wsstate.FileIOCounters()["file_io_total"]
		for range 20 {
			children := r.WorktreeChildrenSnapshot(target)
			if len(children) != 1 || children[0].Address != AgentAddress(id) || children[0].State != AgentWaiting || children[0].Live {
				t.Fatalf("parked snapshot=%+v", children)
			}
		}
		if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
			t.Fatalf("diagnostic occupancy added %d file operations", delta)
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		if !r.parked[id] || r.convs[id] != nil || r.unparking[id] != nil || r.convGen[id] != gen || !reflect.DeepEqual(r.closedIndex[id], summary) || r.parkedSlotCursor[id] != cursor || (r.parkStop[id] == nil) != (watch == nil) {
			t.Fatal("diagnostics mutated parked metadata or rehydrated its loop")
		}
	}
	check()
	// Cold startup must retain its already-resolved binding too.
	h.runner.Close()
	h.start()
	if !h.runner.isParked(id) || h.runner.residentConv(id) {
		t.Fatal("startup did not leave the settled child parked")
	}
	check()
}

func TestWorktreeChildrenSnapshotRetainsCanonicalParkedBinding(t *testing.T) {
	r := NewRunner(Options{Dir: t.TempDir()})
	t.Cleanup(r.Close)
	target, elsewhere := canonicalWorktreePath(t.TempDir()), canonicalWorktreePath(t.TempDir())
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(target, alias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	created := time.Unix(1700000000, 100)
	rec := Record{ReplyID: "parked", Root: alias, Parent: &leadParent, Backend: BackendClaude,
		CreatedAt: created.UTC().Format(time.RFC3339), CreatedUnixNano: created.UnixNano()}
	r.loadParked(rec)
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, alias); err != nil {
		t.Fatal(err)
	}
	// Summary refreshes preserve binding spellings, and the release comparison
	// keeps the record's subsecond creation instant.
	r.mu.Lock()
	r.storeClosedLocked(rec, r.parkedState(rec))
	r.mu.Unlock()
	r.noteCheckoutRelease(target, time.Unix(1700000000, 50))
	before := wsstate.FileIOCounters()["file_io_total"]
	children := r.WorktreeChildrenSnapshot(target)
	if len(children) != 1 || children[0].BoundBeforeRelease {
		t.Fatalf("retained alias/nanosecond binding lost: %+v", children)
	}
	if got := r.WorktreeChildrenSnapshot(elsewhere); len(got) != 0 {
		t.Fatalf("snapshot re-resolved the changed symlink: %+v", got)
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("retained-path snapshots added %d file operations", delta)
	}
	r.noteCheckoutRelease(target, time.Unix(1700000000, 150))
	if children = r.WorktreeChildrenSnapshot(target); len(children) != 1 || !children[0].BoundBeforeRelease {
		t.Fatalf("cached release not reflected: %+v", children)
	}
}

func TestWorktreeChildrenSnapshotIncludesResidentAndRetainedProcessMetadata(t *testing.T) {
	target := canonicalWorktreePath(t.TempDir())
	rec := Record{ReplyID: "resident", Root: target, Cwd: target, Parent: &leadParent, CreatedAt: "2026-12-09T00:00:00Z", HolderID: "live-holder", HostPID: 42}
	r := NewRunner(Options{Dir: t.TempDir()})
	t.Cleanup(r.Close)
	r.mu.Lock()
	r.convs[rec.ReplyID] = &conv{r: r, rec: rec, canonRoot: target, canonCwd: target, turn: true}
	r.retiredPiBindings = map[string]retiredPiBinding{"retired": {root: target, createdAt: "2026-12-08T00:00:00Z", child: BoundWorktreeChild{Address: "id:retired", State: AgentRunning, Live: true}}}
	r.deadBindings = map[string]deadBindingOccupancy{"dead": {root: target, rec: Record{ReplyID: "dead", Parent: &leadParent, CreatedAt: "2026-12-07T00:00:00Z", HolderID: "stopping"}}}
	r.mu.Unlock()
	// Remove the manually built resident before Close tries to stop its loop.
	t.Cleanup(func() { r.mu.Lock(); delete(r.convs, rec.ReplyID); r.mu.Unlock() })
	before := wsstate.FileIOCounters()["file_io_total"]
	got := r.WorktreeChildrenSnapshot(target)
	if len(got) != 3 || got[0].Address != "id:dead" || got[1].Address != "id:retired" || got[2].Address != "id:resident" || got[2].State != AgentRunning || got[2].PID != 42 || !got[2].Live {
		t.Fatalf("resident/retained occupancy=%+v", got)
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("resident snapshots added %d file operations", delta)
	}
}
