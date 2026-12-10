package wsauditstore

import (
	"math"
	"reflect"
	"testing"
)

func TestCandidateInventoryCounts(t *testing.T) {
	i := newSegmentInventory()
	segs := []segment{{seq: 1}, {seq: 2}, {seq: 3}, {seq: 4}}
	check := func(want map[string]int, total int) {
		t.Helper()
		if !reflect.DeepEqual(i.sessionCandidates, want) || i.freezableCandidates() != total {
			t.Fatalf("candidates=%v total=%d, want %v total=%d", i.sessionCandidates, i.freezableCandidates(), want, total)
		}
	}
	i.syncRawFloor("known", "known", segs, 3)
	check(map[string]int{"known": 2}, 2)
	i.syncRawFloor("unknown", "unknown", segs, math.MaxUint64)
	// Exercise an absent floor as well as the explicit unknown sentinel.
	delete(i.floors, "unknown")
	i.mu.Lock()
	i.recountCandidates("unknown")
	i.mu.Unlock()
	check(map[string]int{"known": 2, "unknown": 3}, 5)
	i.setCandidateFloor("known", 0)
	check(map[string]int{"known": 0, "unknown": 3}, 3)
	i.setCandidateFloor("known", math.MaxUint64)
	check(map[string]int{"known": 3, "unknown": 3}, 6)
	i.setCandidateFloor("known", math.MaxUint64) // unchanged floor is a no-op
	i.forgetRaw(i.raw["known"][4])               // newest disappears: seq 3 is now kept
	check(map[string]int{"known": 2, "unknown": 3}, 5)
	i.forgetRaw(i.raw["known"][1])
	check(map[string]int{"known": 1, "unknown": 3}, 4)
	i.syncRawFloor("known", "known", segs[:2], 2)
	check(map[string]int{"known": 1, "unknown": 3}, 4)
	i.syncRawFloor("known", "known", nil, 0)
	check(map[string]int{"unknown": 3}, 3)
	i.removeSession("unknown")
	check(map[string]int{}, 0)
	if _, ok := i.floors["unknown"]; ok {
		t.Fatal("removeSession retained the floor")
	}
	i.syncRawFloor("last", "last", segs[:1], 0)
	i.forgetRaw(i.raw["last"][1])
	check(map[string]int{}, 0)
}
