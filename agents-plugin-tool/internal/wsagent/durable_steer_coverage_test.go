package wsagent

import (
	"cmp"
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type durableCoverageProc struct {
	*queuedMailProc
	turns int
}

func (p *durableCoverageProc) submitTurn(id, text string, steers []durableSteer, interactive bool) error {
	p.turns++
	return p.queuedMailProc.submitTurn(id, text, steers, interactive)
}

// Own the loop so a receipt can land between the checkpoint and its kick.
func durableCoveragePair(t *testing.T, board bool) (*conv, *durableCoverageProc, *childMailRecorder) {
	t.Helper()
	var c *conv
	var proc *queuedMailProc
	if board {
		c, proc = newBoardSteerLead(t, "Werk")
	} else {
		c, proc = newQueuedMailWorker(t, ProcessDurable, nil)
		// Only a conversation parent receives abnormal-exit notices.
		c.rec.Parent = &ParentRef{Kind: ParentConversation, ReplyID: "parent"}
		c.r.mu.Lock()
		c.r.convs[c.id] = c
		c.r.mu.Unlock()
		t.Cleanup(func() {
			c.r.mu.Lock()
			delete(c.r.convs, c.id)
			c.r.mu.Unlock()
		})
	}
	mail := &childMailRecorder{}
	c.r.opts.ChildMail = mail.add
	p := &durableCoverageProc{queuedMailProc: proc}
	c.proc = p
	c.sends, c.drained, c.turnMark = 1, 1, 1
	c.rec.Sends, c.rec.Drained, c.rec.TurnMark = 1, 1, 1
	for i, text := range []string{"earlier steer", "later steer"} {
		if _, err := c.r.Send(c.id, text); err != nil {
			t.Fatal(err)
		}
		wstestutil.WaitSignal(t, "send wakes durable inbox", c.inboxC)
		held, err := wsinbox.Held(c.inbox)
		if err != nil || len(held) != 1 {
			t.Fatalf("held before promotion = %+v, %v", held, err)
		}
		if _, err := wsinbox.Steer(c.inbox, held[0].Name); err != nil {
			t.Fatal(err)
		}
		c.steer()
		if len(p.attempts) != i+1 || p.attempts[i].ID == "" || p.attempts[i].Mark != uint64(i+2) || !strings.Contains(p.attempts[i].Text, text) {
			t.Fatalf("steer %d submissions = %+v", i, p.attempts)
		}
	}
	if p.attempts[0].ID == p.attempts[1].ID {
		t.Fatal("distinct steers share a receipt ID")
	}
	return c, p, mail
}

func durableCoverageRecord(t *testing.T, c *conv, mark uint64) Record {
	t.Helper()
	saved := queuedMailSnapshot(t, c)
	live := c.rec
	if c.turnMark != mark || live.TurnMark != mark || saved.TurnMark != mark ||
		saved.Sends != 3 || live.Sends != 3 || saved.Drained != 3 || live.Drained != 3 {
		t.Fatalf("want mark %d of 3, loop=%d, saved mark/sends/drained=%d/%d/%d, live=%d/%d/%d",
			mark, c.turnMark, saved.TurnMark, saved.Sends, saved.Drained, live.TurnMark, live.Sends, live.Drained)
	}
	if saved.TurnOpen != live.TurnOpen || saved.Voided != live.Voided ||
		!reflect.DeepEqual(saved.LastTurn, live.LastTurn) || !reflect.DeepEqual(saved.DurableTurn, live.DurableTurn) {
		t.Fatalf("saved open=%v voided=%d last=%+v turn=%+v, live open=%v voided=%d last=%+v turn=%+v",
			saved.TurnOpen, saved.Voided, saved.LastTurn, saved.DurableTurn, live.TurnOpen, live.Voided, live.LastTurn, live.DurableTurn)
	}
	if !slices.Equal(saved.Reports, live.Reports) || !reflect.DeepEqual(saved.Queued, live.Queued) ||
		!slices.EqualFunc(saved.DurableSteers, live.DurableSteers, func(a, b durableSteer) bool { return reflect.DeepEqual(a, b) }) {
		t.Fatalf("saved reports=%q queue=%+v steers=%+v, live reports=%q queue=%+v steers=%+v",
			saved.Reports, saved.Queued, saved.DurableSteers, live.Reports, live.Queued, live.DurableSteers)
	}
	return saved
}

func checkDurableCoverageDone(t *testing.T, c *conv, mail *childMailRecorder, turns uint64) {
	t.Helper()
	signal := c.settleC
	c.reply = "final answer"
	c.handle(Event{TurnID: c.rec.DurableTurn.ID, TurnEnd: true})
	wstestutil.WaitSignal(t, "durable settlement published", signal)
	c.kick()
	got, err := c.r.Wait(context.Background(), c.id, 0)
	if err != nil || got.Status != TurnDone || got.n != turns || got.mark != 3 || got.Message != "final answer" {
		t.Fatalf("Wait after idle kick = %+v, %v", got, err)
	}
	rec := durableCoverageRecord(t, c, 3)
	if c.turn || rec.TurnOpen || rec.DurableTurn != nil || len(rec.DurableSteers)+len(rec.Reports)+len(rec.Queued) != 0 || c.cancelledNoticeMark != 0 {
		t.Fatalf("unexpected work or cancellation after idle kick: %+v, cancelled=%d", rec, c.cancelledNoticeMark)
	}
	gotMail := mail.list()
	if rec.Lead {
		if len(gotMail) != 0 {
			t.Fatalf("lead mailed %+v", gotMail)
		}
	} else if rec.LastTurn == nil || rec.LastTurn.Mark != 3 || len(gotMail) != 1 ||
		gotMail[0].recipient != rec.Parent.ReplyID || gotMail[0].env.Content != "final answer" {
		t.Fatalf("worker settlement = %+v, parent mail = %+v", rec.LastTurn, gotMail)
	}
}

func TestDurableSteerCoverageReceipts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		first  int
		prefix uint64
	}{
		{"in order", 0, 2},
		{"later first", 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, p, mail := durableCoveragePair(t, false)
			id := c.rec.DurableTurn.ID
			c.handle(Event{TurnID: id, durableSteerID: p.attempts[tc.first].ID})
			rec := durableCoverageRecord(t, c, tc.prefix)
			remaining := p.attempts[1-tc.first]
			if len(rec.DurableSteers) != 1 || rec.DurableSteers[0].ID != remaining.ID || rec.DurableSteers[0].Mark != 3 {
				t.Fatalf("unresolved steer must retain coverage through 3: %+v", rec.DurableSteers)
			}
			c.handle(Event{TurnID: id, durableSteerID: remaining.ID})
			rec = durableCoverageRecord(t, c, 3)
			if !rec.TurnOpen || rec.DurableTurn == nil || rec.DurableTurn.ID != id || len(rec.DurableSteers) != 0 || c.settled.n != 0 {
				t.Fatalf("receipt failed to commit on original open turn: %+v", rec)
			}
			checkDurableCoverageDone(t, c, mail, 1)
			if p.turns != 0 {
				t.Fatalf("accepted steers started %d more turns", p.turns)
			}
		})
	}
}

func TestDurableSteerCoverageRequeue(t *testing.T) {
	for _, name := range []string{"reports", "board queue"} {
		t.Run(name, func(t *testing.T) {
			c, p, mail := durableCoveragePair(t, name == "board queue")
			id := c.rec.DurableTurn.ID
			first := p.attempts[0]
			fallback := cmp.Or(first.Clean, first.Text)
			c.handle(Event{TurnID: id, durableSteerID: p.attempts[1].ID})
			durableCoverageRecord(t, c, 1)
			c.turn, c.reply = false, "original answer"
			if err := c.completeTurn(TurnDone, "", c.turnMark); err != nil {
				t.Fatal(err)
			}
			checkFallback := func() {
				t.Helper()
				rec := durableCoverageRecord(t, c, 1)
				if rec.TurnOpen || rec.DurableTurn != nil || len(rec.DurableSteers) != 0 || c.settled.n != 1 || c.settled.mark != 1 || !c.hasPendingKick() {
					t.Fatalf("requeue lost original settlement or wake: %+v, settled=%+v", rec, c.settled)
				}
				if rec.Lead {
					if len(rec.Reports) != 0 || len(rec.Queued) != 1 || rec.Queued[0].Text != fallback || rec.Queued[0].After != 1 ||
						!rec.Queued[0].User || first.board == nil || !slices.Equal(rec.Queued[0].boardInputIDs(), first.board.IDs) {
						t.Fatalf("board fallback = %+v, reports=%q", rec.Queued, rec.Reports)
					}
				} else if rec.LastTurn != nil || rec.Voided != 1 || len(rec.Queued) != 0 || !slices.Equal(rec.Reports, []string{fallback}) {
					t.Fatalf("worker fallback = %+v", rec)
				}
				if got, err := c.r.Wait(context.Background(), c.id, 0); err != nil || got.Status != TurnRunning {
					t.Fatalf("Wait for requeued send = %+v, %v", got, err)
				}
			}
			checkFallback()
			// Exercise the ID lookup itself, even if the turn filter also drops the event.
			c.acceptDurableSteer(first.ID)
			checkFallback()
			c.kick()
			rec := durableCoverageRecord(t, c, 3)
			if !c.turn || rec.DurableTurn == nil || rec.DurableTurn.ID != p.turnID || p.turnID == "" || p.turnID == id ||
				rec.DurableTurn.Text != p.prompt || len(p.replayed) != 0 ||
				strings.Count(p.prompt, "earlier steer") != 1 || strings.Contains(p.prompt, "later steer") || len(rec.Reports)+len(rec.Queued) != 0 {
				t.Fatalf("fallback turn = %+v, submitted %q with %+v", rec.DurableTurn, p.prompt, p.replayed)
			}
			c.handle(Event{TurnID: id, durableSteerID: first.ID})
			if got, err := c.r.Wait(context.Background(), c.id, 0); err != nil || got.Status != TurnRunning || c.settled.mark != 1 {
				t.Fatalf("stale receipt during successor: Wait=%+v, %v, settled=%+v", got, err, c.settled)
			}
			checkDurableCoverageDone(t, c, mail, 2)
			if p.turns != 1 || len(p.attempts) != 2 {
				t.Fatalf("got %d fallback turns and %d steer attempts", p.turns, len(p.attempts))
			}
		})
	}
}
