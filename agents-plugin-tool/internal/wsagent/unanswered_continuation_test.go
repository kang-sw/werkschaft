package wsagent

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

type unansweredDelivery struct {
	names   []string
	payload string
	queued  []QueuedInput
	bubbles []wslive.RingRecord
}

func unansweredBubbles(t *testing.T, c *conv) []wslive.RingRecord {
	t.Helper()
	var got []wslive.RingRecord
	for _, row := range deliveryRing(t, c) {
		if row.Kind == wslive.RingUser || row.Kind == wslive.RingWake {
			got = append(got, row)
		}
	}
	return got
}

func (d unansweredDelivery) checkHistory(t *testing.T, c *conv) {
	t.Helper()
	unansweredClaims(t, c)
	if probe, ok := c.live.currentSlot().(*inboxWakeProbe); ok && probe.wakes != 0 {
		t.Fatalf("inbox mutated %d times after receipt", probe.wakes)
	}
	if names, err := wsinbox.DrainedNames(c.inbox); err != nil || !slices.Equal(names, d.names) {
		t.Fatalf("drained %q, %v, want %q", names, err, d.names)
	}
	if got := unansweredBubbles(t, c); !reflect.DeepEqual(got, d.bubbles) {
		t.Fatalf("input history changed: before=%+v after=%+v", d.bubbles, got)
	}
}

func (d unansweredDelivery) checkPrompt(t *testing.T, prompt string) {
	t.Helper()
	if !strings.Contains(prompt, d.payload) || strings.Count(prompt, "same user") != 2 ||
		strings.Count(prompt, "same mail") != 2 || strings.Count(prompt, "held prefix") != 1 || strings.Contains(prompt, "later") {
		t.Fatalf("want canonical input %q exactly once in %q", d.payload, prompt)
	}
}

// Drive two identical pairs through the real inbox, steer acceptance and
// owned abort. The ordinary mail and queued input arrive after the cut.
func unansweredDispatch(t *testing.T, backend string) (*conv, *queuedMailProc, unansweredDelivery) {
	t.Helper()
	var c *conv
	var p *queuedMailProc
	end := Event{TurnEnd: true, TurnReason: wslive.TurnAborted}
	if backend == BackendWerk {
		c, p = unansweredConv(t, "lead", backend)
		end.TurnID = c.rec.DurableTurn.ID
	} else {
		c, _ = unansweredNative(t, "lead")
	}
	c.r.opts.MailLegend = func(_ string, texts, senders []string) []string {
		if len(senders) == 0 {
			return texts
		}
		return []string{"[senders: " + senders[0] + "]\n\n" + texts[0]}
	}
	c.r.opts.RestoreBundle = func(_, _, _ string, _ RestoreCause, _ []AgentChild) (string, error) {
		return "<ws-restore cause=\"compaction\">\nstate\n</ws-restore>\n", nil
	}
	var d unansweredDelivery
	var parts []string
	accept := func(i int) {
		t.Helper()
		if backend == BackendWerk {
			if len(p.attempts) != i+1 {
				t.Fatalf("steers=%+v", p.attempts)
			}
			c.handle(Event{TurnID: end.TurnID, durableSteerID: p.attempts[i].ID})
		}
	}
	for i := 0; i < 2; i++ {
		src := unansweredSend(t, c, "same user")
		c.steer()
		accept(2 * i)
		if !c.steerMail(ClaimedMail{Text: "same mail\n</held-mail>", Sender: "alice"}) {
			t.Fatal("mail not steered")
		}
		accept(2*i + 1)
		entries := unansweredEntries(t, queuedMailSnapshot(t, c), 2*i+2, 0)
		unansweredInbox(t, entries[2*i], src, true)
		d.names = append(d.names, src.Name)
		parts = append(parts, src.Entry.Text(), "<held-mail>\n[senders: alice]\n\nsame mail\n&lt;/held-mail&gt;\n</held-mail>")
	}
	d.payload = strings.Join(append(parts, "<held-mail>\nheld prefix\n</held-mail>", "Continue the work that was pending."), "\n\n")
	slices.Sort(d.names)
	d.bubbles = unansweredBubbles(t, c)
	if len(d.bubbles) != 4 || d.bubbles[0].Kind != wslive.RingUser || d.bubbles[1].Kind != wslive.RingWake || d.bubbles[2].Kind != wslive.RingUser || d.bubbles[3].Kind != wslive.RingWake {
		t.Fatalf("missing submissions: %+v", d.bubbles)
	}
	d.checkHistory(t, c)
	entries := unansweredEntries(t, queuedMailSnapshot(t, c), 4, 0)
	unansweredInterrupt(t, c)
	c.handle(end)
	unansweredFrozen(t, c, entries)
	d.queued = []QueuedInput{{Text: "later queued", User: true}}
	if err := c.update(func(rec *Record) {
		rec.Mail = []string{"held prefix"}
		rec.Queued = slices.Clone(d.queued)
	}); err != nil {
		t.Fatal(err)
	}
	c, p = unansweredReopen(t, c, compactStageQueued)
	if backend == BackendWerk {
		c.proc = &unansweredTransport{queuedMailProc: p, holder: &unansweredHolder{}}
	}
	if !c.compactIdle() || !c.compactCommand || p.prompt != "" {
		t.Fatalf("dispatch: command=%v prompt=%q err=%q", c.compactCommand, p.prompt, c.lastError())
	}
	return c, p, d
}

func unansweredCompleted(t *testing.T, backend string) (*conv, *queuedMailProc, unansweredDelivery) {
	t.Helper()
	c, _, d := unansweredDispatch(t, backend)
	if backend == BackendWerk {
		c.handle(Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd}, compactCommandDone: true})
	} else {
		c, _ = unansweredReopen(t, c, compactStageRunning)
	}
	c, p := unansweredReopen(t, c, compactStageCompleted)
	d.checkHistory(t, c)
	return c, p, d
}

func TestUnansweredContinuationRetry(t *testing.T) {
	for _, backend := range []string{BackendPiRPC, BackendWerk} {
		t.Run(backend, func(t *testing.T) {
			c, p, d := unansweredCompleted(t, backend)
			saved := queuedMailSnapshot(t, c)
			id := saved.UnansweredInputs.RequestID
			retained := func(c *conv) {
				t.Helper()
				got := queuedMailSnapshot(t, c)
				if !got.matchesUnanswered() || !reflect.DeepEqual(got.UnansweredInputs, saved.UnansweredInputs) || got.DurableTurn != nil ||
					!reflect.DeepEqual(got.Queued, d.queued) || !slices.Equal(got.Mail, saved.Mail) {
					t.Fatalf("lost pending input: journal=%+v durable=%+v queue=%+v mail=%q", got.UnansweredInputs, got.DurableTurn, got.Queued, got.Mail)
				}
				d.checkHistory(t, c)
			}
			var failed bool
			if backend == BackendWerk {
				c.r.opts.beforeDurableWrite = func(next Record) error {
					if next.DurableTurn == nil {
						return nil
					}
					failed = true
					return errors.New("reject durable admission")
				}
				c.compactIdle()
				c.r.opts.beforeDurableWrite = nil
				if !failed || p.turnID != "" || p.prompt != "" || c.turn || !c.compactResume {
					t.Fatalf("admission: failed=%v turn=%q prompt=%q err=%q", failed, p.turnID, p.prompt, c.lastError())
				}
			} else {
				p.rejectPrompt = true
				c.compactIdle()
				d.checkPrompt(t, p.prompt)
				if c.turn || !c.compactResume || !strings.Contains(c.lastError(), "prompt refused") {
					t.Fatalf("send refusal: turn=%v err=%q", c.turn, c.lastError())
				}
			}
			retained(c)
			c, p = unansweredReopen(t, c, compactStageCompleted)
			if backend == BackendWerk {
				// The durable admission succeeds before transport rejection.
				p.rejectPrompt = true
				c.compactIdle()
				got := queuedMailSnapshot(t, c)
				if c.turn || id == "" || p.turnID != id || got.DurableTurn == nil || got.DurableTurn.ID != id || got.DurableTurn.Text != p.prompt ||
					got.UnansweredInputs != nil || got.PendingCompaction != nil || len(got.Mail) != 0 || !reflect.DeepEqual(got.Queued, d.queued) {
					t.Fatalf("committed retry: turn=%q durable=%+v journal=%+v err=%q", p.turnID, got.DurableTurn, got.UnansweredInputs, c.lastError())
				}
			} else {
				// Lose every write after the holder accepts the send. Restart
				// from the store without flushing the live dirty record.
				c.onPersistRecord = func(next Record) error {
					if next.UnansweredInputs != nil {
						return nil
					}
					failed = true
					return errors.New("lose consumption receipt")
				}
				c.compactIdle()
				if !failed || !c.turn || !c.unansweredSavePending || c.rec.UnansweredInputs != nil {
					t.Fatalf("lost receipt: failed=%v turn=%v dirty=%v", failed, c.turn, c.unansweredSavePending)
				}
				retained(c)
			}
			d.checkPrompt(t, p.prompt)
			accepted := p.prompt
			if backend == BackendWerk {
				c, p = unansweredReopen(t, c, "")
				c.resumeDurableTurn()
				if p.turnID != id || len(p.replayed) != 0 {
					t.Fatalf("retry turn=%q want %q, steers=%+v", p.turnID, id, p.replayed)
				}
			} else {
				c, p = unansweredReopen(t, c, compactStageCompleted)
				c.compactIdle()
			}
			got := queuedMailSnapshot(t, c)
			if !c.turn || p.prompt != accepted || got.UnansweredInputs != nil || got.PendingCompaction != nil || len(got.Mail) != 0 || !reflect.DeepEqual(got.Queued, d.queued) {
				t.Fatalf("retry: before=%q after=%q journal=%+v mail=%q queue=%+v err=%q", accepted, p.prompt, got.UnansweredInputs, got.Mail, got.Queued, c.lastError())
			}
			d.checkHistory(t, c)
		})
	}
}

func TestUnansweredContinuationSnapshot(t *testing.T) {
	for _, backend := range []string{BackendPiRPC, BackendWerk} {
		for _, change := range []string{"append", "replace"} {
			t.Run(backend+"/"+change, func(t *testing.T) {
				c, p, d := unansweredCompleted(t, backend)
				restore := c.r.opts.RestoreBundle
				replacement := newReportID()
				late := QueuedInput{Text: "later during render", User: true}
				// Simulate an arrival between snapshot and admission. A new
				// mail entry can have the same text as the captured one.
				c.r.opts.RestoreBundle = func(b, dir, key string, cause RestoreCause, children []AgentChild) (string, error) {
					if err := c.update(func(rec *Record) {
						rec.Mail = append(rec.Mail, "held prefix", "later mail")
						rec.Queued = append(rec.Queued, late)
						if change == "replace" {
							next := *rec.UnansweredInputs
							next.Entries = slices.Clone(next.Entries)
							next.Entries[3].ID = replacement
							rec.UnansweredInputs = &next
						}
					}); err != nil {
						t.Fatal(err)
					}
					return restore(b, dir, key, cause, children)
				}
				c.compactIdle()
				c.r.opts.RestoreBundle = restore
				got := queuedMailSnapshot(t, c)
				if !reflect.DeepEqual(got.Queued, append(d.queued, late)) {
					t.Fatalf("queued=%+v", got.Queued)
				}
				if change == "replace" {
					if p.prompt != "" || c.turn || got.DurableTurn != nil || !got.matchesUnanswered() ||
						unansweredEntries(t, got, 4, 0)[3].ID != replacement || !slices.Equal(got.Mail, []string{"held prefix", "held prefix", "later mail"}) {
						t.Fatalf("stale admission: prompt=%q journal=%+v mail=%q", p.prompt, got.UnansweredInputs, got.Mail)
					}
				} else {
					d.checkPrompt(t, p.prompt)
					if !c.turn || got.UnansweredInputs != nil || got.PendingCompaction != nil || !slices.Equal(got.Mail, []string{"held prefix", "later mail"}) {
						t.Fatalf("consumed wrong prefix: turn=%v journal=%+v mail=%q", c.turn, got.UnansweredInputs, got.Mail)
					}
				}
				d.checkHistory(t, c)
			})
		}
	}
}

func TestUnansweredContinuationTerminal(t *testing.T) {
	for _, backend := range []string{BackendPiRPC, BackendWerk} {
		for _, outcome := range []string{"cancel", "failure"} {
			t.Run(backend+"/"+outcome, func(t *testing.T) {
				c, p, d := unansweredDispatch(t, backend)
				if outcome == "cancel" {
					c.requestStop("cancelled")
				} else {
					c.handle(Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: "failed"}, compactCommandDone: true})
				}
				c.compactIdle()
				got := queuedMailSnapshot(t, c)
				if c.turn || c.compactResume || p.prompt != "" || got.UnansweredInputs != nil || got.DurableTurn != nil ||
					got.PendingCompaction != nil && got.PendingCompaction.Resume || !slices.Equal(got.Mail, []string{"held prefix"}) ||
					!reflect.DeepEqual(got.Queued, d.queued) || len(got.Steered)+len(got.DurableSteers)+len(got.Reports) != 0 {
					t.Fatalf("after %s: turn=%v resume=%v prompt=%q pending=%+v journal=%+v queued=%+v mail=%q reports=%q", outcome, c.turn, c.compactResume, p.prompt, got.PendingCompaction, got.UnansweredInputs, got.Queued, got.Mail, got.Reports)
				}
				d.checkHistory(t, c)
			})
		}
	}
}
