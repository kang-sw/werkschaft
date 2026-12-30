package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The pool owns no runner state. Its gate makes the handler/summary boundary
// observable without an inference clock or a production test hook.
type executeHandoffPool struct {
	called   chan wsagent.EphemeralRequest
	release  chan struct{}
	canceled chan struct{}
	once     sync.Once
}

func (*executeHandoffPool) SupportsHarness(string) bool { return true }
func (p *executeHandoffPool) Execute(ctx context.Context, req wsagent.EphemeralRequest) (string, error) {
	dl, ok := ctx.Deadline()
	remaining := time.Until(dl)
	if !ok || remaining > 5*time.Minute || remaining < 5*time.Minute/2 || req.Timeout != 0 || req.ResponseStartTimeout != 30*time.Second || req.InferenceTimeout != 2*time.Minute {
		return "", fmt.Errorf("incorrect live handoff budget: start=%v inference=%v wall=%v", req.ResponseStartTimeout, req.InferenceTimeout, remaining)
	}
	p.called <- req
	select {
	case <-ctx.Done():
		p.once.Do(func() { close(p.canceled) })
		return "", ctx.Err()
	case <-p.release:
		return `{"current_work":"authored executor handoff","next_step":"continue"}`, nil
	}
}

func newPooledExecute(t *testing.T) (*executeRecovery, *executeWorker, *executeHandoffPool) {
	t.Helper()
	f := newExecuteRecovery(t)
	pool := &executeHandoffPool{called: make(chan wsagent.EphemeralRequest, 8), release: make(chan struct{}), canceled: make(chan struct{})}
	f.host.SetCompactionSummary(wsagent.CompactionSummaryWiring{Pool: pool, Stage: wsagent.SupervisorStage{Role: wsagent.CompactionSummaryRole, Size: "medium", SystemPrompt: "Summarize historical data.", Schema: json.RawMessage(`{"type":"object"}`)}})
	setGlobalConfigForTest(t, f.server, f.key, wsconfig.ItemCompactionSummaryMode, wsconfig.CompactionSummaryPooled)
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	completeRecoveryCall(t, w, call)
	// Drain the completed first call's stopped timer before testing the next
	// call's timer registration.
	receiveMCPResearch(t, "first call timer", f.clock.registered)
	setPooledExecuteRoute(t, f, "claude.small")
	return f, w, pool
}
func setPooledExecuteRoute(t *testing.T, f *executeRecovery, route string) {
	t.Helper()
	resolver := f.server.sessionResolver(f.key, builtinConfigDefaults())
	if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(fmt.Sprintf(`{"nodes":{"whiteboard-executor":{"*":%q}}}`, route)), wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
}
func pendingPooledExecute(t *testing.T, f *executeRecovery, w *executeWorker, pool *executeHandoffPool) *boardExecution {
	t.Helper()
	receiveMCPResearch(t, "handoff summary entered", pool.called)
	f.boards.mu.Lock()
	p := f.boards.executions[f.key]
	f.boards.mu.Unlock()
	if p == nil {
		t.Fatal("summary lost execution reservation")
	}
	w.request = p.id
	rec := f.bound(t, w)
	if rec.BoardSidecarRequest != p.id || rec.BoardSidecarInterruption == "" || !rec.BoardSidecarJSON || rec.TurnOpen || p.turn.BoardSidecarContext().Err() != nil {
		t.Fatalf("uncheckpointed or canceled handoff: request=%q open=%v interruption=%q", rec.BoardSidecarRequest, rec.TurnOpen, rec.BoardSidecarInterruption)
	}
	if len(f.backend.snapshot()) != 1 || len(w.proc.sent()) != 1 {
		t.Fatal("launched or sent before summary gate")
	}
	return p
}
func continuePooledExecute(t *testing.T, f *executeRecovery, w *executeWorker) {
	t.Helper()
	w.mcpResearchStart = receiveMCPResearch(t, "replacement process", f.backend.started)
	wstestutil.WaitSignal(t, "handoff input delivered", w.proc.inputSent)
	w.Server = f.connect(t, w.id, w.spec.WSMCP.Env, false)
	rec := f.bound(t, w)
	if rec.BoardSidecarRequest != w.request || rec.Tier != "small" || len(w.proc.sent()) != 1 || !strings.Contains(w.proc.sent()[0], "request_id "+w.request+"\n") {
		t.Fatalf("wrong continuation: %+v %q", rec, w.proc.sent())
	}
}
func pooledExecuteMail(t *testing.T, f *executeRecovery, w *executeWorker, want string) {
	t.Helper()
	f.awaitSettlement(t, w)
	// Join all runner deliveries before checking exactly-once mail.
	f.host.Close()
	mail, err := NewLeadMailbox(f.dir).Drain(f.root, f.key, nil)
	if err != nil || len(mail) != 1 || mail[0].Sender != w.id {
		t.Fatalf("mail=%+v err=%v", mail, err)
	}
	var result boardExecuteResult
	start := strings.Index(mail[0].Text, "{")
	if start < 0 || json.Unmarshal([]byte(mail[0].Text[start:]), &result) != nil || result.Status != want || result.RequestID != w.request || result.AgentID != "id:"+w.id {
		t.Fatalf("wrong completion: %q", mail[0].Text)
	}
}

func TestWhiteboardExecutePooledDetachedCompletion(t *testing.T) {
	for _, mode := range []string{"async", "timer", "inline"} {
		t.Run(mode, func(t *testing.T) {
			f, w, pool := newPooledExecute(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			args := executeArgs()
			args["async"] = mode == "async"
			call := f.execute(t, ctx, args)
			p := pendingPooledExecute(t, f, w, pool)
			if mode != "inline" {
				if mode == "timer" {
					f.clock.fire(t, time.Minute)
				}
				got := executeResult(t, call.await(t), false)
				if got.Status != "in_flight" || got.RequestID != w.request || got.AgentID != "id:"+w.id || len(got.Results) != 0 {
					t.Fatal(got)
				}
				cancel() // Handler return disarms request cancellation, including its defer.
				if p.turn.BoardSidecarContext().Err() != nil {
					t.Fatal("handler return canceled detached summary")
				}
				if mode == "async" && len(f.clock.registered) != 0 {
					t.Fatal("async call started inline timer")
				}
			} else {
				timer := receiveMCPResearch(t, "sync timer starts during summary", f.clock.registered)
				if timer.duration != time.Minute {
					t.Fatal(timer.duration)
				}
			}
			close(pool.release)
			continuePooledExecute(t, f, w)
			if !strings.Contains(w.proc.sent()[0], "authored executor handoff") {
				t.Fatal("pooled prose missing from restore")
			}
			w.readBoard(t)
			w.proc.reply(`{"plan":"noop"}`)
			if mode == "inline" {
				if got := executeResult(t, call.await(t), false); got.Status != "noop" || got.RequestID != w.request {
					t.Fatal(got)
				}
				f.awaitSettlement(t, w)
				f.host.Close()
				f.mail(t, w, "")
			} else {
				pooledExecuteMail(t, f, w, "noop")
			}
		})
	}
}

func TestWhiteboardExecutePooledInterruptedReplay(t *testing.T) {
	f, w, pool := newPooledExecute(t)
	args := executeArgs()
	args["async"] = true
	call := f.execute(t, context.Background(), args)
	pendingPooledExecute(t, f, w, pool)
	if got := executeResult(t, call.await(t), false); got.Status != "in_flight" {
		t.Fatal(got)
	}
	// Read the acknowledged request from SQLite, then replay that real record
	// through runner startup while inference has never been released.
	saved := f.row(t, w.id)
	if saved.BoardSidecarRequest != w.request || saved.BoardSidecarInterruption == "" {
		t.Fatal("acknowledged request not durable")
	}
	f.host.Close()
	wstestutil.WaitSignal(t, "shutdown canceled held inference", pool.canceled)
	// A graceful close can settle in memory. Restore the exact acknowledged
	// SQLite snapshot to model a daemon crash before that settlement commit.
	// Discard shutdown mail so the assertion below can only observe replay.
	f.mail(t, w, "failed")
	raw, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.PutRecord(context.Background(), w.id, "", raw); err != nil {
		t.Fatal(err)
	}
	f.closeStores()
	f.start(t, false)
	f.awaitSettlement(t, w)
	f.mail(t, w, "failed")
	f.restart(t)
	f.mail(t, w, "")
	if len(f.backend.snapshot()) != 1 {
		t.Fatal("restart launched an unacknowledged intent")
	}
}

func TestWhiteboardExecutePooledReplaceDuringSummary(t *testing.T) {
	f, w, pool := newPooledExecute(t)
	clock := installReplaceClock(f.executeFixture)
	pred := f.execute(t, context.Background(), executeArgs())
	pendingPooledExecute(t, f, w, pool)
	receiveMCPResearch(t, "predecessor inline timer", f.clock.registered)
	setPooledExecuteRoute(t, f, "claude.medium")
	succ := f.execute(t, context.Background(), replaceArgs(false))
	force, budget := clock.nextPair(t)
	wstestutil.WaitSignal(t, "replacement cancels predecessor inference", pool.canceled)
	if got := executeResult(t, pred.await(t), false); got.Status != "failed" || got.RequestID != w.request || !strings.Contains(got.Error, "interrupted") {
		t.Fatal(got)
	}
	next := f.worker(t, succ)
	if next.key == w.key || len(f.backend.snapshot()) != 2 {
		t.Fatal("replacement did not create exactly one new executor")
	}
	completeRecoveryCall(t, next, succ)
	waitReplaceTimerStopped(t, force, budget)
	f.awaitSettlement(t, next)
	f.host.Close()
	f.mail(t, w, "")
}

func TestWhiteboardExecutePooledAbortAndReuse(t *testing.T) {
	for _, mode := range []string{"caller", "interrupt", "close", "quit"} {
		t.Run(mode, func(t *testing.T) {
			f, w, pool := newPooledExecute(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			call := f.execute(t, ctx, executeArgs())
			p := pendingPooledExecute(t, f, w, pool)
			receiveMCPResearch(t, "sync waiter armed", f.clock.registered)
			switch mode {
			case "caller":
				cancel()
			case "interrupt":
				p.turn.InterruptBoardSidecar(false)
			case "close":
				if _, err := f.host.CloseConversation(w.id); err != nil {
					t.Fatal(err)
				}
			case "quit":
				f.host.Close()
			}
			got := executeResult(t, call.await(t), mode == "caller")
			if got.Status != "failed" || got.RequestID != w.request {
				t.Fatal(got)
			}
			wstestutil.WaitSignal(t, "summary aborted", pool.canceled)
			f.awaitSettlement(t, w)
			if len(f.backend.snapshot()) != 1 || len(w.proc.sent()) != 1 {
				t.Fatal("abort submitted replacement work")
			}
			if mode == "caller" || mode == "interrupt" {
				// Taking the ordinary route again proves cmpActive and both reservations
				// were cleared; a handler response alone cannot establish that.
				setPooledExecuteRoute(t, f, "claude.medium")
				next := f.execute(t, context.Background(), executeArgs())
				w.next(t)
				completeRecoveryCall(t, w, next)
			}
			f.host.Close()
			f.mail(t, w, "")
		})
	}
}

func TestWhiteboardExecutePooledLateFailure(t *testing.T) {
	for _, async := range []bool{false, true} {
		t.Run(fmt.Sprintf("async=%v", async), func(t *testing.T) {
			f, w, pool := newPooledExecute(t)
			args := executeArgs()
			args["async"] = async
			call := f.execute(t, context.Background(), args)
			pendingPooledExecute(t, f, w, pool)
			if async {
				if got := executeResult(t, call.await(t), false); got.Status != "in_flight" {
					t.Fatal(got)
				}
			}
			// Change the actual parent binding while the summary is held.
			if err := f.host.BindBoardSidecar(f.key, w.key, ""); err != nil {
				t.Fatal(err)
			}
			close(pool.release)
			if !async {
				if got := executeResult(t, call.await(t), false); got.Status != "failed" || got.Error == "" || got.RequestID != w.request {
					t.Fatal(got)
				}
			}
			f.awaitSettlement(t, w)
			if len(f.backend.snapshot()) != 1 {
				t.Fatal("late refusal launched a replacement")
			}
			if err := f.host.BindBoardSidecarPrompt(f.key, "", w.key, f.server.boardSidecarPromptBase); err != nil {
				t.Fatal(err)
			}
			setPooledExecuteRoute(t, f, "claude.medium")
			failedRequest := w.request
			next := f.execute(t, context.Background(), executeArgs())
			w.next(t)
			completeRecoveryCall(t, w, next)
			if async {
				w.request = failedRequest
				pooledExecuteMail(t, f, w, "failed")
			} else {
				f.host.Close()
				f.mail(t, w, "")
			}
		})
	}
}
