package wsagent

import (
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type capturedChildMail struct {
	recipient string
	env       wsmailbox.Envelope
	hold      *CollectionMailHold
}

type childMailRecorder struct {
	mu  sync.Mutex
	got []capturedChildMail
}

func (m *childMailRecorder) add(recipient string, env wsmailbox.Envelope, hold *CollectionMailHold) error {
	m.mu.Lock()
	m.got = append(m.got, capturedChildMail{recipient: recipient, env: env, hold: hold})
	m.mu.Unlock()
	return nil
}

func (m *childMailRecorder) list() []capturedChildMail {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]capturedChildMail(nil), m.got...)
}

func ownedTestRender(_ AgentCaller, ref AgentPlaybookRef, resolve func(string) (string, error)) (AgentPlaybook, error) {
	_, err := resolve("small")
	return AgentPlaybook{Role: "leaf", Bind: func(string) string {
		return PlaybookBoardExplorerMarker + "\n" + PlaybookNoDelegatesMarker + "\n" + PlaybookNoMailboxMarker + "\nExplore."
	}}, err
}

func spawnOwnedTest(t *testing.T, h *harness, owned *OwnedTurn) string {
	t.Helper()
	res, err := h.runner.AgentSpawnPlaybook(h.leadCaller(), AgentPlaybookSpawnRequest{
		Playbook: "probe", Prompt: "explore", Authority: "read-only", Owned: owned,
	}, ownedTestRender)
	if err != nil {
		t.Fatal(err)
	}
	return agentID(res.Address)
}

func ownedResult(t *testing.T, owned *OwnedTurn) TurnResult {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case res := <-owned.Done():
		return res
	case <-timer.C:
		t.Fatal("owned turn did not settle")
		return TurnResult{}
	}
}

func TestOwnedTurnDeliveryAndClose(t *testing.T) {
	for _, mode := range []string{"inline", "detach", "async", "failed-start", "failed-turn", "process-loss", "cancel", "cancel-async"} {
		t.Run(mode, func(t *testing.T) {
			mail := &childMailRecorder{}
			h, _ := agentHarness(t, func(o *Options) {
				o.Keys = webResearchKeys{o.Keys.(*fakeKeys)}
				o.ChildMail = mail.add
			})
			if mode == "failed-start" {
				h.backend.mu.Lock()
				h.backend.startErr = errors.New("fixture start failure")
				h.backend.mu.Unlock()
			}
			owned := NewOwnedTurn(mode == "async" || mode == "cancel-async")
			id := spawnOwnedTest(t, h, owned)
			var p *fakeProc
			if mode != "failed-start" {
				p = h.backend.waitProc(t, 0)
				p.nextSent(t)
			}
			switch mode {
			case "detach":
				if !owned.Detach() {
					t.Fatal("detach before settle lost ownership")
				}
				p.reply("board summary")
			case "cancel", "cancel-async":
				owned.Cancel()
			case "failed-start":
			case "failed-turn":
				p.events <- Event{TurnEnd: true, TurnError: "fixture turn failure"}
			case "process-loss":
				p.exit()
			default:
				p.reply("board summary")
			}
			inline := mode == "inline" || mode == "failed-start" || mode == "failed-turn" || mode == "process-loss"
			if inline {
				res := ownedResult(t, owned)
				if res.ID != id {
					t.Fatalf("owned result id = %q", res.ID)
				}
				if mode == "inline" {
					if res.Status != TurnDone || res.Message != "board summary" {
						t.Fatalf("result = %+v", res)
					}
					// Settlement has won; detaching must leave the result inline.
					if owned.Detach() {
						t.Fatal("detach after settle took inline result")
					}
				} else if res.Status != TurnFailed || res.Error == "" {
					t.Fatalf("failure = %+v", res)
				}
			}
			eventually(t, "owned child closes", func() bool { return h.state(id).Status == StatusClosed })
			h.runner.Close() // Join close/report work before negative delivery assertions.
			// exit() has already terminated the process without the fake Close flag.
			if p != nil && mode != "process-loss" && !p.isClosed() {
				t.Fatal("child process was not stopped")
			}
			want := 0
			if mode == "detach" || mode == "async" {
				want = 1
			}
			got := mail.list()
			if len(got) != want {
				t.Fatalf("child mail = %+v, want %d", got, want)
			}
			if want == 1 && (got[0].recipient != leadParent.ReplyID || got[0].env.From != "" || got[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+id || got[0].env.Content != "board summary") {
				t.Fatalf("child mail = %+v", got[0])
			}
			rec := h.record(id)
			if !rec.CloseAfterReport {
				t.Fatalf("record = %+v", rec)
			}
			if mode != "cancel" && mode != "cancel-async" {
				wantStatus := TurnDone
				if mode == "failed-start" || mode == "failed-turn" || mode == "process-loss" {
					wantStatus = TurnFailed
				}
				if rec.LastTurn == nil || rec.LastTurn.Result.Status != wantStatus {
					t.Fatalf("record LastTurn = %+v, want status %q", rec.LastTurn, wantStatus)
				}
			}
			if !inline {
				select {
				case res := <-owned.Done():
					t.Fatalf("non-inline result = %+v", res)
				default:
				}
			}
		})
	}
}

func TestOwnedTurnSettleDetachBarriers(t *testing.T) {
	for _, settleFirst := range []bool{true, false} {
		name := "detach-first"
		if settleFirst {
			name = "settle-first"
		}
		t.Run(name, func(t *testing.T) {
			owned := NewOwnedTurn(false)
			settleGate, detachGate := make(chan struct{}), make(chan struct{})
			settled, detached := make(chan struct{}), make(chan struct{})
			var releaseSettle, releaseDetach sync.Once
			unblockSettle := func() { releaseSettle.Do(func() { close(settleGate) }) }
			unblockDetach := func() { releaseDetach.Do(func() { close(detachGate) }) }
			t.Cleanup(func() {
				unblockSettle()
				unblockDetach()
				wstestutil.WaitSignal(t, "settle goroutine joined", settled)
				wstestutil.WaitSignal(t, "detach goroutine joined", detached)
			})
			var claim int32
			var detach bool
			go func() { <-settleGate; claim = owned.claim(TurnResult{Message: "answer"}); close(settled) }()
			go func() { <-detachGate; detach = owned.Detach(); close(detached) }()
			if settleFirst {
				unblockSettle()
				wstestutil.WaitSignal(t, "settlement wins", settled)
				unblockDetach()
				wstestutil.WaitSignal(t, "detach loses", detached)
			} else {
				unblockDetach()
				wstestutil.WaitSignal(t, "detach wins", detached)
				unblockSettle()
				wstestutil.WaitSignal(t, "settlement follows", settled)
			}
			deliveries := 0
			select {
			case res := <-owned.Done():
				deliveries++
				if res.Message != "answer" {
					t.Fatal(res)
				}
			default:
			}
			if claim == ownedAsync {
				deliveries++
			}
			if deliveries != 1 || detach == settleFirst || settleFirst && claim != ownedInline {
				t.Fatalf("claim=%d detach=%v deliveries=%d", claim, detach, deliveries)
			}
		})
	}
}

func TestOwnedTurnCancelBeforeBind(t *testing.T) {
	owned := NewOwnedTurn(false)
	owned.Cancel()
	called := false
	owned.bind(func() { called = true })
	if !called || owned.claim(TurnResult{}) != ownedCancelled {
		t.Fatal("cancel before binding was lost")
	}
}

func TestOwnedTurnAsyncClosesAfterReportReturns(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	mail := &childMailRecorder{}
	h, _ := agentHarness(t, func(o *Options) {
		o.Keys = webResearchKeys{o.Keys.(*fakeKeys)}
		o.ChildMail = func(recipient string, env wsmailbox.Envelope, hold *CollectionMailHold) error {
			close(entered)
			<-release
			return mail.add(recipient, env, hold)
		}
	})
	// Always release a blocked callback before the harness cleanup joins it.
	defer close(release)
	id := spawnOwnedTest(t, h, NewOwnedTurn(true))
	p := h.backend.waitProc(t, 0)
	p.nextSent(t)
	p.reply("summary")
	wstestutil.WaitSignal(t, "child mail entered", entered)
	if st := h.state(id); st.Status == StatusClosed || p.isClosed() {
		t.Fatal("child closed before delivery finished")
	}
	// A separate release channel lets the defer remain safe on assertion failure.
	// Complete this fixture by returning; a cleanup checks after release.
	t.Cleanup(func() {
		eventually(t, "child closes after delivery", func() bool { return h.state(id).Status == StatusClosed })
		h.runner.Close()
		if got := mail.list(); len(got) != 1 || got[0].recipient != leadParent.ReplyID || got[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+id || got[0].env.Content != "summary" {
			t.Fatalf("child mail = %+v", got)
		}
	})
}

func TestOwnedTurnDurablePublication(t *testing.T) {
	for _, async := range []bool{false, true} {
		name := "inline"
		if async {
			name = "async"
		}
		t.Run(name, func(t *testing.T) {
			mail := &childMailRecorder{}
			h, _ := agentHarness(t, func(o *Options) {
				o.ChildMail = mail.add
				reg := o.Backends[suiteBackend]
				reg.ProcessKind = ProcessDurable
				o.Backends[suiteBackend] = reg
			})
			// Publish through the real durable record transition without launching a
			// harness: fakeBackend intentionally has no durable process implementation.
			id := h.create("chat").ID
			c := h.runner.conv(id)
			owned := NewOwnedTurn(async)
			owned.bind(c.closeAfterReportLater)
			var err error
			c.do(func() {
				c.owned = owned
				c.update(func(rec *Record) {
					rec.Parent = &leadParent
					rec.CloseAfterReport = true
					rec.TurnOpen = true
					rec.DurableTurn = &durableTurnInput{ID: "owned-durable-turn", Text: "explore"}
				})
				c.reply = "durable summary"
				err = c.completeTurn(TurnDone, "", 1)
			})
			if err != nil {
				t.Fatal(err)
			}
			if !async {
				if got := ownedResult(t, owned); got.Message != "durable summary" {
					t.Fatal(got)
				}
			}
			eventually(t, "durable owned child closes", func() bool { return h.state(id).Status == StatusClosed })
			h.runner.Close()
			want := 0
			if async {
				want = 1
			}
			got := mail.list()
			if len(got) != want {
				t.Fatalf("child mail = %+v, want %d", got, want)
			}
			if want == 1 && (got[0].recipient != leadParent.ReplyID || got[0].env.From != "" || got[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+id || got[0].env.Content != "durable summary") {
				t.Fatalf("child mail = %+v", got[0])
			}
			rec := c.record()
			if rec.TurnOpen || rec.DurableTurn != nil || rec.LastTurn == nil || rec.LastTurn.Mark != 1 || rec.LastTurn.Result.Status != TurnDone {
				t.Fatalf("durable record = %+v", rec)
			}
		})
	}
}

func TestOwnedTurnReloadReportsThenCloses(t *testing.T) {
	for _, reported := range []bool{false, true} {
		name := "interrupted"
		if reported {
			name = "already-reported"
		}
		t.Run(name, func(t *testing.T) {
			mail := &childMailRecorder{}
			h := newHarness(t, map[string]string{"chat": chatProfile})
			h.runner.Close()
			h.config.ChildMail = mail.add
			h.config.ParkIdleChildren = true
			rec := Record{ReplyID: "reloadowned", Root: h.root, WSKey: "reload-key", Backend: suiteBackend, Profile: "chat", Parent: &leadParent,
				CreatedAt: h.config.Now().UTC().Format(time.RFC3339), CloseAfterReport: true, TurnOpen: true}
			if reported {
				rec.TurnOpen = false
				rec.LastTurn = turnStamp(0, TurnDone)
			}
			dir := wsdashboard.SessionDir(h.dir, rec.ReplyID)
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := writeRecord(dir, rec); err != nil {
				t.Fatal(err)
			}
			h.start()
			eventually(t, "reloaded ephemeral child closes", func() bool { return h.state(rec.ReplyID).Status == StatusClosed })
			h.runner.Close()
			want := 1
			if reported {
				want = 0
			}
			got := mail.list()
			if len(got) != want {
				t.Fatalf("child mail = %+v, want %d", got, want)
			}
			if !reported && (got[0].recipient != leadParent.ReplyID || got[0].env.From != "" || got[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+rec.ReplyID || !strings.HasPrefix(got[0].env.Content, "turn "+TurnInterrupted)) {
				t.Fatalf("child mail = %+v", got[0])
			}
		})
	}
}

func TestAgentSpawnBatchDoesNotTakeOwnedTurn(t *testing.T) {
	mail := &childMailRecorder{}
	h, _ := agentHarness(t, func(o *Options) {
		o.Keys = webResearchKeys{o.Keys.(*fakeKeys)}
		o.ChildMail = mail.add
	})
	owned := NewOwnedTurn(false)
	out, err := h.runner.AgentSpawnBatch(h.leadCaller(), AgentBatchRequest{Agents: []AgentBatchItem{{Playbook: &AgentPlaybookSpawnRequest{
		Playbook: "probe", Prompt: "explore", Authority: "read-only", Owned: owned,
	}}}}, ownedTestRender)
	if err != nil || len(out.Results) != 1 || !out.Results[0].OK {
		t.Fatalf("batch = %+v, %v", out, err)
	}
	id := out.Results[0].ID
	p := h.backend.waitProc(t, 0)
	p.nextSent(t)
	p.reply("batch report")
	eventually(t, "ordinary batch mail", func() bool { return len(mail.list()) == 1 })
	if got := mail.list()[0]; got.recipient != leadParent.ReplyID || got.env.From != "" || got.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || got.env.Content != "batch report" {
		t.Fatalf("child mail = %+v", got)
	}
	if rec := h.record(id); rec.CloseAfterReport {
		t.Fatal("batch retained owned turn")
	}
	if c := h.runner.conv(id); c == nil || c.owned != nil {
		t.Fatal("batch bound an owned turn")
	}
	if !owned.Detach() {
		t.Fatal("batch claimed caller's turn")
	}
	if _, err := h.runner.CloseConversation(id); err != nil {
		t.Fatal(err)
	}
}

func TestOwnedTurnCloseAfterReportHoldingSurvivesRestart(t *testing.T) {
	testHoldingWorkerRestart(t, true)
}

func TestOwnedTurnInlineCheckpointRetry(t *testing.T) {
	mail := &childMailRecorder{}
	h, _ := agentHarness(t, func(o *Options) {
		o.Keys = webResearchKeys{o.Keys.(*fakeKeys)}
		o.heartbeat = time.Hour
		o.ChildMail = mail.add
	})
	owned := NewOwnedTurn(false)
	id := spawnOwnedTest(t, h, owned)
	p := h.backend.waitProc(t, 0)
	p.nextSent(t)
	c := h.settledLoop(id)
	allowWrite := rejectChildCheckpoint(c)
	p.reply("inline answer")
	eventually(t, "inline result reserved", func() bool { return owned.state.Load() == ownedInline })
	requireUnsettledChild(t, h, id, true)
	if owned.Detach() {
		t.Fatal("detach stole the inline reservation after a failed checkpoint")
	}
	c.do(c.heartbeat)
	requireUnsettledChild(t, h, id, true)
	if len(owned.Done()) != 0 || len(mail.list()) != 0 || p.isClosed() {
		t.Fatalf("premature delivery: inline=%d mail=%+v closed=%v", len(owned.Done()), mail.list(), p.isClosed())
	}
	allowWrite()
	c.do(c.heartbeat)
	if got := ownedResult(t, owned); got.ID != id || got.Status != TurnDone || got.Message != "inline answer" {
		t.Fatalf("retried inline result = %+v", got)
	}
	eventually(t, "inline child closes after retry", func() bool { return h.state(id).Status == StatusClosed })
	h.runner.Close()
	requireChildStamp(t, h.record(id), 1, TurnDone)
	if len(owned.Done()) != 0 || len(mail.list()) != 0 || !p.isClosed() {
		t.Fatalf("after inline delivery: extra results=%d mail=%+v closed=%v", len(owned.Done()), mail.list(), p.isClosed())
	}
}
