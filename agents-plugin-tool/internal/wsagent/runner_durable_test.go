package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDurableRunnerLoadsPrivateStateAcrossAnOlderScheduler(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	opts := h.opts
	opts.Holders = nil
	gotReports := &reports{}
	opts.ChildMail = h.recordChildMail(gotReports)
	reg := opts.Backends[BackendClaude]
	reg.ProcessKind = ProcessDurable
	opts.Backends[BackendClaude] = reg

	start := func(options Options) *Runner {
		t.Helper()
		r := NewRunner(options)
		r.Start(nil)
		t.Cleanup(r.Close)
		return r
	}

	rec := Record{
		ReplyID: "fixture", WSKey: "fixture-key", Backend: BackendClaude, Profile: AgentWorkerProfile(BackendClaude),
		Root: h.root, CreatedAt: opts.Now().UTC().Format(time.RFC3339),
		Parent:   &ParentRef{Kind: ParentLead, ReplyID: "parent"},
		TurnOpen: true, TurnMark: 2, TurnStartedAt: opts.Now().UnixMilli(),
		LastTurn: turnStamp(1, TurnDone),
	}
	dir := wsdashboard.SessionDir(opts.Dir, rec.ReplyID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	newRunner := start(opts)
	if err := newRunner.persistAgentRecord(dir, rec); err != nil {
		t.Fatal(err)
	}
	projection, err := readRecord(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !projection.handedOff() || projection.TurnOpen || projection.TurnStartedAt != 0 {
		t.Fatal("legacy projection contains active runner state")
	}
	if projection.LastTurn == nil || projection.LastTurn.Mark != 1 || projection.LastTurn.Result.Status != TurnDone {
		t.Fatal("legacy projection lost settled history")
	}
	newRunner.Close()

	oldOpts := opts
	oldOpts.Backends = maps.Clone(opts.Backends)
	reg.ProcessKind = ProcessExternal
	oldOpts.Backends[BackendClaude] = reg
	oldRunner := start(oldOpts)
	if oldRunner.conv(rec.ReplyID) != nil || len(gotReports.list()) != 0 {
		t.Fatal("legacy startup scheduled the projected record")
	}
	oldRunner.Close()

	// Simulate a missing history projection after a successful private
	// commit. The successor can reconstruct it without changing the turn.
	if err := os.Remove(recordPath(dir)); err != nil {
		t.Fatal(err)
	}
	successor := start(opts)
	c := successor.conv(rec.ReplyID)
	if c == nil {
		t.Fatal("successor did not restore the private record")
	}
	recovered := c.record()
	if !recovered.TurnOpen || recovered.TurnMark != rec.TurnMark || recovered.TurnStartedAt != rec.TurnStartedAt {
		t.Fatal("successor changed the active turn")
	}
	if len(gotReports.list()) != 0 {
		t.Fatal("startup sent child mail before recovery")
	}
	projection, err = readRecord(dir)
	if err != nil || !projection.handedOff() || projection.TurnOpen {
		t.Fatalf("successor did not reconstruct a fenced projection: %v", err)
	}
}

func TestRunnerWithExternalBackendsDoesNotOpenPrivateStore(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	r := NewRunner(Options{Dir: dir})
	r.Start(nil)
	t.Cleanup(r.Close)
	if _, err := os.Stat(filepath.Join(dir, wsmeta.DBName)); !os.IsNotExist(err) {
		t.Fatalf("metadata store opened without a durable backend: %v", err)
	}
}

func TestForgetClosedKeepsPrivateRecordWhileSpawnIsPending(t *testing.T) {
	t.Parallel()
	const backend = "fixture"
	r := NewRunner(Options{
		Dir:      t.TempDir(),
		Backends: map[string]BackendRegistration{backend: {ProcessKind: ProcessDurable}},
	})
	r.Start(nil)
	t.Cleanup(r.Close)
	rec := Record{
		ReplyID: "finished", Backend: backend, Root: t.TempDir(), WSKey: "fixture-key",
		ClosedAt: r.opts.Now().UTC().Format(time.RFC3339),
	}
	dir := wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := r.persistAgentRecord(dir, rec); err != nil {
		t.Fatal(err)
	}
	parent := ParentRef{Kind: ParentConversation, ReplyID: rec.ReplyID}
	child := Record{ReplyID: "child", Parent: &parent, ClosedAt: rec.ClosedAt}
	_, release, err := r.reserveSpawnWidth(ParentRef{Kind: ParentConversation, ReplyID: child.ReplyID})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	r.loadClosed(rec)
	r.loadClosed(child)

	if r.ForgetClosed(rec.ReplyID) {
		t.Fatal("ForgetClosed allowed a purge while a spawn behind a closed child was pending")
	}
	rows, err := r.durableRecords.DurableAgentRecords(context.Background())
	if err != nil || len(rows) != 1 || rows[0].ReplyID != rec.ReplyID {
		t.Fatalf("private records during deferred purge = %d, error %v", len(rows), err)
	}
	if st, err := r.Get(rec.ReplyID); err != nil || st.Status != StatusClosed {
		t.Fatalf("record during deferred purge = %+v, %v, want closed", st, err)
	}

	release()
	if !r.ForgetClosed(rec.ReplyID) {
		t.Fatal("ForgetClosed deferred purge after the spawn reservation was released")
	}
	rows, err = r.durableRecords.DurableAgentRecords(context.Background())
	if err != nil || len(rows) != 0 {
		t.Fatalf("private records after purge = %d, error %v", len(rows), err)
	}
	if _, err := os.Stat(recordPath(dir)); err != nil {
		t.Fatalf("caller no longer owns directory cleanup: %v", err)
	}
}

func TestDurableSettlementCommitsBeforeWaitAndReport(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		execHold  bool
		hasSteers bool
	}{
		{name: "immediate"},
		{name: "held by exec", execHold: true, hasSteers: true},
		{name: "held by reports", execHold: false, hasSteers: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			const backend = "fixture"
			var r *Runner
			var c *conv
			var signal chan struct{}
			var childMails int
			var lastMail capturedChildMail
			r = NewRunner(Options{
				Dir: dir,
				Backends: map[string]BackendRegistration{
					backend: {ProcessKind: ProcessDurable},
				},
				ChildMail: func(recipient string, env wsmailbox.Envelope, hold *CollectionMailHold) error {
					childMails++
					lastMail = capturedChildMail{recipient: recipient, env: env, hold: hold}
					if !isClosed(signal) {
						t.Fatal("child mail fired before settlement woke waiters")
					}
					rows, err := r.durableRecords.DurableAgentRecords(context.Background())
					if err != nil || len(rows) != 1 {
						t.Fatalf("durable state during callback = %v, %v", rows, err)
					}
					committed, err := decodeRecord("fixture", rows[0].ReplyID, rows[0].JSON)
					if err != nil || committed.LastTurn == nil || committed.LastTurn.Result.Status != TurnDone ||
						committed.TurnOpen || committed.DurableTurn != nil || len(committed.DurableSteers) != 0 || len(committed.Reports) != 0 {
						t.Fatalf("callback did not observe its committed settlement: %+v, %v", committed, err)
					}
					if c.settled.Message != env.Content {
						t.Fatalf("settled message %q != child mail %q", c.settled.Message, env.Content)
					}
					if tc.hasSteers {
						if committed.LastTurn.Mark != 3 || env.Content != "turn 2 final" {
							t.Fatalf("Turn 2 settlement mismatch: mark=%d content=%q", committed.LastTurn.Mark, env.Content)
						}
					} else if committed.LastTurn.Mark != 2 || env.Content != "final answer" {
						t.Fatalf("Turn 1 settlement mismatch: mark=%d content=%q", committed.LastTurn.Mark, env.Content)
					}
					return nil
				},
			})
			r.openDurableAgentRecords()
			t.Cleanup(r.Close)
			if r.durableRecords == nil {
				t.Fatal("the private record store did not open")
			}
			rec := Record{ReplyID: "fixturechild", Backend: backend, Profile: AgentWorkerProfile(backend), Root: dir, WSKey: "fixture-key",
				Parent: &ParentRef{Kind: ParentLead, ReplyID: "parent"}, TurnMark: 2,
				TurnOpen: true, TurnStartedAt: r.opts.Now().UnixMilli(), DurableTurn: &durableTurnInput{ID: "original", Text: "work"},
			}
			if tc.hasSteers {
				rec.DurableSteers = []durableSteer{{ID: "report", Text: "held report", Mark: 3}, {ID: "mail", Text: "mail legend: original mail", Mail: "original mail"}}
			}
			sessionDir := wsdashboard.SessionDir(dir, rec.ReplyID)
			if err := os.MkdirAll(sessionDir, 0o700); err != nil {
				t.Fatal(err)
			}
			c = &conv{r: r, rec: rec, dir: sessionDir, reply: "final answer", settleC: make(chan struct{})}
			c.live = newLiveWriter(sessionDir, rec.WSKey, backend, r.opts.Now, r.opts.Log)
			if err := r.persistAgentRecord(c.dir, rec); err != nil {
				t.Fatal(err)
			}

			signal = c.settleC
			if tc.hasSteers {
				if tc.execHold {
					r.ExpectExecJobs()
				}
				if err := c.completeTurn(TurnDone, "", 2); err != nil {
					t.Fatal(err)
				}
				if childMails != 0 || !c.holding || c.holdingShell || c.rec.TurnOpen || c.rec.DurableTurn != nil ||
					c.rec.LastTurn != nil || c.rec.Voided != 2 ||
					len(c.rec.DurableSteers) != 0 || !slices.Equal(c.rec.Reports, []string{"held report", "original mail"}) {
					t.Fatalf("held Turn 1 state mismatch: childMails=%d holding=%v shell=%v rec=%+v", childMails, c.holding, c.holdingShell, c.rec)
				}
				if !isClosed(signal) || c.settled.n != 1 || c.settled.mark != 2 || c.settled.Status != TurnDone || c.settled.Message != "final answer" {
					t.Fatalf("held Turn 1 did not wake Wait with settled result: settled=%+v", c.settled)
				}
				if tc.execHold {
					r.BindExecJobs(nil)
					c.refreshHolding()
					if !c.holding || c.holdingShell {
						t.Fatalf("pending reports did not keep holding after exec release: holding=%v shell=%v", c.holding, c.holdingShell)
					}
				}
			}

			if err := r.durableRecords.Close(); err != nil {
				t.Fatal(err)
			}
			nextText := strings.Join(c.rec.Reports, "\n\n")
			startNext := func() (bool, error) {
				return c.admitDurableTurn(nextText, nil, 3, r.opts.Now().UnixMilli(), false, true, false, false)
			}
			if tc.hasSteers {
				if accepted, err := startNext(); err == nil || accepted {
					t.Fatal("a failed write admitted a new turn")
				}
				if !c.holding || c.rec.TurnOpen || !slices.Equal(c.rec.Reports, []string{"held report", "original mail"}) {
					t.Fatal("failed write discarded holding or pending reports")
				}
			} else {
				if err := c.completeTurn(TurnDone, "", 2); err == nil {
					t.Fatal("settlement reported success despite a closed private store")
				}
				if !c.rec.TurnOpen || c.rec.DurableTurn == nil || c.reply == "" {
					t.Fatal("failed write discarded the open turn")
				}
				select {
				case <-signal:
					t.Fatal("failed write woke result waiters")
				default:
				}
				if childMails != 0 || c.settled.n != 0 {
					t.Fatal("failed write published a turn")
				}
			}

			r.openDurableAgentRecords()
			wantMessage := "final answer"
			wantMark := uint64(2)
			wantSettled := uint64(1)
			if tc.hasSteers {
				sent := make(chan string, 1)
				c.proc = &recordingMCPProcess{Process: &fakeProc{sent: sent}}
				if accepted, err := startNext(); err != nil || !accepted {
					t.Fatalf("the next turn was not admitted: %v", err)
				}
				select {
				case got := <-sent:
					if got != "held report\n\noriginal mail" {
						t.Errorf("the next turn received %q", got)
					}
				default:
					t.Fatal("the next turn did not receive the pending input")
				}
				if c.holding || c.holdingShell || !c.rec.TurnOpen || len(c.rec.Reports) != 0 {
					t.Fatalf("admitted Turn 2 did not clear holding/reports: holding=%v rec=%+v", c.holding, c.rec)
				}
				signal = c.settleC
				c.reply = "turn 2 final"
				wantMessage = "turn 2 final"
				wantMark = 3
				wantSettled = 2
				if err := c.completeTurn(TurnDone, "", 3); err != nil {
					t.Fatal(err)
				}
			} else if err := c.completeTurn(TurnDone, "", 2); err != nil {
				t.Fatal(err)
			}
			if childMails != 1 || c.settled.n != wantSettled || c.settled.mark != wantMark ||
				c.settled.Status != TurnDone || c.settled.Message != wantMessage {
				t.Fatalf("settled %d times (mark %d, want %d; msg %q, want %q) and mailed %d times",
					c.settled.n, c.settled.mark, wantMark, c.settled.Message, wantMessage, childMails)
			}
			if lastMail.recipient != "parent" || lastMail.env.From != "" ||
				lastMail.env.ReplyTo != wsmailbox.ReplyIDPrefix+rec.ReplyID ||
				lastMail.env.Content != wantMessage || lastMail.hold != nil {
				t.Fatalf("unexpected child mail envelope: %+v", lastMail)
			}
			if c.holding || c.holdingShell {
				t.Fatalf("completed turn left holding set: holding=%v shell=%v", c.holding, c.holdingShell)
			}
			if !isClosed(signal) {
				t.Fatal("committed result did not wake waiters")
			}
			projected, err := readRecord(sessionDir)
			if err != nil || projected.TurnOpen || projected.DurableTurn != nil ||
				projected.LastTurn == nil || projected.LastTurn.Mark != wantMark || projected.LastTurn.Result.Status != TurnDone {
				t.Fatalf("incorrect history projection after settlement: %+v, %v", projected, err)
			}
		})
	}
}

func TestDurableExecHoldClearsWithoutFallbackMail(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	const backend = "fixture"
	var childMails int
	r := NewRunner(Options{
		Dir: dir,
		Backends: map[string]BackendRegistration{
			backend: {ProcessKind: ProcessDurable},
		},
		ChildMail: func(string, wsmailbox.Envelope, *CollectionMailHold) error {
			childMails++
			return nil
		},
	})
	r.openDurableAgentRecords()
	t.Cleanup(r.Close)
	rec := Record{
		ReplyID: "execheld", Backend: backend, Profile: AgentWorkerProfile(backend), Root: dir, WSKey: "fixture-key",
		Parent: &ParentRef{Kind: ParentLead, ReplyID: "parent"}, TurnMark: 1,
		TurnOpen: true, TurnStartedAt: r.opts.Now().UnixMilli(), DurableTurn: &durableTurnInput{ID: "turn1", Text: "work"},
	}
	sessionDir := wsdashboard.SessionDir(dir, rec.ReplyID)
	if err := os.MkdirAll(sessionDir, 0o700); err != nil {
		t.Fatal(err)
	}
	c := &conv{r: r, rec: rec, dir: sessionDir, reply: "held by exec", settleC: make(chan struct{})}
	c.live = newLiveWriter(sessionDir, rec.WSKey, backend, r.opts.Now, r.opts.Log)
	if err := r.persistAgentRecord(c.dir, rec); err != nil {
		t.Fatal(err)
	}
	r.ExpectExecJobs()
	signal := c.settleC
	if err := c.completeTurn(TurnDone, "", 1); err != nil {
		t.Fatal(err)
	}
	if !isClosed(signal) || c.settled.Status != TurnDone || c.settled.Message != "held by exec" {
		t.Fatalf("exec-held turn did not settle Wait result: %+v", c.settled)
	}
	if childMails != 0 || !c.holding || !c.holdingShell {
		t.Fatalf("exec-held turn state = childMails:%d holding:%v shell:%v, want 0/true/true", childMails, c.holding, c.holdingShell)
	}
	if rec := c.record(); rec.TurnOpen || rec.LastTurn != nil || rec.Voided != 1 {
		t.Fatalf("exec-held settlement record = %+v", rec)
	}
	r.BindExecJobs(nil)
	c.refreshHolding()
	if c.holding || c.holdingShell || childMails != 0 {
		t.Fatalf("releasing exec hold kept holding or synthesized fallback mail: holding=%v shell=%v mails=%d", c.holding, c.holdingShell, childMails)
	}
}

func durableTurnHarness(t *testing.T, beforeWrite func(Record) error) (*harness, *reports, <-chan durableTurnInput) {
	t.Helper()
	h := newHarness(t, map[string]string{"chat": `{"backend":"claude","ws_tools":["tickets.query"]}`})
	h.runner.Close()
	submitted := make(chan durableTurnInput, 16)
	reg := h.config.Backends[suiteBackend]
	reg.Backend = durableStartFixture{fakeBackend: h.backend, submitted: submitted}
	reg.ProcessKind = ProcessDurable
	h.config.Backends[suiteBackend] = reg
	h.endpoint = "http://127.0.0.1:1"
	got := &reports{h: h}
	h.config.ChildMail = got.add
	h.config.beforeDurableWrite = beforeWrite
	h.start()
	return h, got, submitted
}

func nextDurableInput(t *testing.T, submitted <-chan durableTurnInput) durableTurnInput {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case input := <-submitted:
		return input
	case <-timer.C:
		t.Fatal("no typed input reached the process")
		return durableTurnInput{}
	}
}

func TestDurableRunnerResumesOriginalTurnAfterExecBinding(t *testing.T) {
	t.Parallel()
	h, got, submitted := durableTurnHarness(t, nil)
	idle := h.create("chat")
	child := h.spawn("first input", leadParent)
	input := nextDurableInput(t, submitted)
	firstSpec := h.backend.waitProcStart(t, 0)
	old := h.runner.conv(child.ID).record()
	if old.DurableTurn == nil || *old.DurableTurn != input || input.ID == "" || !strings.Contains(input.Text, "first input") ||
		firstSpec.SessionID == "" || old.SessionID != firstSpec.SessionID || !old.TurnOpen || len(old.Queued) != 0 {
		t.Fatal("process received input without a matching admission and backend identity")
	}
	h.runner.Close()
	if len(got.list()) != 0 {
		t.Fatal("replacement settled the unfinished turn")
	}

	h.runner = NewRunner(h.config)
	t.Cleanup(h.runner.Close)
	h.runner.SetEndpoint(h.endpoint)
	h.runner.ExpectExecJobs()
	h.runner.Start(nil)
	c := h.runner.conv(child.ID)
	if c == nil || h.backend.startCount() != 1 {
		t.Fatal("active turn was not retained behind the exec binding fence")
	}
	h.runner.BindExecJobs(nil)
	if recovered := nextDurableInput(t, submitted); recovered != input {
		t.Fatalf("resumed input changed: got %+v, want %+v", recovered, input)
	}
	spec := h.backend.waitProcStart(t, 1)
	rec := c.record()
	if spec.SessionID != old.SessionID || rec.TurnMark != old.TurnMark || rec.TurnStartedAt != old.TurnStartedAt {
		t.Fatal("replacement started a different session or turn boundary")
	}
	hello, _, ok := h.runner.ResolveMCPToken(spec.MCPSession.Token)
	if !ok || hello.Conversation != child.ID {
		t.Fatal("resumed process has no restored MCP authority")
	}

	c.do(func() { c.handle(Event{TurnEnd: true, TurnID: "earlier"}) })
	if rec := c.record(); rec.DurableTurn == nil || rec.DurableTurn.ID != input.ID || len(got.list()) != 0 {
		t.Fatal("a stale end event settled the active turn")
	}
	p := h.backend.proc(1)
	p.events <- Event{TurnID: input.ID, Live: &wslive.Event{Kind: wslive.KindReply, Text: "final result", Final: true}}
	p.events <- Event{TurnID: input.ID, TurnEnd: true}
	wstestutil.Wait(t, "the recovered turn is mailed", func() (bool, string) {
		return len(got.list()) == 1, fmt.Sprintf("got %d child mails", len(got.list()))
	})
	c.do(func() { c.handle(Event{TurnID: input.ID, TurnEnd: true}) })
	rec = c.record()
	if rec.DurableTurn != nil || rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Mark != old.TurnMark || rec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("original turn's completion did not reconcile durable status: %+v", rec)
	}
	if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" ||
		rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+child.ID || rep.env.Content != "final result" || rep.hold != nil {
		t.Fatalf("unexpected child mail after recovery: %+v", rep)
	}
	waitCtx, cancelWait := wstestutil.WaitContext(t)
	defer cancelWait()
	if waitRes, err := h.runner.Wait(waitCtx, child.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil ||
		waitRes.Status != TurnDone || waitRes.Message != "final result" {
		t.Fatalf("Wait = %+v, %v", waitRes, err)
	}
	h.runner.conv(idle.ID).do(func() {})
	if h.backend.startCount() != 2 || len(got.list()) != 1 {
		t.Fatal("replacement woke the idle session or sent an extra report")
	}
	if _, err := h.runner.Send(idle.ID, "wake"); err != nil {
		t.Fatal(err)
	}
	if wake := nextDurableInput(t, submitted); wake.ID == input.ID || !strings.Contains(wake.Text, "wake") {
		t.Fatal("an idle session did not accept a new turn on wake")
	}
}

func TestDurableRunnerRecoversInboxClaimsAcrossCommit(t *testing.T) {
	t.Parallel()
	for _, committed := range []bool{false, true} {
		name := "before commit"
		if committed {
			name = "after commit"
		}
		t.Run(name, func(t *testing.T) {
			h, _, submitted := durableTurnHarness(t, nil)
			st := h.create("chat")
			c := h.runner.conv(st.ID)
			_, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Parts: []string{"once only"}}, h.config.Now())
			if err != nil {
				t.Fatal(err)
			}
			held, err := wsinbox.Held(c.inbox)
			if err != nil || len(held) != 1 {
				t.Fatalf("stage inbox fixture: %v, %d messages", err, len(held))
			}
			claims, err := wsinbox.ClaimInputs(c.inbox, held)
			if err != nil || len(claims) != 1 {
				t.Fatalf("claim inbox fixture: %v, %d messages", err, len(claims))
			}
			if committed {
				c.do(func() {
					err = c.commitDurableRecord(func(rec *Record) {
						rec.Queued = []QueuedInput{{Text: claims[0].Entry.Text()}}
						rec.DurableInboxClaims = []string{claims[0].Name}
					}, nil)
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			h.runner.Close()
			h.start()
			input := nextDurableInput(t, submitted)
			if strings.Count(input.Text, "once only") != 1 {
				t.Fatalf("claimed input was lost or duplicated: %q", input.Text)
			}
			drained, err := wsinbox.Drained(c.inbox)
			if err != nil || len(drained) != 1 || drained[0].Name != claims[0].Name {
				t.Fatal("the recovered claim did not reach drained history once")
			}
		})
	}
}

func TestDurableRunnerRetriesWithSameIdentity(t *testing.T) {
	t.Parallel()
	for _, failure := range []string{"submit", "process exit", "settlement", "repeated submit"} {
		t.Run(failure, func(t *testing.T) {
			var refused atomic.Bool
			h, got, submitted := durableTurnHarness(t, func(rec Record) error {
				if failure == "settlement" && rec.DurableTurn == nil && !rec.TurnOpen && rec.LastTurn != nil &&
					refused.CompareAndSwap(false, true) {
					return errors.New("the test refused the terminal record write")
				}
				return nil
			})
			switch failure {
			case "submit":
				h.backend.setFailSends(1)
			case "repeated submit":
				h.backend.setFailSends(2)
			}
			child := h.spawn("first input", leadParent)
			c := h.runner.conv(child.ID)
			input := nextDurableInput(t, submitted)
			first := h.backend.waitProc(t, 0)
			spec := h.backend.start(0)
			original := c.record()
			if original.DurableTurn == nil || *original.DurableTurn != input || original.SessionID != spec.SessionID {
				t.Fatal("the first attempt did not have a committed identity")
			}

			settle := func(p *fakeProc) {
				p.events <- Event{TurnID: input.ID, Live: &wslive.Event{Kind: wslive.KindReply, Text: "final result", Final: true}}
				p.events <- Event{TurnID: input.ID, TurnEnd: true}
			}
			if failure == "process exit" {
				first.exit()
			} else if failure == "settlement" {
				settle(first)
			}
			if retry := nextDurableInput(t, submitted); retry != input {
				t.Fatalf("retry changed the admitted input: %+v, want %+v", retry, input)
			}
			rec := c.record()
			if rec.DurableTurn == nil || *rec.DurableTurn != input || rec.SessionID != spec.SessionID ||
				rec.TurnMark != original.TurnMark || rec.TurnStartedAt != original.TurnStartedAt || len(got.list()) != 0 {
				t.Fatal("a retry changed the turn boundary or reported prematurely")
			}

			retrying := first
			if failure == "settlement" {
				if !refused.Load() || h.backend.startCount() != 1 {
					t.Fatal("retry did not follow a failed settlement on the existing process")
				}
			} else {
				retrying = h.backend.waitProc(t, 1)
				if h.backend.start(1).SessionID != spec.SessionID {
					t.Fatal("retried process started a new session")
				}
			}
			if failure == "repeated submit" {
				wstestutil.Wait(t, "the second refused process stops", func() (bool, string) {
					return retrying.isClosed(), "process still running"
				})
				var retried string
				var hasProc bool
				c.do(func() {
					retried = c.durableRetried
					hasProc = c.proc != nil
				})
				if retried != input.ID || hasProc {
					t.Fatalf("loop state after retry exhaustion: retried=%q hasProc=%v", retried, hasProc)
				}
				select {
				case extra := <-submitted:
					t.Fatalf("retry bound allowed another automatic submission: %+v", extra)
				default:
				}
				if h.backend.startCount() != 2 {
					t.Fatalf("retry bound started %d processes, want 2", h.backend.startCount())
				}
				if rec := c.record(); rec.DurableTurn == nil || *rec.DurableTurn != input || len(got.list()) != 0 {
					t.Fatal("exhausted retry discarded or settled the active input")
				}
				return
			}
			settle(retrying)
			wstestutil.Wait(t, "the retry settles once", func() (bool, string) {
				return len(got.list()) == 1, fmt.Sprintf("got %d child mails", len(got.list()))
			})
			rec = c.record()
			if rec.DurableTurn != nil || rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Mark != original.TurnMark || rec.LastTurn.Result.Status != TurnDone {
				t.Fatalf("the retry lost its stable settlement identity: %+v", rec)
			}
			if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" ||
				rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+child.ID || rep.env.Content != "final result" || rep.hold != nil {
				t.Fatalf("the retry sent unexpected child mail: %+v", rep)
			}
			waitCtx, cancelWait := wstestutil.WaitContext(t)
			defer cancelWait()
			if waitRes, err := h.runner.Wait(waitCtx, child.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil ||
				waitRes.Status != TurnDone || waitRes.Message != "final result" {
				t.Fatalf("Wait = %+v, %v", waitRes, err)
			}
		})
	}
}

func TestClosedDurableRecordPointLookup(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	opts := h.opts
	reg := opts.Backends[BackendClaude]
	reg.ProcessKind = ProcessDurable
	opts.Backends[BackendClaude] = reg
	r := NewRunner(opts)
	store, err := wsmeta.Open(t.TempDir(), wsmeta.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	r.durableRecords = store
	rec := Record{ReplyID: "closedworker", WSKey: "fixture-key", Root: h.root, Backend: BackendClaude, ClosedAt: "2026-12-09T00:00:00Z"}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutDurableAgentRecord(context.Background(), wsmeta.DurableAgentRecord{ReplyID: rec.ReplyID, Backend: rec.Backend, JSON: raw}); err != nil {
		t.Fatal(err)
	}
	got, ok := r.readClosedRecordFromStore(rec.ReplyID, closedSummary{state: State{Backend: BackendClaude}})
	if !ok || got.ReplyID != rec.ReplyID || got.ClosedAt != rec.ClosedAt {
		t.Fatalf("%+v %v", got, ok)
	}
}

func TestDurableRecordStartupErrorIsPreserved(t *testing.T) {
	h := newLeadHarness(t)
	opts := h.opts
	reg := opts.Backends[BackendClaude]
	reg.ProcessKind = ProcessDurable
	opts.Backends[BackendClaude] = reg
	// A regular file cannot serve as the database directory on any platform.
	opts.Dir = filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(opts.Dir, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(opts)
	r.openDurableAgentRecords()
	if r.durableRecordsErr == nil {
		t.Fatal("expected startup failure")
	}
	err := r.persistAgentRecord("", Record{ReplyID: "fixture", Backend: BackendClaude})
	if !errors.Is(err, r.durableRecordsErr) {
		t.Fatalf("lost startup cause: %v", err)
	}
}

func TestDurableCutSettlementSuppressesInterimMailAndRecovers(t *testing.T) {
	t.Parallel()
	h, got, submitted := durableTurnHarness(t, nil)
	child := h.spawn("cut work", leadParent)
	input := nextDurableInput(t, submitted)
	p0 := h.backend.waitProc(t, 0)
	c := h.runner.conv(child.ID)
	var cutErr error
	var holdingBeforeClose bool
	var signal chan struct{}
	c.do(func() {
		signal = c.settleC
		c.reply = "interim before cut"
		c.compactCutResume = true
		c.compactPending = &compactRequest{resume: true, hint: "cut checkpoint"}
		// Model endTurn clearing c.turn and emitting KindTurnEnd before completeTurn.
		c.setStatus(func() { c.turn = false })
		c.apply(wslive.Event{Kind: wslive.KindTurnEnd, Reason: wslive.TurnAborted})
		cutErr = c.completeTurn(TurnDone, "", c.turnMark)
		holdingBeforeClose = c.holding
	})
	if cutErr != nil {
		t.Fatalf("cut completeTurn: %v", cutErr)
	}
	wstestutil.WaitSignal(t, "cut interim turn settled", signal)
	c.doT(t, func(failf func(string, ...any)) {
		if c.settled.mark != 1 || c.settled.Status != TurnDone || c.settled.Message != "interim before cut" {
			failf("cut interim settlement = %+v", c.settled)
		}
	})
	if !holdingBeforeClose || len(got.list()) != 0 {
		t.Fatalf("cut settlement did not suppress interim mail: holding=%v mails=%+v", holdingBeforeClose, got.list())
	}
	rec := c.record()
	if rec.TurnOpen || rec.DurableTurn != nil || rec.LastTurn != nil || rec.Voided != 1 ||
		rec.PendingCompaction == nil || rec.PendingCompaction.Stage != compactStageQueued || !rec.PendingCompaction.Resume || rec.PendingCompaction.Hint != "cut checkpoint" {
		t.Fatalf("cut settlement record = %+v", rec)
	}

	c.do(func() {
		c.compactResume = true
		c.compactNote = "handoff summary"
		c.recordDurableCutCheckpoint()
	})
	h.runner.Close()
	p0.exit()
	h.start()

	cont := nextDurableInput(t, submitted)
	if cont.ID == input.ID || !strings.Contains(cont.Text, "handoff summary") {
		t.Fatalf("recovered continuation input = %+v", cont)
	}
	p1 := h.backend.waitProc(t, 1)
	c2 := h.runner.conv(child.ID)
	if c2 == nil {
		t.Fatal("restarted runner lost cut child")
	}
	if rec := c2.record(); rec.PendingCompaction != nil || !rec.TurnOpen || rec.DurableTurn == nil || len(got.list()) != 0 {
		t.Fatalf("post-recovery cut state = %+v, mails=%+v", rec, got.list())
	}
	p1.events <- Event{TurnID: cont.ID, Live: &wslive.Event{Kind: wslive.KindReply, Text: "resumed cut final", Final: true}}
	p1.events <- Event{TurnID: cont.ID, TurnEnd: true}
	wstestutil.Wait(t, "cut continuation mails parent", func() (bool, string) {
		return len(got.lead()) == 1, fmt.Sprintf("got %d child mails", len(got.lead()))
	})
	if rep := got.lead()[0]; rep.recipient != leadParent.ReplyID || rep.env.From != "" ||
		rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+child.ID || rep.env.Content != "resumed cut final" || rep.hold != nil {
		t.Fatalf("unexpected cut continuation mail: %+v", rep)
	}
	if rec := c2.record(); rec.TurnOpen || rec.DurableTurn != nil || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("final cut continuation record = %+v", rec)
	}
	waitCtx, cancelWait := wstestutil.WaitContext(t)
	defer cancelWait()
	if waitRes, err := h.runner.Wait(waitCtx, child.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil ||
		waitRes.Status != TurnDone || waitRes.Message != "resumed cut final" {
		t.Fatalf("Wait = %+v, %v", waitRes, err)
	}
}
