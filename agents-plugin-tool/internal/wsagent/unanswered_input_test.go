package wsagent

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

// Hide ClearSteered to exercise the same plain stdin path as Claude workers.
type unansweredStdin struct {
	Process
	steerer
}

type unansweredACP struct{ *queuedMailProc }

func (*unansweredACP) SteerConfirmed() bool    { return true }
func (*unansweredACP) SteerReplacesTurn() bool { return true }

func unansweredConv(t *testing.T, role, backend string) (*conv, *queuedMailProc) {
	t.Helper()
	rec := Record{
		ReplyID: role, WSKey: role + "-key", Root: t.TempDir(), Backend: backend,
		TurnOpen: true, TurnStartedAt: 1000, TurnStartSeq: 3, Sends: 7, Drained: 6, TurnMark: 6,
	}
	if role == "lead" {
		rec.Lead = true
	} else {
		rec.Parent = &leadParent
	}
	kind := ProcessExternal
	if backend == BackendWerk {
		kind = ProcessDurable
		rec.DurableTurn = &durableTurnInput{ID: "running", Text: "initial"}
	} else {
		rec.HolderID = "holder"
	}
	c, p := restoreQueuedMailWorker(t, kind, rec)
	c.sends, c.drained, c.turnMark = rec.Sends, rec.Drained, rec.TurnMark
	switch backend {
	case BackendClaude:
		c.proc = unansweredStdin{p, p}
	case BackendAgy:
		c.proc = &unansweredACP{p}
	case BackendPiRPC:
		c.r.opts.Backends[backend] = builtinRegistration(backend)
	}
	t.Cleanup(c.stopIdle)
	return c, p
}

func unansweredSend(t *testing.T, c *conv, text string) wsinbox.Record {
	t.Helper()
	// Identical timestamps make two equal bodies identical on the wire too.
	entry := wsinbox.Entry{Parts: []string{text}, Steer: true, User: true, SentAt: 1700000000000}
	name, _, err := wsinbox.Send(c.inbox, entry, c.r.opts.Now())
	if err != nil {
		t.Fatal(err)
	}
	return wsinbox.Record{Name: name, Entry: entry}
}

func unansweredClaims(t *testing.T, c *conv, want ...string) {
	t.Helper()
	if got, err := wsinbox.ClaimNames(c.inbox); err != nil || !slices.Equal(got, want) {
		t.Fatalf("claims = %v, %v, want %v", got, err, want)
	}
}

func unansweredEntries(t *testing.T, rec Record, accepted, pending int) []unansweredInput {
	t.Helper()
	j := rec.UnansweredInputs
	if accepted+pending == 0 {
		if j != nil {
			t.Fatalf("unexpected unanswered journal %+v", j)
		}
		return nil
	}
	if j == nil || j.TurnID == "" || len(j.Entries) != accepted+pending {
		t.Fatalf("want %d accepted and %d candidates, got %+v", accepted, pending, j)
	}
	seen := map[string]bool{}
	for i, in := range j.Entries {
		if in.ID == "" || seen[in.ID] || (in.Accepted != 0) != (i < accepted) || in.Published != (i < accepted) ||
			(i > 0 && i < accepted && j.Entries[i-1].Accepted >= in.Accepted) {
			t.Fatalf("invalid identity or acceptance at %d in %+v", i, j)
		}
		seen[in.ID] = true
	}
	return j.Entries
}

func unansweredInbox(t *testing.T, in unansweredInput, src wsinbox.Record, lead bool) {
	t.Helper()
	if !slices.Equal(in.InboxIDs, []string{src.ID()}) || len(in.Queued) != 1 ||
		in.Queued[0].Text != src.Entry.Text() || in.Queued[0].User != lead ||
		!slices.Equal(in.Queued[0].InboxClaims, []string{src.Name}) {
		t.Fatalf("lost inbox provenance for %+v in %+v", src, in)
	}
}

func TestUnansweredInbox(t *testing.T) {
	for _, role := range []string{"lead", "worker"} {
		for _, backend := range []string{BackendClaude, BackendAgy, BackendWerk} {
			t.Run(role+"/"+backend, func(t *testing.T) {
				c, p := unansweredConv(t, role, backend)
				src := unansweredSend(t, c, "same body")
				var staged *unansweredJournal
				p.onSteer = func(int) error {
					rec := queuedMailSnapshot(t, c)
					in := unansweredEntries(t, rec, 0, 1)[0]
					unansweredInbox(t, in, src, rec.Lead)
					staged = c.rec.UnansweredInputs
					if in.Sends != 7 || staged.StartedAt != 1000 || staged.StartSeq != 3 || staged.Sends != 7 {
						t.Fatalf("missing turn fence %+v", staged)
					}
					switch backend {
					case BackendWerk:
						if len(rec.DurableSteers) != 1 || rec.DurableSteers[0].ID != in.ID || in.ID != p.attempts[0].ID ||
							staged.TurnID != rec.DurableTurn.ID || !slices.Equal(rec.DurableInboxClaims, []string{src.Name}) {
							t.Fatalf("missing durable transfer %+v, %+v", in, rec.DurableSteers)
						}
						unansweredClaims(t, c)
					case BackendAgy:
						if len(rec.Steered) != 1 || in.Seq != 1 || rec.Steered[0].Seq != in.Seq {
							t.Fatalf("missing native transfer %+v, %+v", in, rec.Steered)
						}
						unansweredClaims(t, c, src.Name)
					case BackendClaude:
						unansweredClaims(t, c, src.Name)
					}
					return nil
				}
				c.steer()
				s := requireRouterSteer(t, p, 1, "same body")
				switch backend {
				case BackendAgy:
					c.handle(Event{SteerAnswer: &SteerAnswer{Text: s.Text}})
					unansweredEntries(t, queuedMailSnapshot(t, c), 0, 1)
					unansweredClaims(t, c, src.Name)
					c.handle(Event{UserTaken: s.Text})
				case BackendWerk:
					unansweredEntries(t, queuedMailSnapshot(t, c), 0, 1)
					c.handle(Event{TurnID: staged.TurnID, durableSteerID: s.ID})
				}
				rec := queuedMailSnapshot(t, c)
				got := unansweredEntries(t, rec, 1, 0)[0]
				unansweredInbox(t, got, src, rec.Lead)
				if got.ID != staged.Entries[0].ID || staged.Entries[0].Accepted != 0 || rec.UnansweredInputs.TurnID != staged.TurnID ||
					len(rec.Steered)+len(rec.DurableSteers)+len(rec.Queued)+len(rec.Reports) != 0 {
					t.Fatalf("receipt changed staged snapshot or left ordinary work: staged=%+v saved=%+v", staged, rec.UnansweredInputs)
				}
				unansweredClaims(t, c)
				if drained, err := wsinbox.Drained(c.inbox); err != nil || len(drained) != 1 || drained[0].Name != src.Name {
					t.Fatalf("drained=%+v, %v", drained, err)
				}
			})
		}
	}
}

func TestUnansweredSubmissionFailure(t *testing.T) {
	for _, role := range []string{"lead", "worker"} {
		for _, backend := range []string{BackendClaude, BackendAgy, BackendWerk} {
			t.Run(role+"/"+backend, func(t *testing.T) {
				c, p := unansweredConv(t, role, backend)
				src := unansweredSend(t, c, "recover this")
				if backend != BackendAgy {
					p.onSteer = func(int) error { return errors.New("submission failed") }
				}
				c.steer()
				s := requireRouterSteer(t, p, 1, "recover this")
				if backend == BackendAgy {
					c.handle(Event{SteerAnswer: &SteerAnswer{Text: s.Text, Refusal: "busy"}})
				}
				rec := queuedMailSnapshot(t, c)
				if backend == BackendWerk {
					in := unansweredEntries(t, rec, 0, 1)[0]
					if len(rec.DurableSteers) != 1 || rec.DurableSteers[0].ID != s.ID || in.ID != s.ID {
						t.Fatalf("lost durable retry ID %q: %+v", s.ID, rec.DurableSteers)
					}
					unansweredClaims(t, c)
					return
				}
				unansweredEntries(t, rec, 0, 0)
				if len(rec.Steered) != 0 {
					t.Fatalf("failed steer still in flight: %+v", rec.Steered)
				}
				if rec.Lead {
					if len(rec.Queued) != 1 || rec.Queued[0].Text != src.Entry.Text() || !slices.Equal(rec.Queued[0].InboxClaims, []string{src.Name}) {
						t.Fatalf("lost lead fallback: %+v", rec.Queued)
					}
					unansweredClaims(t, c, src.Name)
				} else {
					if !slices.Equal(rec.Reports, []string{src.Entry.Text()}) {
						t.Fatalf("lost worker fallback: %q", rec.Reports)
					}
					unansweredClaims(t, c)
				}
			})
		}
	}
}

func TestUnansweredNativeReceiptWriteFailure(t *testing.T) {
	for _, transport := range []string{"plain", "confirmed"} {
		t.Run(transport, func(t *testing.T) {
			c, p := newBoardSteerLead(t, transport)
			block := stageRouterSteerInput(t, c)
			var failed bool
			observeQueuedMailWrites(c, func(rec Record) error {
				if j := rec.UnansweredInputs; j != nil && j.Entries[0].Accepted != 0 {
					failed = true
					return errors.New("receipt write failed")
				}
				return nil
			})
			id := queueBoardSteer(t, c, "board answer")
			s := requireRouterSteer(t, p, 1, block)
			acceptRouterSteer(c, transport, s)
			if !failed {
				t.Fatal("acceptance write not attempted")
			}
			c.steer()
			candidate := unansweredEntries(t, queuedMailSnapshot(t, c), 0, 1)[0]
			// queueBoardSteer mirrors the composer: User without the retired
			// per-message WhiteboardFirst. Board attribution rides User (the
			// boardUserInputs / boardSidecarQueue predicate), and the flag must
			// not be invented on the way through the queue.
			boardIDs, boardUser := boardUserInputs(candidate.Queued)
			if !slices.Equal(candidate.InboxIDs, []string{id}) || !candidate.Queued[0].User || candidate.Queued[0].WhiteboardFirst ||
				!boardUser || !slices.Equal(boardIDs, []string{id}) || strings.Contains(candidate.Queued[0].Text, block) {
				t.Fatalf("incorrect board payload %+v", candidate)
			}
			countUsers := func() int {
				rows, err := wslive.ReadRing(wslive.RingDir(c.dir))
				if err != nil {
					t.Fatal(err)
				}
				n := 0
				for _, r := range rows {
					if r.Kind == wslive.RingUser && strings.Contains(r.Text, "board answer") {
						n++
					}
				}
				return n
			}
			unansweredClaims(t, c, id+".json")
			if countUsers() != 0 {
				t.Fatal("published before receipt commit")
			}
			observeQueuedMailWrites(c, nil)
			c.heartbeat()
			c.steer()
			got := unansweredEntries(t, queuedMailSnapshot(t, c), 1, 0)[0]
			if got.ID != candidate.ID || countUsers() != 1 || len(p.attempts) != 1 {
				t.Fatalf("failed receipt retry: %+v, writes=%d, bubbles=%d", got, len(p.attempts), countUsers())
			}
			unansweredClaims(t, c)
			boardSteerSnapshot(t, c, id)
			checkRouterPending(t, c, "")
		})
	}
}

func TestUnansweredDurableWriteFailure(t *testing.T) {
	c, p := unansweredConv(t, "worker", BackendWerk)
	src := unansweredSend(t, c, "save first")
	c.r.opts.beforeDurableWrite = func(Record) error { return errors.New("journal unavailable") }
	c.steer()
	unansweredClaims(t, c, src.Name)
	if len(p.attempts) != 0 || c.rec.UnansweredInputs != nil || len(c.rec.DurableSteers) != 0 {
		t.Fatal("published or submitted a failed admission")
	}
	unansweredEntries(t, queuedMailSnapshot(t, c), 0, 0)
	c.r.opts.beforeDurableWrite = nil
	c.steer()
	s := requireRouterSteer(t, p, 1, "save first")
	unansweredClaims(t, c)
	c.r.opts.beforeDurableWrite = func(Record) error { return errors.New("receipt unavailable") }
	c.handle(Event{TurnID: "running", durableSteerID: s.ID})
	if c.durableRetried != "running" {
		t.Fatalf("missing retry for failed receipt: %q", c.durableRetried)
	}
	for _, rec := range []Record{c.rec, queuedMailSnapshot(t, c)} {
		in := unansweredEntries(t, rec, 0, 1)[0]
		if in.ID != s.ID || len(rec.DurableSteers) != 1 || rec.DurableSteers[0].ID != s.ID {
			t.Fatalf("lost receipt retry owner %+v", in)
		}
	}
	c.r.opts.beforeDurableWrite = nil
	c.handle(Event{TurnID: "running", durableSteerID: s.ID})
	if got := unansweredEntries(t, queuedMailSnapshot(t, c), 1, 0)[0]; got.ID != s.ID {
		t.Fatalf("receipt changed identity %+v", got)
	}
}

func TestUnansweredMailWritePrefix(t *testing.T) {
	for _, role := range []string{"lead", "worker"} {
		t.Run(role, func(t *testing.T) {
			c, p := unansweredConv(t, role, BackendClaude)
			c.r.opts.MailLegend = func(_ string, texts, senders []string) []string { return []string{senders[0] + ": " + texts[0]} }
			c.rec.Mail = []string{"same", "same", "tail"}
			c.heldSenders = []string{"a", "b", "c"}
			var first string
			p.onSteer = func(n int) error {
				if n == 1 {
					entries := unansweredEntries(t, queuedMailSnapshot(t, c), 0, 3)
					first = entries[0].ID
					if entries[1].Text != "b: same" {
						t.Fatalf("lost sender: %+v", entries)
					}
					return nil
				}
				return errors.New("write refused")
			}
			c.steerQueuedMail()
			rec := queuedMailSnapshot(t, c)
			got := unansweredEntries(t, rec, 1, 0)[0]
			if len(p.attempts) != 2 || got.ID != first || got.Mail != "same" || got.Text != "a: same" ||
				!slices.Equal(rec.Mail, []string{"same", "tail"}) || !slices.Equal(c.heldSenders, []string{"b", "c"}) {
				t.Fatalf("accepted=%+v remaining=%q senders=%q attempts=%+v", got, rec.Mail, c.heldSenders, p.attempts)
			}
		})
	}
}

func TestUnansweredNativeStageWriteFailure(t *testing.T) {
	for _, backend := range []string{BackendClaude, BackendAgy} {
		t.Run(backend, func(t *testing.T) {
			c, p := unansweredConv(t, "lead", backend)
			src := unansweredSend(t, c, "save before submit")
			failed := false
			c.onPersistRecord = func(next Record) error {
				if next.UnansweredInputs != nil {
					failed = true
					unansweredClaims(t, c, src.Name)
					return errors.New("staging write failed")
				}
				return nil
			}
			c.steer()
			rec := queuedMailSnapshot(t, c)
			unansweredEntries(t, rec, 0, 0)
			if !failed || len(p.attempts) != 0 || len(rec.Steered) != 0 || len(rec.Queued) != 1 ||
				!slices.Equal(rec.Queued[0].InboxClaims, []string{src.Name}) || rec.Queued[0].Text != src.Entry.Text() {
				t.Fatalf("stage failed=%v, attempts=%+v, queued=%+v", failed, p.attempts, rec.Queued)
			}
			unansweredClaims(t, c, src.Name)
		})
	}
}
