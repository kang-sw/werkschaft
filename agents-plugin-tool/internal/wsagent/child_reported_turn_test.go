package wsagent

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// These tests cover a worker W that waits for its child C, between the
// admission of C's terminal mail and the checkpoint of C's turn. W's final
// result must reach the lead exactly once whatever delays that checkpoint,
// and W must stay held while C still has work that will wake it.

// storeMail serves worker mailboxes from the production store, so a runner
// under test claims and peeks what keyed admission enqueued.
type storeMail struct {
	*fakeMail
	store wsmailbox.Store
	// offline hides waiting mail, as if the daemon ended before the claim.
	offline   atomic.Bool
	claimMu   sync.Mutex
	delivered map[string][]string // recipient reply-id to claimed bodies
}

func newStoreMail(store wsmailbox.Store) *storeMail {
	return &storeMail{fakeMail: newFakeMail(), store: store, delivered: map[string][]string{}}
}

// Watch reports mail that waited while no runner watched, as the daemon's
// first check does.
func (m *storeMail) Watch(root, key string, changed func()) func() {
	stop := m.fakeMail.Watch(root, key, changed)
	if senders, err := m.PeekMailSenders(root, key); err != nil || len(senders) > 0 {
		changed()
	}
	return stop
}

func (m *storeMail) PeekMailSenders(_, key string) ([]string, error) {
	if m.offline.Load() {
		return nil, nil
	}
	queue, err := m.store.ReplyQueueAutomatic(wsmailbox.ReplyID(key))
	var senders []string
	for _, env := range queue {
		senders = append(senders, strings.TrimPrefix(env.ReplyTo, wsmailbox.ReplyIDPrefix))
	}
	return senders, err
}

func (m *storeMail) Drain(_, key string, relation func(string) string) ([]ClaimedMail, error) {
	if m.offline.Load() {
		return nil, nil
	}
	id := wsmailbox.ReplyID(key)
	var queue []wsmailbox.Envelope
	err := m.store.Update("worker-claim", func(tx *wsmailbox.Tx) error {
		var err error
		queue, err = tx.ClaimQueue("", id, true)
		return err
	})
	var out []ClaimedMail
	m.claimMu.Lock()
	defer m.claimMu.Unlock()
	for _, env := range queue {
		sender := strings.TrimPrefix(env.ReplyTo, wsmailbox.ReplyIDPrefix)
		text := env.Content
		if rel := relation(sender); rel != "" {
			text = "(" + rel + ") " + text
		}
		out = append(out, ClaimedMail{Text: text, Sender: sender})
		m.delivered[id] = append(m.delivered[id], env.Content)
	}
	return out, err
}

// mailTo is every body recipient got: claimed ones, then those waiting.
func (m *storeMail) mailTo(t *testing.T, recipient string) []string {
	t.Helper()
	waiting, err := m.store.ReplyQueue(recipient)
	if err != nil {
		t.Fatal(err)
	}
	m.claimMu.Lock()
	defer m.claimMu.Unlock()
	out := slices.Clone(m.delivered[recipient])
	for _, env := range waiting {
		out = append(out, env.Content)
	}
	return out
}

// configure routes keyed admission and callback notices to the store.
func (m *storeMail) configure(o *Options) {
	record := o.ChildMail
	o.Mail = m
	o.ChildMailStore = func() wsmailbox.Store { return m.store }
	o.ChildMail = func(to string, env wsmailbox.Envelope, hold *CollectionMailHold) error {
		if err := record(to, env, hold); err != nil {
			return err
		}
		return m.store.PostSystem(to, env.Label, env.Content, time.Now())
	}
}

type reportedKind string

const (
	reportedCallback reportedKind = "callback" // external processes, ChildMail only
	reportedKeyed    reportedKind = "keyed"    // external processes, production store
	reportedDurable  reportedKind = "durable"  // durable processes, production store
)

// reportedPair is a lead's worker w, idle and held after an interim turn,
// and its child c in its first turn. Heartbeats run only when driven.
type reportedPair struct {
	t         *testing.T
	h         *harness
	got       *reports
	mail      *storeMail // nil for reportedCallback
	submitted <-chan durableTurnInput
	w, c      string
	wp, cp    *fakeProc // nil for reportedDurable
}

func newReportedPair(t *testing.T, kind reportedKind) *reportedPair {
	t.Helper()
	p := &reportedPair{t: t}
	configure := func(o *Options) {
		o.heartbeat = time.Hour
		if kind != reportedCallback {
			p.mail = newStoreMail(admissionStore(t))
			p.mail.configure(o)
		}
	}
	if kind == reportedDurable {
		p.h, p.got, p.submitted = durableTurnHarness(t, nil)
		p.h.runner.Close()
		configure(&p.h.config)
		p.h.start()
		p.w = p.h.spawn("work", leadParent).ID
		p.workerInput()
		p.c = p.h.spawn("sub task", ParentRef{Kind: ParentConversation, ReplyID: p.w}).ID
		nextDurableInput(t, p.submitted)
	} else {
		p.h, p.got = agentHarness(t, configure)
		p.w, p.wp = p.h.agentRunning(p.h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "medium", Authority: "workdir-write"})
		p.c, p.cp = p.spawnChild("sub task")
	}
	p.finish(p.w, "interim")
	p.requireHeld("the child's first turn is open")
	return p
}

func (p *reportedPair) spawnChild(prompt string) (string, *fakeProc) {
	p.t.Helper()
	return p.h.agentRunning(p.h.holderOf(p.w), AgentSpawnRequest{Prompt: prompt, Tier: "small", Authority: "read-only"})
}

// finish ends id's running turn with text; its settlement attempt has
// returned when finish does.
func (p *reportedPair) finish(id, text string) {
	p.t.Helper()
	c := p.h.settledLoop(id)
	c.do(func() {
		var turn string
		if c.rec.DurableTurn != nil {
			turn = c.rec.DurableTurn.ID
		}
		c.handle(Event{TurnID: turn, Live: &wslive.Event{Kind: wslive.KindReply, Text: text, Final: true}})
		c.handle(Event{TurnID: turn, TurnEnd: true})
	})
	p.h.settledLoop(id)
}

// workerInput is the next input w's process takes.
func (p *reportedPair) workerInput() string {
	p.t.Helper()
	if p.submitted != nil {
		return nextDurableInput(p.t, p.submitted).Text
	}
	return p.wp.nextSent(p.t)
}

func (p *reportedPair) requireWorkerReads(want string) {
	p.t.Helper()
	if input := p.workerInput(); strings.Count(input, want) != 1 {
		p.t.Fatalf("worker input = %q, want %q once", input, want)
	}
}

// holdCheckpoint blocks c's next terminal record write until the gate is
// released; the write then returns result. Later writes pass.
func (p *reportedPair) holdCheckpoint(result error) *gate {
	p.t.Helper()
	c := p.h.settledLoop(p.c)
	g := newGate(p.t, func() {})
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.onPersistRecord = func(rec Record) error {
		if rec.LastTurn == nil {
			return nil
		}
		c.onPersistRecord = nil
		g.wait()
		return result
	}
	return g
}

// reportUnsaved ends c's turn with its mail admitted and its checkpoint
// refused until the returned func allows it.
func (p *reportedPair) reportUnsaved(text string) (allow func()) {
	p.t.Helper()
	c := p.h.settledLoop(p.c)
	allow = rejectChildCheckpoint(c)
	if p.submitted == nil {
		p.finish(p.c, text)
	} else {
		// A failed durable settlement would replay the turn at once. Stop
		// at the failed write, where a crash or a close can interrupt it.
		c.do(func() {
			c.setStatus(func() { c.turn = false })
			c.reply = text
			if err := c.completeTurn(TurnDone, "", c.rec.TurnMark); !errors.Is(err, errChildCheckpoint) {
				p.t.Errorf("durable checkpoint = %v, want it refused", err)
			}
		})
	}
	if rec := c.record(); !rec.TurnOpen || rec.LastTurn != nil {
		p.t.Fatalf("child after a refused checkpoint: open=%v stamp=%+v", rec.TurnOpen, rec.LastTurn)
	}
	return allow
}

// saveReport lets c's refused checkpoint pass on a driven heartbeat.
func (p *reportedPair) saveReport(allow func()) {
	p.t.Helper()
	allow()
	c := p.h.settledLoop(p.c)
	c.do(c.heartbeat)
	if rec := c.record(); rec.LastTurn == nil && rec.Voided == 0 {
		p.t.Fatalf("child checkpoint still refused: %+v", rec)
	}
}

func (p *reportedPair) mailTo(id string) []string {
	p.t.Helper()
	if p.mail != nil {
		return p.mail.mailTo(p.t, id)
	}
	var out []string
	for _, m := range p.got.forRecipient(id) {
		out = append(out, m.env.Content)
	}
	return out
}

func (p *reportedPair) requireWorkerMail(want ...string) {
	p.t.Helper()
	if got := p.mailTo(p.w); !slices.Equal(got, want) {
		p.t.Fatalf("worker mail = %q, want %q", got, want)
	}
}

// requireHeld checks that w settled its last turn as interim.
func (p *reportedPair) requireHeld(why string) {
	p.t.Helper()
	rec := p.h.settledLoop(p.w).record()
	if st := p.h.state(p.w); !st.Holding || st.Status != StatusIdle || rec.TurnOpen || rec.LastTurn != nil {
		p.t.Fatalf("%s: worker status=%s holding=%v open=%v stamp=%+v, want it held", why, st.Status, st.Holding, rec.TurnOpen, rec.LastTurn)
	}
	if lead := p.mailTo(leadParent.ReplyID); len(lead) != 0 {
		p.t.Fatalf("%s: lead mail = %q, want none", why, lead)
	}
}

// requireFinal checks, after w's pending wakes and heartbeats ran, that the
// lead got text and nothing else.
func (p *reportedPair) requireFinal(text string) {
	p.t.Helper()
	c := p.h.settledLoop(p.w)
	for range 3 {
		c.do(c.heartbeat)
	}
	rec, st := c.record(), p.h.state(p.w)
	if lead := p.mailTo(leadParent.ReplyID); !slices.Equal(lead, []string{text}) {
		p.t.Fatalf("lead mail = %q, want only %q (worker status=%s holding=%v open=%v stamp=%+v)", lead, text, st.Status, st.Holding, rec.TurnOpen, rec.LastTurn)
	}
	if st.Holding || rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
		p.t.Fatalf("worker after its final result: holding=%v open=%v stamp=%+v", st.Holding, rec.TurnOpen, rec.LastTurn)
	}
}

func TestReportedChildCheckpointHeld(t *testing.T) {
	t.Parallel()
	for _, kind := range []reportedKind{reportedCallback, reportedKeyed} {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			p := newReportedPair(t, kind)
			write := p.holdCheckpoint(nil)
			p.cp.reply("child done")
			write.awaitEntered(t)
			p.requireWorkerReads("(child) child done")
			p.finish(p.w, "final")
			write.release()
			p.h.settledLoop(p.c)
			p.requireFinal("final")
			p.requireWorkerMail("child done")
		})
	}
}

func TestReportedChildCheckpointFailsOnce(t *testing.T) {
	t.Parallel()
	for _, duringWrite := range []bool{false, true} {
		t.Run(fmt.Sprintf("worker_finishes_during_write=%v", duringWrite), func(t *testing.T) {
			t.Parallel()
			p := newReportedPair(t, reportedKeyed)
			write := p.holdCheckpoint(errChildCheckpoint)
			p.cp.reply("child done")
			write.awaitEntered(t)
			p.requireWorkerReads("(child) child done")
			if duringWrite {
				p.finish(p.w, "final")
			}
			write.release()
			c := p.h.settledLoop(p.c)
			if rec := c.record(); !rec.TurnOpen || rec.LastTurn != nil {
				t.Fatalf("child after the failed write: open=%v stamp=%+v", rec.TurnOpen, rec.LastTurn)
			}
			if !duringWrite {
				p.finish(p.w, "final")
			}
			c.do(c.heartbeat)
			requireChildStamp(t, c.record(), 1, TurnDone)
			p.requireFinal("final")
			p.requireWorkerMail("child done")
		})
	}
}

func TestReportedChildNewSendHoldsWorker(t *testing.T) {
	t.Parallel()
	p := newReportedPair(t, reportedKeyed)
	allow := p.reportUnsaved("child done")
	if _, err := p.h.runner.Send(p.c, "second request"); err != nil {
		t.Fatal(err)
	}
	p.requireWorkerReads("(child) child done")
	p.finish(p.w, "interim after the first answer")
	p.requireHeld("the child owes an answer to a newer send")

	p.saveReport(allow)
	if input := p.cp.nextSent(t); !strings.Contains(input, "second request") {
		t.Fatalf("child input = %q", input)
	}
	p.requireHeld("the child answers the newer send")
	p.finish(p.c, "second answer")
	p.requireWorkerReads("(child) second answer")
	p.finish(p.w, "final")
	p.requireFinal("final")
	p.requireWorkerMail("child done", "second answer")
}

func TestReportedChildOtherWorkHoldsWorker(t *testing.T) {
	t.Parallel()
	for name, work := range map[string]func(*testing.T, *conv){
		"background_task": func(_ *testing.T, c *conv) { c.setStatus(func() { c.bgTasks = 1 }) },
		"queued_input": func(t *testing.T, c *conv) {
			if err := c.update(func(rec *Record) { rec.Queued = append(rec.Queued, QueuedInput{Text: "queued"}) }); err != nil {
				t.Error(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := newReportedPair(t, reportedKeyed)
			p.reportUnsaved("child done")
			c := p.h.settledLoop(p.c)
			c.do(func() { work(t, c) })
			p.requireWorkerReads("(child) child done")
			p.finish(p.w, "interim")
			p.requireHeld("the reported child still has " + name)
		})
	}
}

// W's own turn ends after C's mail is admitted and before the wake for it
// arrives. No hook sits between the two, so W's loop is stopped while C
// reports, and the wake it was sent is withheld until W's turn has ended.
func TestReportedChildUnrelatedTurnEndsBeforeWake(t *testing.T) {
	t.Parallel()
	p := newReportedPair(t, reportedKeyed)
	if _, err := p.h.runner.Send(p.w, "unrelated request"); err != nil {
		t.Fatal(err)
	}
	p.requireWorkerReads("unrelated request")

	w := p.h.settledLoop(p.w)
	loop := newGate(t, func() {})
	go w.do(loop.wait)
	loop.awaitEntered(t)
	write := p.holdCheckpoint(nil)
	p.cp.reply("child done")
	write.awaitEntered(t)
	select {
	case <-w.mailC:
	default:
		t.Fatal("the admitted child mail did not wake the worker")
	}
	loop.release()
	p.finish(p.w, "unrelated answer")
	p.requireHeld("admitted child mail is unread")

	p.h.runner.flushParentChildMail(p.w) // the withheld wake
	p.requireWorkerReads("(child) child done")
	write.release()
	p.h.settledLoop(p.c)
	p.finish(p.w, "final")
	p.requireFinal("final")
	p.requireWorkerMail("child done")
}

// The daemon ends after C's mail was admitted, before W claimed it and
// before C's turn was saved. W then finishes while C's startup settlement is
// pending (an external turn) or C replays its turn (a durable one). Start
// waits for the first settlement attempt, so the external case fails that
// attempt after C's record is loaded and leaves it to the heartbeat.
func TestReportedChildRestartBeforeCheckpoint(t *testing.T) {
	t.Parallel()
	for _, kind := range []reportedKind{reportedKeyed, reportedDurable} {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			p := newReportedPair(t, kind)
			p.mail.offline.Store(true)
			p.reportUnsaved("child done")
			before := p.h.settledLoop(p.c).record()
			p.h.runner.Close()
			p.mail.offline.Store(false)

			var refuse atomic.Bool
			if kind == reportedKeyed {
				broken := admissionStore(t)
				blockAdmission(t, broken)
				p.h.config.ChildMailStore = func() wsmailbox.Store {
					if refuse.Load() {
						return broken
					}
					return p.mail.store
				}
				// The nudge is composed just before the admission.
				p.h.config.WorktreeNudge = func(_, id string) string {
					if id == p.c {
						refuse.Store(true)
					}
					return ""
				}
			}
			starts := p.h.backend.startCount()
			p.h.start()
			p.h.runner.flushParentChildMail(p.w) // end the child-mail debounce
			if kind == reportedKeyed {
				if !refuse.Swap(false) {
					t.Fatal("the child did not try to settle at startup")
				}
				p.wp = p.h.backend.waitProc(t, starts)
				p.requireWorkerReads("(child) child done")
			} else {
				replay, input := nextDurableInput(t, p.submitted), nextDurableInput(t, p.submitted)
				if replay.ID != before.DurableTurn.ID {
					replay, input = input, replay
				}
				if replay != *before.DurableTurn || strings.Count(input.Text, "(child) child done") != 1 {
					t.Fatalf("after restart: replay=%+v worker input=%+v", replay, input)
				}
			}
			if rec := p.h.runner.conv(p.c).record(); !rec.TurnOpen || rec.LastTurn != nil {
				t.Fatalf("child settled too early: open=%v stamp=%+v", rec.TurnOpen, rec.LastTurn)
			}
			p.finish(p.w, "final")
			if kind == reportedKeyed {
				c := p.h.settledLoop(p.c)
				c.do(c.heartbeat)
			} else {
				p.finish(p.c, "replayed result")
			}
			if rec := p.h.settledLoop(p.c).record(); rec.TurnOpen || rec.LastTurn == nil {
				t.Fatalf("child did not settle: open=%v stamp=%+v", rec.TurnOpen, rec.LastTurn)
			}
			p.requireFinal("final")
			p.requireWorkerMail("child done")
		})
	}
}

func TestReportedChildSiblingHoldsWorker(t *testing.T) {
	t.Parallel()
	p := newReportedPair(t, reportedKeyed)
	sibling, _ := p.spawnChild("sibling task")
	write := p.holdCheckpoint(nil)
	p.cp.reply("child done")
	write.awaitEntered(t)
	p.requireWorkerReads("(child) child done")
	p.finish(p.w, "interim after the first child")
	p.requireHeld("the sibling is still working")
	write.release()
	p.h.settledLoop(p.c)
	p.requireHeld("the sibling is still working after the first checkpoint")
	p.finish(sibling, "sibling done")
	p.requireWorkerReads("(child) sibling done")
	p.finish(p.w, "final")
	p.requireFinal("final")
	p.requireWorkerMail("child done", "sibling done")
}

// A collection holds one member's mail back from W. The other member's mail
// went past the quota-exhausted W, so only its checkpoint discharges it.
func TestReportedChildRoutedPastCollectionHoldsWorker(t *testing.T) {
	paths := wsmailbox.Paths{Config: wsconfig.Options{ConfigHome: t.TempDir()}, State: wsstate.Options{CacheHome: t.TempDir()}}
	persistent, err := wsmailbox.OpenPersistent(paths) // keeps live mail holds
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := persistent.Close(); err != nil {
			t.Error(err)
		}
	})
	env := newHopTestEnv(t, false, nil)
	h := env.h
	h.runner.Close()
	mail := newStoreMail(paths.Store())
	mail.configure(&h.config)
	h.config.heartbeat = time.Hour
	reg := h.config.Backends[BackendClaude]
	reg.Backend, reg.ProcessKind = h.backend, ProcessExternal
	h.config.Backends[BackendClaude] = reg
	h.start()

	worker, wp, _ := env.spawnDirectWorker(t, leadParent, BackendClaude, "worker", "medium")
	starts := h.backend.startCount()
	out, err := h.runner.AgentSpawnBatch(h.holderOf(worker.ID), AgentBatchRequest{
		Collect: true, Agents: []AgentBatchItem{collectionItem("sibling"), collectionItem("routed")},
	}, nil)
	if err != nil || out.Collection == nil {
		t.Fatalf("batch = %+v, %v", out, err)
	}
	for i := range 2 {
		h.backend.waitProc(t, starts+i).nextSent(t)
	}
	p := &reportedPair{t: t, h: h, got: env.got, mail: mail, w: worker.ID, c: out.Collection.Members[1], wp: wp}
	p.finish(out.Collection.Members[0], "held sibling")
	resetsAt := env.currentNow().Add(10 * time.Minute).UnixMilli()
	env.failWithUsageLimit(wp, "worker quota", resetsAt)
	w := h.runner.conv(p.w)
	wstestutil.Wait(t, "worker exhaustion settled", func() (bool, string) {
		rec := w.record()
		return !rec.TurnOpen && rec.LastTurn != nil, fmt.Sprintf("open=%v stamp=%+v", rec.TurnOpen, rec.LastTurn)
	})

	c := h.settledLoop(p.c)
	key := h.runner.childSettlementKey(c.record(), c.record().TurnMark)
	allow := rejectChildCheckpoint(c)
	c.do(func() {
		c.handle(Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "member quota", ResetsAt: resetsAt}})
		c.handle(Event{TurnEnd: true, TurnError: "member quota"})
	})
	requireAdmission(t, mail.store, key, true)
	holding := func() bool {
		w.do(func() { w.refreshHolding() })
		return h.state(p.w).Holding
	}
	if !holding() || h.runner.CollectionRestoreState(p.w) == "" {
		t.Fatalf("worker released before the group: holding=%v group=%q", h.state(p.w).Holding, h.runner.CollectionRestoreState(p.w))
	}
	if got := mail.delivered[p.w]; len(got) != 0 {
		t.Fatalf("worker read held mail: %q", got)
	}
	p.saveReport(allow)
	if state := h.runner.CollectionRestoreState(p.w); state != "" {
		t.Fatalf("group kept after the checkpoint: %s", state)
	}
	p.requireWorkerMail("held sibling")
}

func TestReportedChildClosedBeforeCheckpoint(t *testing.T) {
	t.Parallel()
	for _, kind := range []reportedKind{reportedKeyed, reportedDurable} {
		for _, reported := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/reported=%v", kind, reported), func(t *testing.T) {
				t.Parallel()
				p := newReportedPair(t, kind)
				var want []string
				if reported {
					want = []string{"child done"}
					p.reportUnsaved("child done")
					p.requireWorkerReads("(child) child done")
				}
				if _, err := p.h.runner.CloseConversation(p.c); err != nil {
					t.Fatal(err)
				}
				notices := p.got.forRecipient(p.w) // keyed child mail is not recorded here
				if reported && len(notices) != 0 {
					t.Fatalf("notices for a reported child = %+v, want none", notices)
				}
				if !reported {
					if len(notices) != 1 || !strings.Contains(notices[0].env.Content, "exited before normal settlement (closed)") {
						t.Fatalf("notices for an unreported child = %+v, want one", notices)
					}
					want = []string{notices[0].env.Content}
					p.requireWorkerReads(notices[0].env.Content)
				}
				p.finish(p.w, "final")
				p.requireFinal("final")
				p.requireWorkerMail(want...)
			})
		}
	}
}

// The reported turn is settled for W, but a newer send it never answered is
// lost with the close and still needs its notice.
func TestReportedChildClosedWithNewSendNotifiesWorker(t *testing.T) {
	t.Parallel()
	for _, kind := range []reportedKind{reportedKeyed, reportedDurable} {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			p := newReportedPair(t, kind)
			p.reportUnsaved("child done")
			if _, err := p.h.runner.Send(p.c, "second request"); err != nil {
				t.Fatal(err)
			}
			if _, err := p.h.runner.CloseConversation(p.c); err != nil {
				t.Fatal(err)
			}
			notices := p.got.forRecipient(p.w)
			if len(notices) != 1 || !strings.Contains(notices[0].env.Content, "exited before normal settlement (closed)") {
				t.Fatalf("notices for an unanswered send = %+v, want one", notices)
			}
		})
	}
}

func TestReportedChildNextTurnHoldsWorker(t *testing.T) {
	t.Parallel()
	p := newReportedPair(t, reportedKeyed)
	p.finish(p.c, "child done")
	requireChildStamp(t, p.h.record(p.c), 1, TurnDone)
	p.requireWorkerReads("(child) child done")
	if _, err := p.h.runner.Send(p.c, "second request"); err != nil {
		t.Fatal(err)
	}
	if input := p.cp.nextSent(t); !strings.Contains(input, "second request") {
		t.Fatalf("child input = %q", input)
	}
	p.finish(p.w, "interim after the first answer")
	p.requireHeld("the child's next turn is open")
	p.finish(p.c, "second answer")
	p.requireWorkerReads("(child) second answer")
	p.finish(p.w, "final")
	p.requireFinal("final")
	p.requireWorkerMail("child done", "second answer")
}
