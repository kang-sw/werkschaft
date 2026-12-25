package wswhiteboard

import (
	"strings"
	"testing"
)

const readyStem = "261225-feat-x"

// readyFakeLease is a TicketLeaseResolver over fakeTickets: started/known
// answer every stem unless perStem overrides it; calls counts lookups.
type readyFakeLease struct {
	fakeTickets
	started, known bool
	perStem        map[string]bool // known started answers by stem
	calls          map[string]int
}

func (f *readyFakeLease) TicketStarted(stem string) (bool, bool) {
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[stem]++
	if v, ok := f.perStem[stem]; ok {
		return v, true
	}
	return f.started, f.known
}

// readyApply applies cmds to s with status-only tickets and checks the
// apply wrote no waiting_ready_unstarted itself and synthesized no ask.
func readyApply(t *testing.T, s *State, tickets TicketResolver, cmds string) Outcome {
	t.Helper()
	before := len(s.Items)
	out, problems := Apply(s, cmds, Env{Now: stateNow, Tickets: tickets})
	if len(problems) != 0 {
		t.Fatalf("Apply: %v", problems)
	}
	if got := len(s.Items) - before; got != strings.Count(cmds, "<wb:add") {
		t.Fatalf("warning synthesized asks: %+v", s.Items)
	}
	if strings.Contains(out.Info, "waiting_ready_unstarted") {
		t.Fatalf("Apply rendered the lease warning under the lock: %q", out.Info)
	}
	return out
}

func waitingTopic(name, label, on string) string {
	return `<wb:topic name="` + name + `" label="` + label + `"><wb:log>w</wb:log><wb:state value="waiting" on="` + on + `"/></wb:topic>`
}

func TestWaitingReadyUnstartedWarning(t *testing.T) {
	ready := fakeTickets{readyStem: TicketReady}
	implLink := `<wb:topic name="impl" tickets="` + readyStem + `"><wb:log>i</wb:log><wb:state value="implementing" owner="executor" eta_minutes="1"/></wb:topic>`
	implOther := `<wb:topic name="impl" tickets="261225-feat-other"><wb:log>i</wb:log><wb:state value="implementing" owner="executor" eta_minutes="1"/></wb:topic>`
	ask := `<wb:topic name="w"><wb:add class="check"><wb:title>Verify</wb:title></wb:add></wb:topic>`
	const want = `waiting_ready_unstarted: "W" (ticket:` + readyStem + `)`
	for _, tc := range []struct {
		name    string
		tickets TicketResolver // under the lock (status only)
		leases  *readyFakeLease
		extra   string
		warn    bool
	}{
		{"unleased ready, lease-aware", ready, &readyFakeLease{known: true}, "", true},
		{"lease says started", ready, &readyFakeLease{started: true, known: true}, "", false},
		{"open ask", ready, &readyFakeLease{known: true}, ask, false},
		{"plain, no implementing", ready, nil, "", true},
		{"plain, unrelated implementing", ready, nil, implOther, true},
		{"plain, linked implementing", ready, nil, implLink, false},
		{"unknown lease, no implementing", ready, &readyFakeLease{}, "", true},
		{"unknown lease, linked implementing", ready, &readyFakeLease{}, implLink, false},
		{"known lease overrides board link", ready, &readyFakeLease{known: true}, implLink, true},
		{"nil resolver", nil, &readyFakeLease{known: true}, "", false},
		{"todo", fakeTickets{readyStem: TicketTodo}, &readyFakeLease{known: true}, "", false},
		{"done", fakeTickets{readyStem: TicketDone}, &readyFakeLease{known: true}, "", false},
		{"unknown stem", fakeTickets{}, &readyFakeLease{known: true}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := readyApply(t, &State{}, tc.tickets, waitingTopic("w", "W", "ticket:"+readyStem)+tc.extra)
			var leases TicketLeaseResolver
			if tc.leases != nil {
				leases = tc.leases
			}
			got := WaitingReadyUnstartedWarning(out.WaitingReady, leases)
			if (got == want) != tc.warn || (!tc.warn && got != "") {
				t.Fatalf("warning %q, want warn=%v", got, tc.warn)
			}
		})
	}
}

// TestWaitingReadyApplyNeverConsultsLeases pins the lock boundary: Apply
// consults only TicketStatus, even when the resolver could answer leases.
func TestWaitingReadyApplyNeverConsultsLeases(t *testing.T) {
	r := &readyFakeLease{fakeTickets: fakeTickets{readyStem: TicketReady}, known: true}
	out := readyApply(t, &State{}, r, waitingTopic("w", "W", "ticket:"+readyStem))
	if len(r.calls) != 0 {
		t.Fatalf("lease lookups under Apply: %v", r.calls)
	}
	want := []WaitingReadyCandidate{{Topic: "w", Label: "W", Stem: readyStem}}
	if len(out.WaitingReady) != 1 || out.WaitingReady[0] != want[0] {
		t.Fatalf("candidates %+v, want %+v", out.WaitingReady, want)
	}
}

func TestWaitingReadyUnstartedNoCandidateWithOpenAsk(t *testing.T) {
	out := readyApply(t, &State{}, fakeTickets{readyStem: TicketReady}, waitingTopic("w", "W", "ticket:"+readyStem)+`<wb:topic name="w"><wb:add class="check"><wb:title>Verify</wb:title></wb:add></wb:topic>`)
	if len(out.WaitingReady) != 0 {
		t.Fatalf("candidates with an open ask: %+v", out.WaitingReady)
	}
}

func TestWaitingReadyUnstartedMixedTargets(t *testing.T) {
	const other = "261225-feat-y"
	// owner and topic:x are not ticket targets even when a resolver would
	// call them ready; the todo ticket is filtered by status.
	tickets := fakeTickets{readyStem: TicketReady, other: TicketTodo, "owner": TicketReady, "x": TicketReady, "topic:x": TicketReady}
	out := readyApply(t, &State{}, tickets, `<wb:topic name="x"><wb:log>x</wb:log></wb:topic>`+waitingTopic("w", "W", "owner ticket:"+other+" topic:x ticket:"+readyStem))
	if len(out.WaitingReady) != 1 || out.WaitingReady[0].Stem != readyStem {
		t.Fatalf("candidates %+v, want only %s", out.WaitingReady, readyStem)
	}
	if got, want := WaitingReadyUnstartedWarning(out.WaitingReady, nil), `waiting_ready_unstarted: "W" (ticket:`+readyStem+`)`; got != want {
		t.Fatalf("warning %q, want %q", got, want)
	}
}

func TestWaitingReadyUnstartedSharedStemOrderAndMemo(t *testing.T) {
	const second, leased = "261225-feat-second", "261225-feat-leased"
	tickets := fakeTickets{readyStem: TicketReady, second: TicketReady, leased: TicketReady}
	// Topic keys sort b-topic after a-topic regardless of command order.
	cmds := waitingTopic("b-topic", "Beta", "ticket:"+readyStem) +
		waitingTopic("a-topic", "Alpha", "ticket:"+second+" ticket:"+leased+" ticket:"+readyStem)
	out := readyApply(t, &State{}, tickets, cmds)
	leases := &readyFakeLease{known: true, perStem: map[string]bool{leased: true}}
	got := WaitingReadyUnstartedWarning(out.WaitingReady, leases)
	want := `waiting_ready_unstarted: "Alpha" (ticket:` + second + `, ticket:` + readyStem + `), "Beta" (ticket:` + readyStem + `)`
	if got != want {
		t.Fatalf("warning\n got %q\nwant %q", got, want)
	}
	for stem, n := range leases.calls {
		if n != 1 {
			t.Fatalf("stem %s resolved %d times, want 1", stem, n)
		}
	}
	if len(leases.calls) != 3 {
		t.Fatalf("resolved stems %v, want 3", leases.calls)
	}
}

func TestWaitingReadyUnstartedClosedTopic(t *testing.T) {
	cmds := `<wb:topic name="w" label="W"><wb:log>w</wb:log><wb:state value="waiting" on="ticket:` + readyStem + `"/><wb:close result="parked"/></wb:topic>`
	out := readyApply(t, &State{}, fakeTickets{readyStem: TicketReady}, cmds)
	if len(out.WaitingReady) != 0 {
		t.Fatalf("closed topic candidates: %+v", out.WaitingReady)
	}
}

// TestWaitingReadyUnstartedClearedByLaterAsk pins the per-apply cadence: a
// later update opening an ask on the topic clears the warning.
func TestWaitingReadyUnstartedClearedByLaterAsk(t *testing.T) {
	s := &State{}
	tickets := fakeTickets{readyStem: TicketReady}
	out := readyApply(t, s, tickets, waitingTopic("w", "W", "ticket:"+readyStem))
	if WaitingReadyUnstartedWarning(out.WaitingReady, nil) == "" {
		t.Fatal("first apply: no warning")
	}
	out = readyApply(t, s, tickets, `<wb:topic name="w"><wb:add class="check"><wb:title>Hold until the prerequisite lands?</wb:title></wb:add></wb:topic>`)
	if len(out.WaitingReady) != 0 {
		t.Fatalf("ask did not clear the candidate: %+v", out.WaitingReady)
	}
}

// TestStructuralWarningsExposedSeparately pins that the existing structural
// lines reach Outcome.StructuralWarnings verbatim as Info carries them.
func TestStructuralWarningsExposedSeparately(t *testing.T) {
	out := readyApply(t, &State{}, nil, `<wb:topic name="d" label="D"><wb:log>d</wb:log><wb:state value="discussing"/></wb:topic>`+waitingTopic("w", "W", "owner"))
	want := []string{`discussing_without_open_items: "D"`, `waiting_without_implementing: "W"`}
	if len(out.StructuralWarnings) != 2 || out.StructuralWarnings[0] != want[0] || out.StructuralWarnings[1] != want[1] {
		t.Fatalf("structural %q, want %q", out.StructuralWarnings, want)
	}
	if !strings.Contains(out.Info, strings.Join(want, "\n")) {
		t.Fatalf("Info %q lacks the structural lines", out.Info)
	}
}
