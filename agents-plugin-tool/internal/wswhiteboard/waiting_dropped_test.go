package wswhiteboard

import (
	"strings"
	"testing"
)

func TestWaitingViewHasDropped(t *testing.T) {
	tickets := fakeTickets{"261115-feat-done": TicketDone, "261115-bug-dropped": TicketDropped}
	for _, tc := range []struct {
		name, on string
		dropped  bool
	}{
		{"all-done", "ticket:261115-feat-done", false},
		{"mixed", "ticket:261115-feat-done ticket:261115-bug-dropped", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := waitingBoard(t)
			stateApply(t, s, stateCommand("waiting", `on="`+tc.on+`"`), stateNow)
			w := s.WaitingTopics(tickets)["Work"]
			if !w.Ready || w.HasDropped != tc.dropped {
				t.Fatalf("view: %+v", w)
			}
			for _, dep := range w.Targets {
				if !dep.Resolved {
					t.Fatalf("target not resolved: %+v", dep)
				}
			}
		})
	}
}

func TestDependencyPopoverDroppedBlocker(t *testing.T) {
	deps := []DependencyView{
		{Token: "ticket:a", Label: "ticket:a", Status: "done", Resolved: true},
		{Token: "ticket:b", Label: "ticket:b", Status: "dropped", Resolved: true},
	}
	topic := TopicView{Name: "work", Label: "Work", Anchor: "topic-work", WaitingReady: true, WaitingDropped: true, Dependencies: deps}
	view := View{Layout: LayoutFull, ReplyID: "r", Lang: "en", Topics: []TopicView{topic}}
	for _, out := range stateViewOutputs(t, view) {
		wantAll(t, out, "Ready to proceed · A blocker was dropped — re-check this work",
			`class="dbtn amber"`, `class="sum amber"`, `href="#i-ask"`)
		wantNone(t, out, `class="dbtn green"`, `class="sum green"`, `class="bar green"`, "All targets resolved")
	}
	topic.WaitingDropped = false
	for _, out := range stateViewOutputs(t, View{Layout: view.Layout, ReplyID: "r", Lang: "en", Topics: []TopicView{topic}}) {
		wantAll(t, out, "Ready to proceed · All targets resolved", `class="dbtn green"`, `class="sum green"`)
		wantNone(t, out, "blocker was dropped", `href="#i-ask"`)
	}
}

func TestPlanUnblockedDroppedWording(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  string
		dropped bool
	}{{"done", TicketDone, false}, {"dropped", TicketDropped, true}} {
		t.Run(tc.name, func(t *testing.T) {
			s := waitingBoard(t)
			stateApply(t, s, stateCommand("waiting", `on="ticket:261115-feat-x"`), stateNow)
			plans := s.planUnblocked("lead", map[string]string{"Work": "t2"}, fakeTickets{"261115-feat-x": tc.status})
			if len(plans) != 1 {
				t.Fatalf("plans: %+v", plans)
			}
			msg := plans[0].message
			if !strings.Contains(msg, "resolved targets: ticket:261115-feat-x") {
				t.Fatal(msg)
			}
			if got := strings.Contains(msg, "blocker dropped: ticket:261115-feat-x"); got != tc.dropped {
				t.Fatalf("dropped wording=%v: %s", got, msg)
			}
			if !tc.dropped && !strings.Contains(msg, "resolved targets: ticket:261115-feat-x\nReconcile") {
				t.Fatal(msg)
			}
		})
	}
}
