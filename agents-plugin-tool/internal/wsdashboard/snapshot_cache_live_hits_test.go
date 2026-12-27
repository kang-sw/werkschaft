package wsdashboard

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// TestSnapshotCacheLiveHits: every read served from a hosted copy counts one
// live hit and no file-cache hit or miss; disk reads and memory inspections
// count none.
func TestSnapshotCacheLiveHits(t *testing.T) {
	if got := (*SnapshotCache)(nil).LiveHits(); got != 0 {
		t.Fatalf("nil cache LiveHits = %d", got)
	}
	dir, id := t.TempDir(), "livehits"
	if err := os.MkdirAll(SessionDir(dir, id), 0o755); err != nil {
		t.Fatal(err)
	}
	writeSnapshot(t, dir, id, &wslive.Snapshot{SchemaVersion: 1, UpdatedAt: 1000})
	c := &SnapshotCache{}
	if c.Snapshot(dir, id) == nil || c.Snapshot(dir, id) == nil || c.FreshSnapshot(dir, id) == nil {
		t.Fatal("disk snapshot not read")
	}
	if hits, misses := c.Counts(); c.LiveHits() != 0 || hits == 0 || misses == 0 {
		t.Fatalf("disk reads: live=%d hits=%d misses=%d", c.LiveHits(), hits, misses)
	}

	second := &SnapshotCache{}
	path := wslive.SnapshotPath(SessionDir(dir, id))
	for _, step := range []struct {
		name           string
		folded, shared bool
	}{{name: "folded", folded: true}, {name: "unfolded"}, {name: "shared", folded: true, shared: true}} {
		t.Run(step.name, func(t *testing.T) {
			c, second = &SnapshotCache{}, &SnapshotCache{}
			live, _ := c.publishLive(dir, id, wslive.Snapshot{SchemaVersion: 1, UpdatedAt: 2000}, step.folded)
			second.SetLiveParsed(dir, id, live)
			if step.shared {
				c.shareObserved(dir, id)
			}
			if _, served := c.foldedCopy(path); served != (step.folded && !step.shared) {
				t.Fatalf("foldedCopy served = %t", served)
			} else if served != (c.LiveHits() == 1) {
				t.Fatalf("foldedCopy served = %t counted %d", served, c.LiveHits())
			}
			before := c.LiveHits()
			expect := func(read string, want int64) {
				t.Helper()
				if got := c.LiveHits() - before; got != want {
					t.Fatalf("%s counted %d live hits, want %d", read, got, want)
				}
				before = c.LiveHits()
			}
			if c.Snapshot(dir, id) == nil {
				t.Fatal("no snapshot")
			}
			expect("Snapshot", 1)

			io := wsstate.FileIOCounters()["file_io_total"]
			c.snapshotWithoutObserved(dir, id)
			expect("snapshotWithoutObserved", 1)
			c.FreshSnapshot(dir, id)
			expect("FreshSnapshot", 1)
			if step.folded && !step.shared {
				c.Snapshot(dir, id)
				expect("folded Snapshot", 1)
			}
			if got := wsstate.FileIOCounters()["file_io_total"] - io; got != 0 {
				t.Fatalf("live reads made %d file operations", got)
			}

			if c.lastKnown(dir, id) == nil || !c.hasLive(dir, id) {
				t.Fatal("live copy not held")
			}
			expect("inspection", 0)
			second.FreshSnapshot(dir, id)
			if second.LiveHits() != 1 {
				t.Fatalf("second cache LiveHits = %d", second.LiveHits())
			}
			for _, cache := range []*SnapshotCache{c, second} {
				if hits, misses := cache.Counts(); hits != 0 || misses != 0 {
					t.Fatalf("live reads counted in Counts: %d, %d", hits, misses)
				}
			}
		})
	}
}

func liveHitsRailRow(t *testing.T, view RailView, id string) RailRow {
	t.Helper()
	var lists [][]RailRow
	for _, ws := range view.Workspaces {
		lists = append(lists, ws.Sessions, ws.Ended)
		for _, wt := range ws.Worktrees {
			lists = append(lists, wt.Sessions, wt.Ended)
		}
	}
	for _, list := range lists {
		for _, row := range list {
			if row.ReplyID == id {
				return row
			}
		}
	}
	t.Fatalf("no rail row %s", id)
	return RailRow{}
}

// TestSnapshotCacheLiveHitsHostedRail: rail renders of hosted sessions count
// live hits, show the published state, and both metric routes report them.
func TestSnapshotCacheLiveHitsHostedRail(t *testing.T) {
	f := startPageFixture(t)
	snap := func(phase string) wslive.Snapshot {
		return wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 30000,
			Lead: wslive.Lead{Activity: wslive.Activity{Phase: phase}}}
	}
	slot, ok := f.d.OpenHostedSlot(SessionDir(f.dir, "livesession"))
	if !ok {
		t.Fatal("OpenHostedSlot failed")
	}
	t.Cleanup(slot.Close)
	slot.(ObservedFoldSlot).FoldsObserved()
	slot.Publish(snap(wslive.PhaseReplying))
	f.d.snapshots.SetLive(f.dir, "boardsession", snap(wslive.PhaseReplying))

	reader := f.d.pages()
	reader.freshRailSnapshots = true
	for i := 0; i < 2; i++ {
		before := f.d.snapshots.LiveHits()
		view := f.d.railBaseView(reader)
		if got := f.d.snapshots.LiveHits() - before; got < 2 {
			t.Fatalf("render %d counted %d live hits, want one per hosted session", i, got)
		}
		if !liveHitsRailRow(t, view, "livesession").Working {
			t.Fatal("replying session is not working")
		}
	}

	slot.Publish(snap(wslive.PhasePermission))
	if liveHitsRailRow(t, f.d.railBaseView(f.d.pages()), "livesession").Working {
		t.Fatal("rail kept the replaced state")
	}

	check := func(route string, read func() map[string]int64) {
		t.Helper()
		before := f.d.snapshots.LiveHits()
		got := read()
		after := f.d.snapshots.LiveHits()
		if v := got["snapshot_cache_live_hits"]; v == 0 || v < before || v > after {
			t.Fatalf("%s snapshot_cache_live_hits = %d, want %d..%d", route, v, before, after)
		}
		for _, k := range []string{"snapshot_cache_hits", "snapshot_cache_misses"} {
			if _, ok := got[k]; !ok {
				t.Fatalf("%s lacks %s", route, k)
			}
		}
	}
	check("self metrics", func() map[string]int64 { return f.d.selfMetricsSubsystems().Streams })
	check("pprof streams", func() map[string]int64 {
		w := httptest.NewRecorder()
		f.d.serveStreams(w, httptest.NewRequest("GET", "/debug/pprof/streams", nil))
		var out map[string]int64
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	})
}

// TestRailFreshRailSnapshots: a single-target fresh reader leaves the other
// rail sessions' cached inputs alone; the all-session read-through and the
// hiring roster read every one again.
func TestRailFreshRailSnapshots(t *testing.T) {
	f := startPageFixture(t)
	ids := []string{"livesession", "boardsession"}
	writeSnapshot(t, f.dir, "boardsession", &wslive.Snapshot{SchemaVersion: 1})
	for _, id := range ids {
		ageFile(t, wslive.SnapshotPath(SessionDir(f.dir, id)), time.Hour)
	}
	reads := map[string]int{}
	f.d.railInputs.mu.Lock()
	f.d.railInputs.onRead = func(id string) { reads[id]++ }
	f.d.railInputs.mu.Unlock()
	f.d.railBaseView(f.d.pages())
	f.d.railBaseView(f.d.pages())

	sequences := func() (out [2]uint64) {
		for i, id := range ids {
			out[i] = f.d.snapshots.usageSeqFor(f.dir, id)
		}
		return out
	}
	clear(reads)
	seq := sequences()
	_, misses := f.d.snapshots.Counts()
	single := f.d.pages()
	single.freshSnapshots = true
	f.d.railBaseView(single)
	if _, got := f.d.snapshots.Counts(); got != misses || len(reads) != 0 || sequences() != seq {
		t.Fatalf("single-target fresh reader re-read the rail: reads=%v misses %d->%d", reads, misses, got)
	}

	through := func(name string, render func()) {
		t.Helper()
		clear(reads)
		seq := sequences()
		render()
		next := sequences()
		for i, id := range ids {
			if reads[id] != 1 || next[i] == seq[i] {
				t.Fatalf("%s did not read %s through: reads=%v", name, id, reads)
			}
		}
	}
	through("freshRailSnapshots", func() {
		reader := f.d.pages()
		reader.freshRailSnapshots = true
		f.d.railBaseView(reader)
	})
	through("sessionRoster", func() {
		if _, err := f.d.sessionRoster("livesession"); err != nil {
			t.Fatal(err)
		}
	})
}
