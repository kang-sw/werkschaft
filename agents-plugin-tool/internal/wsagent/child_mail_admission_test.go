package wsagent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// A transient store reopens the ring for every operation, including the
// recipient's claim and the successor runner's admission lookup.
func admissionStore(t *testing.T) wsmailbox.Store {
	t.Helper()
	return wsmailbox.Paths{
		Config: wsconfig.Options{ConfigHome: t.TempDir()},
		State:  wsstate.Options{CacheHome: t.TempDir()},
	}.Store()
}

// A file at the ring directory makes every admission fail, including the
// immediate second attempt. The same store becomes usable upon removal.
func blockAdmission(t *testing.T, store wsmailbox.Store) func() {
	t.Helper()
	if err := os.WriteFile(store.RingIdentity(), nil, 0600); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := os.Remove(store.RingIdentity()); err != nil {
			t.Fatal(err)
		}
	}
}

func requireAdmission(t *testing.T, store wsmailbox.Store, key string, want bool) {
	t.Helper()
	if got, err := store.HasAdmission(key); err != nil || got != want {
		t.Fatalf("HasAdmission(%q) = %v, %v, want %v", key, got, err, want)
	}
}

func claimChildAdmission(t *testing.T, store wsmailbox.Store, id string, want ...string) {
	t.Helper()
	var mail []wsmailbox.Envelope
	if err := store.Update("parent-claim", func(tx *wsmailbox.Tx) error {
		var err error
		mail, err = tx.ClaimQueue("", leadParent.ReplyID, false)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(mail) != len(want) {
		t.Fatalf("claimed %+v, want %q", mail, want)
	}
	for i, env := range mail {
		if env.From != "" || env.ReplyTo != wsmailbox.ReplyIDPrefix+id || env.Content != want[i] {
			t.Fatalf("mail[%d] = %+v, want %q from child %s", i, env, want[i], id)
		}
	}
}

// Fail only the staged terminal write. Earlier input, interim cut and
// unrelated record writes must continue to reach the real backing store.
var errChildCheckpoint = errors.New("fixture: child checkpoint refused")

func rejectChildCheckpoint(c *conv) func() {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.onPersistRecord = func(rec Record) error {
		if rec.LastTurn != nil {
			return errChildCheckpoint
		}
		return nil
	}
	return func() {
		c.wmu.Lock()
		defer c.wmu.Unlock()
		c.onPersistRecord = nil
	}
}

func admissionRecord(t *testing.T, h *harness, id string) Record {
	t.Helper()
	if h.runner.durableRecords == nil {
		return h.record(id)
	}
	row, ok, err := h.runner.durableRecords.DurableAgentRecord(context.Background(), id)
	if err != nil || !ok {
		t.Fatalf("private record %s: found=%v err=%v", id, ok, err)
	}
	rec, err := decodeRecord("private record", id, row.JSON)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func requireChildStamp(t *testing.T, rec Record, mark uint64, status string) {
	t.Helper()
	if rec.TurnOpen || rec.DurableTurn != nil || rec.LastTurn == nil || rec.LastTurn.Mark != mark || rec.LastTurn.Result.Status != status {
		t.Fatalf("open=%v durable=%+v stamp=%+v, want settled %s at %d", rec.TurnOpen, rec.DurableTurn, rec.LastTurn, status, mark)
	}
}

func requireUnsettledChild(t *testing.T, h *harness, id string, open bool) {
	t.Helper()
	// The failed attempt has returned on the loop. Wait with a zero budget
	// still checks any result already published for the current send mark.
	if got, err := h.runner.Wait(context.Background(), id, 0); err != nil || got.Status != TurnRunning {
		t.Fatalf("Wait during failure = %+v, %v", got, err)
	}
	c := h.settledLoop(id)
	for _, rec := range []Record{c.record(), admissionRecord(t, h, id)} {
		if rec.TurnOpen != open || rec.LastTurn != nil || rec.ClosedAt != "" {
			t.Fatalf("premature settlement: open=%v stamp=%+v closed=%q", rec.TurnOpen, rec.LastTurn, rec.ClosedAt)
		}
	}
}

func TestChildMailAdmissionNormalCompletion(t *testing.T) {
	store := admissionStore(t)
	h, fallback := agentHarness(t, func(o *Options) {
		o.ChildMailStore = func() wsmailbox.Store { return store }
	})
	id, p := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
	c := h.settledLoop(id)
	rec := c.record()
	key := h.runner.childSettlementKey(rec, rec.TurnMark)
	var witnessed bool
	var lookupErr error
	c.wmu.Lock()
	c.onPersistRecord = func(next Record) error {
		if next.LastTurn != nil {
			witnessed, lookupErr = store.HasAdmission(key)
		}
		return nil
	}
	c.wmu.Unlock()
	p.reply("final answer")
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, id, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "final answer" {
		t.Fatalf("Wait = %+v, %v", res, err)
	}
	h.settledLoop(id)
	c.wmu.Lock()
	c.onPersistRecord = nil
	c.wmu.Unlock()
	if !witnessed || lookupErr != nil {
		t.Fatalf("witness at checkpoint = %v, %v", witnessed, lookupErr)
	}
	requireChildStamp(t, h.record(id), rec.TurnMark, TurnDone)
	requireAdmission(t, store, key, false)
	claimChildAdmission(t, store, id, "final answer")
	if got := fallback.list(); len(got) != 0 {
		t.Fatalf("extra callback: %+v", got)
	}
}

func TestChildMailAdmissionReplay(t *testing.T) {
	for _, durable := range []bool{false, true} {
		t.Run(fmt.Sprintf("durable=%v", durable), func(t *testing.T) {
			store := admissionStore(t)
			restore := blockAdmission(t, store)
			var h *harness
			var fallback *reports
			var submitted <-chan durableTurnInput
			if durable {
				h, fallback, submitted = durableTurnHarness(t, nil)
			} else {
				h, fallback = spawnHarness(t)
			}
			h.runner.Close()
			h.config.ChildMailStore = func() wsmailbox.Store { return store }
			h.config.heartbeat = time.Hour
			h.start()
			id := h.spawn("work", leadParent).ID
			var input durableTurnInput
			if durable {
				input = nextDurableInput(t, submitted)
			} else {
				h.backend.waitProc(t, 0).nextSent(t)
			}
			c := h.settledLoop(id)
			rec := c.record()
			key := h.runner.childSettlementKey(rec, rec.TurnMark)
			var err error
			c.do(func() {
				c.setStatus(func() { c.turn = false })
				c.reply = "original result"
				err = c.completeTurn(TurnDone, "", rec.TurnMark)
			})
			var terminal *terminalSettlementError
			if !errors.As(err, &terminal) || len(fallback.list()) != 0 {
				t.Fatalf("keyed failure = %v, fallback = %+v", err, fallback.list())
			}
			requireUnsettledChild(t, h, id, true)
			restore()
			requireAdmission(t, store, key, false)
			rejectChildCheckpoint(c)
			c.do(func() { err = c.retryTurnSettlement(TurnDone, "", rec.TurnMark) })
			if !errors.As(err, &terminal) || !errors.Is(err, errChildCheckpoint) {
				t.Fatalf("retry checkpoint error = %v", err)
			}
			requireUnsettledChild(t, h, id, true)
			claimChildAdmission(t, store, id, "original result")
			requireAdmission(t, store, key, true)

			// Discard all loop state between acceptance and the record stamp.
			// The external turn is interrupted, the durable journal replays.
			h.runner.Close()
			h.start()
			status := TurnInterrupted
			if durable {
				if resumed := nextDurableInput(t, submitted); resumed != input {
					t.Fatalf("resumed %+v, want %+v", resumed, input)
				}
				c = h.settledLoop(id)
				c.do(func() {
					// New work ordinarily suppresses TurnDone. The witness must
					// override that classification even after the parent's claim.
					c.setStatus(func() { c.bgTasks = 1 })
					c.handle(Event{TurnID: input.ID, Live: &wslive.Event{Kind: wslive.KindReply, Text: "replayed result", Final: true}})
					c.handle(Event{TurnID: input.ID, TurnEnd: true})
				})
				if !h.state(id).Holding {
					t.Fatal("durable replay did not encounter changed holding")
				}
				status = TurnDone
			}
			h.settledLoop(id)
			requireChildStamp(t, admissionRecord(t, h, id), rec.TurnMark, status)
			requireAdmission(t, store, key, false)
			claimChildAdmission(t, store, id)
			if got := fallback.list(); len(got) != 0 {
				t.Fatalf("keyed settlement also posted through callback: %+v", got)
			}
		})
	}
}

func TestChildMailAdmissionQueuedInput(t *testing.T) {
	for _, failure := range []string{"enqueue", "checkpoint"} {
		t.Run(failure, func(t *testing.T) {
			store := admissionStore(t)
			mail := newFakeMail()
			var nudges int
			h, fallback := agentHarness(t, func(o *Options) {
				o.heartbeat = time.Hour // Only explicit heartbeat steps can retry.
				o.Mail = mail
				o.WorktreeNudge = func(_, _ string) string {
					nudges++
					return ""
				}
				o.ChildMailStore = func() wsmailbox.Store { return store }
			})
			id, p := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "first", Tier: "small", Authority: "read-only"})
			c := h.settledLoop(id)
			rec := c.record()
			key := h.runner.childSettlementKey(rec, rec.TurnMark)
			var restore func()
			if failure == "enqueue" {
				restore = blockAdmission(t, store)
			} else {
				restore = rejectChildCheckpoint(c)
			}
			c.do(func() {
				c.handle(Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "first answer", Final: true}})
				c.handle(Event{TurnEnd: true})
			})
			requireUnsettledChild(t, h, id, true)
			if failure == "checkpoint" {
				claimChildAdmission(t, store, id, "first answer")
				requireAdmission(t, store, key, true)
			}

			if _, err := h.runner.Send(id, "second request"); err != nil {
				t.Fatal(err)
			}
			mail.deliver(rec.WSKey, "follow-up mail")
			eventually(t, "loop queued new mail", func() bool { return len(c.record().Mail) == 1 })
			var pending settlementRetry
			var reply string
			var bypass bool
			c.do(func() {
				c.kick()
				c.heartbeat() // Still failing. Neither route may replace the turn.
				c.heartbeat() // Persistent failure must not rebuild accepted mail.
				bypass = c.canKick() || c.settleOrRetry(TurnFailed, "replacement", c.sendCount())
				if c.pendingSettlement != nil {
					pending = *c.pendingSettlement
				}
				reply = c.reply
			})
			if bypass || pending.status != TurnDone || pending.mark != rec.TurnMark || pending.decision != settlementTerminal || reply != "first answer" || p.isClosed() {
				t.Fatalf("pending=%+v reply=%q bypass=%v closed=%v", pending, reply, bypass, p.isClosed())
			}
			requireUnsettledChild(t, h, id, true)
			requireNoProcSend(t, h, id, p, "pending settlement")
			if got := fallback.list(); len(got) != 0 {
				t.Fatalf("failed keyed delivery used callback: %+v", got)
			}
			wantNudges := 1
			if nudges != wantNudges {
				t.Fatalf("failed retries nudges = %d, want %d", nudges, wantNudges)
			}
			restore()
			var result TurnResult
			c.do(func() {
				c.heartbeat()
				result = c.settled
			})
			if failure == "enqueue" {
				wantNudges++ // Admission still needs the complete delivery path.
			}
			if nudges != wantNudges {
				t.Fatalf("successful retry nudges = %d, want %d", nudges, wantNudges)
			}
			if result.Status != TurnDone || result.mark != rec.TurnMark || result.Message != "first answer" || result.n != 1 {
				t.Fatalf("retried settlement = %+v", result)
			}
			if sent := p.nextSent(t); strings.Count(sent, "second request") != 1 || strings.Count(sent, "follow-up mail") != 1 {
				t.Fatalf("successor input = %q", sent)
			}
			h.settledLoop(id)
			if got, err := h.runner.Wait(context.Background(), id, 0); err != nil || got.Status != TurnRunning {
				t.Fatalf("first answer satisfied successor Wait: %+v, %v", got, err)
			}
			if failure == "enqueue" {
				claimChildAdmission(t, store, id, "first answer")
			}
			requireAdmission(t, store, key, false)
			claimChildAdmission(t, store, id)
			requireNoProcSend(t, h, id, p, "after successor launch")
			if got := fallback.list(); len(got) != 0 {
				t.Fatalf("extra callback mail: %+v", got)
			}
		})
	}
}

func TestChildMailAdmissionAsyncOwned(t *testing.T) {
	for _, prelaunch := range []bool{false, true} {
		t.Run(fmt.Sprintf("prelaunch=%v", prelaunch), func(t *testing.T) {
			store := admissionStore(t)
			restore := blockAdmission(t, store)
			h, fallback := agentHarness(t, func(o *Options) {
				o.Keys = webResearchKeys{o.Keys.(*fakeKeys)}
				o.heartbeat = time.Hour
				o.ChildMailStore = func() wsmailbox.Store { return store }
			})
			if prelaunch {
				h.backend.mu.Lock()
				h.backend.startErr = errors.New("launch refused")
				h.backend.mu.Unlock()
			}
			owned := NewOwnedTurn(true)
			id := spawnOwnedTest(t, h, owned)
			var p *fakeProc
			if !prelaunch {
				p = h.backend.waitProc(t, 0)
				p.nextSent(t)
				p.events <- Event{TurnEnd: true, TurnError: "turn refused"}
			}
			c := h.settledLoop(id)
			var pending settlementRetry
			eventually(t, "failed async admission retained", func() bool {
				c.do(func() {
					if c.pendingSettlement != nil {
						pending = *c.pendingSettlement
					}
				})
				return pending.status == TurnFailed
			})
			if pending.mark != 1 || pending.decision != settlementTerminal || pending.errText == "" {
				t.Fatalf("pending failure = %+v", pending)
			}
			requireUnsettledChild(t, h, id, !prelaunch)
			key := h.runner.childSettlementKey(c.record(), pending.mark)
			restore()
			allowWrite := rejectChildCheckpoint(c)
			c.do(c.heartbeat)
			requireUnsettledChild(t, h, id, !prelaunch)
			if p != nil && p.isClosed() {
				t.Fatal("async process closed during failed checkpoint")
			}
			claimChildAdmission(t, store, id, "turn failed: "+pending.errText)
			requireAdmission(t, store, key, true)
			allowWrite()
			c.do(c.heartbeat)
			eventually(t, "async owner closed after checkpoint", func() bool { return h.state(id).Status == StatusClosed })
			h.runner.Close()
			requireChildStamp(t, h.record(id), pending.mark, TurnFailed)
			requireAdmission(t, store, key, false)
			claimChildAdmission(t, store, id)
			if len(fallback.list()) != 0 || len(owned.Done()) != 0 {
				t.Fatalf("extra delivery: callback=%+v inline=%d", fallback.list(), len(owned.Done()))
			}
		})
	}
}

func TestChildMailAdmissionAbandonedCut(t *testing.T) {
	store := admissionStore(t)
	blocked := admissionStore(t)
	blockAdmission(t, blocked)
	current := store
	h, fallback := agentHarness(t, func(o *Options) {
		o.heartbeat = time.Hour
		o.ChildMailStore = func() wsmailbox.Store { return current }
	})
	id, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
	c := h.settledLoop(id)
	var interim bool
	c.do(func() {
		c.setStatus(func() { c.turn = false })
		c.compactCutResume = true
		interim = c.settleOrRetry(TurnDone, "", c.turnMark)
	})
	rec := h.record(id)
	if !interim || rec.TurnOpen || rec.LastTurn != nil || rec.Voided != 1 {
		t.Fatalf("self-cut: settled=%v open=%v last=%+v voided=%d", interim, rec.TurnOpen, rec.LastTurn, rec.Voided)
	}
	key := h.runner.childSettlementKey(rec, rec.TurnMark)
	if key == h.runner.childTurnKey(rec) {
		t.Fatal("abandoned cut reused an open turn's key")
	}
	var pending settlementRetry
	c.do(func() {
		current = blocked
		c.abandonStandaloneCut("continuation failed")
		current = store
		if c.pendingSettlement != nil {
			pending = *c.pendingSettlement
		}
	})
	if pending.status != TurnFailed || pending.mark != rec.TurnMark || pending.errText != "continuation failed" || c.record().LastTurn != nil {
		t.Fatalf("abandonment while ring unavailable = %+v", pending)
	}
	allowWrite := rejectChildCheckpoint(c)
	c.do(c.heartbeat)
	claimChildAdmission(t, store, id, "turn failed: continuation failed")
	requireAdmission(t, store, key, true)
	if h.record(id).LastTurn != nil {
		t.Fatal("failed checkpoint recorded terminal cut")
	}
	allowWrite()
	c.do(c.heartbeat)
	requireChildStamp(t, h.record(id), rec.TurnMark, TurnFailed)
	requireAdmission(t, store, key, false)
	claimChildAdmission(t, store, id)
	if got := fallback.list(); len(got) != 0 {
		t.Fatalf("callback bypass: %+v", got)
	}
}

func TestChildMailAdmissionParentEndsDuringNudge(t *testing.T) {
	mail := newPeekingMail()
	var child string
	nudge := newGate(t, func() {})
	h, got := agentHarness(t, func(o *Options) {
		o.Mail = mail
		o.WorktreeNudge = func(_, id string) string {
			if id == child {
				nudge.wait()
				return testNudge
			}
			return ""
		}
	})
	defer nudge.release() // Release before runner cleanup, including on Fatal.
	parent, pp, id, cp := runningPair(t, h, mail)
	child = id
	cp.reply("child answer")
	nudge.awaitEntered(t)
	childRec := h.record(child)
	if !childRec.TurnOpen || childRec.LastTurn != nil {
		t.Fatal("child stamped before WorktreeNudge returned")
	}
	pp.reply("waiting for child")
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, parent, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone {
		t.Fatalf("parent wait = %+v, %v", res, err)
	}
	h.settledLoop(parent)
	if rec := h.record(parent); rec.TurnOpen || rec.LastTurn != nil || !h.state(parent).Holding || len(got.list()) != 0 {
		t.Fatalf("interim parent published: open=%v stamp=%+v holding=%v mail=%+v", rec.TurnOpen, rec.LastTurn, h.state(parent).Holding, got.list())
	}
	nudge.release()
	sent := pp.nextSent(t)
	h.settledLoop(child)
	h.settledLoop(parent)
	mails := got.forRecipient(parent)
	if len(mails) != 1 || mails[0].env.Content != "child answer"+testNudge || strings.Count(sent, "(child) child answer") != 1 || !strings.Contains(sent, strings.TrimSpace(testNudge)) {
		t.Fatalf("parent mail=%+v input=%q", mails, sent)
	}
	requireNoProcSend(t, h, parent, pp, "after nudge")
	requireNoLeadMail(t, h, got, parent, "interim parent")
	requireChildStamp(t, h.record(child), 1, TurnDone)
}

func TestChildMailAdmissionCallbackOnly(t *testing.T) {
	for _, durable := range []bool{false, true} {
		t.Run(fmt.Sprintf("durable=%v", durable), func(t *testing.T) {
			var calls int
			var published bool
			var c *conv
			h, _ := agentHarness(t, func(o *Options) {
				if durable {
					reg := o.Backends[suiteBackend]
					reg.ProcessKind = ProcessDurable
					o.Backends[suiteBackend] = reg
				}
				o.ChildMail = func(string, wsmailbox.Envelope, *CollectionMailHold) error {
					calls++
					published = c.record().LastTurn != nil
					return errors.New("callback refused")
				}
			})
			id := h.create("chat").ID
			c = h.settledLoop(id)
			var err error
			c.do(func() {
				err = c.update(func(rec *Record) {
					rec.Parent = &leadParent
					rec.TurnOpen = true
					if durable {
						rec.DurableTurn = &durableTurnInput{ID: "callback-turn", Text: "work"}
					}
				})
				if err == nil {
					c.reply = "answer"
					err = c.completeTurn(TurnDone, "", 1)
				}
			})
			if durable {
				// Without a keyed store the durable callback is a postcommit observer.
				if err != nil || calls != 1 || !published {
					t.Fatalf("durable callback calls=%d published=%v err=%v", calls, published, err)
				}
				requireChildStamp(t, admissionRecord(t, h, id), 1, TurnDone)
			} else {
				var terminal *terminalSettlementError
				if !errors.As(err, &terminal) || calls != 2 || published {
					t.Fatalf("external callback calls=%d published=%v err=%v", calls, published, err)
				}
				requireUnsettledChild(t, h, id, true)
			}
		})
	}
}
