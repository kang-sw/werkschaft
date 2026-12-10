package wsagent

import (
	"fmt"
	"io"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

// spawnSeedEvents is one seedSpawnRows pass over n descendants: a third
// running, the rest idle (done rows), every tenth a nested child, each with
// its own response evidence window.
func spawnSeedEvents(n int) []wslive.Event {
	var out []wslive.Event
	for i := range n {
		st := State{ID: fmt.Sprintf("c%03d", i), Backend: "pi", Status: StatusIdle, Label: fmt.Sprintf("child %d", i), Model: "m"}
		if i%3 == 0 {
			st.Status = StatusRunning
		}
		if i >= 10 && i%10 == 0 {
			st.Parent = &ParentRef{Kind: ParentConversation, ReplyID: fmt.Sprintf("c%03d", i/10)}
		}
		for j := range 2 {
			st.Observations = append(st.Observations, wslive.ModelObservation{ID: fmt.Sprintf("c%d-o%d", i, j), Model: "m", Source: "pi.assistant", At: int64(1_000 + i*10 + j)})
		}
		out = append(out, SpawnAgentEvents(st, fmt.Sprintf("child-key-%d", i))...)
	}
	return out
}

// cacheSlot publishes into a dashboard snapshot cache, as the daemon's
// hosted slot does.
type cacheSlot struct {
	cache *wsdashboard.SnapshotCache
	dir   string
}

func (s *cacheSlot) Publish(snap wslive.Snapshot) { s.cache.SetLive(s.dir, "r-beat", snap) }
func (*cacheSlot) RingAppended()                  {}
func (*cacheSlot) Close()                         {}

func benchWriter(b *testing.B, clock *time.Time) *liveWriter {
	b.Helper()
	w := newLiveWriter(b.TempDir(), "lead-key", "pi", func() time.Time { return *clock }, io.Discard)
	for _, ev := range spawnSeedEvents(200) {
		w.applyQuiet(ev)
	}
	return w
}

// BenchmarkSeedSpawnRowsRetain is one seedSpawnRows pass of 200
// descendants' events over the rows a previous pass left.
func BenchmarkSeedSpawnRowsRetain(b *testing.B) {
	events := spawnSeedEvents(200)
	b.Run("sequential", func(b *testing.B) {
		clock := time.UnixMilli(1_000_000)
		w := benchWriter(b, &clock)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			for _, ev := range events {
				w.applyQuiet(ev)
			}
		}
	})
	b.Run("batch", func(b *testing.B) {
		clock := time.UnixMilli(1_000_000)
		w := benchWriter(b, &clock)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			w.applyQuietBatch(events)
		}
	})
}

// TestApplyQuietBatchMatchesApplyQuiet pins the seeding batch to per-event
// applyQuiet: the same snapshot, running native count, and persisted
// evidence after each pass, over a roster that overflows both retention caps
// and changes between passes (statuses flip, rows nest, native rows run).
func TestApplyQuietBatchMatchesApplyQuiet(t *testing.T) {
	t.Parallel()
	clock := time.UnixMilli(1_000_000)
	now := func() time.Time { return clock }
	seqDir, batDir := t.TempDir(), t.TempDir()
	seq := newLiveWriter(seqDir, "lead-key", "pi", now, io.Discard)
	bat := newLiveWriter(batDir, "lead-key", "pi", now, io.Discard)
	for pass := range 4 {
		events := spawnSeedEvents(120 + pass*30)
		for i := range events {
			if (i+pass)%17 == 0 && events[i].Status == wslive.StatusRunning {
				events[i].Status = wslive.StatusDone
			}
		}
		events = append(events,
			wslive.Event{Kind: wslive.KindAgent, AgentID: "native-a", Status: wslive.StatusRunning},
			wslive.Event{Kind: wslive.KindAgent, AgentID: "c001", Status: []string{wslive.StatusRunning, wslive.StatusDone}[pass%2]},
			wslive.Event{Kind: wslive.KindAgent, AgentID: "pi:c002", AgentKind: wslive.AgentKindPi, Status: "bogus"})
		for _, ev := range events {
			seq.applyQuiet(ev)
		}
		bat.applyQuietBatch(events)
		clock = clock.Add(time.Second)
		a, b := seq.st.Snapshot(clock.UnixMilli()), bat.st.Snapshot(clock.UnixMilli())
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("pass %d: snapshots differ", pass)
		}
		if seq.runningNativeAgents.Load() != bat.runningNativeAgents.Load() || !bat.hasRunningNativeAgents() {
			t.Fatalf("pass %d: running native %d != %d", pass, seq.runningNativeAgents.Load(), bat.runningNativeAgents.Load())
		}
		seqObs, _ := wslive.ReadObserved(seqDir)
		batObs, _ := wslive.ReadObserved(batDir)
		if len(seqObs) == 0 || !reflect.DeepEqual(seqObs, batObs) {
			t.Fatalf("pass %d: persisted evidence differs (%d vs %d)", pass, len(seqObs), len(batObs))
		}
	}
}

// TestFlushSnapshotIdleHeartbeatPublishes pins the hosted heartbeat around
// the slot's dedupe: an unchanged beat still serves the new updatedAt and
// writes no file, and a change after it is served as a change.
func TestFlushSnapshotIdleHeartbeatPublishes(t *testing.T) {
	t.Parallel()
	clock := time.UnixMilli(1_000_000)
	dir := t.TempDir()
	w := newLiveWriter(dir, "lead-key", "pi", func() time.Time { return clock }, io.Discard)
	writes := 0
	write := w.writeSnapshotFile
	w.writeSnapshotFile = func(path string, raw []byte, mode os.FileMode) error {
		writes++
		return write(path, raw, mode)
	}
	cache := &wsdashboard.SnapshotCache{}
	stateDir := t.TempDir()
	w.setSlot(&cacheSlot{cache: cache, dir: stateDir})
	w.applyQuietBatch(spawnSeedEvents(20))
	w.forceSnapshot()
	base := writes
	for range 3 {
		clock = clock.Add(wslive.HeartbeatInterval)
		w.heartbeatSnapshot()
		got := cache.Snapshot(stateDir, "r-beat")
		if got == nil || got.UpdatedAt != clock.UnixMilli() {
			t.Fatalf("heartbeat served %v, want updatedAt %d", got, clock.UnixMilli())
		}
	}
	if writes != base {
		t.Fatalf("idle heartbeats wrote %d files", writes-base)
	}
	clock = clock.Add(wslive.HeartbeatInterval)
	w.applyQuiet(wslive.Event{Kind: wslive.KindAgent, AgentID: "pi:c000", AgentKind: wslive.AgentKindPi, Status: wslive.StatusDone, Label: "renamed"})
	w.heartbeatSnapshot()
	got := cache.Snapshot(stateDir, "r-beat")
	found := false
	for _, a := range got.Agents {
		found = found || (a.ID == "pi:c000" && a.Label == "renamed" && a.Status == wslive.StatusDone)
	}
	if !found || got.UpdatedAt != clock.UnixMilli() {
		t.Fatalf("a change after idle beats was not served: %+v", got.Agents)
	}
	if writes == base {
		t.Fatal("a changed heartbeat wrote no snapshot")
	}
}

// BenchmarkFlushSnapshotIdleHeartbeat is one hosted heartbeat of an idle
// session: nothing changed, so only updatedAt reaches the live slot and the
// disk write is skipped.
func BenchmarkFlushSnapshotIdleHeartbeat(b *testing.B) {
	clock := time.UnixMilli(1_000_000)
	w := benchWriter(b, &clock)
	w.setSlot(&cacheSlot{cache: &wsdashboard.SnapshotCache{}, dir: b.TempDir()})
	w.forceSnapshot()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		clock = clock.Add(wslive.HeartbeatInterval)
		w.heartbeatSnapshot()
	}
}
