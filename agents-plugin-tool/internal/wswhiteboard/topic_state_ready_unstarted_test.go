package wswhiteboard

import (
	"strings"
	"testing"
)

const readyStem = "261225-feat-x"

type readyFakeTickets struct {
	status map[string]string
}

func (f readyFakeTickets) TicketStatus(stem string) (string, bool) {
	s, ok := f.status[stem]
	return s, ok
}

type readyFakeLease struct {
	readyFakeTickets
	started, known bool
	calls          int
}

func (f *readyFakeLease) TicketStarted(string) (bool, bool) {
	f.calls++
	return f.started, f.known
}

func readyUnstartedApply(t *testing.T, tickets TicketResolver, extra string) string {
	t.Helper()
	s := &State{}
	cmds := `<wb:topic name="w" label="W"><wb:log>w</wb:log><wb:state value="waiting" on="ticket:` + readyStem + `"/></wb:topic>` + extra
	out, problems := Apply(s, cmds, Env{Now: stateNow, Tickets: tickets})
	if len(problems) != 0 {
		t.Fatalf("Apply: %v", problems)
	}
	if len(s.Items) != strings.Count(extra, "<wb:add") {
		t.Fatalf("warning synthesized asks: %+v", s.Items)
	}
	return out.Info
}

func TestWaitingReadyUnstartedWarning(t *testing.T) {
	ready := readyFakeTickets{status: map[string]string{readyStem: TicketReady}}
	implLink := `<wb:topic name="impl" tickets="` + readyStem + `"><wb:log>i</wb:log><wb:state value="implementing" owner="executor" eta_minutes="1"/></wb:topic>`
	implOther := `<wb:topic name="impl" tickets="261225-feat-other"><wb:log>i</wb:log><wb:state value="implementing" owner="executor" eta_minutes="1"/></wb:topic>`
	ask := `<wb:topic name="w"><wb:add class="check"><wb:title>Verify</wb:title></wb:add></wb:topic>`
	const want = `waiting_ready_unstarted: "W" (ticket:` + readyStem + `)`
	for _, tc := range []struct {
		name    string
		tickets TicketResolver
		extra   string
		warn    bool
	}{
		{"unleased ready, lease-aware", &readyFakeLease{readyFakeTickets: ready, known: true}, "", true},
		{"lease says started", &readyFakeLease{readyFakeTickets: ready, started: true, known: true}, "", false},
		{"open ask", &readyFakeLease{readyFakeTickets: ready, known: true}, ask, false},
		{"plain, no implementing", ready, "", true},
		{"plain, unrelated implementing", ready, implOther, true},
		{"plain, linked implementing", ready, implLink, false},
		{"unknown lease, no implementing", &readyFakeLease{readyFakeTickets: ready}, "", true},
		{"unknown lease, linked implementing", &readyFakeLease{readyFakeTickets: ready}, implLink, false},
		{"known lease overrides board link", &readyFakeLease{readyFakeTickets: ready, known: true}, implLink, true},
		{"nil resolver", nil, "", false},
		{"todo", readyFakeTickets{status: map[string]string{readyStem: TicketTodo}}, "", false},
		{"done", readyFakeTickets{status: map[string]string{readyStem: TicketDone}}, "", false},
		{"unknown stem", readyFakeTickets{status: map[string]string{}}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := readyUnstartedApply(t, tc.tickets, tc.extra)
			if got := strings.Contains(info, want); got != tc.warn {
				t.Fatalf("warn=%v want %v: %q", got, tc.warn, info)
			}
			if tc.warn && !strings.HasSuffix(info, want) {
				t.Fatalf("not appended last: %q", info)
			}
		})
	}
}

func TestWaitingReadyUnstartedNoLookupWithOpenAsk(t *testing.T) {
	f := &readyFakeLease{readyFakeTickets: readyFakeTickets{status: map[string]string{readyStem: TicketReady}}, known: true}
	readyUnstartedApply(t, f, `<wb:topic name="w"><wb:add class="check"><wb:title>Verify</wb:title></wb:add></wb:topic>`)
	if f.calls != 0 {
		t.Fatalf("lease lookups with open ask: %d", f.calls)
	}
}
