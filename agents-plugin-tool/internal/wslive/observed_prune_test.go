package wslive

import (
	"fmt"
	"reflect"
	"testing"
	"time"
)

// pruneFixture is one agent's records, a minute apart and ending at now:
// early model changes, a long repeated run, and a recent change.
func pruneFixture(agent string, n int, now time.Time) []ObservedRecord {
	out := make([]ObservedRecord, n)
	for i := range out {
		model := "m1"
		switch {
		case i >= 3 && i < 6:
			model = "m2"
		case i >= n-5:
			model = "m3"
		}
		at := now.Add(-time.Duration(n-1-i) * time.Minute)
		out[i] = ObservedRecord{AgentID: agent, ModelObservation: ModelObservation{ID: fmt.Sprintf("%s-%d", agent, i), Model: model, Source: "claude.assistant", At: at.UnixMilli()}}
	}
	return out
}

func TestObservedKeepPreservesVisibleModels(t *testing.T) {
	for _, agents := range [][]string{{""}, {"", "child-a", "child-b"}} {
		var all []ObservedRecord
		for _, agent := range agents {
			all = append(all, pruneFixture(agent, 150, time.Unix(100000, 0))...)
		}
		kept := observedKeep(all)
		if !reflect.DeepEqual(logModels(kept), logModels(all)) {
			t.Fatal("keep-set changed Current or History")
		}
		if want := len(agents) * (3 + observedPruneRecent); len(kept) != want {
			t.Fatalf("kept %d records, want %d", len(kept), want)
		}
		if !reflect.DeepEqual(observedKeep(kept), kept) {
			t.Fatal("keep-set is not idempotent")
		}
	}
}

// Once both segments have discarded a repeat, a late different model cannot
// reconstruct the original return point. This is the accepted compaction limit.
func TestObservedKeepLateDifferentModelRedatesReturn(t *testing.T) {
	records := retentionRecords("", 12)
	kept := observedKeep(records)
	if !reflect.DeepEqual(logModels(kept), logModels(records)) {
		t.Fatal("static compaction changed the fold")
	}
	if len(kept) != 1+observedPruneRecent {
		t.Fatalf("kept %d, want first plus eight", len(kept))
	}
	late := ObservedRecord{ModelObservation: ModelObservation{ID: "late-x", Model: "X", Source: "pi.assistant", At: 1500}}
	full := logModels(append(append([]ObservedRecord(nil), records...), late))[""]
	retained := logModels(append(kept, late))[""]
	wantFull := []ModelChange{
		{Model: "Y", At: 1000, Source: "pi.assistant"},
		{Previous: "Y", Model: "X", At: 1500, Source: "pi.assistant"},
		{Previous: "X", Model: "Y", At: 2000, Source: "pi.assistant"},
	}
	wantRetained := append([]ModelChange(nil), wantFull...)
	wantRetained[2].At = 5000
	if !reflect.DeepEqual(full.History, wantFull) || !reflect.DeepEqual(retained.History, wantRetained) {
		t.Fatalf("return drift: full=%+v retained=%+v", full.History, retained.History)
	}
	if !reflect.DeepEqual(retained.Current, records[11].ModelObservation) || !reflect.DeepEqual(full.Current, retained.Current) {
		t.Fatal("late insertion changed latest Current")
	}
}
