package wslive

import (
	"fmt"
	"maps"
	"reflect"
	"sort"
	"testing"
)

func liveObservedEvent(r ObservedRecord) Event {
	o := r.ModelObservation
	ev := Event{Kind: KindStatus, Observed: &o}
	if r.AgentID != "" {
		ev.Kind, ev.AgentID = KindAgent, r.AgentID
	}
	return ev
}

func observedRecordKeys(m map[string]ObservedRecord) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func observedSliceKeys(records []ObservedRecord) []string {
	keys := make([]string, 0, len(records))
	for _, r := range records {
		keys = append(keys, observationKey(r))
	}
	sort.Strings(keys)
	return keys
}

func observedMapFromSlice(records []ObservedRecord) map[string]ObservedRecord {
	out := make(map[string]ObservedRecord, len(records))
	for _, r := range records {
		out[observationKey(r)] = r
	}
	return out
}

func TestLiveObservedSameModelStreamBounded(t *testing.T) {
	st := NewState("live-same-model")
	agents := []string{"", "child-a", "child-b"}
	const perAgent = 520
	maxPerAgent := 1 + observedPruneRecent
	latest := make(map[string]ObservedRecord, len(agents))

	for i := 0; i < perAgent; i++ {
		for aIdx, agent := range agents {
			rate := float64(10 + i%50)
			r := ObservedRecord{
				AgentID: agent,
				ModelObservation: ModelObservation{
					ID:        fmt.Sprintf("%s-%04d", agent, i),
					Model:     "model-steady",
					Source:    "pi.assistant",
					At:        int64(1000 + i*100 + aIdx),
					OutputTps: &rate,
				},
			}
			if _, err := st.Apply(liveObservedEvent(r), r.At); err != nil {
				t.Fatalf("apply %s: %v", r.ID, err)
			}
			latest[agent] = r
		}
		counts := map[string]int{}
		for _, o := range st.observations {
			counts[o.AgentID]++
		}
		for _, agent := range agents {
			if counts[agent] > maxPerAgent {
				t.Fatalf("step %d agent %q retained %d observations, want <= %d", i, agent, counts[agent], maxPerAgent)
			}
		}
	}

	if got, want := len(st.observations), len(agents)*maxPerAgent; got != want {
		t.Fatalf("total retained observations = %d, want %d", got, want)
	}
	for aIdx, agent := range agents {
		model := st.observed[agent]
		if model == nil {
			t.Fatalf("agent %q missing ObservedModel", agent)
		}
		if !reflect.DeepEqual(model.Current, latest[agent].ModelObservation) {
			t.Fatalf("agent %q Current = %+v, want %+v", agent, model.Current, latest[agent].ModelObservation)
		}
		wantHistory := []ModelChange{{Model: "model-steady", At: int64(1000 + aIdx), Source: "pi.assistant"}}
		if !reflect.DeepEqual(model.History, wantHistory) {
			t.Fatalf("agent %q History = %+v, want %+v", agent, model.History, wantHistory)
		}
		responses := st.ObservedResponses(agent)
		if len(responses) != maxPerAgent {
			t.Fatalf("ObservedResponses(%q) len = %d, want %d", agent, len(responses), maxPerAgent)
		}
		for j := 1; j < len(responses); j++ {
			if responses[j].At < responses[j-1].At {
				t.Fatalf("ObservedResponses(%q) out of order at %d", agent, j)
			}
		}
		if !reflect.DeepEqual(responses[len(responses)-1], latest[agent].ModelObservation) {
			t.Fatalf("ObservedResponses(%q) latest = %+v, want %+v", agent, responses[len(responses)-1], latest[agent].ModelObservation)
		}
	}
}

func TestLiveObservedMultiTransitionParity(t *testing.T) {
	st := NewState("live-transitions")
	agents := []string{"", "child-a"}
	phases := []string{"m1", "m2", "m1", "m3", "m2", "m4"}
	const repeatsPerPhase = 60

	var all []ObservedRecord
	seq := 0
	for _, model := range phases {
		for rep := 0; rep < repeatsPerPhase; rep++ {
			seq++
			for aIdx, agent := range agents {
				r := ObservedRecord{
					AgentID: agent,
					ModelObservation: ModelObservation{
						ID:     fmt.Sprintf("%s-%04d", agent, seq),
						Model:  model,
						Source: "claude.assistant",
						At:     int64(1000 + seq*100 + aIdx),
					},
				}
				all = append(all, r)
				if _, err := st.Apply(liveObservedEvent(r), r.At); err != nil {
					t.Fatalf("apply %s: %v", r.ID, err)
				}
			}
		}
	}

	wantKept := observedKeep(all)
	if !reflect.DeepEqual(observedRecordKeys(st.observations), observedSliceKeys(wantKept)) {
		t.Fatalf("retained keys differ from observedKeep: got %d, want %d", len(st.observations), len(wantKept))
	}
	wantModels := summarizeObserved(observedMapFromSlice(all))
	if !reflect.DeepEqual(st.observed, wantModels) {
		t.Fatalf("st.observed differs from full unpruned summarizeObserved")
	}
	for _, agent := range agents {
		if got := len(st.observed[agent].History); got != len(phases) {
			t.Fatalf("agent %q history len = %d, want %d (distinct transitions)", agent, got, len(phases))
		}
		for i, model := range phases {
			if st.observed[agent].History[i].Model != model {
				t.Fatalf("agent %q history[%d].Model = %q, want %q", agent, i, st.observed[agent].History[i].Model, model)
			}
		}
	}
}

func TestSeedObservedPrunesUncompactedLog(t *testing.T) {
	agents := []string{"", "child-a", "child-b"}
	var raw, cleanedDeduped []ObservedRecord
	for aIdx, agent := range agents {
		for i := 0; i < 200; i++ {
			model := "m1"
			switch {
			case i >= 20 && i < 60:
				model = "m2"
			case i >= 120 && i < 150:
				model = "m3"
			}
			r := ObservedRecord{
				AgentID: agent,
				ModelObservation: ModelObservation{
					ID:     fmt.Sprintf("%s-%04d", agent, i),
					Model:  model,
					Source: "pi.assistant",
					At:     int64(1000 + i*100 + aIdx),
				},
			}
			raw = append(raw, r)
			cleanedDeduped = append(cleanedDeduped, r)
		}
	}
	// Duplicate identity (first winner must hold) and invalid record.
	dup := raw[5]
	dup.Model = "should-lose"
	raw = append(raw, dup)
	raw = append(raw, ObservedRecord{
		AgentID:          "bad id",
		ModelObservation: ModelObservation{ID: "bad", Model: "m9", Source: "pi.assistant", At: 999999},
	})

	st := NewState("seed-prune")
	st.SeedObserved(raw)

	wantKept := observedKeep(cleanedDeduped)
	if len(st.observations) != len(wantKept) {
		t.Fatalf("len(st.observations) = %d, want %d", len(st.observations), len(wantKept))
	}
	if !reflect.DeepEqual(observedRecordKeys(st.observations), observedSliceKeys(wantKept)) {
		t.Fatalf("seeded keys differ from observedKeep")
	}
	wantModels := summarizeObserved(observedMapFromSlice(cleanedDeduped))
	if !reflect.DeepEqual(st.observed, wantModels) {
		t.Fatalf("seeded st.observed differs from full unpruned summarizeObserved")
	}

	// Idempotent re-seed.
	prevObs := maps.Clone(st.observations)
	st.SeedObserved(raw)
	if !reflect.DeepEqual(st.observations, prevObs) {
		t.Fatalf("re-seed changed st.observations")
	}
	if !reflect.DeepEqual(st.observed, wantModels) {
		t.Fatalf("re-seed changed st.observed")
	}
}

func TestLiveObservedReplayMiddleRepeatZeroChurn(t *testing.T) {
	st := NewState("zero-churn-replay")
	const n = 25
	leadRecs := make([]ObservedRecord, n)
	childRecs := make([]ObservedRecord, n)
	for i := 0; i < n; i++ {
		leadRecs[i] = ObservedRecord{
			ModelObservation: ModelObservation{
				ID:     fmt.Sprintf("lead-%02d", i),
				Model:  "steady-model",
				Source: "pi.assistant",
				At:     int64(1000 + i*1000),
			},
		}
		if _, err := st.Apply(liveObservedEvent(leadRecs[i]), leadRecs[i].At); err != nil {
			t.Fatal(err)
		}
		childRecs[i] = ObservedRecord{
			AgentID: "child-a",
			ModelObservation: ModelObservation{
				ID:     fmt.Sprintf("child-%02d", i),
				Model:  "steady-child-model",
				Source: "pi.assistant",
				At:     int64(1000 + i*1000),
			},
		}
		if _, err := st.Apply(liveObservedEvent(childRecs[i]), childRecs[i].At); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		name   string
		agent  string
		replay ObservedRecord
	}{
		{name: "lead-pruned-middle", agent: "", replay: leadRecs[5]},
		{name: "child-pruned-middle", agent: "child-a", replay: childRecs[5]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, present := st.observations[observationKey(tc.replay)]; present {
				t.Fatalf("fixture record %s was not pruned", tc.replay.ID)
			}
			prevPtr := st.observed[tc.agent]
			prevObs := maps.Clone(st.observations)

			if accepted, persist := st.addObserved(tc.replay); accepted || len(persist) != 0 {
				t.Fatalf("addObserved accepted=%t persist=%+v, want false/empty", accepted, persist)
			}
			res, err := st.Apply(liveObservedEvent(tc.replay), 999999)
			if err != nil {
				t.Fatalf("replay apply failed: %v", err)
			}
			// KindAgent unconditionally sets res.Changed=true at state.go:580;
			// KindStatus leaves res.Changed=false when addObserved rejects.
			if tc.agent == "" && res.Changed {
				t.Fatalf("replayed pruned middle repeat set res.Changed = true")
			}
			if len(res.Observed) != 0 {
				t.Fatalf("replayed pruned middle repeat emitted %+v, want empty", res.Observed)
			}
			if !reflect.DeepEqual(st.observations, prevObs) {
				t.Fatalf("replayed pruned middle repeat mutated st.observations")
			}
			if st.observed[tc.agent] != prevPtr {
				t.Fatalf("replayed pruned middle repeat replaced *ObservedModel pointer")
			}
		})
	}
}

func TestLiveObservedLateDifferentModelAndSuccessor(t *testing.T) {
	t.Run("inside-pruned-span", func(t *testing.T) {
		st := NewState("late-diff-pruned")
		for i := 1; i <= 15; i++ {
			r := ObservedRecord{
				ModelObservation: ModelObservation{
					ID:     fmt.Sprintf("r-%02d", i),
					Model:  "m1",
					Source: "pi.assistant",
					At:     int64(i * 1000),
				},
			}
			if _, err := st.Apply(liveObservedEvent(r), r.At); err != nil {
				t.Fatal(err)
			}
		}
		// Retained before late arrival: 1000 (first) and 8000..15000 (latest 8).
		late := ObservedRecord{
			ModelObservation: ModelObservation{
				ID:     "late-m2",
				Model:  "m2",
				Source: "pi.assistant",
				At:     5000,
			},
		}
		res, err := st.Apply(liveObservedEvent(late), 20000)
		if err != nil {
			t.Fatal(err)
		}
		if !res.Changed {
			t.Fatal("late different-model arrival left res.Changed = false")
		}
		if len(res.Observed) != 2 {
			t.Fatalf("len(res.Observed) = %d (%+v), want 2", len(res.Observed), res.Observed)
		}
		if res.Observed[0].ID != "late-m2" || res.Observed[1].ID != "r-08" {
			t.Fatalf("res.Observed = %+v, want [late-m2, r-08]", res.Observed)
		}
		wantHistory := []ModelChange{
			{Model: "m1", At: 1000, Source: "pi.assistant"},
			{Previous: "m1", Model: "m2", At: 5000, Source: "pi.assistant"},
			{Previous: "m2", Model: "m1", At: 8000, Source: "pi.assistant"},
		}
		if !reflect.DeepEqual(st.observed[""].History, wantHistory) {
			t.Fatalf("History = %+v, want %+v", st.observed[""].History, wantHistory)
		}
		if st.observed[""].Current.ID != "r-15" {
			t.Fatalf("Current = %+v, want r-15", st.observed[""].Current)
		}
	})

	t.Run("inside-recent-window", func(t *testing.T) {
		st := NewState("late-diff-recent")
		for i := 1; i <= 15; i++ {
			r := ObservedRecord{
				ModelObservation: ModelObservation{
					ID:     fmt.Sprintf("r-%02d", i),
					Model:  "m1",
					Source: "pi.assistant",
					At:     int64(i * 1000),
				},
			}
			if _, err := st.Apply(liveObservedEvent(r), r.At); err != nil {
				t.Fatal(err)
			}
		}
		late := ObservedRecord{
			ModelObservation: ModelObservation{
				ID:     "late-m3",
				Model:  "m3",
				Source: "pi.assistant",
				At:     11500,
			},
		}
		res, err := st.Apply(liveObservedEvent(late), 20000)
		if err != nil {
			t.Fatal(err)
		}
		if !res.Changed || len(res.Observed) != 2 {
			t.Fatalf("changed=%t observed=%+v, want changed=true len=2", res.Changed, res.Observed)
		}
		if res.Observed[0].ID != "late-m3" || res.Observed[1].ID != "r-12" {
			t.Fatalf("res.Observed = %+v, want [late-m3, r-12]", res.Observed)
		}
		wantHistory := []ModelChange{
			{Model: "m1", At: 1000, Source: "pi.assistant"},
			{Previous: "m1", Model: "m3", At: 11500, Source: "pi.assistant"},
			{Previous: "m3", Model: "m1", At: 12000, Source: "pi.assistant"},
		}
		if !reflect.DeepEqual(st.observed[""].History, wantHistory) {
			t.Fatalf("History = %+v, want %+v", st.observed[""].History, wantHistory)
		}
	})

	t.Run("supersedes-old-change-point", func(t *testing.T) {
		st := NewState("late-supersede")
		records := []ObservedRecord{
			{ModelObservation: ModelObservation{ID: "r-01", Model: "m1", Source: "pi.assistant", At: 1000}},
		}
		for i := 2; i <= 10; i++ {
			records = append(records, ObservedRecord{
				ModelObservation: ModelObservation{ID: fmt.Sprintf("r-%02d", i), Model: "m2", Source: "pi.assistant", At: int64(i * 1000)},
			})
		}
		for _, r := range records {
			if _, err := st.Apply(liveObservedEvent(r), r.At); err != nil {
				t.Fatal(err)
			}
		}
		late := ObservedRecord{
			ModelObservation: ModelObservation{ID: "late-m2", Model: "m2", Source: "pi.assistant", At: 1500},
		}
		res, err := st.Apply(liveObservedEvent(late), 20000)
		if err != nil {
			t.Fatal(err)
		}
		if !res.Changed || len(res.Observed) != 1 || res.Observed[0].ID != "late-m2" {
			t.Fatalf("changed=%t observed=%+v, want [late-m2]", res.Changed, res.Observed)
		}
		if _, exists := st.observations[observationKey(records[1])]; exists {
			t.Fatalf("superseded change point %s was not pruned", records[1].ID)
		}
		wantHistory := []ModelChange{
			{Model: "m1", At: 1000, Source: "pi.assistant"},
			{Previous: "m1", Model: "m2", At: 1500, Source: "pi.assistant"},
		}
		if !reflect.DeepEqual(st.observed[""].History, wantHistory) {
			t.Fatalf("History = %+v, want %+v", st.observed[""].History, wantHistory)
		}
	})
}

func TestLiveObservedSnapshotImmutability(t *testing.T) {
	st := NewState("snap-immutable")
	for i := 0; i < 12; i++ {
		leadRec := ObservedRecord{
			ModelObservation: ModelObservation{
				ID:     fmt.Sprintf("lead-%02d", i),
				Model:  "m1",
				Source: "pi.assistant",
				At:     int64(1000 + i*100),
			},
		}
		if _, err := st.Apply(liveObservedEvent(leadRec), leadRec.At); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			childRec := ObservedRecord{
				AgentID: "child-a",
				ModelObservation: ModelObservation{
					ID:     "child-00",
					Model:  "c1",
					Source: "pi.assistant",
					At:     1000,
				},
			}
			if _, err := st.Apply(liveObservedEvent(childRec), childRec.At); err != nil {
				t.Fatal(err)
			}
		}
	}

	snap1 := st.Snapshot(5000)
	leadModel1 := snap1.Lead.Observed
	childModel1 := snap1.ObservedAgents["child-a"]
	if leadModel1 == nil || childModel1 == nil {
		t.Fatal("missing ObservedModel on initial snapshot")
	}
	if cap(leadModel1.History) != len(leadModel1.History) || cap(childModel1.History) != len(childModel1.History) {
		t.Fatal("published History must be clipped to length")
	}
	wantLeadCurrent := leadModel1.Current
	wantLeadHistory := append([]ModelChange(nil), leadModel1.History...)
	wantChildCurrent := childModel1.Current
	wantChildHistory := append([]ModelChange(nil), childModel1.History...)

	// Advance lead with both same-model evictions and a model change.
	for i := 12; i < 20; i++ {
		model := "m1"
		if i >= 16 {
			model = "m2"
		}
		r := ObservedRecord{
			ModelObservation: ModelObservation{
				ID:     fmt.Sprintf("lead-%02d", i),
				Model:  model,
				Source: "pi.assistant",
				At:     int64(1000 + i*100),
			},
		}
		if _, err := st.Apply(liveObservedEvent(r), r.At); err != nil {
			t.Fatal(err)
		}
	}

	if !reflect.DeepEqual(leadModel1.Current, wantLeadCurrent) || !reflect.DeepEqual(leadModel1.History, wantLeadHistory) {
		t.Fatalf("earlier snapshot lead ObservedModel mutated: got %+v", leadModel1)
	}
	if !reflect.DeepEqual(childModel1.Current, wantChildCurrent) || !reflect.DeepEqual(childModel1.History, wantChildHistory) {
		t.Fatalf("earlier snapshot child ObservedModel mutated: got %+v", childModel1)
	}
	if st.observed["child-a"] != childModel1 {
		t.Fatal("unrelated agent *ObservedModel pointer was replaced on lead update")
	}
	snap2 := st.Snapshot(9000)
	if snap2.Lead.Observed == leadModel1 {
		t.Fatal("lead update reused earlier snapshot *ObservedModel pointer")
	}
	if snap2.Lead.Observed.Current.Model != "m2" || len(snap2.Lead.Observed.History) != 2 {
		t.Fatalf("updated snapshot lead ObservedModel = %+v", snap2.Lead.Observed)
	}
}

// Reproduces the round-36 out-of-order arrival sequence from
// TestObservedStorageGetsOnlyFoldChanges: rejecting same-model middle repeats
// even inside the recent-8 window keeps live st.observations and durable
// stored.observations identical so a late different-model record never causes
// phantom transitions in durable storage.
func TestLiveObservedOutOfOrderRepeatNoPhantomTransition(t *testing.T) {
	rec := func(id, model string, at int64) ObservedRecord {
		return ObservedRecord{ModelObservation: ModelObservation{
			ID: id, Model: model, Source: "pi.assistant", At: at,
		}}
	}
	steps := []struct {
		r            ObservedRecord
		wantRejected bool
	}{
		{rec("-3", "m2", 5), false},
		{rec("-5", "m1", 6), false},
		{rec("-0", "m2", 7), false},
		{rec("-9", "m1", 6), true}, // same-model middle repeat inside recent-8
		{rec("-1", "m2", 7), false},
		{rec("-2", "m0", 7), false},
		{rec("-11", "m1", 4), false},
		{rec("-10", "m1", 6), false},
		{rec("-6", "m1", 6), true}, // same-model middle repeat inside recent-8
		{rec("-4", "m1", 2), false},
		{rec("-8", "m1", 1), false},
		{rec("-7", "m2", 2), false}, // late different-model arrival before -11
	}

	st := NewState("ooo-no-phantom")
	stored := NewState("")
	for i, step := range steps {
		res, err := st.Apply(liveObservedEvent(step.r), step.r.At)
		if err != nil {
			t.Fatalf("step %d (%s): %v", i, step.r.ID, err)
		}
		if step.wantRejected {
			if res.Changed || len(res.Observed) != 0 {
				t.Fatalf("step %d (%s): changed=%t observed=%+v, want false/empty", i, step.r.ID, res.Changed, res.Observed)
			}
		} else if !res.Changed || len(res.Observed) == 0 {
			t.Fatalf("step %d (%s): changed=%t observed=%+v, want accepted+persisted", i, step.r.ID, res.Changed, res.Observed)
		}
		stored.SeedObserved(res.Observed)
		if !reflect.DeepEqual(stored.observations, st.observations) {
			t.Fatalf("step %d (%s): stored.observations != st.observations", i, step.r.ID)
		}
		if !reflect.DeepEqual(stored.observed, st.observed) {
			t.Fatalf("step %d (%s): stored.observed != st.observed\nstored=%+v\nstate =%+v", i, step.r.ID, stored.observed[""], st.observed[""])
		}
	}

	wantHistory := []ModelChange{
		{Model: "m1", At: 1, Source: "pi.assistant"},
		{Previous: "m1", Model: "m2", At: 2, Source: "pi.assistant"},
		{Previous: "m2", Model: "m1", At: 4, Source: "pi.assistant"},
		{Previous: "m1", Model: "m2", At: 5, Source: "pi.assistant"},
		{Previous: "m2", Model: "m1", At: 6, Source: "pi.assistant"},
		{Previous: "m1", Model: "m2", At: 7, Source: "pi.assistant"},
		{Previous: "m2", Model: "m0", At: 7, Source: "pi.assistant"},
	}
	if !reflect.DeepEqual(st.observed[""].History, wantHistory) {
		t.Fatalf("History = %+v, want %+v", st.observed[""].History, wantHistory)
	}
}
