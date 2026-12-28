package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// This dedicated --no-session stand-in keeps its checkpoint in memory. The
// real stream, mapper, recovery actor and private router receipt remain in use.
// It makes no claim about provider cancellation or SDK implementation details.
type routerDegenerationBackend struct {
	*fakeBackend
	f *routerDegenerationFixture
}

func (b *routerDegenerationBackend) Start(_ context.Context, spec StartSpec) (Process, error) {
	b.f.starts.Add(1)
	if !spec.silentReport || spec.Holder != nil || spec.audit != nil {
		b.f.t.Error("router lost its dedicated private launch")
	}
	if spec.MCPSession != nil {
		spec.MCPSession.Started(nil, 123)
	}
	return b.f.p, nil
}

type routerDegenerationFixture struct {
	*silentFixture
	c                                                           *conv
	p                                                           *pirpcProcess
	receipt                                                     <-chan TurnResult
	timer                                                       chan time.Time
	starts, prompts, aborts, restores, stops, timerStops        atomic.Int32
	mu                                                          sync.Mutex
	history, sent                                               []string
	restoreID                                                   string
	restoreEntered                                              chan struct{}
	sendEntered                                                 chan struct{}
	fastEntered                                                 chan struct{}
	releaseFast                                                 func()
	fastWait                                                    <-chan struct{}
	missingCheckpoint, failRestore, holdRestore, holdSend, fast bool
}

type routerDegenerationChild struct{ f *routerDegenerationFixture }

func (p routerDegenerationChild) name() string { return "offline-router-pi" }
func (p routerDegenerationChild) kill()        { p.f.p.finish(nil) }
func (p routerDegenerationChild) stop(<-chan struct{}) {
	p.f.stops.Add(1)
	p.f.p.finish(nil)
}
func (p routerDegenerationChild) write(raw []byte) error {
	f := p.f
	var req struct {
		ID, Type, Message string
		Checkpoint        json.RawMessage
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		return err
	}
	data := map[string]any{}
	switch req.Type {
	case "prompt":
		n := f.prompts.Add(1)
		f.mu.Lock()
		if n == 2 && !slices.Equal(f.history, []string{"earlier-history"}) {
			f.t.Errorf("retry context retained failed attempt: %q", f.history)
		}
		f.sent = append(f.sent, req.Message)
		f.history = append(f.history, req.Message)
		f.mu.Unlock()
		data["disposition"] = "started"
		if !f.missingCheckpoint {
			data["wsCheckpoint"] = map[string]any{"sessionId": "router-memory", "leafId": "earlier-history"}
		}
		f.feed(`{"type":"agent_start"}`, `{"type":"turn_start"}`)
		if n == 2 && f.holdSend {
			f.sendEntered <- struct{}{}
			return nil
		}
		if n == 2 && f.fast {
			f.complete("answer.go:42")
			f.fastEntered <- struct{}{}
			<-f.fastWait
		}
	case "abort":
		f.aborts.Add(1) // Ack only: the test controls terminal settlement.
	case "ws_restore_checkpoint":
		f.restores.Add(1)
		var cp map[string]string
		if json.Unmarshal(req.Checkpoint, &cp) != nil || cp["sessionId"] != "router-memory" || cp["leafId"] != "earlier-history" {
			f.t.Errorf("restore lost pre-attempt checkpoint: %s", req.Checkpoint)
		}
		f.mu.Lock()
		f.restoreID = req.ID
		if !f.failRestore {
			f.history = []string{"earlier-history"}
		}
		f.mu.Unlock()
		f.restoreEntered <- struct{}{}
		if f.holdRestore {
			return nil
		}
		data["restored"] = !f.failRestore
	default:
		return fmt.Errorf("unexpected offline router RPC %q", req.Type)
	}
	f.answer(req.ID, data)
	return nil
}

func newRouterDegenerationFixture(t *testing.T, configure func(*routerDegenerationFixture)) *routerDegenerationFixture {
	t.Helper()
	s := newSilentFixture(t)
	s.runner.Close()
	f := &routerDegenerationFixture{silentFixture: s, history: []string{"earlier-history"}, restoreEntered: make(chan struct{}, 4), fastEntered: make(chan struct{}, 4), sendEntered: make(chan struct{}, 4)}
	gate, release := piDegenerationGate(t)
	f.releaseFast = release
	f.fastWait = gate
	if configure != nil {
		configure(f)
	}
	f.timer = fakePiDegenerationTimer(t)
	newDegenerationTimer = func(d time.Duration) (<-chan time.Time, func()) {
		if d != 3*time.Second {
			t.Errorf("L1 grace=%s", d)
		}
		return f.timer, func() { f.timerStops.Add(1) }
	}
	m := newPiRPCMapper("router-memory", "", false)
	f.p = &pirpcProcess{streamProcess: newStreamProcess(m, pirpcProtocol{}), m: m, epoch: "router-test"}
	f.p.child = routerDegenerationChild{f}
	reg := BuiltinBackendRegistrations()[BackendPiRPC]
	reg.Backend = &routerDegenerationBackend{fakeBackend: s.backend, f: f}
	s.config.Backends[BackendPiRPC] = reg
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(s.config.Config, "small", "", "offline-model", BackendPiRPC, "low"); err != nil {
		t.Fatal(err)
	}
	s.start()
	t.Cleanup(release)
	lead, err := s.runner.CreateLead(BackendPiRPC, s.root, LeadOptions{Model: "offline-model"})
	if err != nil {
		t.Fatal(err)
	}
	s.lead = s.runner.resident(lead.ID).record()
	if s.lead.Backend != BackendPiRPC {
		t.Fatalf("fixture lead backend=%s", s.lead.Backend)
	}
	id, receipt, err := s.runner.runRouterExplore(s.lead.ReplyID, s.lead.OpenGen, "", "", "which file?")
	if err != nil {
		t.Fatal(err)
	}
	f.c, f.receipt = s.runner.resident(id), receipt
	f.waitPhase(degenerationPhaseIdle)
	f.barrier()
	return f
}

func (f *routerDegenerationFixture) feed(lines ...string) {
	for _, line := range lines {
		f.p.feed([]byte(line), 0, false)
	}
}
func (f *routerDegenerationFixture) answer(id string, data map[string]any) {
	f.feed(jsonLine(map[string]any{"type": "response", "id": id, "success": true, "data": data}))
}
func (f *routerDegenerationFixture) barrier() {
	f.t.Helper()
	g := &compactBoundaryGate{done: make(chan struct{})}
	f.p.deliver(Event{boundaryGate: g})
	wstestutil.WaitSignal(f.t, "router consumed preceding stream events", g.done)
}
func (f *routerDegenerationFixture) waitPhase(phase degenerationPhase) {
	f.t.Helper()
	wstestutil.Wait(f.t, "router recovery phase", func() (bool, string) {
		if len(f.receipt) > 0 {
			f.t.Fatalf("router settled before expected phase: %+v", <-f.receipt)
		}
		ok := false
		f.c.doLoop(func() {
			if phase == degenerationPhaseIdle {
				ok = f.c.proc == f.p && f.c.degeneration == nil && f.p.promptSnapshot().text != ""
			} else {
				ok = f.c.degeneration != nil && f.c.degeneration.phase == phase
			}
		})
		return ok, fmt.Sprintf("want phase=%d prompts=%d aborts=%d", phase, f.prompts.Load(), f.aborts.Load())
	})
}
func (f *routerDegenerationFixture) trip(kind string) {
	f.t.Helper()
	f.mu.Lock()
	f.history = append(f.history, "runaway-private-sample")
	f.mu.Unlock()
	f.feed(jsonLine(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]string{"type": kind, "delta": strings.Repeat("runaway-private-sample ", 256)}}))
	wstestutil.Wait(f.t, "router abort ack without settlement", func() (bool, string) {
		ok := false
		f.c.doLoop(func() {
			d := f.c.degeneration
			ok = d != nil && d.phase == degenerationPhaseL1 && d.abortAck && !d.settled && f.c.turn && f.c.reply == ""
		})
		return ok, fmt.Sprintf("aborts=%d", f.aborts.Load())
	})
	if f.restores.Load() != 0 || f.stops.Load() != 0 || len(f.receipt) != 0 {
		f.t.Fatal("abort ack settled or retried an unterminated attempt")
	}
}
func (f *routerDegenerationFixture) settleAbort() { f.feed(`{"type":"agent_settled","aborted":true}`) }
func (f *routerDegenerationFixture) complete(text string) {
	f.feed(jsonLine(map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "content": []any{map[string]string{"type": "text", "text": text}}}}), `{"type":"agent_settled"}`)
}
func (f *routerDegenerationFixture) result(ch <-chan TurnResult, status, message string) TurnResult {
	f.t.Helper()
	r, _ := wstestutil.WaitSignalOr(f.t, "private router receipt", nil, ch)
	if status == TurnFailed && r.Error != degenerationAbortedError {
		f.t.Fatalf("failure lost degeneration status: %+v", r)
	}
	if status == TurnDone && (r.Error != "" || r.diagnostic != "") {
		f.t.Fatalf("successful answer retained failed attempt diagnostic: %+v", r)
	}
	if r.ID != f.c.id || r.Status != status || r.Message != message || strings.Contains(r.Message, "sample=") || strings.Contains(r.Message, degenerationMarker) || strings.Contains(r.Message, "runaway-private-sample") {
		f.t.Fatalf("unclean router receipt: %+v", r)
	}
	return r
}
func (f *routerDegenerationFixture) gone(ch <-chan TurnResult) {
	f.t.Helper()
	wstestutil.WaitSignal(f.t, "router teardown", f.c.done)
	if len(ch) != 0 {
		f.t.Fatal("router receipt resolved more than once")
	}
	if f.p.degenerationHold.Load() || f.c.degeneration != nil || f.c.modelWaitC != nil || f.c.proc != nil || f.starts.Load() != 1 || f.timerStops.Load() != 1 {
		f.t.Fatalf("recovery leaked state or admitted a fresh router: starts=%d timer stops=%d hold=%t", f.starts.Load(), f.timerStops.Load(), f.p.degenerationHold.Load())
	}
	f.quiet(f.t)
}

func TestRouterExploreDegenerationAckNeedsTerminal(t *testing.T) {
	for _, kind := range []string{"text_delta", "thinking_delta"} {
		t.Run(kind, func(t *testing.T) {
			f := newRouterDegenerationFixture(t, nil)
			f.trip(kind)
			f.timer <- time.Time{}
			r := f.result(f.receipt, TurnFailed, "")
			if r.Error != degenerationAbortedError || !strings.Contains(r.diagnostic, "sample=") {
				t.Fatalf("missing private failure evidence: %+v", r)
			}
			f.gone(f.receipt)
			if f.stops.Load() != 1 || f.prompts.Load() != 1 || f.restores.Load() != 0 {
				t.Fatal("L2 failed to close exactly the dedicated process without retry")
			}
		})
	}
}

func TestRouterExploreDegenerationL1RetryOnce(t *testing.T) {
	f := newRouterDegenerationFixture(t, nil)
	f.trip("thinking_delta")
	f.settleAbort()
	wstestutil.Wait(t, "one clean retry", func() (bool, string) {
		return f.prompts.Load() == 2 && !f.p.degenerationHold.Load(), fmt.Sprintf("prompts=%d", f.prompts.Load())
	})
	f.mu.Lock()
	same := len(f.sent) == 2 && f.sent[0] == f.sent[1]
	f.mu.Unlock()
	if !same || f.restores.Load() != 1 {
		t.Fatal("retry did not restore and replay exact original input")
	}
	f.barrier()
	// A second trip retains the logical retry budget even after agent_start.
	f.feed(jsonLine(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]string{"type": "text_delta", "delta": strings.Repeat("runaway-private-sample ", 256)}}))
	wstestutil.Wait(t, "second abort", func() (bool, string) { return f.aborts.Load() == 2, "" })
	f.settleAbort()
	f.result(f.receipt, TurnFailed, "")
	wstestutil.WaitSignal(t, "second-trip teardown", f.c.done)
	if f.prompts.Load() != 2 || f.restores.Load() != 1 || f.timerStops.Load() != 2 || f.p.degenerationHold.Load() || len(f.receipt) != 0 {
		t.Fatal("second trip retried or leaked recovery state")
	}
	f.quiet(t)
}

func TestRouterExploreDegenerationFastSuccessAndReuse(t *testing.T) {
	f := newRouterDegenerationFixture(t, func(f *routerDegenerationFixture) { f.fast = true })
	f.trip("text_delta")
	f.settleAbort()
	wstestutil.WaitSignal(t, "retry completed before prompt ack", f.fastEntered)
	f.result(f.receipt, TurnDone, "answer.go:42")
	f.c.doLoop(func() {
		if f.c.degeneration != nil || f.p.degenerationHold.Load() || f.c.modelWaitC != nil {
			t.Error("fast settlement retained timer, hold or recovery")
		}
	})
	f.timer <- time.Time{} // A stopped deadline cannot affect a successor.
	// The old send result must not consume the next turn's private receipt.
	id, ch, err := f.runner.runRouterExplore(f.lead.ReplyID, f.lead.OpenGen, f.c.id, "", "follow-up")
	if err != nil || id != f.c.id {
		t.Fatalf("warm reuse: %q %v", id, err)
	}
	f.releaseFast()
	wstestutil.Wait(t, "reused prompt", func() (bool, string) { return f.prompts.Load() == 3, "" })
	f.complete("follow.go:7")
	f.result(ch, TurnDone, "follow.go:7")
	f.runner.closeRouterExplore(f.c.id)
	f.gone(ch)
	if f.restores.Load() != 1 || len(f.receipt) != 0 {
		t.Fatal("late ack changed earlier receipt or replayed restoration")
	}
}

func TestRouterExploreDegenerationUnsafeRetrySuppressed(t *testing.T) {
	for _, mode := range []string{"missing checkpoint", "failed restore", "tool start", "late tool start", "tool during restore", "tool at write lock", "revoked restore", "revoked write lock"} {
		t.Run(mode, func(t *testing.T) {
			f := newRouterDegenerationFixture(t, func(f *routerDegenerationFixture) {
				f.missingCheckpoint = mode == "missing checkpoint"
				f.failRestore = mode == "failed restore"
				f.holdRestore = strings.HasPrefix(mode, "revoked") || mode == "tool during restore" || mode == "tool at write lock"
			})
			// Missing evidence still permits the original prompt to run.
			if mode == "tool start" {
				f.feed(`{"type":"tool_execution_start","toolCallId":"late","toolName":"read"}`)
				f.barrier()
			}
			f.trip("thinking_delta")
			if mode == "late tool start" {
				f.feed(`{"type":"tool_execution_start","toolCallId":"late","toolName":"read"}`)
				f.barrier()
			}
			f.settleAbort()
			if f.holdRestore {
				wstestutil.WaitSignal(t, "restore request", f.restoreEntered)
				f.mu.Lock()
				rid := f.restoreID
				f.mu.Unlock()
				if mode == "revoked write lock" || mode == "tool at write lock" {
					// Returning from write releases writeMu; take it before answering
					// restore so retry admission must queue behind this causal lock.
					f.p.writeMu.Lock()
					var once sync.Once
					unlock := func() { once.Do(f.p.writeMu.Unlock) }
					t.Cleanup(unlock)
					f.answer(rid, map[string]any{"restored": true})
					wstestutil.Wait(t, "retry waiting for write lock", func() (bool, string) { return f.p.promptSnapshot().revision == 2, "" })
					if mode == "tool at write lock" {
						f.feed(`{"type":"tool_execution_start","toolCallId":"late","toolName":"read"}`)
						f.barrier()
					} else {
						f.c.silent.revoked.Store(true)
					}
					unlock()
				} else {
					if mode == "tool during restore" {
						f.feed(`{"type":"tool_execution_start","toolCallId":"late","toolName":"read"}`)
						f.barrier()
					} else {
						f.c.silent.revoked.Store(true)
					}
					f.answer(rid, map[string]any{"restored": true})
				}
			}
			if strings.HasPrefix(mode, "revoked") {
				// The revoked loop ends before or after it takes the retry result,
				// so either the failed attempt or the loop's stop settles.
				r, _ := wstestutil.WaitSignalOr(t, "private router receipt", nil, f.receipt)
				failed := r.Status == TurnFailed && r.Error == degenerationAbortedError
				stopped := r.Status == TurnInterrupted && r.Error == "router worker stopped"
				if r.ID != f.c.id || r.Message != "" || !failed && !stopped {
					t.Fatalf("revoked receipt = %+v, want the failed attempt or the router stop", r)
				}
				if n := f.restores.Load(); n != 1 {
					t.Fatalf("revoked attempt restored %d times, want 1", n)
				}
			} else {
				f.result(f.receipt, TurnFailed, "")
			}
			f.gone(f.receipt)
			if f.prompts.Load() != 1 {
				t.Fatal("unsafe retry reached SDK")
			}
		})
	}
}

func TestRouterExploreDegenerationTransportFailure(t *testing.T) {
	for _, phase := range []string{"L1", "restore", "send"} {
		for _, fatal := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/fatal=%t", phase, fatal), func(t *testing.T) {
				f := newRouterDegenerationFixture(t, func(f *routerDegenerationFixture) {
					f.holdRestore = phase == "restore"
					f.holdSend = phase == "send"
				})
				f.trip("text_delta")
				if phase != "L1" {
					f.settleAbort()
					wstestutil.WaitSignal(t, "restore reached", f.restoreEntered)
					if phase == "send" {
						wstestutil.WaitSignal(t, "retry written without prompt ack", f.sendEntered)
						f.waitPhase(degenerationPhaseSend)
					}
				}
				if fatal {
					f.p.deliver(Event{Fatal: errors.New("offline transport failure")})
				} else {
					f.p.finish(nil)
				}
				f.result(f.receipt, TurnFailed, "")
				f.gone(f.receipt)
				want := int32(1)
				if phase == "send" {
					want = 2
				}
				if f.prompts.Load() != want || f.stops.Load() != 1 {
					t.Fatalf("transport failure skipped dedicated close or admitted another retry: prompts=%d stops=%d", f.prompts.Load(), f.stops.Load())
				}
			})
		}
	}
}
