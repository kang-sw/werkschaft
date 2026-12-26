package wsagent

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/codexshard"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

type boardConfirmedProc struct{ *queuedMailProc }

func (*boardConfirmedProc) SteerConfirmed() bool { return true }

// The test owns the conversation loop. The fake process inspects the lead
// from inside the write, before it can acknowledge, refuse or return.
func newBoardSteerLead(t *testing.T, transport string) (*conv, *queuedMailProc) {
	t.Helper()
	lead, _ := newBoardSidecarLead(t)
	rec := lead.rec
	rec.TurnOpen = true
	kind := ProcessExternal
	if transport == "Werk" {
		rec.Backend = BackendWerk
		rec.DurableTurn = &durableTurnInput{ID: "turn", Text: "A"}
		kind = ProcessDurable
	}
	c, p := restoreQueuedMailWorker(t, kind, rec)
	if transport == "confirmed" {
		c.proc = &boardConfirmedProc{p}
	}
	registerBoardSteerLead(t, c, lead.r.opts.WhiteboardRevision, false)
	return c, p
}

func registerBoardSteerLead(t *testing.T, c *conv, revision func(string, string) uint64, replaying bool) {
	t.Helper()
	c.r.opts.WhiteboardRevision = revision
	c.replaying = replaying
	c.r.mu.Lock()
	c.r.convs[c.id] = c
	c.r.mu.Unlock()
	t.Cleanup(func() {
		c.r.mu.Lock()
		delete(c.r.convs, c.id)
		c.r.mu.Unlock()
	})
}

func queueBoardSteer(t *testing.T, c *conv, text string) string {
	t.Helper()
	name, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{
		Parts: []string{text}, User: true, Steer: true, WhiteboardFirst: true,
		SentAt: 1700000000000,
	}, c.r.opts.Now())
	if err != nil {
		t.Fatal(err)
	}
	c.steer()
	return (wsinbox.Record{Name: name}).ID()
}

func boardSteerSnapshot(t *testing.T, c *conv, want ...string) *BoardSidecarWarning {
	t.Helper()
	ids, cell, resident := c.r.BoardSidecarInputs(c.rec.WSKey)
	if !resident || cell == nil || !slices.Equal(ids, want) {
		t.Fatalf("resident=%v warning=%v ids=%v, want %v", resident, cell, ids, want)
	}
	return cell
}

func TestBoardSidecarSteerDelivery(t *testing.T) {
	for _, transport := range []string{"Werk", "confirmed", "plain"} {
		for _, outcome := range []string{"accepted", "rejected"} {
			t.Run(transport+"/"+outcome, func(t *testing.T) {
				c, p := newBoardSteerLead(t, transport)
				first := sidecarInteraction(t, c, "A")
				first.Admit()
				if _, err := c.setWhiteboardOnlyOp(true); err != nil {
					t.Fatal(err)
				}
				checkA := func() {
					t.Helper()
					if boardSteerSnapshot(t, c, "A") != first {
						t.Fatal("pending or rejected steer replaced A's warning")
					}
				}
				reject := outcome == "rejected"
				p.onSteer = func(int) error {
					checkA()
					if reject && transport != "confirmed" {
						return errors.New("refused")
					}
					return nil
				}
				id := queueBoardSteer(t, c, "answer B")
				if len(p.attempts) != 1 || !strings.Contains(p.attempts[0].Text, c.boardDirective()) || !c.rec.WhiteboardOnly {
					t.Fatalf("missing sticky directive on B: %+v", p.attempts)
				}
				s := p.attempts[0]
				var receipt Event
				switch transport {
				case "Werk":
					checkA()
					receipt = Event{TurnID: "turn", durableSteerID: s.ID}
					if reject {
						if err := c.commitDurableTurn(TurnResult{Status: TurnDone}, nil); err != nil {
							t.Fatal(err)
						}
					}
				case "confirmed":
					checkA()
					answer := &SteerAnswer{Text: s.Text}
					if reject {
						answer.Refusal = "refused"
					}
					c.handle(Event{SteerAnswer: answer})
					checkA()
					receipt = Event{UserTaken: s.Text}
				}
				if reject {
					checkA()
					if len(c.rec.Queued) != 1 || !slices.Equal(c.rec.Queued[0].boardInputIDs(), []string{id}) {
						t.Fatalf("lost B on requeue: %+v", c.rec.Queued)
					}
					first.Commit()
					c.stageWhiteboardNudge("", longReply)
					checkSidecarAdvisory(t, c, 0)
					return
				}
				if transport != "plain" {
					c.handle(receipt)
				}
				second := boardSteerSnapshot(t, c, "A", id)
				if second == first {
					t.Fatal("B inherited A's warning")
				}
				if transport != "plain" {
					c.handle(receipt)
					if boardSteerSnapshot(t, c, "A", id) != second {
						t.Fatal("duplicate receipt replaced B's warning")
					}
				}
				first.Commit()
				first.Finish()
				c.stageWhiteboardNudge("", longReply)
				checkSidecarAdvisory(t, c, 1)
			})
		}
	}
}

func TestBoardSidecarSteerActiveCheckpoint(t *testing.T) {
	for _, transport := range []string{"Werk", "confirmed", "plain"} {
		t.Run(transport, func(t *testing.T) {
			c, p := newBoardSteerLead(t, transport)
			const origin = "20261217T010203.000000000Z-abcdef01"
			first := sidecarInteraction(t, c, origin)
			c.rec.TurnStartedAt = 42
			if transport != "Werk" {
				c.rec.HolderID, c.rec.TurnOpen = "held", false
			}
			c.rec.checkpointBoardInputs(boardDeliveryIDs(c.wbInputs))
			check := func(rec Record, want ...string) {
				t.Helper()
				if rec.BoardSidecarActive == nil || !slices.Equal(rec.BoardSidecarActive.IDs, want) {
					t.Fatalf("active checkpoint %+v, want %v", rec.BoardSidecarActive, want)
				}
			}
			id := queueBoardSteer(t, c, "steer answer")
			if transport != "plain" {
				check(queuedMailSnapshot(t, c), origin)
				var receiptWrites int
				observeQueuedMailWrites(c, func(next Record) error {
					if len(next.Steered)+len(next.DurableSteers) == 0 {
						receiptWrites++
						check(next, origin, id)
					}
					return nil
				})
				if transport == "Werk" {
					c.handle(Event{TurnID: "turn", durableSteerID: p.attempts[0].ID})
				} else {
					c.handle(Event{UserTaken: p.attempts[0].Text})
				}
				observeQueuedMailWrites(c, nil)
				if receiptWrites != 1 {
					t.Fatalf("receipt writes = %d", receiptWrites)
				}
			}
			saved := queuedMailSnapshot(t, c)
			check(saved, origin, id)
			if boardSteerSnapshot(t, c, origin, id) == first {
				t.Fatal("accepted steer inherited the previous warning")
			}
			if transport == "Werk" {
				fresh, proc := restoreQueuedMailWorker(t, ProcessDurable, saved)
				fresh.turn = false
				fresh.resumeDurableTurn()
				if !slices.Equal(boardDeliveryIDs(fresh.wbInputs), []string{origin, id}) || proc.turnID != "turn" ||
					proc.prompt != "A" || len(proc.replayed) != 0 {
					t.Fatalf("recovered deliveries %v, prompt %q, replayed %+v", boardDeliveryIDs(fresh.wbInputs), proc.prompt, proc.replayed)
				}
			}
			if err := c.commitTurn(TurnResult{Status: TurnDone}, nil); err != nil {
				t.Fatal(err)
			}
			if queuedMailSnapshot(t, c).BoardSidecarActive != nil {
				t.Fatal("settlement retained active IDs")
			}
			c.noteBoardSidecarInputs(nil)
			boardSteerSnapshot(t, c, origin, id)
		})
	}
}

func TestBoardSidecarSteerTaggedReplay(t *testing.T) {
	t.Run("applied quiet echo keeps later matching steer", func(t *testing.T) {
		c, p := newBoardSteerLead(t, "confirmed")
		const origin = "20261217T010203.000000000Z-abcdef01"
		first := sidecarInteraction(t, c, origin)
		c.rec.TurnStartedAt = 42
		c.rec.HolderID, c.rec.TurnOpen = "held", false
		c.rec.checkpointBoardInputs(boardDeliveryIDs(c.wbInputs))
		id1 := queueBoardSteer(t, c, "answer B")
		tag := codexSteerID(codexshard.PreMaskID(p.attempts[0].Text))
		c.handle(Event{UserTaken: p.attempts[0].Text, userTakenID: tag})
		second := boardSteerSnapshot(t, c, origin, id1)
		if second == first {
			t.Fatal("accepted first steer inherited previous warning")
		}
		id2 := queueBoardSteer(t, c, "answer B")
		if len(p.attempts) != 2 || p.attempts[0].Text != p.attempts[1].Text {
			t.Fatalf("attempts = %+v", p.attempts)
		}
		if len(c.steered) != 1 || len(queuedMailSnapshot(t, c).Steered) != 1 {
			t.Fatal("expected one pending identical steer")
		}
		c.handle(Event{Replay: true, UserTaken: p.attempts[0].Text, userTakenID: tag})
		if len(c.steered) != 1 || len(queuedMailSnapshot(t, c).Steered) != 1 {
			t.Fatal("quiet tagged echo consumed the later queued steer")
		}
		if boardSteerSnapshot(t, c, origin, id1) != second {
			t.Fatal("quiet tagged echo changed delivery IDs or warning")
		}
		c.handle(Event{UserTaken: p.attempts[1].Text, userTakenID: tag})
		if len(c.steered) != 0 || boardSteerSnapshot(t, c, origin, id1, id2) == second {
			t.Fatal("later matching steer was not accepted live")
		}
	})
	for _, tc := range []struct {
		name  string
		valid bool
	}{{"rejoin valid holder", true}, {"rejoin invalid holder", false}} {
		t.Run(tc.name, func(t *testing.T) {
			c, p := newBoardSteerLead(t, "confirmed")
			const origin = "20261217T010203.000000000Z-abcdef01"
			sidecarInteraction(t, c, origin)
			c.rec.TurnStartedAt = 42
			c.rec.HolderID, c.rec.TurnOpen = "held", false
			c.rec.checkpointBoardInputs(boardDeliveryIDs(c.wbInputs))
			id := queueBoardSteer(t, c, "answer B")
			tag := codexSteerID(codexshard.PreMaskID(p.attempts[0].Text))
			saved := queuedMailSnapshot(t, c)
			fresh, _ := restoreQueuedMailWorker(t, ProcessExternal, saved)
			registerBoardSteerLead(t, fresh, c.r.opts.WhiteboardRevision, true)
			var receiptWrites int
			observeQueuedMailWrites(fresh, func(next Record) error {
				if len(next.Steered) == 0 {
					receiptWrites++
					if next.BoardSidecarActive == nil || !slices.Equal(next.BoardSidecarActive.IDs, []string{origin, id}) {
						t.Fatalf("active checkpoint %+v, want %v", next.BoardSidecarActive, []string{origin, id})
					}
				}
				return nil
			})
			fresh.handle(Event{UserTaken: p.attempts[0].Text, userTakenID: tag})
			observeQueuedMailWrites(fresh, nil)
			if receiptWrites != 1 {
				t.Fatalf("checkpoint writes = %d, want 1", receiptWrites)
			}
			if ids, warning, resident := fresh.r.BoardSidecarInputs(fresh.rec.WSKey); !resident || len(ids) != 0 || warning != nil {
				t.Fatalf("rejoin acceptance published IDs before holder validation: ids=%v warning=%v", ids, warning)
			}
			fresh.wbHolderMatched = tc.valid
			fresh.replayDone(false)
			ids, warning, resident := fresh.r.BoardSidecarInputs(fresh.rec.WSKey)
			if tc.valid {
				if !resident || !slices.Equal(ids, []string{origin, id}) || warning == nil {
					t.Fatalf("validated holder did not restore the accepted IDs: ids=%v warning=%v", ids, warning)
				}
				return
			}
			if !resident || len(ids) != 0 || warning != nil {
				t.Fatalf("invalid holder published accepted IDs: ids=%v warning=%v", ids, warning)
			}
			if queuedMailSnapshot(t, fresh).BoardSidecarActive != nil {
				t.Fatal("invalid holder retained active checkpoint")
			}
		})
	}
}

func TestBoardSidecarSteerFailedRetry(t *testing.T) {
	c, p := newBoardSteerLead(t, "confirmed")
	first := sidecarInteraction(t, c, "A")
	id := queueBoardSteer(t, c, "answer B")
	c.handle(Event{SteerAnswer: &SteerAnswer{Text: p.attempts[0].Text, Refusal: "busy"}})
	c.turn = false
	var during *BoardSidecarWarning
	c.proc = transcriptSendProbe{Process: p, send: func(string) error {
		during = boardSteerSnapshot(t, c, id)
		return errors.New("send failed")
	}}
	c.kickInput()
	if during == nil || during == first || boardSteerSnapshot(t, c, "A") != first {
		t.Fatal("failed retry did not restore A's interaction")
	}
}

func TestBoardSidecarSteerLegacyRewrite(t *testing.T) {
	for _, transport := range []string{"Werk", "confirmed"} {
		t.Run(transport, func(t *testing.T) {
			c, p := newBoardSteerLead(t, transport)
			first := sidecarInteraction(t, c, "A")
			id := queueBoardSteer(t, c, "answer B")
			third := queueBoardSteer(t, c, "answer C")
			if len(p.attempts) != 2 {
				t.Fatalf("steers = %+v", p.attempts)
			}
			var old preSidecarRecord
			if err := json.Unmarshal(mustJSON(t, queuedMailSnapshot(t, c)), &old); err != nil {
				t.Fatal(err)
			}
			old.Label = "old writer"
			if transport == "Werk" {
				if !strings.Contains(string(old.unknown["board_sidecar_queue"]), id) || strings.Contains(string(mustJSON(t, old.DurableSteers)), id) {
					t.Fatal("pending IDs must survive outside the nested journal")
				}
			}
			if err := json.Unmarshal(mustJSON(t, old), &c.rec); err != nil {
				t.Fatal(err)
			}
			c.steered = slices.Clone(c.rec.Steered)
			if c.rec.Label != old.Label || boardSteerSnapshot(t, c, "A") != first {
				t.Fatal("legacy edit lost or pending steer published on recovery")
			}
			for i, s := range p.attempts {
				ev := Event{Replay: true, UserTaken: s.Text}
				if transport == "Werk" {
					ev = Event{Replay: true, TurnID: "turn", durableSteerID: s.ID}
				}
				c.handle(ev)
				if i == 0 {
					boardSteerSnapshot(t, c, "A", id)
				}
			}
			boardSteerSnapshot(t, c, "A", id, third)
			if strings.Contains(string(mustJSON(t, c.rec)), "board_sidecar_queue") {
				t.Fatal("accepted steer retained pending evidence")
			}
		})
	}
}
