package wsagent

import (
	"errors"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDeliverMeetingTranscriptRefusals(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"closed", "worker", "child-lead", "handoff", "turn", "compacting", "command", "pending", "stopped-loop"} {
		t.Run(kind, func(t *testing.T) {
			c := &conv{rec: Record{Lead: true, ReplyID: "lead"}, reqs: make(chan func()), done: make(chan struct{}), alarmActivityGen: 17}
			r := &Runner{convs: map[string]*conv{"lead": c}}
			c.r = r
			want := ErrMeetingLeadBusy
			switch kind {
			case "closed":
				c.closed = true
				c.syncStateLocked()
				want = ErrMeetingLeadGone
			case "worker":
				c.rec.Lead = false
				want = ErrMeetingLeadGone
			case "child-lead":
				c.rec.Parent = &ParentRef{ReplyID: "parent"}
				want = ErrMeetingLeadGone
			case "handoff":
				c.rec.HandedOffAt = "now"
				want = ErrMeetingLeadGone
			case "turn":
				c.turn = true
			case "compacting":
				c.compacting = true
			case "command":
				c.compactCommand = true
			case "pending":
				c.held = 1
			case "stopped-loop":
				close(c.done)
				want = ErrMeetingLeadGone
			}
			if kind != "stopped-loop" {
				go func() {
					defer close(c.done)
					for fn := range c.reqs {
						fn()
					}
				}()
				t.Cleanup(func() { close(c.reqs); wstestutil.WaitSignal(t, "meeting refusal loop joined", c.done) })
			}
			if err := r.DeliverMeetingTranscript("lead", "meeting"); !errors.Is(err, want) {
				t.Fatalf("got %v want %v", err, want)
			}
			if c.alarmCheckPending || c.alarmCheckReport != "" || c.alarmActivityGen != 17 {
				t.Fatal("refusal changed alarm state")
			}
		})
	}
	r := &Runner{parked: map[string]bool{"parked": true}}
	for _, id := range []string{"unknown", "parked"} {
		if err := r.DeliverMeetingTranscript(id, "meeting"); !errors.Is(err, ErrMeetingLeadGone) {
			t.Fatal(err)
		}
	}
}

func TestDeliverMeetingTranscriptOrdinarySettleAndAlarmState(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	settled := make(chan LeadTurnSnapshot, 16)
	idle := make(chan LeadIdleSnapshot, 16)
	busy := make(chan string, 16)
	h.opts.OnLeadBusy = func(id string) { busy <- id }
	h.opts.OnLeadTurnSettled = func(_ string, s LeadTurnSnapshot) { settled <- s }
	h.opts.OnLeadIdle = func(_ string, s LeadIdleSnapshot) { idle <- s }
	h.start()
	id, holder := h.runLead("initial")
	alarmReceive(t, busy)
	h.holders.out(holder, turnLines("sess-1", "u1", "done")...)
	h.idle(id)
	alarmReceive(t, settled)
	before := alarmReceive(t, idle)
	c := h.runner.resident(id)
	// Normal admission increments activity exactly once in notifyLeadBusy.
	// An extra method-owned write would break this exact delta.
	if err := h.runner.DeliverMeetingTranscript(id, "first transcript"); err != nil {
		t.Fatal(err)
	}
	c.do(func() {
		if c.alarmCheckPending || c.alarmCheckReport != "" || c.alarmActivityGen != before.ActivityGen+1 {
			t.Error("method directly wrote alarm state")
		}
		if c.turnAlarmCheckOnly || c.turnDaemonInternal {
			t.Error("meeting tagged internal or alarm-only")
		}
	})
	h.holders.out(holder, turnLines("sess-1", "u2", "notes updated")...)
	h.idle(id)
	alarmReceive(t, busy)
	snap := alarmReceive(t, settled)
	alarmReceive(t, idle)
	if snap.AlarmCheckOnly || snap.DaemonInternal || snap.TurnReply != "notes updated" {
		t.Fatalf("settle=%+v", snap)
	}
	if err := h.runner.DeliverMeetingTranscript(id, "second transcript"); err != nil {
		t.Fatal(err)
	}
	alarmReceive(t, busy)
	c.do(func() {
		if c.alarmActivityGen != before.ActivityGen+2 || c.alarmCheckPending || c.alarmCheckReport != "" {
			t.Error("ordinary admission accounting changed")
		}
	})
	h.holders.out(holder, turnLines("sess-1", "u3", "decisions updated")...)
	h.idle(id)
	snap = alarmReceive(t, settled)
	final := alarmReceive(t, idle)
	if snap.AlarmCheckOnly || snap.DaemonInternal || final.DaemonInternal || final.AlarmCheckOnly {
		t.Fatal("meeting omitted ordinary settle path")
	}
}
