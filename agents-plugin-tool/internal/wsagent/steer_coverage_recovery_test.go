package wsagent

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

func TestWorkerSteerCoverageRecovery(t *testing.T) {
	runQueuedMailBackends(t, func(t *testing.T, kind ProcessKind) {
		t.Run("promoted", func(t *testing.T) { checkRecoveredOvertake(t, kind, false) })
		t.Run("cancelled gap", func(t *testing.T) { checkRecoveredOvertake(t, kind, true) })
	})
}

func checkRecoveredOvertake(t *testing.T, kind ProcessKind, cancel bool) {
	c, p := newQueuedMailWorker(t, kind, nil)
	c.rec.Parent = &ParentRef{Kind: ParentConversation, ReplyID: "parent"}
	mail := &childMailRecorder{}
	c.r.opts.ChildMail = mail.add
	c.rec.Sends, c.rec.TurnMark, c.rec.Drained = 1, 1, 1
	c.restoreSendCoverage()
	send := func(text string, steer bool) string {
		t.Helper()
		c.wmu.Lock()
		defer c.wmu.Unlock()
		c.mu.Lock()
		name, err := c.enqueueInputLocked(text, false, false, "", steer)
		if err != nil {
			t.Fatal(err)
		}
		return name
	}
	take := func(text string) {
		t.Helper()
		c.steer()
		if len(p.attempts) != 1 || !strings.Contains(p.attempts[0].Text, text) {
			t.Fatalf("steering %q: %+v", text, p.attempts)
		}
		s := p.attempts[0]
		if kind == ProcessDurable {
			c.acceptDurableSteer(s.ID)
		} else {
			c.steerAnswered(SteerAnswer{Text: s.Text})
			c.steerTaken(s.Text, false)
		}
	}
	if cancel {
		if _, err := wsinbox.Cancel(c.inbox, send("cancel me", false)); err != nil {
			t.Fatal(err)
		}
		c.refreshHeld()
	}
	held := send("promote me", false)
	send("overtaking", true)
	take("overtaking")

	// Rebuild the loop from its persisted record and original inbox.
	// No steer journal entry survives the first receipt.
	saved := queuedMailSnapshot(t, c)
	if !saved.TurnOpen || saved.TurnMark != 1 || saved.Drained != 2 || len(saved.Steered)+len(saved.DurableSteers) != 0 {
		t.Fatalf("after overtake: %+v", saved)
	}
	inbox := c.inbox
	c, p = restoreQueuedMailWorker(t, kind, saved)
	c.r.opts.ChildMail = mail.add
	c.inbox = inbox
	c.refreshHeld()
	c.restoreSendCoverage()
	if c.drained != 1 || c.turnMark != 1 || c.steerDrainMark != 2 || c.held != 1 {
		t.Fatalf("restored drained=%d turn=%d candidate=%d held=%d", c.drained, c.turnMark, c.steerDrainMark, c.held)
	}
	if _, err := wsinbox.Steer(inbox, held); err != nil {
		t.Fatal(err)
	}
	take("promote me")
	want := uint64(3)
	if cancel {
		want = 1
	}
	c.turn, c.reply = false, "answer"
	if err := c.completeTurn(TurnDone, "", c.turnMark); err != nil {
		t.Fatal(err)
	}
	c.kick()
	rec := queuedMailSnapshot(t, c)
	if rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Mark != want || rec.Drained != want || c.settled.mark != want {
		t.Fatalf("want mark %d, settled=%+v last=%+v drained=%d", want, c.settled, rec.LastTurn, rec.Drained)
	}
	got := mail.list()
	if cancel {
		if len(got) != 2 || !strings.Contains(got[1].env.Content, "(cancelled)") {
			t.Fatalf("missing cancellation: %+v", got)
		}
	} else if len(got) != 1 || got[0].env.Content != "answer" {
		t.Fatalf("unexpected parent mail: %+v", got)
	}
}

func TestWorkerSteerCoverageRecoveryBoundaries(t *testing.T) {
	// Older writers saved a raw send snapshot of 3. Two inputs remain
	// held, including a fourth send that arrived after the steer.
	rec := Record{Parent: &leadParent, TurnOpen: true, Sends: 4, Drained: 3, TurnMark: 1,
		Steered: []steeredReport{{Seq: 1}}, SteerMarks: map[int]uint64{1: 3}}
	c := &conv{rec: rec, held: 2}
	c.restoreSendCoverage()
	if c.steered[0].Mark != 1 || c.drained != 1 || c.steerDrainMark != 2 {
		t.Fatalf("legacy steer=%d drained=%d count=%d", c.steered[0].Mark, c.drained, c.steerDrainMark)
	}

	// Downgrade retirement closes the record directly. A later restart
	// must not seed the next turn from the old count.
	rec.TurnOpen, rec.Voided, rec.Drained = false, 1, 2
	rec.Steered, rec.SteerMarks = nil, nil
	retired := &conv{rec: rec, held: 2}
	retired.restoreSendCoverage()
	if retired.drained != 1 || retired.steerDrainMark != 0 {
		t.Fatalf("retired drained=%d count=%d", retired.drained, retired.steerDrainMark)
	}

	// A zero-mark legacy turn may be retired using Drained alone.
	rec.TurnOpen, rec.TurnMark, rec.Voided = true, 0, 0
	rec.saveSteerDrain(0, 2)
	if rec.Drained != 0 {
		t.Fatalf("retirement would void %d unproven sends", rec.Drained)
	}
}
