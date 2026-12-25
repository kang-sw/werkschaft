package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func (w *executeWorker) interrupt() {
	w.proc.mu.Lock()
	defer w.proc.mu.Unlock()
	w.proc.events <- wsagent.Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: `{"plan":"done"}`, Final: true}}
	w.proc.events <- wsagent.Event{TurnEnd: true, TurnReason: wslive.TurnAborted}
}

func (f *executeFixture) detach(t *testing.T, call *mcpResearchCall, w *executeWorker, expiry bool) {
	t.Helper()
	if expiry {
		f.clock.fire(t, time.Minute)
	}
	got := executeResult(t, call.await(t), false)
	if got.Status != "in_flight" || got.RequestID != w.request || got.AgentID != "id:"+w.id || len(got.Results) != 0 {
		t.Fatal(got)
	}
	if len(f.clock.registered) > 0 {
		t.Fatal("unexpected extra timer")
	}
}

func (f *executeFixture) mailed(t *testing.T, w *executeWorker) boardExecuteResult {
	t.Helper()
	mail := f.checkDelivery(t, w, 1)
	if len(w.spawn.req.Owned.Done()) != 0 {
		t.Fatal("mail also delivered inline")
	}
	text := mail[0].Text
	var result boardExecuteResult
	start := strings.Index(text, "{")
	if start < 0 || json.Unmarshal([]byte(text[start:]), &result) != nil || result.RequestID != w.request || result.AgentID != w.spawn.res.Address {
		t.Fatalf("unmatched completion: %q", text)
	}
	return result
}

func TestWhiteboardExecuteProjection(t *testing.T) {
	for _, mode := range []string{"inline", "async", "timeout", "append failure"} {
		t.Run(mode, func(t *testing.T) {
			f := newExecuteFixture(t)
			args := executeArgs()
			if mode == "async" || mode == "append failure" {
				args["async"] = true
			}
			call := f.execute(t, context.Background(), args)
			w := f.worker(t, call)
			if mode != "inline" {
				f.detach(t, call, w, mode == "timeout")
			}
			// Intervening input is already drained when this update arrives.
			inbox, err := f.server.sessionInboxDir(f.key)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := wsinbox.Send(inbox, wsinbox.Entry{Parts: []string{"Later input"}}, time.Now()); err != nil {
				t.Fatal(err)
			}
			if _, err := wsinbox.Drain(inbox); err != nil {
				t.Fatal(err)
			}
			parent := wsdashboard.SessionDir(f.dir, wsmailbox.ReplyID(f.key))
			if _, ok := f.server.appendHostedRing(f.key, parent, []wslive.RingEntry{{Kind: wslive.RingUser, Text: "Later input"}}); !ok {
				t.Fatal("write parent input")
			}
			var attempts atomic.Int32
			appendRing := currentLiveSeams().appendRing
			before := setLiveSeams(func(seam *liveSeams) {
				seam.appendRing = func(dir string, entries []wslive.RingEntry) (int, error) {
					for _, e := range entries {
						if e.Kind == wslive.RingWhiteboardEffects {
							attempts.Add(1)
							if mode == "append failure" {
								return 0, errors.New("projection failed")
							}
						}
					}
					return appendRing(dir, entries)
				}
			})
			t.Cleanup(func() { setLiveSeams(func(seam *liveSeams) { *seam = before }) })
			mcpResearchText(t, w.update("plan", executeCommands), false)
			wantCards := 1
			if mode == "append failure" {
				wantCards = 0
			}
			check := func() {
				t.Helper()
				inputSeen := false
				cards := 0
				for _, row := range readLiveRing(t, parent) {
					if row.Kind == wslive.RingUser && row.Text == "Later input" {
						inputSeen = true
					}
					if row.Kind == wslive.RingWhiteboardEffects {
						cards++
						if _, ok := wslive.DecodeWhiteboardEffects(row.RingEntry); !ok || !inputSeen || !strings.Contains(row.Text, `"id":41`) {
							t.Fatalf("card order or contents: %+v", row)
						}
					}
				}
				if !inputSeen || cards != wantCards || attempts.Load() != 1 {
					t.Fatalf("input=%v cards=%d attempts=%d", inputSeen, cards, attempts.Load())
				}
			}
			check() // Commit has returned, process has not yet reported.
			for _, e := range inputEntries(t, &whiteboardFixture{s: f.server, key: f.key, root: f.root}) {
				if len(e.Inputs) != 0 || e.InputsFloor != "" {
					t.Fatalf("guessed input attribution: %+v", e)
				}
			}
			for _, k := range f.server.sessions.listOverrideKeys(f.key) {
				if strings.HasPrefix(k, wsconfig.ItemWorkflowWhiteboardEnabled) {
					t.Fatal("executor enabled lead board manual")
				}
			}
			w.proc.reply(`{"plan":"done"}`)
			var result boardExecuteResult
			if mode == "inline" {
				result = executeResult(t, call.await(t), false)
				f.checkDelivery(t, w, 0)
			} else {
				result = f.mailed(t, w)
			}
			if result.Status != "completed" || !reflect.DeepEqual(result.Results["plan"], boardIntentResult{Status: "completed", IDs: []int{41}, Panels: []string{"p1"}, Entries: []string{"e3"}}) {
				t.Fatalf("commit status or IDs lost: %+v", result)
			}
			if !responseIsError(w.update("plan", executeCommands)) {
				t.Fatal("late retry admitted")
			}
			check()
		})
	}
}

func TestWhiteboardExecuteInterrupted(t *testing.T) {
	for _, mode := range []string{"inline", "async", "timeout", "async failure"} {
		t.Run(mode, func(t *testing.T) {
			f := newExecuteFixture(t)
			args := executeArgs()
			args["async"] = strings.HasPrefix(mode, "async")
			call := f.execute(t, context.Background(), args)
			w := f.worker(t, call)
			if mode != "inline" {
				f.detach(t, call, w, mode == "timeout")
			}
			if mode == "async failure" {
				// The reply is loose prose now: after a board read with no
				// commits and no tool error the clean turn settles noop and
				// preserves the text.
				w.readBoard(t)
				w.proc.reply(`{"plan":"failed: missing context"}`)
				got := f.mailed(t, w)
				if got.Status != "noop" || got.Results["plan"].Status != "noop" || got.Results["plan"].Error != "" ||
					got.Report != `{"plan":"failed: missing context"}` {
					t.Fatal(got)
				}
				return
			}
			mcpResearchText(t, w.update("plan", executeCommands), false)
			var failedMu sync.Mutex
			var failed []string
			stop := f.host.Runner.Watch(func(st wsagent.State) {
				if st.ID != w.id || st.Transition == nil || st.Transition.Kind != "failed" {
					return
				}
				failedMu.Lock()
				failed = append(failed, st.Error)
				failedMu.Unlock()
			})
			t.Cleanup(stop)
			w.interrupt()
			var got boardExecuteResult
			if mode == "inline" {
				got = executeResult(t, call.await(t), false)
			}
			wstestutil.Wait(t, "interrupted executor record settled while resident", func() (bool, string) {
				rec, ok := f.owner.RecordByReplyID(w.id)
				if !ok || rec.LastTurn == nil {
					return false, fmt.Sprintf("exists=%v turn_open=%v last_turn_present=%v", ok, rec.TurnOpen, rec.LastTurn != nil)
				}
				return !rec.TurnOpen && rec.LastTurn.Result.Status == wsagent.TurnInterrupted && rec.ClosedAt == "",
					fmt.Sprintf("turn_open=%v status=%s closed=%q", rec.TurnOpen, rec.LastTurn.Result.Status, rec.ClosedAt)
			})
			if mode == "inline" {
				f.checkDelivery(t, w, 0)
			} else {
				got = f.mailed(t, w)
			}
			failedMu.Lock()
			failedCopy := append([]string(nil), failed...)
			failedMu.Unlock()
			if len(failedCopy) != 1 || failedCopy[0] != "turn aborted" {
				t.Fatalf("failed lifecycle emissions = %q, want one with turn aborted", failedCopy)
			}
			item := got.Results["plan"]
			if got.Status != "partial" || item.Status != "partial" || got.Error != "executor turn interrupted" || item.Error != got.Error ||
				!reflect.DeepEqual(item.IDs, []int{41}) || !reflect.DeepEqual(item.Panels, []string{"p1"}) || !reflect.DeepEqual(item.Entries, []string{"e3"}) {
				t.Fatalf("interruption after confirmed write: %+v", got)
			}
		})
	}
}

func TestWhiteboardExecuteQuotaCleanAbort(t *testing.T) {
	f := newExecuteRecovery(t)
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	reset := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	w.proc.events <- wsagent.Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "quota", ResetsAt: reset}}
	w.proc.events <- wsagent.Event{TurnEnd: true, TurnReason: wslive.TurnAborted}
	got := executeResult(t, call.await(t), false)
	if got.Status != "failed" || got.RequestID != w.request || !strings.Contains(got.Error, "whiteboard executor usage limit reached") ||
		strings.Contains(got.Error, "turn aborted") {
		t.Fatal(got)
	}
	f.awaitSettlement(t, w)
	original := f.bound(t, w)
	if !original.BoardSidecarQuota || original.BoardSidecarResetAt != reset {
		t.Fatalf("quota=%v reset=%d", original.BoardSidecarQuota, original.BoardSidecarResetAt)
	}
}

func TestWhiteboardExecuteFirstUseBusy(t *testing.T) {
	f := newExecuteFixture(t)
	// Both contenders send before any worker has been allowed to finish.
	args := executeArgs()
	args["async"] = true
	a := f.execute(t, context.Background(), args)
	b := f.execute(t, context.Background(), args)
	first, second := a.await(t), b.await(t)
	if responseIsError(first) {
		first, second = second, first
	}
	got := executeResult(t, first, false)
	busy := executeResult(t, second, true)
	w := f.worker(t, a)
	if got.RequestID != w.request || got.Status != "in_flight" || got.AgentID != "id:"+w.id || busy.RequestID == w.request || busy.Status != "failed" || !strings.Contains(busy.Error, "busy") {
		t.Fatalf("results=%+v %+v", got, busy)
	}
	w.readBoard(t)
	w.proc.reply(`{"plan":"noop"}`)
	if got := f.mailed(t, w); got.Status != "noop" {
		t.Fatal(got)
	}
	if len(f.backend.snapshot()) != 1 || len(w.proc.sent()) != 1 || len(f.host.spawned) != 0 {
		t.Fatal("overlap spawned or queued work")
	}
}

func TestWhiteboardExecuteCancelAfterCommit(t *testing.T) {
	f := newExecuteFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	args := executeArgs()
	args["intents"] = map[string]string{"plan": "Add a check and panel.", "other": "Add another check."}
	call := f.execute(t, ctx, args)
	w := f.worker(t, call)
	mcpResearchText(t, w.update("plan", executeCommands), false)
	cancel()
	got := executeResult(t, call.await(t), true)
	item := got.Results["plan"]
	if got.Status != "partial" || got.RequestID != w.request || !strings.Contains(got.Error, "cancel") ||
		got.Results["other"].Status != "failed" || item.Status != "partial" || !reflect.DeepEqual(item.IDs, []int{41}) ||
		!reflect.DeepEqual(item.Panels, []string{"p1"}) || !reflect.DeepEqual(item.Entries, []string{"e3"}) {
		t.Fatalf("lost cancellation evidence: %+v", got)
	}
	if !responseIsError(w.update("other", executeCommands)) {
		t.Fatal("cancelled request still writable")
	}
	wstestutil.WaitSignal(t, "runner interrupts cancelled turn", w.proc.interrupted)
	w.interrupt()
	f.checkDelivery(t, w, 0)
}

// The inbox holds only the inert dispatch notice before the owned prompt is
// delivered: no intent frame, raw body, or request ID can be parsed there.
func assertInertDispatch(t *testing.T, held []wsinbox.Record, prompt string) {
	t.Helper()
	if len(held) != 1 || len(held[0].Entry.Parts) != 1 {
		t.Fatalf("held dispatch = %+v", held)
	}
	notice := held[0].Entry.Parts[0]
	text := held[0].Entry.Text()
	if len(notice) > 80 || !strings.Contains(notice, "dispatch") || strings.Contains(text, prompt) ||
		strings.Contains(text, "request_id ") || strings.Contains(text, "begin_intent ") || strings.Contains(text, "<wb:selection>") {
		t.Fatalf("held dispatch is not an inert notice: %+v", held[0].Entry)
	}
}

func TestWhiteboardExecuteStartupWithdrawal(t *testing.T) {
	for _, mode := range []string{"cancel", "interrupt", "waiter", "steered waiter"} {
		t.Run(mode, func(t *testing.T) {
			f := newExecuteFixture(t)
			gate := make(chan struct{})
			release := sync.OnceFunc(func() { close(gate) })
			defer release()
			f.backend.startGate = gate
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			args := executeArgs()
			args["async"] = !strings.Contains(mode, "waiter")
			call := f.execute(t, ctx, args)
			start := receiveMCPResearch(t, "executor entering start", f.backend.started)
			spawn := receiveMCPResearch(t, "executor dispatch", f.host.spawned)
			w := &executeWorker{mcpResearchStart: start, spawn: spawn, id: strings.TrimPrefix(spawn.res.Address, "id:")}
			inbox := wsinbox.Dir(start.spec.Dir)
			held, err := wsinbox.Held(inbox)
			if err != nil {
				t.Fatal(err)
			}
			assertInertDispatch(t, held, spawn.req.Prompt)
			if mode == "steered waiter" {
				if _, err := wsinbox.SteerWithAdmission(inbox, held[0].Name, nil); err != nil {
					t.Fatal(err)
				}
			}
			if strings.Contains(mode, "waiter") {
				cancel()
			}
			result := executeResult(t, call.await(t), strings.Contains(mode, "waiter"))
			if strings.Contains(mode, "waiter") {
				if result.Status != "failed" || !strings.Contains(result.Error, "cancel") {
					t.Fatal(result)
				}
			} else {
				if result.Status != "in_flight" {
					t.Fatal(result)
				}
				if mode == "interrupt" {
					_, _, err = wsinbox.Interrupt(inbox, time.Now())
				} else {
					_, err = wsinbox.Cancel(inbox, held[0].Name)
				}
				if err != nil {
					t.Fatal(err)
				}
				f.host.InboxChanged(w.id)
			}
			release()
			wstestutil.Wait(t, "withdrawn prompt settled", func() (bool, string) {
				rec, ok := f.owner.RecordByReplyID(w.id)
				f.boards.mu.Lock()
				pending := f.boards.executions[f.key] != nil
				f.boards.mu.Unlock()
				return !pending && ok && rec.LastTurn != nil && rec.LastTurn.Result.Status == wsagent.TurnInterrupted && !rec.TurnOpen && rec.ClosedAt == "", "waiting for interruption and release"
			})
			if len(start.proc.sent()) != 0 {
				t.Fatal("withdrawn intent reached the model")
			}
			next := f.execute(t, context.Background(), executeArgs())
			w.next(t)
			w.key = start.spec.WSMCP.Env[wsagent.EnvAgentSessionKey]
			w.Server = f.connect(t, w.id, start.spec.WSMCP.Env, false)
			w.readBoard(t)
			w.proc.reply(`{"plan":"noop"}`)
			if got := executeResult(t, next.await(t), false); got.Status != "noop" || got.RequestID != w.request || w.request == result.RequestID {
				t.Fatal(got)
			}
			if strings.Contains(mode, "waiter") {
				f.checkDelivery(t, w, 0)
			} else {
				w.request = result.RequestID
				if got := f.mailed(t, w); got.Status != "failed" || !strings.Contains(got.Error, "interrupted") {
					t.Fatal(got)
				}
			}
		})
	}
}

func TestWhiteboardExecuteWaitRaces(t *testing.T) {
	for _, mode := range []string{"settle then expire", "cancel and expire", "cancel after settle"} {
		t.Run(mode, func(t *testing.T) {
			f := newExecuteFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			release := make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			f.server.whiteboardExecuteTimer = func(d time.Duration) (<-chan time.Time, func()) {
				ch, stop := f.clock.timer(d)
				<-release // Hold the waiter until both outcomes are ready.
				return ch, stop
			}
			call := f.execute(t, ctx, executeArgs())
			w := f.worker(t, call)
			timer := receiveMCPResearch(t, "timer registration", f.clock.registered)
			if mode != "cancel and expire" {
				w.readBoard(t)
				w.proc.reply(`{"plan":"noop"}`)
				wstestutil.Wait(t, "runner claimed inline before expiry", func() (bool, string) { return len(w.spawn.req.Owned.Done()) == 1, "waiting for claim" })
			}
			cancelled := strings.HasPrefix(mode, "cancel")
			if cancelled {
				cancel()
			}
			timer.c <- time.Unix(1, 0)
			unblock()
			got := executeResult(t, call.await(t), cancelled)
			if cancelled {
				if got.Status != "failed" || !strings.Contains(got.Error, "cancel") {
					t.Fatal(got)
				}
			} else if got.Status != "noop" {
				t.Fatal(got)
			}
			if mode == "cancel and expire" {
				if !responseIsError(w.update("plan", executeCommands)) {
					t.Fatal("cancelled request still writable")
				}
				wstestutil.WaitSignal(t, "runner interrupt", w.proc.interrupted)
				w.interrupt()
				wstestutil.Wait(t, "aborted turn checkpoint", func() (bool, string) {
					rec, ok := f.owner.RecordByReplyID(w.id)
					f.boards.mu.Lock()
					pending := f.boards.executions[f.key] != nil
					f.boards.mu.Unlock()
					return !pending && ok && !rec.TurnOpen && rec.LastTurn != nil && rec.LastTurn.Result.Status == wsagent.TurnInterrupted, "waiting for interruption and release"
				})
			}
			f.server.whiteboardExecuteTimer = f.clock.timer
			next := f.execute(t, context.Background(), executeArgs())
			w.next(t)
			w.readBoard(t)
			w.proc.reply(`{"plan":"noop"}`)
			if got := executeResult(t, next.await(t), false); got.Status != "noop" || got.RequestID != w.request {
				t.Fatal(got)
			}
			f.checkDelivery(t, w, 0)
		})
	}
}

func TestWhiteboardExecuteStartupSteer(t *testing.T) {
	f := newExecuteFixture(t)
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	f.backend.startGate = gate
	plan := "Add a check and panel.\n<wb:selection>\n<wb:mention topic=\"design\">Draft</wb:mention>\n<wb:comment>Revise this</wb:comment>\n[Image #1]\n</wb:selection>\nKeep </ws:user> literal."
	args := executeArgs()
	args["intents"] = map[string]string{"plan": plan}
	call := f.execute(t, context.Background(), args)
	start := receiveMCPResearch(t, "executor entering start", f.backend.started)
	spawn := receiveMCPResearch(t, "executor dispatch", f.host.spawned)
	w := &executeWorker{mcpResearchStart: start, spawn: spawn, id: strings.TrimPrefix(spawn.res.Address, "id:")}
	inbox := wsinbox.Dir(start.spec.Dir)
	held, err := wsinbox.Held(inbox)
	if err != nil {
		t.Fatal(err)
	}
	assertInertDispatch(t, held, spawn.req.Prompt)
	if _, err := wsinbox.SteerWithAdmission(inbox, held[0].Name, nil); err != nil {
		t.Fatal(err)
	}
	release()
	w.next(t)
	if id := verifyLiteralIntentPrompt(t, w.proc.sent()[0], []string{"plan"}, map[string]string{"plan": plan}); id != w.request {
		t.Fatalf("steered launch request id %q != %q", id, w.request)
	}
	w.key = start.spec.WSMCP.Env[wsagent.EnvAgentSessionKey]
	w.Server = f.connect(t, w.id, start.spec.WSMCP.Env, false)
	mcpResearchText(t, w.update("plan", executeCommands), false)
	w.proc.reply(`{"plan":"done"}`)
	got := executeResult(t, call.await(t), false)
	if got.Status != "completed" || got.RequestID != w.request || len(got.Results) != 1 ||
		!reflect.DeepEqual(got.Results["plan"].IDs, []int{41}) {
		t.Fatal(got)
	}
	wstestutil.Wait(t, "steered call releases reservation", func() (bool, string) {
		f.boards.mu.Lock()
		pending := f.boards.executions[f.key] != nil
		f.boards.mu.Unlock()
		return !pending, "waiting for release"
	})
	next := f.execute(t, context.Background(), executeArgs())
	previous := w.request
	w.next(t)
	if id := verifyLiteralIntentPrompt(t, w.proc.sent()[1], []string{"plan"}, map[string]string{"plan": "Add a check and panel."}); id != w.request || id == previous {
		t.Fatalf("steered follow-up request id %q != %q or reused %q", id, w.request, previous)
	}
	w.readBoard(t)
	w.proc.reply(`{"plan":"noop"}`)
	if got := executeResult(t, next.await(t), false); got.Status != "noop" || got.RequestID != w.request || got.RequestID == previous {
		t.Fatal(got)
	}
	if len(f.backend.snapshot()) != 1 || len(w.proc.sent()) != 2 || len(f.host.spawned) != 0 {
		t.Fatal("steered follow-up replaced or duplicated executor")
	}
	f.checkDelivery(t, w, 0)
}
