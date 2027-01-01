package wsagent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestSpawnAgentEventsPreallocatedOwnership(t *testing.T) {
	rate, tokens := 12.5, 42.0
	latest := wslive.ModelObservation{ID: "latest", Model: "m", OutputTps: &rate}
	for _, count := range []int{0, 1, 3} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			st := State{ID: "kid", Status: StatusRunning, Model: "m", Effort: "high",
				Observed: &latest, ContextTokens: &tokens, OutputTps: &rate, ContextWindow: 100,
				Parent:  &ParentRef{Kind: ParentConversation, ReplyID: "parent"},
				Batches: []wslive.BatchView{{Epoch: "epoch", CallCount: 1}}}
			for i := range count {
				st.Observations = append(st.Observations, wslive.ModelObservation{
					ID: fmt.Sprint(i), Model: "m", OutputTps: &rate})
			}
			got := SpawnAgentEvents(st, "key")
			base := SpawnAgentEvent(st, "key")
			if count > 0 {
				base.Observed = nil
			}
			if len(got) != count+1 || cap(got) != len(got) || !reflect.DeepEqual(got[0], base) {
				t.Fatalf("lifecycle/capacity: len=%d cap=%d row=%+v", len(got), cap(got), got[0])
			}
			for i := range count {
				want := base
				want.Batches, want.Model, want.Effort, want.ContextTokens, want.OutputTps = nil, "", "", nil, nil
				want.ContextWindow, want.ContextCompaction = nil, nil
				want.Observed = &st.Observations[i]
				if !reflect.DeepEqual(got[i+1], want) || got[i+1].Observed == &st.Observations[i] {
					t.Fatalf("observation %d differs or aliases input value", i)
				}
			}
			other := SpawnAgentEvents(st, "key")
			raw := append([]byte(nil), other[0].Batches[0]...)
			got[0].Label = "mutated"
			got[0].Batches[0][0] = '!'
			if count > 0 {
				got[1].Observed.ID = "mutated"
			}
			if other[0].Label == "mutated" || !bytes.Equal(other[0].Batches[0], raw) ||
				(count > 0 && (other[1].Observed.ID != "0" || st.Observations[0].ID != "0")) {
				t.Fatal("public call storage/payload leaked into another call or input")
			}
			// With no observation list, preserve the existing shared latest pointer.
			if count == 0 && other[0].Observed != st.Observed {
				t.Fatal("changed existing latest-observation pointer semantics")
			}
		})
	}
}

// Inspect the entire retained capacity, not just length zero: old conv pointers,
// strings, RawMessages and observation pointers must be unreachable from scratch.
func assertSpawnScratchCleared(t *testing.T, scratch *spawnSeedScratch) {
	t.Helper()
	if scratch == nil {
		t.Fatal("eligible pass did not create scratch")
	}
	v := reflect.ValueOf(scratch).Elem()
	for i := range v.NumField() {
		f := v.Field(i)
		name := v.Type().Field(i).Name
		limit := spawnScratchRowLimit
		if i < 6 {
			limit = spawnScratchDescendantLimit
		}
		if f.Len() != 0 {
			t.Fatalf("%s retains %d entries", name, f.Len())
		}
		if f.Kind() == reflect.Slice {
			if f.Cap() > limit {
				t.Fatalf("%s capacity %d exceeds %d", name, f.Cap(), limit)
			}
			all := f.Slice(0, f.Cap())
			for j := range all.Len() {
				if !all.Index(j).IsZero() {
					t.Fatalf("%s[%d] retains data", name, j)
				}
			}
		}
	}
}

func TestSeedSpawnScratchExitCleanup(t *testing.T) {
	t.Run("zero-kept", func(t *testing.T) {
		r, parent := seedTestTree(t, Options{})
		child := addSeedChild(r, "closed", "parent", "a")
		child.closed = true // unknown closed child is not kept
		seedNow(parent)
		assertSpawnScratchCleared(t, parent.spawnScratch)
		if parent.live.seedPrevValid || len(parent.live.st.AgentRows()) != 0 {
			t.Fatal("empty selection retained a projection")
		}
	})
	t.Run("apply-identical-change", func(t *testing.T) {
		r, parent := seedTestTree(t, Options{})
		child := addSeedChild(r, "kid", "parent", "a")
		seedNow(parent)
		assertSpawnScratchCleared(t, parent.spawnScratch)
		rev := parent.live.stateRev
		seedNow(parent)
		assertSpawnScratchCleared(t, parent.spawnScratch)
		if parent.live.stateRev != rev {
			t.Fatal("identical pass applied again")
		}
		child.rec.Label = "changed"
		seedNow(parent)
		assertSpawnScratchCleared(t, parent.spawnScratch)
		if parent.live.stateRev == rev {
			t.Fatal("changed pass was skipped")
		}
		// Dirty=false and throttled exits never fill a previously cleared scratch.
		parent.seedSpawnRows()
		parent.spawnDirty = true
		parent.seedSpawnRows()
		if parent.spawnTimer != nil {
			parent.spawnTimer.Stop()
		}
		assertSpawnScratchCleared(t, parent.spawnScratch)
	})
}

func TestSeedSpawnScratchSteadyReuse(t *testing.T) {
	parent := newIdleChurnSpawnParent(t)
	seedNow(parent)
	s := parent.spawnScratch
	assertSpawnScratchCleared(t, s)
	nodeBase, queueBase := &s.nodes[:cap(s.nodes)][0], &s.queue[:cap(s.queue)][0]
	eventBase := &s.events[:cap(s.events)][0]
	seenMap, knownMap, rowsMap := reflect.ValueOf(s.seen).Pointer(), reflect.ValueOf(s.known).Pointer(), reflect.ValueOf(s.rows).Pointer()
	rev := parent.live.stateRev
	for range 4 {
		seedNow(parent)
		assertSpawnScratchCleared(t, s)
		if &s.nodes[:cap(s.nodes)][0] != nodeBase || &s.queue[:cap(s.queue)][0] != queueBase ||
			&s.events[:cap(s.events)][0] != eventBase ||
			reflect.ValueOf(s.seen).Pointer() != seenMap || reflect.ValueOf(s.known).Pointer() != knownMap ||
			reflect.ValueOf(s.rows).Pointer() != rowsMap {
			t.Fatal("steady 2,000-descendant pass discarded reusable storage")
		}
	}
	if parent.live.stateRev != rev {
		t.Fatal("steady projection was not identical")
	}
	t.Logf("steady capacities: nodes=%d queue=%d keep=%d protected=%d relevant=%d events=%d",
		cap(s.nodes), cap(s.queue), cap(s.keep), cap(s.protectedKeep), cap(s.relevant), cap(s.events))
}

func TestSeedSpawnScratchBurstRelease(t *testing.T) {
	for _, tc := range []struct {
		name string
		n    int
		live bool
	}{
		{"descendants", spawnScratchDescendantLimit + 1, false},
		{"kept-rows", spawnScratchRowLimit + 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, parent := seedTestTree(t, Options{})
			for i := range tc.n {
				child := addSeedChild(r, fmt.Sprintf("kid-%05d", i), "parent", "a")
				child.turn = tc.live
			}
			seedNow(parent)
			seedNow(parent) // known/rows see the reducer's bounded retained subset
			s := parent.spawnScratch
			assertSpawnScratchCleared(t, s)
			if tc.live {
				// The reducer retains at most 64 running rows; known/rows stay small.
				if s.order != nil || s.events != nil {
					t.Fatal("oversized kept-row containers retained")
				}
			} else if s.nodes != nil || s.seen != nil || s.queue != nil ||
				s.keep != nil || s.protectedKeep != nil || s.relevant != nil {
				t.Fatal("oversized descendant containers retained")
			}
			// Following a burst, return to a small selection and reuse normally.
			r.childrenIndex = make(map[ParentRef]map[string]bool)
			for _, child := range r.convs {
				if child != parent {
					child.turn = false
				}
			}
			seedNow(parent)
			assertSpawnScratchCleared(t, s)
		})
	}
}

// Exercise the capacity boundary separately from entry high-water: maps have no
// exposed bucket cap, while even a short slice can retain an oversized array.
func TestSpawnScratchCapacityAndMapHighWater(t *testing.T) {
	for _, n := range []int{spawnScratchRowLimit, spawnScratchRowLimit + 1} {
		s := &spawnSeedScratch{
			known: make(map[string]bool), rows: make(map[string]wslive.AgentRow),
			omitted: make([]string, 1, n), events: make([]wslive.Event, 1, n), order: make([]int, 1, n),
		}
		s.omitted[0], s.events[0].Observed = "retained", &wslive.ModelObservation{ID: "retained"}
		s.events[0].Batches = []json.RawMessage{json.RawMessage("retained")}
		for i := range n {
			key := fmt.Sprint(i)
			s.known[key], s.rows[key] = true, wslive.AgentRow{ID: key}
		}
		oldEvents, oldOmitted := s.events[:cap(s.events)], s.omitted[:cap(s.omitted)]
		s.release()
		assertSpawnScratchCleared(t, s)
		if n > spawnScratchRowLimit && (s.known != nil || s.rows != nil || s.omitted != nil || s.events != nil || s.order != nil) {
			t.Fatal("burst storage not dropped")
		}
		if n == spawnScratchRowLimit && (s.known == nil || s.rows == nil || s.events == nil) {
			t.Fatal("storage at the boundary dropped")
		}
		if !reflect.ValueOf(oldEvents[0]).IsZero() || oldOmitted[0] != "" {
			t.Fatal("discarded storage was not cleared")
		}
	}
}

func TestSeedSpawnScratchRetainedPayloadIsolation(t *testing.T) {
	r, parent := seedTestTree(t, Options{})
	child := addSeedChild(r, "kid", "parent", "a")
	rate := 12.0
	child.observations = []wslive.ModelObservation{{ID: "o", Model: "m", Source: "assistant", OutputTps: &rate}}
	child.observed = &child.observations[0]
	child.batches = []wslive.BatchView{{Epoch: "original", CallCount: 1}}
	seedNow(parent)
	heldEvidence := parent.live.seedPrevEvidence
	heldSnapshot := parent.live.st.Snapshot(1000)
	wantSnapshot, err := json.Marshal(heldSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	if len(heldEvidence) != 2 || heldEvidence[1].observed == nil || len(heldEvidence[0].batches) != 1 {
		t.Fatal("fixture did not retain payloads")
	}
	wantRaw := append([]byte(nil), heldEvidence[0].batches[0]...)
	check := func() bool {
		raw, err := json.Marshal(heldSnapshot)
		return err == nil && bytes.Equal(raw, wantSnapshot) &&
			bytes.Equal(heldEvidence[0].batches[0], wantRaw) &&
			heldEvidence[1].observed.ID == "o" && *heldEvidence[1].observed.OutputTps == 12
	}
	// Consumers may retain immutable snapshots while the owner reuses scratch.
	var wg sync.WaitGroup
	wg.Add(1)
	bad := make(chan struct{}, 1)
	go func() {
		defer wg.Done()
		for range 100 {
			if !check() {
				bad <- struct{}{}
				return
			}
		}
	}()
	for i := range 20 {
		child.rec.Label = fmt.Sprint(i)
		child.observations = []wslive.ModelObservation{{ID: fmt.Sprint(i), Model: "changed"}}
		child.batches = []wslive.BatchView{{Epoch: fmt.Sprint(i), CallCount: i}}
		seedNow(parent)
		assertSpawnScratchCleared(t, parent.spawnScratch)
	}
	wg.Wait()
	select {
	case <-bad:
		t.Fatal("retained payload changed during scratch reuse")
	default:
	}
	if !check() {
		t.Fatal("retained payload changed after scratch reuse")
	}
}

func BenchmarkSeedSpawnScratchIdentical(b *testing.B) {
	parent := newIdleChurnSpawnParent(b)
	parent.spawnDirty, parent.spawnNext = true, time.Time{}
	parent.seedSpawnRows()
	rev := parent.live.stateRev
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		parent.spawnDirty, parent.spawnNext = true, time.Time{}
		parent.seedSpawnRows()
	}
	b.StopTimer()
	if parent.live.stateRev != rev {
		b.Fatal("benchmark failed to exercise identical-projection path")
	}
}

func TestSeedSpawnScratchFreshPassParity(t *testing.T) {
	now := func() time.Time { return time.UnixMilli(1_000_000) }
	r, reused := seedTestTree(t, Options{Now: now})
	r2, fresh := seedTestTree(t, Options{Now: now})
	for pass := range 6 {
		for _, runner := range []*Runner{r, r2} {
			switch pass {
			case 1:
				addSeedChild(runner, "kid", "parent", "a")
			case 2:
				c := runner.convs["kid"]
				c.observations = []wslive.ModelObservation{{ID: "o1", Model: "m"}, {ID: "o2", Model: "m"}}
				c.batches = []wslive.BatchView{{Epoch: "e", CallCount: 2}}
				grandchild := addSeedChild(runner, "grandchild", "kid", "b")
				grandchild.turn = true
			case 4:
				c := runner.convs["kid"]
				c.rec.Label = "changed"
				c.batches = nil // lifecycle still emits an explicit empty clear
				c.observations = []wslive.ModelObservation{{ID: "o3", Model: "changed"}}
			case 5:
				runner.convs["grandchild"].turn = false
			}
		}
		seedNow(reused)
		fresh.spawnScratch = nil // reference: no cross-pass container reuse
		seedNow(fresh)
		a, b := reused.live.st.Snapshot(now().UnixMilli()), fresh.live.st.Snapshot(now().UnixMilli())
		if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(reused.live.seedPrevEvidence, fresh.live.seedPrevEvidence) {
			t.Fatalf("pass %d differs from fresh-container projection", pass)
		}
		assertSpawnScratchCleared(t, reused.spawnScratch)
	}
}
