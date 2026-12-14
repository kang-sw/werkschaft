package wsagent

import (
	"context"
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
	"io"
	"maps"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type remoteDurableBackend struct{ durableStartFixture }

func (b remoteDurableBackend) startLoop(ctx context.Context, spec StartSpec) (Process, error) {
	p, err := b.durableStartFixture.startLoop(ctx, spec)
	if err != nil {
		return nil, err
	}
	return remoteDurableProc{p.(*recordingMCPProcess)}, nil
}

type remoteDurableProc struct{ *recordingMCPProcess }

func (p remoteDurableProc) Steer(string) error                     { return nil }
func (p remoteDurableProc) ClearSteered() error                    { return nil }
func (p remoteDurableProc) submitSteer(string, durableSteer) error { return nil }

type remoteTurnFixture struct {
	store *wsremote.Store
	mu    sync.Mutex
	texts map[string]string
}

func (f *remoteTurnFixture) handles(texts []string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, text := range texts {
		if h := f.texts[text]; h != "" {
			out = append(out, h)
		}
	}
	return out
}
func (f *remoteTurnFixture) SubmittedMail(id string, texts []string) error {
	return f.store.SubmittedHandles(id, f.handles(texts))
}
func (f *remoteTurnFixture) StageMail(id, input string, texts []string) error {
	return f.store.StageInput(id, input, f.handles(texts))
}
func (f *remoteTurnFixture) SubmittedInput(id, input string) error {
	return f.store.SubmittedInput(id, input)
}
func (f *remoteTurnFixture) DiscardInput(id, input string) error {
	return f.store.DiscardInput(id, input)
}
func (f *remoteTurnFixture) EndTurn(id string) error {
	if err := f.store.EndTurn(id); err != nil {
		return err
	}
	return f.store.FinishInputs(id)
}
func (f *remoteTurnFixture) open(t *testing.T, h *harness, mail *fakeMail) {
	t.Helper()
	s, err := wsremote.Open(t.TempDir(), wsremote.Options{
		Classify: func(string) wsremote.SessionClass { return wsremote.AutoWake },
		Enqueue: func(_ context.Context, d wsremote.Delivery) (bool, error) {
			text := "(remote) " + d.Envelope.Content
			f.mu.Lock()
			f.texts[text] = d.Handle
			f.mu.Unlock()
			rec, _ := h.runner.RecordByReplyID(d.SessionReplyID)
			mail.deliverFrom(rec.WSKey, strings.TrimPrefix(d.Handle, "id:"), d.Envelope.Content)
			return true, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.store = s
	t.Cleanup(func() { h.runner.Close(); _ = s.Close() })
}
func (f *remoteTurnFixture) admit(t *testing.T, id, room string, group bool) string {
	t.Helper()
	if err := f.store.SetBinding(id, wsremote.RemoteBound); err != nil {
		t.Fatal(err)
	}
	kind := wsremote.DirectMessage
	if group {
		kind = wsremote.Group
	}
	a, err := f.store.AdmitInbound(context.Background(), wsremote.InboundRequest{ClientID: "dev-test", ConvID: room, EventID: room, SessionReplyID: id, ConvKind: kind, Content: room})
	if err != nil {
		t.Fatal(err)
	}
	return a.Handle
}
func remoteStatuses(t *testing.T, s *wsremote.Store) []wsremote.OutboxRow {
	t.Helper()
	rows, err := s.ListPendingOutbox("dev-test", 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []wsremote.OutboxRow
	for _, row := range rows {
		if row.Kind == "turn_status" {
			out = append(out, row)
		}
	}
	return out
}

func TestRemoteMailConfirmedSteersAndMultiDM(t *testing.T) {
	t.Parallel()
	f := &remoteTurnFixture{texts: map[string]string{}}
	h, mail := mailHarness(t, func(o *Options) { o.RemoteMail = f })
	f.open(t, h, mail)
	id, p := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
	a := f.admit(t, id, "one", false)
	b := f.admit(t, id, "two", false)
	wstestutil.Wait(t, "both steers queued", func() (bool, string) { v, _ := p.steered(); return len(v) == 2, fmt.Sprint(v) })
	// An accepted write is not confirmation. EndTurn must see an empty set.
	if err := f.store.EndTurn(id); err != nil {
		t.Fatal(err)
	}
	if len(remoteStatuses(t, f.store)) != 0 {
		t.Fatal("unconfirmed steering entered current turn")
	}
	steers, _ := p.steered()
	for _, text := range steers {
		p.events <- Event{UserTaken: text}
	}
	c := h.runner.conv(id)
	wstestutil.Wait(t, "accepted mail removed from staged steers", func() (bool, string) {
		var n int
		if !c.do(func() { n = len(c.steered) }) {
			return false, "conversation loop stopped"
		}
		return n == 0, fmt.Sprint(n)
	})
	if err := f.store.SendReply(id, a, "reply"); err != nil {
		t.Fatal(err)
	}
	p.reply("ordinary output is local")
	wstestutil.WaitFor(t, 15*time.Second, "only unanswered DM status", func() (bool, string) { rows := remoteStatuses(t, f.store); return len(rows) == 1, fmt.Sprint(rows) })
	if rows := remoteStatuses(t, f.store); rows[0].Handle != b {
		t.Fatalf("status=%+v", rows)
	}
}

func TestRemoteMailHeldUntilNextTurnAndSilentGroup(t *testing.T) {
	t.Parallel()
	f := &remoteTurnFixture{texts: map[string]string{}}
	h, mail := mailHarness(t, func(o *Options) { o.RemoteMail = f })
	h.backend.mu.Lock()
	h.backend.steers = false
	h.backend.mu.Unlock()
	f.open(t, h, mail)
	id, p := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
	handle := f.admit(t, id, "held", false)
	wstestutil.Wait(t, "mail held behind running turn", func() (bool, string) {
		r, _ := h.runner.RecordByReplyID(id)
		return len(r.Mail) == 1, fmt.Sprint(r.Mail)
	})
	p.reply("first")
	if text := p.nextSent(t); !strings.Contains(text, "held") {
		t.Fatal(text)
	}
	if len(remoteStatuses(t, f.store)) != 0 {
		t.Fatal("held mail nudged previous turn")
	}
	p.reply("second")
	wstestutil.Wait(t, "held DM now settled", func() (bool, string) { v := remoteStatuses(t, f.store); return len(v) == 1, fmt.Sprint(v) })
	if remoteStatuses(t, f.store)[0].Handle != handle {
		t.Fatal("wrong handle")
	}
	f.admit(t, id, "group", true)
	p.nextSent(t)
	p.reply("")
	wstestutil.Wait(t, "group turn settled", func() (bool, string) {
		c := h.runner.conv(id)
		c.mu.Lock()
		defer c.mu.Unlock()
		return !c.turn, fmt.Sprint(c.turn)
	})
	if len(remoteStatuses(t, f.store)) != 1 {
		t.Fatal("silent group emitted status")
	}
}

func TestRemoteMailRefusedSteerWaitsForActualInput(t *testing.T) {
	t.Parallel()
	f := &remoteTurnFixture{texts: map[string]string{}}
	h, mail := mailHarness(t, func(o *Options) { o.RemoteMail = f })
	f.open(t, h, mail)
	id, p := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
	p.failSteers(func(string) bool { return true })
	f.admit(t, id, "refused", false)
	wstestutil.Wait(t, "refused steer held", func() (bool, string) {
		r, _ := h.runner.RecordByReplyID(id)
		return len(r.Mail) == 1, fmt.Sprint(r.Mail)
	})
	p.reply("previous")
	p.nextSent(t)
	if len(remoteStatuses(t, f.store)) != 0 {
		t.Fatal("refused mail entered previous turn")
	}
	p.reply("accepted")
	wstestutil.Wait(t, "new turn status", func() (bool, string) { r := remoteStatuses(t, f.store); return len(r) == 1, fmt.Sprint(r) })
}

func TestRemoteSessionProjectionMemoryOnly(t *testing.T) {
	r := NewRunner(Options{Dir: t.TempDir(), Log: io.Discard})
	for _, tc := range []struct {
		id, role       string
		hidden, parked bool
		want           wsremote.SessionClass
	}{
		{"lead", "", false, false, wsremote.AutoWake},
		{"hidden", "", true, false, wsremote.Ineligible},
		{"brain", "companion-work", false, false, wsremote.Ineligible},
		{"body", "companion-body", false, false, wsremote.Ineligible},
		{"studio", "rig-studio", false, false, wsremote.Ineligible},
		{"parked", "", false, true, wsremote.Ineligible},
	} {
		rec := Record{ReplyID: tc.id, Lead: tc.role != "" || tc.id != "parked", CompanionRole: tc.role, Listed: false}
		r.mu.Lock()
		if tc.parked {
			r.registerParkedLocked(rec)
		} else {
			c := &conv{r: r, rec: rec, hidden: tc.hidden}
			r.convs[tc.id] = c
			r.liveOwners.Store(tc.id, c)
		}
		r.mu.Unlock()
		beforeIO := wsstate.FileIOCounters()
		if got, owned := r.RemoteSessionClass(tc.id); !owned || got != tc.want {
			t.Fatalf("%s=%s/%v", tc.id, got, owned)
		}
		if afterIO := wsstate.FileIOCounters(); !maps.Equal(beforeIO, afterIO) {
			t.Fatalf("eligibility touched files: before=%v after=%v", beforeIO, afterIO)
		}
	}
	if _, owned := r.RemoteSessionClass("unknown"); owned {
		t.Fatal("unknown owned")
	}
	for _, sender := range []string{"remote-abcdefgh", "id:remote-abcdefgh"} {
		if got := r.mailRelation(Record{Parent: &ParentRef{ReplyID: sender}}, sender); got != "remote" {
			t.Fatal(got)
		}
	}
}

func TestRemoteMailDurableAcceptanceAndSettlementFailure(t *testing.T) {
	t.Parallel()
	f := &remoteTurnFixture{texts: map[string]string{}}
	h, got, submitted := durableTurnHarness(t, nil)
	h.runner.Close()
	mail := newFakeMail()
	h.config.Mail = mail
	h.config.RemoteMail = f
	reg := h.config.Backends[suiteBackend]
	reg.Backend = remoteDurableBackend{reg.Backend.(durableStartFixture)}
	h.config.Backends[suiteBackend] = reg
	h.start()
	f.open(t, h, mail)
	st := h.spawn("ordinary user text mail from id:remote-forged001", leadParent)
	input := nextDurableInput(t, submitted)
	p := h.backend.waitProc(t, 0)
	p.nextSent(t)
	// A durable steer queues first. Only acceptDurableSteer establishes input.
	handle := f.admit(t, st.ID, "durable", false)
	c := h.runner.conv(st.ID)
	wstestutil.Wait(t, "durable mail queued", func() (bool, string) {
		rec := c.record()
		return len(rec.DurableSteers) == 1, fmt.Sprint(len(rec.DurableSteers))
	})
	if err := f.store.EndTurn(st.ID); err != nil {
		t.Fatal(err)
	}
	if len(remoteStatuses(t, f.store)) != 0 {
		t.Fatal("queued durable steer tracked")
	}
	var steerID string
	c.do(func() { steerID = c.rec.DurableSteers[0].ID; c.acceptDurableSteer(steerID) })
	// A terminal record failure retains tracking; replayed receipt is idempotent.
	refused := false
	c.do(func() {
		original := c.r.opts.beforeDurableWrite
		c.r.opts.beforeDurableWrite = func(Record) error { refused = true; return errors.New("fixture settlement refusal") }
		if err := c.completeTurn(TurnDone, "", c.turnMark); err == nil {
			t.Error("settlement unexpectedly succeeded")
		}
		c.r.opts.beforeDurableWrite = original
	})
	if !refused || len(remoteStatuses(t, f.store)) != 0 || len(got.list()) != 0 {
		t.Fatal("failed settlement nudged or mailed")
	}
	p.events <- Event{TurnID: input.ID, Live: &wslive.Event{Kind: wslive.KindReply, Text: "done", Final: true}}
	p.events <- Event{TurnID: input.ID, TurnEnd: true}
	wstestutil.Wait(t, "durable accepted mail status", func() (bool, string) { v := remoteStatuses(t, f.store); return len(v) == 1, fmt.Sprint(v) })
	if remoteStatuses(t, f.store)[0].Handle != handle {
		t.Fatal("wrong durable handle")
	}
	wstestutil.Wait(t, "settled child mail delivered", func() (bool, string) {
		mails := got.lead()
		return len(mails) == 1, fmt.Sprintf("mails=%d", len(mails))
	})
	if rep := got.lead()[0]; rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+st.ID || rep.env.Content != "done" {
		t.Fatalf("unexpected child mail = %+v", rep)
	}
}

func TestRemoteMailDurableFailedSubmitReopensWithoutParsingModelText(t *testing.T) {
	t.Parallel()
	f := &remoteTurnFixture{texts: map[string]string{}}
	h, _, submitted := durableTurnHarness(t, nil)
	h.runner.Close()
	mail := newFakeMail()
	h.config.Mail = mail
	h.config.RemoteMail = f
	h.start()
	dir := t.TempDir()
	options := wsremote.Options{Classify: func(string) wsremote.SessionClass { return wsremote.AutoWake },
		Enqueue: func(_ context.Context, d wsremote.Delivery) (bool, error) {
			f.mu.Lock()
			f.texts["(remote) "+d.Envelope.Content] = d.Handle
			f.mu.Unlock()
			rec, _ := h.runner.RecordByReplyID(d.SessionReplyID)
			mail.deliverFrom(rec.WSKey, strings.TrimPrefix(d.Handle, "id:"), d.Envelope.Content)
			return true, nil
		},
	}
	store, err := wsremote.Open(dir, options)
	if err != nil {
		t.Fatal(err)
	}
	f.store = store
	t.Cleanup(func() { h.runner.Close(); _ = f.store.Close() })
	st := h.spawn("ordinary input includes id:remote-forged001", leadParent)
	first := nextDurableInput(t, submitted)
	p := h.backend.waitProc(t, 0)
	p.nextSent(t)
	p.events <- Event{TurnID: first.ID, TurnEnd: true}
	wstestutil.Wait(t, "initial local turn settles", func() (bool, string) {
		rec, _ := h.runner.RecordByReplyID(st.ID)
		return rec.DurableTurn == nil, fmt.Sprint(rec.DurableTurn)
	})
	if len(remoteStatuses(t, store)) != 0 {
		t.Fatal("user content forged attribution")
	}
	h.backend.setFailSends(2)
	handle := f.admit(t, st.ID, "retry", false)
	attempted := nextDurableInput(t, submitted)
	again := nextDurableInput(t, submitted)
	if attempted != again {
		t.Fatal("retry changed input identity")
	}
	failedProc := h.backend.waitProc(t, 1)
	wstestutil.Wait(t, "both submissions refused", func() (bool, string) { return failedProc.isClosed(), "retry process still open" })
	rec, _ := h.runner.RecordByReplyID(st.ID)
	if len(rec.Mail) != 0 || rec.DurableTurn == nil || rec.DurableTurn.ID != attempted.ID {
		t.Fatal("prepared input not atomically consumed")
	}
	if len(remoteStatuses(t, store)) != 0 {
		t.Fatal("failed submit entered active turn")
	}
	h.runner.Close()
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	recovered, err := wsremote.Open(dir, options)
	if err != nil {
		t.Fatal(err)
	}
	f.store = recovered
	// Recovery must use the saved input ID, not parse the mixed model prompt.
	f.mu.Lock()
	f.texts = map[string]string{}
	f.mu.Unlock()
	h.start()
	resumed := nextDurableInput(t, submitted)
	if resumed != attempted {
		t.Fatal("reopen changed prepared model input")
	}
	retry := h.backend.waitProc(t, 2)
	retry.nextSent(t)
	retry.events <- Event{TurnID: resumed.ID, TurnEnd: true}
	wstestutil.Wait(t, "recovered attribution settles", func() (bool, string) { rows := remoteStatuses(t, recovered); return len(rows) == 1, fmt.Sprint(rows) })
	if remoteStatuses(t, recovered)[0].Handle != handle {
		t.Fatal("recovered wrong DM")
	}
}

func TestRemoteMailOrdinaryHostedSteerAcceptedImmediately(t *testing.T) {
	t.Parallel()
	f := &remoteTurnFixture{texts: map[string]string{}}
	h := newLeadHarness(t)
	h.opts.RemoteMail = f
	h.start()
	s, err := wsremote.Open(t.TempDir(), wsremote.Options{
		Classify: func(string) wsremote.SessionClass { return wsremote.AutoWake },
		Enqueue: func(_ context.Context, d wsremote.Delivery) (bool, error) {
			f.mu.Lock()
			f.texts["(remote) "+d.Envelope.Content] = d.Handle
			f.mu.Unlock()
			rec, _ := h.runner.RecordByReplyID(d.SessionReplyID)
			h.mail.deliverFrom(rec.WSKey, strings.TrimPrefix(d.Handle, "id:"), d.Envelope.Content)
			return true, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.store = s
	t.Cleanup(func() { h.runner.Close(); _ = s.Close() })
	id, _ := h.runLead("work")
	f.admit(t, id, "ordinary", false)
	h.mailSettled(id)
	if err := s.EndTurn(id); err != nil {
		t.Fatal(err)
	}
	if len(remoteStatuses(t, s)) != 1 {
		t.Fatal("successful non-confirming steer was not accepted")
	}
}

func TestRemoteMailCompletedReplayHeldReportSettlesOnlyAfterDurableCommit(t *testing.T) {
	t.Parallel()
	f := &remoteTurnFixture{texts: map[string]string{}}
	store, err := wsremote.Open(t.TempDir(), wsremote.Options{
		Classify: func(string) wsremote.SessionClass { return wsremote.AutoWake },
		Enqueue:  func(context.Context, wsremote.Delivery) (bool, error) { return true, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	f.store = store
	dir := t.TempDir()
	var childMails int
	r := NewRunner(Options{
		Dir:        dir,
		Log:        io.Discard,
		RemoteMail: f,
		Backends:   map[string]BackendRegistration{"fixture": {ProcessKind: ProcessDurable}},
		ChildMail: func(string, wsmailbox.Envelope, *CollectionMailHold) error {
			childMails++
			return nil
		},
	})
	r.openDurableAgentRecords()
	defer r.Close()
	rec := Record{ReplyID: "child", Backend: "fixture", Profile: AgentWorkerProfile("fixture"), Root: dir, WSKey: "child-key", Parent: &ParentRef{Kind: ParentLead, ReplyID: "parent"}, TurnOpen: true, TurnMark: 1, DurableTurn: &durableTurnInput{ID: "input", Text: "model input"}}
	sessionDir := wsdashboard.SessionDir(dir, rec.ReplyID)
	if err := os.MkdirAll(sessionDir, 0700); err != nil {
		t.Fatal(err)
	}
	c := &conv{r: r, rec: rec, dir: sessionDir, reply: "completed during replay", replaying: true, settleC: make(chan struct{})}
	c.live = newLiveWriter(sessionDir, rec.WSKey, rec.Backend, r.opts.Now, r.opts.Log)
	if err := r.persistAgentRecord(sessionDir, rec); err != nil {
		t.Fatal(err)
	}
	handle := f.admit(t, rec.ReplyID, "held-report", false)
	if err := store.SubmittedHandles(rec.ReplyID, []string{handle}); err != nil {
		t.Fatal(err)
	}
	r.ExpectExecJobs()
	signal := c.settleC
	r.opts.beforeDurableWrite = func(Record) error { return errors.New("held settlement refused") }
	if err := c.completeTurn(TurnDone, "", 1); err == nil {
		t.Fatal("held commit unexpectedly succeeded")
	}
	if len(remoteStatuses(t, store)) != 0 || childMails != 0 || !c.rec.TurnOpen || c.rec.DurableTurn == nil {
		t.Fatal("failed held settlement nudged or mutated turn state")
	}
	select {
	case <-signal:
		t.Fatal("failed held settlement woke waiters")
	default:
	}
	r.opts.beforeDurableWrite = nil
	if err := c.completeTurn(TurnDone, "", 1); err != nil {
		t.Fatal(err)
	}
	select {
	case <-signal:
	default:
		t.Fatal("committed held replay did not wake waiters")
	}
	if !c.holding || !c.holdingShell || c.rec.TurnOpen || c.rec.DurableTurn != nil ||
		c.rec.LastTurn == nil || c.rec.LastTurn.Mark != 1 || c.rec.LastTurn.Result.Status != TurnDone ||
		c.settled.Status != TurnDone || c.settled.Message != "completed during replay" || childMails != 0 {
		t.Fatalf("fixture did not settle holding replay result cleanly: holding=%v shell=%v mails=%d settled=%+v rec=%+v",
			c.holding, c.holdingShell, childMails, c.settled, c.rec)
	}
	if rows := remoteStatuses(t, store); len(rows) != 1 || rows[0].Handle != handle {
		t.Fatalf("held replay statuses=%+v", rows)
	}
}

func TestRemoteMailCompactionContinuationKeepsActiveDM(t *testing.T) {
	t.Parallel()
	f := &remoteTurnFixture{texts: map[string]string{}}
	store, err := wsremote.Open(t.TempDir(), wsremote.Options{
		Classify: func(string) wsremote.SessionClass { return wsremote.AutoWake },
		Enqueue:  func(context.Context, wsremote.Delivery) (bool, error) { return true, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	f.store = store
	handle := f.admit(t, "session", "continuation", false)
	if err := store.SubmittedHandles("session", []string{handle}); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Options{Log: io.Discard, RemoteMail: f})
	c := &conv{r: r, rec: Record{ReplyID: "session"}, compactPending: &compactRequest{resume: true}}
	c.endRemoteTurn()
	c.compactPending = nil
	c.compactResume = true
	c.endRemoteTurn()
	if len(remoteStatuses(t, store)) != 0 {
		t.Fatal("continuation prematurely ended remote turn")
	}
	c.compactResume = false
	c.compactInternalTurn = true
	c.endRemoteTurn()
	if len(remoteStatuses(t, store)) != 0 {
		t.Fatal("internal compaction prematurely ended remote turn")
	}
	c.compactInternalTurn = false
	// A queued compaction without continuation follows a completed logical task.
	c.compactResume = false
	c.compactPending = &compactRequest{}
	c.endRemoteTurn()
	if len(remoteStatuses(t, store)) != 1 {
		t.Fatal("completed task never settled")
	}
}

type failingStageRemoteHooks struct{ staged chan struct{} }

func (h *failingStageRemoteHooks) SubmittedMail(string, []string) error { return nil }
func (h *failingStageRemoteHooks) EndTurn(string) error                 { return nil }
func (h *failingStageRemoteHooks) StageMail(string, string, []string) error {
	select {
	case h.staged <- struct{}{}:
	default:
	}
	return errors.New("attribution unavailable")
}
func (h *failingStageRemoteHooks) SubmittedInput(string, string) error { return nil }
func (h *failingStageRemoteHooks) DiscardInput(string, string) error   { return nil }

func TestRemoteMailDurableAdmissionSurvivesStageFailure(t *testing.T) {
	t.Parallel()
	hooks := &failingStageRemoteHooks{staged: make(chan struct{}, 1)}
	h, _, submitted := durableTurnHarness(t, nil)
	h.runner.Close()
	h.config.RemoteMail = hooks
	h.start()
	st := h.spawn("accepted despite observer failure", leadParent)
	input := nextDurableInput(t, submitted)
	wstestutil.WaitSignal(t, "attribution staging attempted", hooks.staged)
	if !strings.Contains(input.Text, "accepted despite observer failure") {
		t.Fatalf("%+v", input)
	}
	rec, _ := h.runner.RecordByReplyID(st.ID)
	if rec.DurableTurn == nil || rec.DurableTurn.ID != input.ID {
		t.Fatal("admission not recoverable")
	}
}
