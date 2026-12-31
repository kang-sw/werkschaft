package wsdashboard

import (
	"bytes"
	"encoding/json"
	"math"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

// snapshotHeartbeatOracle retains the legacy full marshal/parse path, including
// the distinction between the raw beat and RecoverEndUnknown's decoded value.
func snapshotHeartbeatOracle(t testing.TB, snap wslive.Snapshot) parsedSnapshot {
	t.Helper()
	updatedAt, inProcess := snap.UpdatedAt, snap.InProcessLive
	snap.UpdatedAt = 0
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	p, err := parseSnapshot(raw)
	if err != nil {
		t.Fatal(err)
	}
	p.beat = raw
	p.snap.UpdatedAt, p.snap.InProcessLive = updatedAt, inProcess
	return p
}

func snapshotHeartbeatHeld(cache *SnapshotCache, dir string) *parsedSnapshot {
	cache.liveMu.Lock()
	defer cache.liveMu.Unlock()
	return cache.live[wslive.SnapshotPath(SessionDir(dir, "heartbeat"))]
}

func snapshotHeartbeatAssert(t testing.TB, got *parsedSnapshot, want parsedSnapshot) {
	t.Helper()
	if got == nil {
		t.Fatal("missing published snapshot")
	}
	if !bytes.Equal(got.beat, want.beat) || !bytes.Equal(got.canonical, want.canonical) || got.docOK != want.docOK {
		t.Fatalf("published bytes differ from legacy oracle:\nbeat %s\nwant %s\ncanonical %s\nwant %s", got.beat, want.beat, got.canonical, want.canonical)
	}
	// JSON observes float signs; DeepEqual additionally checks the non-wire marker
	// and nil containers after decoding without treating caller aliases as proof.
	if shareJSON(t, got.snap) != shareJSON(t, want.snap) || !reflect.DeepEqual(got.snap, want.snap) {
		t.Fatal("published snapshot differs from legacy oracle")
	}
}

func TestSnapshotHeartbeatPremarshalReuse(t *testing.T) {
	for _, size := range []string{"typical", "large"} {
		t.Run(size, func(t *testing.T) {
			var cache, other SnapshotCache
			var marshals atomic.Int64
			cache.liveMarshals = &marshals
			parses := 0
			cache.parse = func(raw []byte) (parsedSnapshot, error) {
				parses++
				return parseSnapshot(raw)
			}
			dir := t.TempDir()
			snap := beatSnapshot(t, 10)
			if size == "large" {
				snap = largeBenchSnapshot(t)
			}
			live, changed := cache.publishLive(dir, "heartbeat", snap, false)
			if !changed || !live.valid() || marshals.Load() != 1 || parses != 1 {
				t.Fatal("first publish must marshal and parse once")
			}
			other.SetLiveParsed(dir, "heartbeat", live)
			first, shared := snapshotHeartbeatHeld(&cache, dir), snapshotHeartbeatHeld(&other, dir)
			if !first.beatExact || !sameSnapshotBeat(snap, first.snap) {
				t.Fatal("representative snapshot does not qualify for pre-marshal reuse")
			}
			firstJSON, sharedJSON := shareJSON(t, first.snap), shareJSON(t, shared.snap)
			for i := range 4 {
				snap.UpdatedAt++
				snap.InProcessLive = i%2 == 1
				folded := i%2 == 0
				prev := snapshotHeartbeatHeld(&cache, dir)
				seq := cache.usageSeqFor(dir, "heartbeat")
				live, changed = cache.publishLive(dir, "heartbeat", snap, folded)
				wantChanged := prev.snap.InProcessLive != snap.InProcessLive
				if changed != wantChanged || !live.valid() || marshals.Load() != 1 || parses != 1 {
					t.Fatalf("heartbeat: changed=%t want=%t marshals=%d parses=%d", changed, wantChanged, marshals.Load(), parses)
				}
				other.SetLiveParsed(dir, "heartbeat", live)
				next, received := snapshotHeartbeatHeld(&cache, dir), snapshotHeartbeatHeld(&other, dir)
				snapshotHeartbeatAssert(t, next, snapshotHeartbeatOracle(t, snap))
				if next == prev || received == next || next.folded != folded || received.folded || cache.usageSeqFor(dir, "heartbeat") != seq+1 {
					t.Fatal("heartbeat did not publish independent stamped wrappers")
				}
				if &next.beat[0] != &first.beat[0] || &received.canonical[0] != &first.canonical[0] {
					t.Fatal("heartbeat did not share immutable encoded state")
				}
				if shareJSON(t, first.snap) != firstJSON || shareJSON(t, shared.snap) != sharedJSON || first.folded || shared.folded {
					t.Fatal("heartbeat mutated a retained wrapper")
				}
			}
			seq := uint64(1)
			snap.HolderID, snap.HolderSeq = "holder", &seq
			for i := range 2 {
				prev := snapshotHeartbeatHeld(&cache, dir)
				seq++ // Reuse the caller's pointer in place.
				live, changed = cache.publishLive(dir, "heartbeat", snap, false)
				if changed || !live.valid() || marshals.Load() != int64(2+i) || parses != 2+i {
					t.Fatal("holder movement must rebuild the beat without reporting canonical change")
				}
				next := snapshotHeartbeatHeld(&cache, dir)
				snapshotHeartbeatAssert(t, next, snapshotHeartbeatOracle(t, snap))
				if bytes.Equal(prev.beat, next.beat) || !bytes.Equal(prev.canonical, next.canonical) {
					t.Fatal("holder exclusion leaked into stored beat bytes")
				}
			}
		})
	}
}

// snapshotHeartbeatMutation publishes before mutating the caller's own storage.
// The immutable baseline and every resulting publication are checked against
// the old implementation rather than against comparator expectations.
func snapshotHeartbeatMutation(t *testing.T, snap wslive.Snapshot, mutate func(*wslive.Snapshot)) {
	t.Helper()
	var cache SnapshotCache
	var marshals atomic.Int64
	cache.liveMarshals = &marshals
	dir := t.TempDir()
	if !cache.SetLive(dir, "heartbeat", snap) {
		t.Fatal("first publish did not report a change")
	}
	before := snapshotHeartbeatHeld(&cache, dir)
	beforeOracle := snapshotHeartbeatOracle(t, snap)
	mutate(&snap)
	afterOracle := snapshotHeartbeatOracle(t, snap)
	proof := sameSnapshotBeat(snap, before.snap)
	if before.beatExact && proof && !bytes.Equal(beforeOracle.beat, afterOracle.beat) {
		t.Fatal("comparator proved unequal legacy beat bytes equal")
	}
	wantChanged := !bytes.Equal(beforeOracle.canonical, afterOracle.canonical) || beforeOracle.snap.InProcessLive != snap.InProcessLive
	if changed := cache.SetLive(dir, "heartbeat", snap); changed != wantChanged {
		t.Fatalf("change=%t, want legacy change=%t", changed, wantChanged)
	}
	wantMarshals := int64(2)
	if before.beatExact && proof {
		wantMarshals = 1
	}
	if marshals.Load() != wantMarshals {
		t.Fatalf("full marshals=%d, want %d", marshals.Load(), wantMarshals)
	}
	snapshotHeartbeatAssert(t, before, beforeOracle)
	snapshotHeartbeatAssert(t, snapshotHeartbeatHeld(&cache, dir), afterOracle)
}

func TestSnapshotHeartbeatJSONEdges(t *testing.T) {
	for _, tc := range []struct {
		name   string
		snap   wslive.Snapshot
		mutate func(*wslive.Snapshot)
	}{
		{"escaped", wslive.Snapshot{Adapter: "<>&\"\n\u2028\u2029"}, func(s *wslive.Snapshot) { s.Adapter += "<&>" }},
		{"invalid UTF8 value", wslive.Snapshot{Adapter: "bad\xff"}, func(s *wslive.Snapshot) { s.Adapter = "bad\ufffd" }},
		{"invalid UTF8 key", wslive.Snapshot{ObservedAgents: map[string]*wslive.ObservedModel{"bad\xff": nil}}, func(s *wslive.Snapshot) { delete(s.ObservedAgents, "bad\xff"); s.ObservedAgents["bad\ufffd"] = nil }},
		{"sorted map", wslive.Snapshot{ObservedAgents: map[string]*wslive.ObservedModel{"z": nil, "a": {}}}, func(s *wslive.Snapshot) { s.ObservedAgents = map[string]*wslive.ObservedModel{"a": {}, "z": nil} }},
		{"nil value versus missing key", wslive.Snapshot{ObservedAgents: map[string]*wslive.ObservedModel{"a": nil}}, func(s *wslive.Snapshot) { delete(s.ObservedAgents, "a"); s.ObservedAgents["b"] = nil }},
		{"omitted nil map", wslive.Snapshot{}, func(s *wslive.Snapshot) { s.ObservedAgents = map[string]*wslive.ObservedModel{} }},
		{"omitted nil slice", wslive.Snapshot{}, func(s *wslive.Snapshot) { s.Agents = []wslive.Agent{} }},
		{"required nil slice", wslive.Snapshot{Lead: wslive.Lead{Observed: &wslive.ObservedModel{}}}, func(s *wslive.Snapshot) { s.Lead.Observed.History = []wslive.ModelChange{} }},
		{"required nil pointer", wslive.Snapshot{Usage: &wslive.Usage{Context: &wslive.UsageContext{}}}, func(s *wslive.Snapshot) { n := int64(0); s.Usage.Context.Tokens = &n }},
		{"omitted float zero", wslive.Snapshot{Agents: []wslive.Agent{{ID: "child"}}}, func(s *wslive.Snapshot) { s.Agents[0].OutputTps = math.Copysign(0, -1) }},
		{"required float zero", wslive.Snapshot{Lead: wslive.Lead{OutputRate: &wslive.OutputRate{At: 1}}}, func(s *wslive.Snapshot) { s.Lead.OutputRate.OutputTps = math.Copysign(0, -1) }},
		{"pointer float zero", wslive.Snapshot{Usage: &wslive.Usage{Context: &wslive.UsageContext{Percent: new(float64)}}}, func(s *wslive.Snapshot) { *s.Usage.Context.Percent = math.Copysign(0, -1) }},
		{"ignored batch fields", wslive.Snapshot{Lead: wslive.Lead{Activity: wslive.Activity{Batches: []wslive.BatchView{{}}}}}, func(s *wslive.Snapshot) {
			s.Lead.Batches[0].Calls = []wslive.BatchCall{{Name: "tool"}}
			s.Lead.Batches[0].Usage = &wslive.TokenUsage{Input: 1}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) { snapshotHeartbeatMutation(t, tc.snap, tc.mutate) })
	}
}

func TestSnapshotHeartbeatRecoveredEndUnknown(t *testing.T) {
	var cache SnapshotCache
	var marshals atomic.Int64
	cache.liveMarshals = &marshals
	dir := t.TempDir()
	snap := wslive.Snapshot{Agents: []wslive.Agent{{ID: wslive.NativeAgyPrefix + "child", Status: wslive.StatusDone, EndedAt: 10}}}
	cache.SetLive(dir, "heartbeat", snap)
	first := snapshotHeartbeatHeld(&cache, dir)
	if !first.snap.Agents[0].EndUnknown || first.beatExact || !sameSnapshotBeat(first.snap, first.snap) {
		t.Fatal("fixture must recover a raw-document distinction")
	}
	if cache.SetLive(dir, "heartbeat", snap) || marshals.Load() != 2 {
		t.Fatal("unproven raw input must fall back even for an identical heartbeat")
	}
	snap.Agents[0].EndUnknown = true
	if !cache.SetLive(dir, "heartbeat", snap) || marshals.Load() != 3 {
		t.Fatal("explicit endUnknown must be a raw canonical change despite equal decoded rows")
	}
	next := snapshotHeartbeatHeld(&cache, dir)
	snapshotHeartbeatAssert(t, next, snapshotHeartbeatOracle(t, snap))
	if !next.beatExact || bytes.Equal(first.canonical, next.canonical) {
		t.Fatal("normalized input did not establish a new exact beat")
	}
	if cache.SetLive(dir, "heartbeat", snap) || marshals.Load() != 3 {
		t.Fatal("subsequent exact heartbeat did not skip marshal")
	}
}
