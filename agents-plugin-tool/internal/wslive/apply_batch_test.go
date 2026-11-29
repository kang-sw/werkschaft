package wslive

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"
)

// batchEvent is a random event over a roster large enough to overflow both
// retention caps: pi rows with parent chains, reply-ids, liveness and
// evidence; native rows that alias onto them by id or reply-id; agy native
// rows; lead events, permissions, resets, and refused events.
func batchEvent(r *rand.Rand, step int) Event {
	pi := func() string { return fmt.Sprintf("pi:c%d", r.Intn(90)) }
	statuses := []string{StatusRunning, StatusRunning, StatusDone, StatusFailed, ""}
	switch n := r.Intn(100); {
	case n < 55:
		id := pi()
		ev := Event{Kind: KindAgent, AgentID: id, AgentKind: AgentKindPi, Status: statuses[r.Intn(len(statuses))],
			SessionKey: "key-" + id[3:], Label: "row " + id, Holding: r.Intn(6) == 0, Alive: r.Intn(4) == 0}
		if r.Intn(10) == 0 {
			ev.SessionKey += "-moved" // a reply-id change
		}
		if r.Intn(3) == 0 {
			ev.ParentID = pi()
		}
		if r.Intn(8) == 0 {
			ev.BackgroundTasks = 1
		}
		if r.Intn(3) == 0 {
			ev.Observed = &ModelObservation{ID: fmt.Sprintf("o%d", r.Intn(400)), Model: fmt.Sprintf("m%d", r.Intn(3)), Source: "pi.assistant", At: int64(step - r.Intn(50))}
		}
		if r.Intn(4) == 0 {
			ev.At = int64(step - r.Intn(30)) // a replayed clock
		}
		return ev
	case n < 65:
		k := r.Intn(90)
		ev := Event{Kind: KindAgent, AgentID: fmt.Sprintf("c%d", k), Status: statuses[r.Intn(len(statuses))]}
		if r.Intn(2) == 0 {
			ev.AgentID, ev.SessionKey = fmt.Sprintf("n%d", k), fmt.Sprintf("key-c%d", k)
		}
		return ev
	case n < 70:
		return Event{Kind: KindAgent, AgentID: fmt.Sprintf("%sx%d", NativeAgyPrefix, r.Intn(10)), Status: statuses[r.Intn(len(statuses))]}
	case n < 75:
		return Event{Kind: KindPermission, AgentID: pi(), Tool: "exec", Clear: r.Intn(2) == 0}
	case n < 80:
		return Event{Kind: KindStatus, Observed: &ModelObservation{ID: fmt.Sprintf("lead%d", step), Model: "m", Source: "pi.assistant", At: int64(step)}}
	case n < 85:
		caption := fmt.Sprintf("step %d", step)
		return Event{Kind: KindAgent, Caption: &caption}
	case n < 92:
		return Event{Kind: KindAgent, AgentID: pi(), AgentKind: AgentKindPi, Status: "bogus"}
	case n < 93:
		return Event{Kind: KindReset}
	default:
		return Event{Kind: []string{KindTurnStart, KindTurnEnd}[r.Intn(2)]}
	}
}

func sameApply(t *testing.T, step int, ev Event, seqRes Result, seqErr error, batRes Result, batErr error) {
	t.Helper()
	if fmt.Sprint(seqErr) != fmt.Sprint(batErr) || !reflect.DeepEqual(seqRes, batRes) {
		t.Fatalf("step %d %+v: sequential (%+v, %v) != batch (%+v, %v)", step, ev, seqRes, seqErr, batRes, batErr)
	}
}

// TestBatchApplyMatchesSequential pins Batch.Apply to State.Apply: the same
// result after every event and the same whole state, retention bookkeeping
// (evicted order, aliases, reply-ids) included.
func TestBatchApplyMatchesSequential(t *testing.T) {
	skipped, retained := 0, 0
	for seed := range int64(8) {
		r := rand.New(rand.NewSource(seed))
		seq, bat := NewState("lead-key"), NewState("lead-key")
		b := bat.Batch()
		for step := range 1500 {
			ev := batchEvent(r, 10_000+step)
			now := int64(10_000 + step)
			seqRes, seqErr := seq.Apply(ev, now)
			batRes, batErr := b.Apply(ev, now)
			sameApply(t, step, ev, seqRes, seqErr, batRes, batErr)
			if !reflect.DeepEqual(*seq, *bat) {
				t.Fatalf("seed %d step %d %+v: states differ\nseq evicted %v\nbat evicted %v", seed, step, ev, seq.evicted, bat.evicted)
			}
		}
		// No Snapshot comparison: equal states render equal snapshots, but
		// two native rows aliasing one pi row merge in map order
		// (mergeSpawnAgents), so even one state's snapshots can differ.
		skipped += b.skipped
		retained += len(seq.evicted)
	}
	if skipped == 0 || retained == 0 {
		t.Fatalf("the run exercised no skipped pass (%d) or no eviction (%d)", skipped, retained)
	}
}

// TestBatchApplyRepeatedPassSkipsRetention replays an unchanged roster, as
// each seedSpawnRows pass does: after the first pass every row is reapplied
// with no retention pass, and the state still equals the sequential one.
func TestBatchApplyRepeatedPassSkipsRetention(t *testing.T) {
	var events []Event
	for i := range 40 {
		status := StatusDone
		if i%2 == 0 {
			status = StatusRunning
		}
		id := fmt.Sprintf("pi:c%d", i)
		ev := Event{Kind: KindAgent, AgentID: id, AgentKind: AgentKindPi, Status: status, SessionKey: "key-" + id, Label: id}
		if i >= 4 {
			ev.ParentID = fmt.Sprintf("pi:c%d", i/4)
		}
		events = append(events, ev)
		for j := range 2 {
			obs := ev
			obs.Observed = &ModelObservation{ID: fmt.Sprintf("%s-o%d", id, j), Model: "m", Source: "pi.assistant", At: int64(100 + j)}
			events = append(events, obs)
		}
	}
	seq, bat := NewState("lead-key"), NewState("lead-key")
	for pass := range 3 {
		b := bat.Batch()
		for i, ev := range events {
			now := int64(1_000*pass + i)
			seqRes, seqErr := seq.Apply(ev, now)
			batRes, batErr := b.Apply(ev, now)
			sameApply(t, i, ev, seqRes, seqErr, batRes, batErr)
		}
		if !reflect.DeepEqual(*seq, *bat) {
			t.Fatalf("pass %d: states differ", pass)
		}
		// The first event of a batch always runs its pass; a dropped
		// finished row is stale afterwards and runs none.
		if pass > 0 && b.skipped < len(events)/2 {
			t.Fatalf("pass %d skipped only %d of %d passes", pass, b.skipped, len(events))
		}
	}
}

// TestBatchApplyKeepsEvictionBetweenEvents is why retention is not simply
// deferred to the batch's end: a row evicted mid-batch makes its following
// evidence stale, so that evidence is dropped exactly as Apply drops it.
func TestBatchApplyKeepsEvictionBetweenEvents(t *testing.T) {
	seq, bat := NewState("lead-key"), NewState("lead-key")
	b := bat.Batch()
	apply := func(ev Event, now int64) {
		seqRes, seqErr := seq.Apply(ev, now)
		batRes, batErr := b.Apply(ev, now)
		sameApply(t, int(now), ev, seqRes, seqErr, batRes, batErr)
	}
	for i := range FinishedAgentCap + 1 {
		id := fmt.Sprintf("pi:c%d", i)
		apply(Event{Kind: KindAgent, AgentID: id, AgentKind: AgentKindPi, Status: StatusRunning, SessionKey: "key-" + id}, int64(10+i))
	}
	// The oldest finished row is evicted on the last end.
	for i := FinishedAgentCap; i >= 0; i-- {
		id := fmt.Sprintf("pi:c%d", i)
		apply(Event{Kind: KindAgent, AgentID: id, AgentKind: AgentKindPi, Status: StatusDone, SessionKey: "key-" + id}, int64(100-i))
	}
	evicted := fmt.Sprintf("pi:c%d", FinishedAgentCap)
	if bat.HasAgent(evicted) || len(bat.evicted) != 1 || bat.evicted[0] != evicted {
		t.Fatalf("evicted = %v, want [%s]", bat.evicted, evicted)
	}
	late := Event{Kind: KindAgent, AgentID: evicted, AgentKind: AgentKindPi, Status: StatusDone, SessionKey: "key-" + evicted,
		Observed: &ModelObservation{ID: "late", Model: "m", Source: "pi.assistant", At: 200}}
	held := len(bat.observations)
	apply(late, 200)
	if len(bat.observations) != held || bat.HasAgent(evicted) {
		t.Fatal("evidence of an evicted row was accepted")
	}
	if !reflect.DeepEqual(*seq, *bat) {
		t.Fatal("states differ")
	}
}

// TestBatchApplyHeldRetention leaves a HoldRetention fold to its release.
func TestBatchApplyHeldRetention(t *testing.T) {
	seq, bat := NewState("lead-key"), NewState("lead-key")
	releaseSeq, releaseBat := seq.HoldRetention(), bat.HoldRetention()
	b := bat.Batch()
	for i := range 80 {
		ev := Event{Kind: KindAgent, AgentID: fmt.Sprintf("pi:c%d", i), AgentKind: AgentKindPi, Status: StatusDone}
		seqRes, seqErr := seq.Apply(ev, int64(i))
		batRes, batErr := b.Apply(ev, int64(i))
		sameApply(t, i, ev, seqRes, seqErr, batRes, batErr)
	}
	if len(bat.agents) != 80 {
		t.Fatalf("held retention dropped rows: %d", len(bat.agents))
	}
	releaseSeq()
	releaseBat()
	if !reflect.DeepEqual(*seq, *bat) || len(bat.agents) != FinishedAgentCap {
		t.Fatalf("after release: %d rows", len(bat.agents))
	}
}

// BenchmarkBatchApplyRepeatedPass is one reapplied pass of 200 pi rows with
// their evidence, sequential Apply against Batch.Apply.
func BenchmarkBatchApplyRepeatedPass(b *testing.B) {
	var events []Event
	for i := range 200 {
		status := StatusDone
		if i%3 == 0 {
			status = StatusRunning
		}
		id := fmt.Sprintf("pi:c%d", i)
		ev := Event{Kind: KindAgent, AgentID: id, AgentKind: AgentKindPi, Status: status, SessionKey: "key-" + id, Label: id}
		events = append(events, ev)
		for j := range 2 {
			obs := ev
			obs.Observed = &ModelObservation{ID: fmt.Sprintf("%s-o%d", id, j), Model: "m", Source: "pi.assistant", At: int64(100 + j)}
			events = append(events, obs)
		}
	}
	for _, batch := range []bool{false, true} {
		name := "sequential"
		if batch {
			name = "batch"
		}
		b.Run(name, func(b *testing.B) {
			st := NewState("lead-key")
			for _, ev := range events {
				_, _ = st.Apply(ev, 1)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				apply := st.Apply
				if batch {
					apply = st.Batch().Apply
				}
				for _, ev := range events {
					_, _ = apply(ev, int64(i+2))
				}
			}
		})
	}
}
