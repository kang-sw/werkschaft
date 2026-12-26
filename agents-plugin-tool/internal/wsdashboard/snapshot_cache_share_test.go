package wsdashboard

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// shareSource is a shareBenchHolder that counts the copies it is handed.
type shareSource struct {
	shareBenchHolder
	sets int
}

var _ LiveSnapshotHolder = (*shareSource)(nil)

func (s *shareSource) SetLiveSnapshot(stateDir, replyID string, live LiveSnapshot) {
	s.sets++
	s.shareBenchHolder.SetLiveSnapshot(stateDir, replyID, live)
}

type shareFixture struct {
	d      *Daemon
	src    *shareSource
	dir    string
	parses int // across both caches
}

func newShareFixture(t *testing.T) *shareFixture {
	t.Helper()
	f := &shareFixture{src: &shareSource{}, dir: t.TempDir()}
	stats := &streamStats{}
	f.d = &Daemon{dir: f.dir, snapshots: &SnapshotCache{}, source: agentSessions{inner: f.src}, stats: stats, broker: newBroker(stats)}
	count := func(raw []byte) (parsedSnapshot, error) {
		f.parses++
		return parseSnapshot(raw)
	}
	f.d.snapshots.parse = count
	f.src.cache.parse = count
	return f
}

func (f *shareFixture) open(t *testing.T, reply string) *daemonLiveSlot {
	t.Helper()
	slot, ok := f.d.OpenHostedSlot(SessionDir(f.dir, reply))
	if !ok {
		t.Fatal("OpenHostedSlot failed")
	}
	t.Cleanup(slot.Close)
	return slot.(*daemonLiveSlot)
}

// held is cache's current wrapper for reply, nil when it has none.
func (f *shareFixture) held(cache *SnapshotCache, reply string) *parsedSnapshot {
	cache.liveMu.Lock()
	defer cache.liveMu.Unlock()
	return cache.live[wslive.SnapshotPath(SessionDir(f.dir, reply))]
}

func shareJSON(t testing.TB, v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		t.Error(err)
	}
	return string(raw)
}

// TestLiveShareParseCounts: one publish parses at most once for both caches,
// and not at all when only updatedAt or InProcessLive moved.
func TestLiveShareParseCounts(t *testing.T) {
	f := newShareFixture(t)
	const reply = "shareparse"
	slot := f.open(t, reply)
	publish := func(snap wslive.Snapshot, wantParses int) {
		t.Helper()
		f.parses = 0
		slot.Publish(snap)
		if f.parses != wantParses {
			t.Fatalf("parses = %d, want %d", f.parses, wantParses)
		}
		daemon, source := f.held(f.d.snapshots, reply), f.held(&f.src.cache, reply)
		if daemon == nil || source == nil || daemon == source {
			t.Fatalf("wrappers = %p, %p, want two distinct copies", daemon, source)
		}
		if &daemon.canonical[0] != &source.canonical[0] {
			t.Fatal("the caches hold separate parses")
		}
		if source.snap.UpdatedAt != snap.UpdatedAt || daemon.snap.UpdatedAt != snap.UpdatedAt {
			t.Fatalf("updatedAt = %d, %d, want %d", daemon.snap.UpdatedAt, source.snap.UpdatedAt, snap.UpdatedAt)
		}
	}
	served := func() *wslive.Snapshot { return f.src.cache.lastKnown(f.dir, reply) }

	publish(beatSnapshot(t, 10_000), 1)
	first := served()

	publish(beatSnapshot(t, 40_000), 0)
	beat := served()
	if beat.UpdatedAt != 40_000 || first.UpdatedAt != 10_000 {
		t.Fatalf("heartbeat served %d, earlier pointer %d", beat.UpdatedAt, first.UpdatedAt)
	}

	changed := beatSnapshot(t, 70_000)
	changed.Lead.TurnAddedTokens = 7
	publish(changed, 1)
	if got := served(); got.Lead.TurnAddedTokens != 7 || beat.Lead.TurnAddedTokens != 0 {
		t.Fatalf("content change served %d, earlier pointer %d", got.Lead.TurnAddedTokens, beat.Lead.TurnAddedTokens)
	}

	off := served()
	slot.KeepAliveInProcess()
	publish(changed, 0)
	on := served()
	if !on.InProcessLive || off.InProcessLive {
		t.Fatalf("flip served %t, earlier pointer %t", on.InProcessLive, off.InProcessLive)
	}
	slot.keepAlive.Store(false)
	publish(changed, 0)
	if served().InProcessLive || !on.InProcessLive {
		t.Fatalf("flip back served %t, earlier pointer %t", served().InProcessLive, on.InProcessLive)
	}

	// A source cache that lost its copy gets it back with no parse.
	f.src.cache.ClearLive(f.dir, reply)
	changed.UpdatedAt = 100_000
	publish(changed, 0)
}

// TestLiveShareFoldIsolation: the fold marker stays on the daemon's copy, and
// no publish writes a wrapper a reader retained.
func TestLiveShareFoldIsolation(t *testing.T) {
	f := newShareFixture(t)
	const reply = "sharefold"
	slot := f.open(t, reply)
	slot.FoldsObserved()

	type retained struct {
		p     *parsedSnapshot
		saved parsedSnapshot
	}
	var kept []retained
	check := func() {
		t.Helper()
		daemon, source := f.held(f.d.snapshots, reply), f.held(&f.src.cache, reply)
		if daemon == source {
			t.Fatal("the caches share a wrapper")
		}
		if !daemon.folded || source.folded {
			t.Fatalf("folded = %t, %t, want true, false", daemon.folded, source.folded)
		}
		for i, r := range kept {
			if !reflect.DeepEqual(*r.p, r.saved) {
				t.Fatalf("retained wrapper %d changed: folded %t->%t, updatedAt %d->%d", i,
					r.saved.folded, r.p.folded, r.saved.snap.UpdatedAt, r.p.snap.UpdatedAt)
			}
		}
		kept = append(kept, retained{daemon, *daemon}, retained{source, *source})
	}
	slot.Publish(beatSnapshot(t, 10_000))
	check()
	slot.Publish(beatSnapshot(t, 40_000))
	check()
	changed := beatSnapshot(t, 70_000)
	changed.Lead.TurnAddedTokens = 7
	slot.Publish(changed)
	check()
}

// TestLiveShareFailedPublish: a publish that does not parse reaches neither
// cache, and a daemon with no cache still hands the holder a copy.
func TestLiveShareFailedPublish(t *testing.T) {
	f := newShareFixture(t)
	const reply = "sharefail"
	slot := f.open(t, reply)
	slot.Publish(beatSnapshot(t, 10_000))
	daemon, source := f.held(f.d.snapshots, reply), f.held(&f.src.cache, reply)

	changed := beatSnapshot(t, 40_000)
	changed.Lead.TurnAddedTokens = 7
	unmarshalable := changed
	unmarshalable.Lead.OutputRate = &wslive.OutputRate{OutputTps: math.NaN(), At: 1}
	sets, wakes := f.src.sets, f.d.stats.WakeLive.Load()
	fail := func(name string, snap wslive.Snapshot) {
		t.Helper()
		slot.Publish(snap)
		if f.src.sets != sets {
			t.Fatalf("%s reached the holder", name)
		}
		if f.held(f.d.snapshots, reply) != daemon || f.held(&f.src.cache, reply) != source {
			t.Fatalf("%s replaced a prior copy", name)
		}
		if got := f.d.stats.WakeLive.Load(); got != wakes {
			t.Fatalf("%s reported a change", name)
		}
	}
	fail("a failed marshal", unmarshalable)
	f.d.snapshots.parse = func([]byte) (parsedSnapshot, error) {
		return parsedSnapshot{}, errors.New("parse failed")
	}
	fail("a failed parse", changed)

	f.d.snapshots = nil
	slot.Publish(changed)
	if got := f.d.stats.WakeLive.Load(); got != wakes+1 {
		t.Fatalf("wakes with no daemon cache = %d, want 1", got-wakes)
	}
	if f.src.sets != sets+1 {
		t.Fatalf("holder calls with no daemon cache = %d, want 1", f.src.sets-sets)
	}
	got := f.src.cache.Snapshot(f.dir, reply)
	if got == nil || got.UpdatedAt != 40_000 || got.Lead.TurnAddedTokens != 7 || got.Adapter != "pi" {
		t.Fatalf("holder copy = %+v", got)
	}
}

// TestLiveShareChangeReporting: SetLiveParsed reports what SetLive does, and
// moves only its own cache's usageSeq.
func TestLiveShareChangeReporting(t *testing.T) {
	var direct, parsed SnapshotCache
	dir := t.TempDir()
	const reply = "sharereport"
	changed := beatSnapshot(t, 70_000)
	changed.Lead.TurnAddedTokens = 7
	flipped := changed
	flipped.InProcessLive = true
	for _, step := range []struct {
		name string
		snap wslive.Snapshot
		want bool
	}{
		{"first copy", beatSnapshot(t, 10_000), true},
		{"same content", beatSnapshot(t, 40_000), false},
		{"content change", changed, true},
		{"InProcessLive flip", flipped, true},
	} {
		live, err := NewLiveSnapshot(step.snap)
		if err != nil {
			t.Fatal(err)
		}
		directSeq, parsedSeq := direct.usageSeqFor(dir, reply), parsed.usageSeqFor(dir, reply)
		if got := parsed.SetLiveParsed(dir, reply, live); got != step.want {
			t.Errorf("%s: SetLiveParsed = %t, want %t", step.name, got, step.want)
		}
		if direct.usageSeqFor(dir, reply) != directSeq || parsed.usageSeqFor(dir, reply) != parsedSeq+1 {
			t.Errorf("%s: SetLiveParsed did not advance its own usageSeq alone", step.name)
		}
		if got := direct.SetLive(dir, reply, step.snap); got != step.want {
			t.Errorf("%s: SetLive = %t, want %t", step.name, got, step.want)
		}
		if direct.usageSeqFor(dir, reply) != directSeq+1 || parsed.usageSeqFor(dir, reply) != parsedSeq+1 {
			t.Errorf("%s: SetLive did not advance its own usageSeq alone", step.name)
		}
	}
	before, seq := parsed.lastKnown(dir, reply), parsed.usageSeqFor(dir, reply)
	if parsed.SetLiveParsed(dir, reply, LiveSnapshot{}) {
		t.Error("the zero LiveSnapshot reported a change")
	}
	if parsed.lastKnown(dir, reply) != before || parsed.usageSeqFor(dir, reply) != seq {
		t.Error("the zero LiveSnapshot changed the cache")
	}

	// The receiving cache remembers the output rate, and only that cache.
	rated := changed
	rated.Lead.OutputRate = &wslive.OutputRate{OutputTps: 12.5, At: 5}
	live, err := NewLiveSnapshot(rated)
	if err != nil {
		t.Fatal(err)
	}
	parsed.SetLiveParsed(dir, reply, live)
	if got := parsed.outputRates.Cached(SessionDir(dir, reply)); got == nil || *got != *rated.Lead.OutputRate {
		t.Errorf("remembered output rate = %+v, want %+v", got, *rated.Lead.OutputRate)
	}
	if got := direct.outputRates.Cached(SessionDir(dir, reply)); got != nil {
		t.Errorf("another cache remembered output rate %+v", got)
	}
}

// TestLiveShareConcurrentReaders reads both caches, down into the nested data,
// while publishes move the shared parse between them.
func TestLiveShareConcurrentReaders(t *testing.T) {
	f := newShareFixture(t)
	f.d.snapshots.parse, f.src.cache.parse = nil, nil // the counter is unsynchronized
	const overlay, folded = "shareoverlay", "sharefolded"
	replies := []string{overlay, folded}
	slots := []*daemonLiveSlot{f.open(t, overlay), f.open(t, folded)}
	slots[1].FoldsObserved()
	for _, reply := range replies {
		if err := wslive.WriteObserved(SessionDir(f.dir, reply), []wslive.ObservedRecord{
			{ModelObservation: wslive.ModelObservation{ID: "lead", Model: "m9", Source: "pi.assistant", At: 2000}},
			{AgentID: "pi:c1", ModelObservation: wslive.ModelObservation{ID: "child", Model: "m8", Source: "pi.assistant", At: 2000}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := func(updatedAt, added int64) wslive.Snapshot {
		snap := beatSnapshot(t, updatedAt)
		tokens := int64(1000)
		snap.Usage = &wslive.Usage{Context: &wslive.UsageContext{Tokens: &tokens}}
		snap.Lead.TurnAddedTokens = added
		return snap
	}

	// The first publish after retention is a heartbeat: it reuses the parse a
	// reader holds.
	for _, slot := range slots {
		slot.Publish(snapshot(10_000, 1))
	}
	var retained []*wslive.Snapshot
	var before []string
	for _, reply := range replies {
		for _, cache := range []*SnapshotCache{f.d.snapshots, &f.src.cache} {
			snap := cache.lastKnown(f.dir, reply)
			retained = append(retained, snap)
			before = append(before, shareJSON(t, snap))
		}
	}

	const publishes, reads = 120, 80
	snaps := make([]wslive.Snapshot, publishes)
	for i := range snaps {
		// Content moves every third publish; the others are heartbeats.
		snaps[i] = snapshot(int64(20_000+i), int64(1+i/3))
	}
	now := time.UnixMilli(30_000)
	start := make(chan struct{})
	var wg sync.WaitGroup
	run := func(n int, step func(i int)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := range n {
				step(i)
			}
		}()
	}
	run(publishes, func(i int) {
		for _, slot := range slots {
			slot.keepAlive.Store(i%4 >= 2)
			slot.Publish(snaps[i])
		}
	})
	for _, reply := range replies {
		run(reads, func(int) {
			snap := f.d.snapshots.Snapshot(f.dir, reply)
			shareJSON(t, snap)
			shareJSON(t, withCtxBreakdown(snap, wslive.RingDir(SessionDir(f.dir, reply)), 400))
		})
		run(reads, func(int) {
			snap := f.d.snapshots.lastKnown(f.dir, reply)
			shareJSON(t, snap)
			shareJSON(t, withCtxBreakdown(snap, wslive.RingDir(SessionDir(f.dir, reply)), 400))
		})
		run(reads, func(int) {
			f.src.cache.HashLiveStoresClock(io.Discard, f.dir, reply, now)
			shareJSON(t, f.src.cache.Snapshot(f.dir, reply))
			shareJSON(t, f.src.cache.lastKnown(f.dir, reply))
		})
	}
	close(start)
	wg.Wait()

	for i, snap := range retained {
		if got := shareJSON(t, snap); got != before[i] {
			t.Errorf("retained snapshot %d was mutated:\n%s\n%s", i, before[i], got)
		}
	}
}
