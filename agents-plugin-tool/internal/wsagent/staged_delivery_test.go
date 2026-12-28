package wsagent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// stagedReports stands in for the daemon's callback: it accepts, and checks
// that the runner holds none of the locks a board change could need.
type stagedReports struct {
	mu    sync.Mutex
	calls [][]string
	fail  []error // answers of the next calls, before the default nil
}

func (s *stagedReports) list() [][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

func (s *stagedReports) callback(t *testing.T, conv func(replyID string) *conv) func(string, []string) error {
	return func(replyID string, accepted []string) error {
		c := conv(replyID)
		for name, mu := range map[string]*sync.Mutex{"mu": &c.mu, "wmu": &c.wmu, "inputMu": &c.inputMu} {
			if !mu.TryLock() {
				t.Errorf("staged actions reported under c.%s", name)
				continue
			}
			mu.Unlock()
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.calls = append(s.calls, slices.Clone(accepted))
		if len(s.fail) > 0 {
			err := s.fail[0]
			s.fail = s.fail[1:]
			return err
		}
		return wsinbox.AcceptStagedActions(c.inbox, accepted)
	}
}

func watchStagedReports(t *testing.T, c *conv) *stagedReports {
	t.Helper()
	s := &stagedReports{}
	c.r.opts.StagedActions = s.callback(t, func(string) *conv { return c })
	return s
}

func (s *stagedReports) check(t *testing.T, what string, want ...[]string) {
	t.Helper()
	if got := s.list(); !slices.EqualFunc(got, want, slices.Equal[[]string]) {
		t.Fatalf("%s: reported %v, want %v", what, got, want)
	}
}

func acceptedStagedMarkers(t *testing.T, inbox string) []string {
	t.Helper()
	files, err := os.ReadDir(filepath.Join(inbox, "staged-pending", "accepted"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var ids []string
	for _, file := range files {
		ids = append(ids, wsinbox.Record{Name: file.Name()}.ID())
	}
	return ids
}

func checkStagedMarkers(t *testing.T, what, inbox string, prepared, accepted []string) {
	t.Helper()
	got, err := wsinbox.PreparedStagedActionIDs(inbox)
	if err != nil {
		t.Fatal(err)
	}
	checkStagedIDs(t, what+" prepared", got, prepared)
	checkStagedIDs(t, what+" accepted", acceptedStagedMarkers(t, inbox), accepted)
}

// prepareStagedEntry leaves a prepared marker of an entry whose claim is gone,
// as a runner does once its record holds the text.
func prepareStagedEntry(t *testing.T, c *conv, text string) string {
	t.Helper()
	id := sendStagedSteer(t, c, text, true)
	held, err := wsinbox.Held(c.inbox)
	if err != nil {
		t.Fatal(err)
	}
	recs, err := wsinbox.ClaimInputs(c.inbox, held)
	if err != nil {
		t.Fatal(err)
	}
	if err := wsinbox.PrepareStagedActions(c.inbox, recs); err != nil {
		t.Fatal(err)
	}
	if err := wsinbox.AcknowledgeClaims(c.inbox, steerClaimNames(recs)); err != nil {
		t.Fatal(err)
	}
	return id
}

func idleStagedWorker(t *testing.T, kind ProcessKind) (*conv, *queuedMailProc) {
	t.Helper()
	c, p := newQueuedMailWorker(t, kind, nil)
	c.turn = false
	if err := c.update(func(rec *Record) { rec.TurnOpen, rec.DurableTurn = false, nil }); err != nil {
		t.Fatal(err)
	}
	return c, p
}

// stagedSendProc runs onSend inside the prompt write.
type stagedSendProc struct {
	*queuedMailProc
	onSend func()
}

func (p *stagedSendProc) Send(text string) error {
	p.onSend()
	return p.queuedMailProc.Send(text)
}

// A native prompt accepts the actions of its queue and reports, in order, once
// the write succeeded and before the text leaves the record.
func TestStagedDeliveryNativePrompt(t *testing.T) {
	c, p := idleStagedWorker(t, ProcessExternal)
	reports := watchStagedReports(t, c)
	queued := prepareStagedEntry(t, c, "queued")
	reported := prepareStagedEntry(t, c, "reported")
	if err := c.update(func(rec *Record) {
		rec.Queued = []QueuedInput{{Text: "queued", stagedIDs: []string{queued}}}
		rec.appendReports([]string{"reported"}, []string{reported})
	}); err != nil {
		t.Fatal(err)
	}
	sendStagedSteer(t, c, "plain", false)
	held := sendStagedSteer(t, c, "staged", true)
	c.proc = &stagedSendProc{p, func() {
		reports.check(t, "during the write")
		checkStagedMarkers(t, "during the write", c.inbox, []string{queued, reported, held}, nil)
	}}
	accept := c.r.opts.StagedActions
	c.r.opts.StagedActions = func(replyID string, ids []string) error {
		stored := queuedMailSnapshot(t, c)
		if got := stored.undeliveredStagedIDs(); !slices.Contains(got, queued) || !slices.Contains(got, held) {
			t.Errorf("the text left the record before its actions were accepted: %v", got)
		}
		return accept(replyID, ids)
	}
	c.kick()
	if !c.turn {
		t.Fatalf("no turn started: %s", c.lastErr)
	}
	want := []string{queued, held, reported}
	reports.check(t, "sent", want)
	checkStagedMarkers(t, "sent", c.inbox, nil, []string{queued, reported, held})
	rec := c.record()
	checkStagedIDs(t, "left", rec.undeliveredStagedIDs(), nil)
	c.settleStaged()
	reports.check(t, "settled", want)
}

func TestStagedDeliveryNoActionsNoReport(t *testing.T) {
	c, p := idleStagedWorker(t, ProcessExternal)
	reports := watchStagedReports(t, c)
	sendStagedSteer(t, c, "plain", false)
	c.retryStaged()
	c.kick()
	c.settleStaged()
	if p.prompt == "" {
		t.Fatal("the plain message was not sent")
	}
	reports.check(t, "plain message")
	if _, err := os.Stat(filepath.Join(c.inbox, "staged-pending")); !os.IsNotExist(err) {
		t.Fatalf("a plain message touched the journal: %v", err)
	}
}

// A refused prompt accepts nothing. Its retry accepts once; a drop discards.
func TestStagedDeliveryFailedSend(t *testing.T) {
	for _, outcome := range []string{"retried", "dropped"} {
		t.Run(outcome, func(t *testing.T) {
			c, p := idleStagedWorker(t, ProcessExternal)
			reports := watchStagedReports(t, c)
			id := sendStagedSteer(t, c, "staged", true)
			p.rejectPrompt = true
			c.kick()
			c.settleStaged()
			reports.check(t, "refused")
			checkStagedMarkers(t, "refused", c.inbox, []string{id}, nil)
			rec := queuedMailSnapshot(t, c)
			checkStagedIDs(t, "refused queue", queuedStagedIDs(rec.Queued), []string{id})
			if outcome == "dropped" {
				c.dropHeld()
				c.settleStaged()
				reports.check(t, "dropped")
				checkStagedMarkers(t, "dropped", c.inbox, nil, nil)
				return
			}
			p.rejectPrompt = false
			c.proc = p
			c.kick()
			c.settleStaged()
			reports.check(t, "retried", []string{id})
			checkStagedMarkers(t, "retried", c.inbox, nil, []string{id})
		})
	}
}

// Admission alone accepts nothing: only the submitted durable turn does.
func TestStagedDeliveryDurableTurn(t *testing.T) {
	for _, refuse := range []bool{false, true} {
		t.Run(fmt.Sprintf("refuse=%v", refuse), func(t *testing.T) {
			c, p := idleStagedWorker(t, ProcessDurable)
			reports := watchStagedReports(t, c)
			id := sendStagedSteer(t, c, "staged", true)
			p.rejectPrompt = refuse
			c.kick()
			c.settleStaged()
			if c.rec.DurableTurn == nil {
				t.Fatalf("no durable turn admitted: %s", c.lastErr)
			}
			if refuse {
				reports.check(t, "admitted")
				checkStagedMarkers(t, "admitted", c.inbox, []string{id}, nil)
				p.rejectPrompt = false
				c.proc = p
				c.resumeDurableTurn()
				c.settleStaged()
			}
			reports.check(t, "submitted", []string{id})
			checkStagedMarkers(t, "submitted", c.inbox, nil, []string{id})
		})
	}
}

// stagedPlainProc hides ClearSteered: a worker transport that has it always
// answers its steers.
type stagedPlainProc struct {
	Process
	steerer
}

func newStagedSteerConv(t *testing.T, owner, transport string) (*conv, *queuedMailProc) {
	t.Helper()
	if owner == "lead" {
		return newBoardSteerLead(t, transport)
	}
	kind := ProcessExternal
	if transport == "Werk" {
		kind = ProcessDurable
	}
	c, p := newQueuedMailWorker(t, kind, nil)
	if transport == "plain" {
		c.proc = &stagedPlainProc{p, p}
	}
	if _, confirmed := controlsFor(c.proc).steerTransport(false); confirmed == (transport == "plain") {
		t.Fatalf("%s worker transport: confirmed = %v", transport, confirmed)
	}
	return c, p
}

// A steer accepts its actions on its receipt, or on its write when the
// transport has none. A refused one keeps them for the next turn.
func TestStagedDeliverySteer(t *testing.T) {
	for _, owner := range []string{"lead", "worker"} {
		for _, transport := range []string{"Werk", "confirmed", "plain"} {
			t.Run(owner+"/"+transport, func(t *testing.T) {
				c, p := newStagedSteerConv(t, owner, transport)
				reports := watchStagedReports(t, c)
				id := sendStagedSteer(t, c, "staged", true)
				p.onSteer = func(int) error {
					reports.check(t, "during the write")
					checkStagedMarkers(t, "during the write", c.inbox, []string{id}, nil)
					return nil
				}
				c.steer()
				c.settleStaged()
				if len(p.attempts) != 1 {
					t.Fatalf("steer writes = %d", len(p.attempts))
				}
				if transport != "plain" {
					reports.check(t, "unconfirmed")
					checkStagedMarkers(t, "unconfirmed", c.inbox, []string{id}, nil)
				}
				switch transport {
				case "Werk":
					c.acceptDurableSteer(c.rec.DurableSteers[0].ID)
				case "confirmed":
					c.steerTaken(c.steered[0].Text, false)
				}
				c.settleStaged()
				reports.check(t, "taken", []string{id})
				checkStagedMarkers(t, "taken", c.inbox, nil, []string{id})
			})
		}
	}
}

func TestStagedDeliveryRefusedSteer(t *testing.T) {
	for _, owner := range []string{"lead", "worker"} {
		for _, transport := range []string{"confirmed", "plain"} {
			t.Run(owner+"/"+transport, func(t *testing.T) {
				c, p := newStagedSteerConv(t, owner, transport)
				reports := watchStagedReports(t, c)
				id := sendStagedSteer(t, c, "staged", true)
				p.onSteer = func(int) error { return errors.New("steer refused") }
				c.steer()
				c.settleStaged()
				reports.check(t, "refused")
				checkStagedMarkers(t, "refused", c.inbox, []string{id}, nil)
				rec := c.record()
				checkStagedIDs(t, "requeued", rec.undeliveredStagedIDs(), []string{id})
			})
		}
	}
}

// A restart finds a steer claimed but not recorded. The resumed turn carries
// it, and still only its receipt accepts the actions.
func TestStagedDeliveryResumedSteerClaim(t *testing.T) {
	c, p := newQueuedMailWorker(t, ProcessDurable, nil)
	reports := watchStagedReports(t, c)
	id := sendStagedSteer(t, c, "staged", true)
	held, err := wsinbox.Held(c.inbox)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wsinbox.ClaimInputs(c.inbox, held); err != nil {
		t.Fatal(err)
	}
	c.turn = false
	c.recoverStaged()
	c.resumeDurableTurn()
	c.settleStaged()
	if len(p.replayed) != 1 {
		t.Fatalf("resumed steers = %+v", p.replayed)
	}
	reports.check(t, "resumed")
	checkStagedMarkers(t, "resumed", c.inbox, []string{id}, nil)
	c.acceptDurableSteer(p.replayed[0].ID)
	reports.check(t, "taken", []string{id})
	checkStagedMarkers(t, "taken", c.inbox, nil, []string{id})
}

// The rotation-cap fence drops queued and claimed input with its actions.
func TestStagedDeliveryCapFenceDrops(t *testing.T) {
	c, p := idleStagedWorker(t, ProcessExternal)
	reports := watchStagedReports(t, c)
	queued := prepareStagedEntry(t, c, "queued")
	if err := c.update(func(rec *Record) {
		rec.Queued = []QueuedInput{{Text: "queued", stagedIDs: []string{queued}}}
	}); err != nil {
		t.Fatal(err)
	}
	claimed := sendStagedSteer(t, c, "claimed", true)
	held, err := wsinbox.Held(c.inbox)
	if err != nil {
		t.Fatal(err)
	}
	recs, err := wsinbox.ClaimInputs(c.inbox, held)
	if err != nil {
		t.Fatal(err)
	}
	if err := wsinbox.PrepareStagedActions(c.inbox, recs); err != nil {
		t.Fatal(err)
	}
	checkStagedMarkers(t, "before", c.inbox, []string{queued, claimed}, nil)
	c.recordCapAbortFence()
	c.kick()
	if p.prompt != "" || len(c.rec.Queued) != 0 {
		t.Fatalf("the fence let input through: prompt=%q queue=%+v", p.prompt, c.rec.Queued)
	}
	reports.check(t, "fenced")
	checkStagedMarkers(t, "fenced", c.inbox, nil, nil)
}

// Closing at startup has no loop to discard the actions of the dropped text.
func TestStagedDeliveryStartupClose(t *testing.T) {
	for _, how := range []string{"expired", "dead binding"} {
		t.Run(how, func(t *testing.T) {
			c, _ := idleStagedWorker(t, ProcessExternal)
			id := prepareStagedEntry(t, c, "queued")
			if err := c.update(func(rec *Record) {
				rec.HolderID = ""
				rec.Queued = []QueuedInput{{Text: "queued", stagedIDs: []string{id}}}
			}); err != nil {
				t.Fatal(err)
			}
			checkStagedMarkers(t, "before", c.inbox, []string{id}, nil)
			rec := c.record()
			if how == "expired" {
				if !c.r.retireExpiredAtStart(rec) {
					t.Fatal("startup retirement failed")
				}
			} else {
				c.r.closeDeadAtStart(rec, deadCheckoutRefusal(rec.Root), resolvedAgentBinding{root: rec.Root, cwd: rec.Root})
			}
			checkStagedMarkers(t, "closed", c.inbox, nil, nil)
		})
	}
}

// Startup keeps the actions whose text can still be delivered, discards the
// rest, and replays nothing by itself.
func TestStagedDeliveryRecovery(t *testing.T) {
	c, _ := idleStagedWorker(t, ProcessExternal)
	reports := watchStagedReports(t, c)
	accepted := prepareStagedEntry(t, c, "accepted")
	if err := wsinbox.AcceptStagedActions(c.inbox, []string{accepted}); err != nil {
		t.Fatal(err)
	}
	queued := prepareStagedEntry(t, c, "queued")
	steered := prepareStagedEntry(t, c, "steered")
	prepareStagedEntry(t, c, "orphan")
	claimed := sendStagedSteer(t, c, "claimed", true)
	held, err := wsinbox.Held(c.inbox)
	if err != nil {
		t.Fatal(err)
	}
	recs, err := wsinbox.ClaimInputs(c.inbox, held)
	if err != nil {
		t.Fatal(err)
	}
	if err := wsinbox.PrepareStagedActions(c.inbox, recs); err != nil {
		t.Fatal(err)
	}
	c.rec.Queued = []QueuedInput{{Text: "queued", stagedIDs: []string{queued}}}
	c.steered = []steeredReport{{Text: "steered", stagedIDs: []string{steered}}}
	c.recoverStaged()
	c.settleStaged()
	reports.check(t, "recovered")
	checkStagedMarkers(t, "recovered", c.inbox, []string{queued, steered, claimed}, []string{accepted})
	// The first inbox pass asks for the replay that the crash prevented, until
	// nothing waits for one.
	c.retryStaged()
	reports.check(t, "first pass", nil)
	if err := os.RemoveAll(filepath.Join(c.inbox, "staged-pending", "accepted")); err != nil {
		t.Fatal(err)
	}
	wsinbox.InvalidateNames(filepath.Join(c.inbox, "staged-pending", "accepted"))
	c.retryStaged()
	c.retryStaged()
	reports.check(t, "replayed", nil)
}

// A failed report is repeated with its IDs, in front of newer ones.
func TestStagedDeliveryReportRetry(t *testing.T) {
	c, _ := idleStagedWorker(t, ProcessExternal)
	reports := watchStagedReports(t, c)
	reports.fail = []error{errors.New("board busy"), errors.New("board busy")}
	first, second := prepareStagedEntry(t, c, "first"), prepareStagedEntry(t, c, "second")
	c.acceptStaged([]string{first})
	c.settleStaged()
	reports.check(t, "failed", []string{first})
	c.retryStaged()
	reports.check(t, "failed again", []string{first}, []string{first})
	c.acceptStaged([]string{second})
	reports.check(t, "accepted", []string{first}, []string{first}, []string{first, second})
	checkStagedMarkers(t, "accepted", c.inbox, nil, []string{first, second})
}

func TestStagedDeliveryWithoutCallback(t *testing.T) {
	c, _ := idleStagedWorker(t, ProcessExternal)
	id := sendStagedSteer(t, c, "staged", true)
	c.kick()
	c.settleStaged()
	c.retryStaged()
	checkStagedMarkers(t, "sent", c.inbox, nil, []string{id})
}

// The running loop delivers held staged input at the turn's end, repeats a
// failed report on the next inbox signal, and discards on close.
func TestStagedDeliveryLoop(t *testing.T) {
	reports := &stagedReports{fail: []error{errors.New("board busy")}}
	var r *Runner
	r, _, c := rotationWorkerWith(t, BackendCodex, wsconfig.CompactionModeWS, func(o *Options) {
		o.StagedActions = reports.callback(t, func(id string) *conv { return r.conv(id) })
	})
	on := true
	send := func(text string) string {
		name, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{
			Parts: []string{text}, User: true, SentAt: time.Now().UnixMilli(),
			StagedActions: []wsinbox.StagedAction{{Kind: wsinbox.ActionTopicRubberStamp, Topic: "topic", On: &on}},
		}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return wsinbox.Record{Name: name}.ID()
	}
	id := send("staged")
	c.signalInbox()
	c.doT(t, func(func(string, ...any)) {})
	reports.check(t, "during the turn")
	c.doT(t, func(func(string, ...any)) { c.handle(Event{TurnEnd: true}) })
	wstestutil.Wait(t, "the failed report", func() (bool, string) {
		calls := reports.list()
		return len(calls) == 1 && slices.Equal(calls[0], []string{id}), fmt.Sprintf("reports=%v", calls)
	})
	c.signalInbox()
	wstestutil.Wait(t, "the repeated report", func() (bool, string) {
		calls := reports.list()
		return len(calls) >= 2 && slices.Equal(calls[1], []string{id}), fmt.Sprintf("reports=%v", calls)
	})
	checkStagedMarkers(t, "delivered", c.inbox, nil, []string{id})

	dropped := send("dropped")
	c.doT(t, func(failf func(string, ...any)) {
		held, err := wsinbox.Held(c.inbox)
		if err != nil {
			failf("held: %v", err)
			return
		}
		recs, err := wsinbox.ClaimInputs(c.inbox, held)
		if err != nil || len(recs) != 1 {
			failf("claimed %d: %v", len(recs), err)
			return
		}
		c.prepareStaged(recs)
		c.update(func(rec *Record) {
			rec.Queued = []QueuedInput{{Text: "dropped", stagedIDs: stagedRecordIDs(recs)}}
		})
	})
	checkStagedMarkers(t, "queued", c.inbox, []string{dropped}, []string{id})
	if _, err := r.CloseConversation(c.id); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "the closed loop", c.done)
	checkStagedMarkers(t, "closed", c.inbox, nil, []string{id})
}
