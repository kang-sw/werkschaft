package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wslive"
)

type transitionRecorder struct {
	mu     sync.Mutex
	byID   map[string][]EphemeralCallStatus
	order  []string
}

func newTransitionRecorder(log *EphemeralCallLog) *transitionRecorder {
	r := &transitionRecorder{byID: make(map[string][]EphemeralCallStatus)}
	log.mu.Lock()
	log.onTransition = func(id string, status EphemeralCallStatus) {
		r.mu.Lock()
		if _, seen := r.byID[id]; !seen {
			r.order = append(r.order, id)
		}
		r.byID[id] = append(r.byID[id], status)
		r.mu.Unlock()
	}
	log.mu.Unlock()
	return r
}

func (r *transitionRecorder) seq(id string) []EphemeralCallStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]EphemeralCallStatus(nil), r.byID[id]...)
}

func (r *transitionRecorder) latestID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.order) == 0 {
		return ""
	}
	return r.order[len(r.order)-1]
}

func TestEphemeralCallLogLifecyclePathsAndSequences(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	var tick atomic.Int64
	clock := func() time.Time {
		return now.Add(time.Duration(tick.Add(10)) * time.Millisecond)
	}

	var resetShouldFail atomic.Bool
	var turnErr atomic.Pointer[string]
	var nextReply atomic.Pointer[string]
	var sendTokens atomic.Bool

	fb := &fakeEphemeralBackend{
		newProc: func(spec StartSpec, idx int) *fakeEphemeralProcess {
			p := newFakeEphemeralProcess(idx, true)
			p.onReset = func(fp *fakeEphemeralProcess) error {
				if resetShouldFail.Load() {
					return errors.New("reset broke")
				}
				return nil
			}
			p.onSend = func(fp *fakeEphemeralProcess, text string) {
				if sendTokens.Load() {
					fp.events <- Event{
						TokenUsages: []TokenUsageDelta{
							{Model: "m1", Input: 120, Output: 30, CacheRead: 400},
							{Model: "m2", Input: 50, Output: 20, CacheWrite: 15},
						},
					}
				}
				if te := turnErr.Load(); te != nil && *te != "" {
					fp.events <- Event{TurnEnd: true, TurnError: *te}
					return
				}
				reply := "ok:" + text
				if nr := nextReply.Load(); nr != nil && *nr != "" {
					reply = *nr
				}
				fp.events <- Event{
					Live: &wslive.Event{Kind: wslive.KindReply, Text: reply, Final: true},
				}
				fp.events <- Event{TurnEnd: true}
			}
			return p
		},
	}

	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:      map[string]Backend{"claude": fb},
		ScratchRoot:   t.TempDir(),
		SweepInterval: -1,
		Now:           clock,
	})
	defer pool.Close()
	rec := newTransitionRecorder(pool.CallLog())

	// 1. Cold start (BoundedRotation) + T9 token usage sum across deltas/models.
	sendTokens.Store(true)
	bounded := AcquireSpec{
		Harness:      "claude",
		Model:        "haiku",
		Effort:       "low",
		Mode:         BoundedRotation,
		MaxTurns:     5,
		SystemPrompt: "sys",
	}
	got, err := pool.Execute(context.Background(), EphemeralRequest{
		Acquire:     bounded,
		Prompt:      "first",
		Attribution: EphemeralAttribution{Role: "companion-director", Tier: "director", Session: "sess-1"},
	})
	if err != nil || got != "ok:first" {
		t.Fatalf("cold start = (%q, %v)", got, err)
	}
	id1 := rec.latestID()
	if seq := rec.seq(id1); !reflect.DeepEqual(seq, []EphemeralCallStatus{
		EphemeralStatusQueued, EphemeralStatusStarting, EphemeralStatusRunning, EphemeralStatusSucceeded,
	}) {
		t.Fatalf("cold start sequence = %v", seq)
	}
	d1, ok := pool.CallLog().Get(id1)
	if !ok {
		t.Fatal("missing detail for cold start")
	}
	if d1.Role != "companion-director" || d1.Tier != "director" || d1.Session != "sess-1" || d1.Mode != "bounded_rotation" {
		t.Fatalf("summary = %+v", d1.EphemeralCallSummary)
	}
	if d1.StartedAt == nil || d1.EndedAt == nil || d1.ErrorCode != nil || d1.Error != nil {
		t.Fatalf("timestamps/error = %+v", d1)
	}
	if d1.Usage == nil || d1.Usage.Input != 170 || d1.Usage.Output != 50 || d1.Usage.CacheRead != 400 || d1.Usage.CacheWrite != 15 {
		t.Fatalf("T9 usage = %+v, want {170, 50, 400, 15}", d1.Usage)
	}

	// 2. Warm slot (BoundedRotation) -> queued -> running -> succeeded, nil usage when none reported.
	sendTokens.Store(false)
	if _, err := pool.Execute(context.Background(), EphemeralRequest{
		Acquire: bounded,
		Prompt:  "second",
	}); err != nil {
		t.Fatalf("warm call err: %v", err)
	}
	id2 := rec.latestID()
	if seq := rec.seq(id2); !reflect.DeepEqual(seq, []EphemeralCallStatus{
		EphemeralStatusQueued, EphemeralStatusRunning, EphemeralStatusSucceeded,
	}) {
		t.Fatalf("warm sequence = %v", seq)
	}
	d2, _ := pool.CallLog().Get(id2)
	if d2.Role != "unattributed" || d2.Usage != nil {
		t.Fatalf("warm detail role=%q usage=%+v, want unattributed / nil", d2.Role, d2.Usage)
	}

	// 3. Reset path (PureOneShot): first call cold-starts, second call resets cleanly.
	oneShot := AcquireSpec{Harness: "claude", Model: "haiku", Effort: "low", Mode: PureOneShot}
	if _, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: oneShot, Prompt: "os-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: oneShot, Prompt: "os-2"}); err != nil {
		t.Fatal(err)
	}
	idReset := rec.latestID()
	if seq := rec.seq(idReset); !reflect.DeepEqual(seq, []EphemeralCallStatus{
		EphemeralStatusQueued, EphemeralStatusResetting, EphemeralStatusRunning, EphemeralStatusSucceeded,
	}) {
		t.Fatalf("clean reset sequence = %v", seq)
	}

	// 4. Failed reset path: resetting -> starting -> running -> succeeded.
	resetShouldFail.Store(true)
	if _, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: oneShot, Prompt: "os-3"}); err != nil {
		t.Fatal(err)
	}
	resetShouldFail.Store(false)
	idFailedReset := rec.latestID()
	if seq := rec.seq(idFailedReset); !reflect.DeepEqual(seq, []EphemeralCallStatus{
		EphemeralStatusQueued, EphemeralStatusResetting, EphemeralStatusStarting, EphemeralStatusRunning, EphemeralStatusSucceeded,
	}) {
		t.Fatalf("failed reset sequence = %v", seq)
	}

	// 5. Invalid JSON & schema violation keep raw output with flags.rejected=true.
	schema := json.RawMessage(`{"type":"object","required":["tier"],"properties":{"tier":{"type":"string","enum":["small"]}}}`)
	rawBadJSON := "not json at all"
	nextReply.Store(&rawBadJSON)
	if _, err := pool.Execute(context.Background(), EphemeralRequest{
		Acquire:        oneShot,
		Prompt:         "classify",
		ResponseSchema: schema,
	}); !errors.Is(err, ErrInvalidJSONResponse) {
		t.Fatalf("invalid json err = %v", err)
	}
	dBadJSON, _ := pool.CallLog().Get(rec.latestID())
	if dBadJSON.Status != EphemeralStatusFailed || dBadJSON.ErrorCode == nil || *dBadJSON.ErrorCode != EphemeralErrInvalidJSON ||
		!dBadJSON.Flags.Rejected || dBadJSON.Output == nil || dBadJSON.Output.Text != rawBadJSON || dBadJSON.Error == nil {
		t.Fatalf("invalid json detail = %+v", dBadJSON)
	}

	rawSchemaBad := `{"tier":"xlarge"}`
	nextReply.Store(&rawSchemaBad)
	if _, err := pool.Execute(context.Background(), EphemeralRequest{
		Acquire:        oneShot,
		Prompt:         "classify",
		ResponseSchema: schema,
	}); !errors.Is(err, ErrSchemaViolation) {
		t.Fatalf("schema violation err = %v", err)
	}
	dSchemaBad, _ := pool.CallLog().Get(rec.latestID())
	if dSchemaBad.Status != EphemeralStatusFailed || dSchemaBad.ErrorCode == nil || *dSchemaBad.ErrorCode != EphemeralErrSchemaViolation ||
		!dSchemaBad.Flags.Rejected || dSchemaBad.Output == nil || dSchemaBad.Output.Text != rawSchemaBad {
		t.Fatalf("schema violation detail = %+v", dSchemaBad)
	}
	empty := ""
	nextReply.Store(&empty)

	// 6. Turn failure -> failed / turn_failed.
	boom := "backend exploded"
	turnErr.Store(&boom)
	if _, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: oneShot, Prompt: "fail-turn"}); err == nil {
		t.Fatal("expected turn error")
	}
	turnErr.Store(&empty)
	dTurnFail, _ := pool.CallLog().Get(rec.latestID())
	if dTurnFail.Status != EphemeralStatusFailed || dTurnFail.ErrorCode == nil || *dTurnFail.ErrorCode != EphemeralErrTurnFailed {
		t.Fatalf("turn fail detail = %+v", dTurnFail)
	}

	// 7. Start failure -> queued -> starting -> failed / start_failed.
	fb.mu.Lock()
	fb.startErr = errors.New("cannot spawn")
	fb.mu.Unlock()
	if _, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: oneShot, Prompt: "fail-start"}); err == nil {
		t.Fatal("expected start error")
	}
	fb.mu.Lock()
	fb.startErr = nil
	fb.mu.Unlock()
	idStartFail := rec.latestID()
	if seq := rec.seq(idStartFail); !reflect.DeepEqual(seq, []EphemeralCallStatus{
		EphemeralStatusQueued, EphemeralStatusStarting, EphemeralStatusFailed,
	}) {
		t.Fatalf("start fail sequence = %v", seq)
	}
	dStartFail, _ := pool.CallLog().Get(idStartFail)
	if dStartFail.ErrorCode == nil || *dStartFail.ErrorCode != EphemeralErrStartFailed || dStartFail.StartedAt != nil {
		t.Fatalf("start fail detail = %+v", dStartFail)
	}

	// 8. Pre-gate failures: invalid_schema, unknown_harness, pool_closed echo Acquire fields.
	if _, err := pool.Execute(context.Background(), EphemeralRequest{
		Acquire:        AcquireSpec{Harness: "claude", Model: "m-pre", Effort: "med", Mode: PureOneShot},
		ResponseSchema: json.RawMessage(`{bad`),
	}); err == nil {
		t.Fatal("expected invalid schema error")
	}
	dInvSchema, _ := pool.CallLog().Get(rec.latestID())
	if seq := rec.seq(dInvSchema.ID); !reflect.DeepEqual(seq, []EphemeralCallStatus{EphemeralStatusQueued, EphemeralStatusFailed}) {
		t.Fatalf("invalid_schema seq = %v", seq)
	}
	if dInvSchema.ErrorCode == nil || *dInvSchema.ErrorCode != EphemeralErrInvalidSchema ||
		dInvSchema.Harness != "claude" || dInvSchema.Model != "m-pre" || dInvSchema.Effort != "med" || dInvSchema.StartedAt != nil {
		t.Fatalf("invalid_schema detail = %+v", dInvSchema)
	}

	if _, err := pool.Execute(context.Background(), EphemeralRequest{
		Acquire: AcquireSpec{Harness: "no-such-harness", Model: "m-unk", Effort: "", Mode: BoundedRotation},
	}); err == nil {
		t.Fatal("expected unknown harness error")
	}
	dUnk, _ := pool.CallLog().Get(rec.latestID())
	if dUnk.ErrorCode == nil || *dUnk.ErrorCode != EphemeralErrUnknownHarness ||
		dUnk.Harness != "no-such-harness" || dUnk.Model != "m-unk" || dUnk.Mode != "bounded_rotation" {
		t.Fatalf("unknown_harness detail = %+v", dUnk)
	}

	// Empty system_prompt / prompt / output on terminal entry are non-nil empty bodies, never null.
	if dUnk.SystemPrompt == nil || dUnk.Prompt == nil || dUnk.Output == nil || dUnk.Output.OriginalBytes != 0 {
		t.Fatalf("terminal empty bodies must be non-nil: sys=%v prompt=%v out=%v", dUnk.SystemPrompt, dUnk.Prompt, dUnk.Output)
	}

	if err := pool.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Execute(context.Background(), EphemeralRequest{
		Acquire: AcquireSpec{Harness: "claude", Model: "m-closed"},
	}); !errors.Is(err, ErrEphemeralPoolClosed) {
		t.Fatalf("closed pool err = %v", err)
	}
	dClosed, _ := pool.CallLog().Get(rec.latestID())
	if dClosed.Status != EphemeralStatusFailed || dClosed.ErrorCode == nil || *dClosed.ErrorCode != EphemeralErrPoolClosed {
		t.Fatalf("pool_closed detail = %+v", dClosed)
	}
}

func TestEphemeralCallLogT12ContextClassificationAndImmediateHandoff(t *testing.T) {
	t.Run("companion equal deadline and timeout -> timed_out/timeout immediately", func(t *testing.T) {
		cleanupGate := make(chan struct{})
		defer close(cleanupGate)
		fb := &fakeEphemeralBackend{
			newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
				p := newFakeEphemeralProcess(idx, true)
				p.onSend = func(*fakeEphemeralProcess, string) {
					// Hang until interrupted/closed.
				}
				return p
			},
		}
		pool := NewEphemeralPool(EphemeralPoolOptions{
			Backends:      map[string]Backend{"claude": fb},
			ScratchRoot:   t.TempDir(),
			SweepInterval: -1,
		})
		defer pool.Close()
		rec := newTransitionRecorder(pool.CallLog())

		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		_, err := pool.Execute(ctx, EphemeralRequest{
			Acquire: AcquireSpec{Harness: "claude", Model: "haiku"},
			Prompt:  "hang",
			Timeout: 40 * time.Millisecond,
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want DeadlineExceeded", err)
		}
		// Terminal state must ALREADY be recorded when Execute returns (not waiting on async cleanup).
		list := pool.CallLog().List("")
		if list.OnCount != 0 || list.ErrCount != 1 {
			t.Fatalf("immediate post-return counts on=%d err=%d, want 0, 1", list.OnCount, list.ErrCount)
		}
		d, ok := pool.CallLog().Get(rec.latestID())
		if !ok || d.Status != EphemeralStatusTimedOut || d.ErrorCode == nil || *d.ErrorCode != EphemeralErrTimeout {
			t.Fatalf("detail = %+v", d)
		}
	})

	t.Run("caller cancel mid-turn -> cancelled/cancelled even with async handoff", func(t *testing.T) {
		sent := make(chan struct{}, 1)
		fb := &fakeEphemeralBackend{
			newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
				p := newFakeEphemeralProcess(idx, true)
				p.onSend = func(*fakeEphemeralProcess, string) {
					select {
					case sent <- struct{}{}:
					default:
					}
				}
				return p
			},
		}
		pool := NewEphemeralPool(EphemeralPoolOptions{
			Backends:      map[string]Backend{"claude": fb},
			ScratchRoot:   t.TempDir(),
			SweepInterval: -1,
		})
		defer pool.Close()
		rec := newTransitionRecorder(pool.CallLog())

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := pool.Execute(ctx, EphemeralRequest{
				Acquire: AcquireSpec{Harness: "claude", Model: "haiku"},
				Prompt:  "wait",
				Timeout: 5 * time.Second,
			})
			done <- err
		}()
		<-sent
		cancel()
		err := <-done
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want Canceled", err)
		}
		d, ok := pool.CallLog().Get(rec.latestID())
		if !ok || d.Status != EphemeralStatusCancelled || d.ErrorCode == nil || *d.ErrorCode != EphemeralErrCancelled {
			t.Fatalf("detail = %+v", d)
		}
		// Cancelled calls do not increment err_count.
		if list := pool.CallLog().List(""); list.ErrCount != 0 {
			t.Fatalf("cancelled err_count = %d, want 0", list.ErrCount)
		}
	})

	t.Run("pool close mid-turn -> cancelled/cancelled", func(t *testing.T) {
		sent := make(chan struct{}, 1)
		fb := &fakeEphemeralBackend{
			newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
				p := newFakeEphemeralProcess(idx, true)
				p.onSend = func(*fakeEphemeralProcess, string) {
					select {
					case sent <- struct{}{}:
					default:
					}
				}
				return p
			},
		}
		pool := NewEphemeralPool(EphemeralPoolOptions{
			Backends:      map[string]Backend{"claude": fb},
			ScratchRoot:   t.TempDir(),
			SweepInterval: -1,
		})
		rec := newTransitionRecorder(pool.CallLog())

		done := make(chan error, 1)
		go func() {
			_, err := pool.Execute(context.Background(), EphemeralRequest{
				Acquire: AcquireSpec{Harness: "claude", Model: "haiku"},
				Prompt:  "wait-close",
				Timeout: 5 * time.Second,
			})
			done <- err
		}()
		<-sent
		_ = pool.Close()
		<-done
		d, ok := pool.CallLog().Get(rec.latestID())
		if !ok || d.Status != EphemeralStatusCancelled || d.ErrorCode == nil || *d.ErrorCode != EphemeralErrCancelled {
			t.Fatalf("pool close mid-turn detail = %+v", d)
		}
	})

	t.Run("timeout during gate wait -> queued -> timed_out with null started_at", func(t *testing.T) {
		blockFirst := make(chan struct{})
		firstStarted := make(chan struct{}, 1)
		fb := &fakeEphemeralBackend{
			newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
				p := newFakeEphemeralProcess(idx, true)
				p.onSend = func(fp *fakeEphemeralProcess, text string) {
					select {
					case firstStarted <- struct{}{}:
					default:
					}
					<-blockFirst
					fp.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "done", Final: true}}
					fp.events <- Event{TurnEnd: true}
				}
				return p
			},
		}
		pool := NewEphemeralPool(EphemeralPoolOptions{
			Backends:       map[string]Backend{"claude": fb},
			ScratchRoot:    t.TempDir(),
			SweepInterval:  -1,
			StartupTimeout: 30 * time.Millisecond,
		})
		defer pool.Close()
		rec := newTransitionRecorder(pool.CallLog())

		spec := AcquireSpec{Harness: "claude", Model: "haiku", Mode: BoundedRotation}
		firstDone := make(chan struct{})
		go func() {
			defer close(firstDone)
			_, _ = pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "holder", Timeout: 5 * time.Second})
		}()
		<-firstStarted

		_, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "waiter", Timeout: 30 * time.Millisecond})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("gate wait err = %v, want DeadlineExceeded", err)
		}
		waiterID := rec.latestID()
		close(blockFirst)
		<-firstDone

		if seq := rec.seq(waiterID); !reflect.DeepEqual(seq, []EphemeralCallStatus{EphemeralStatusQueued, EphemeralStatusTimedOut}) {
			t.Fatalf("gate timeout seq = %v", seq)
		}
		d, _ := pool.CallLog().Get(waiterID)
		if d.StartedAt != nil || d.ErrorCode == nil || *d.ErrorCode != EphemeralErrTimeout {
			t.Fatalf("gate timeout detail = %+v", d)
		}
	})

	t.Run("non-context outcomes keep their outcome even if caller ctx expires before return", func(t *testing.T) {
		ctx1, cancel1 := context.WithCancel(context.Background())
		defer cancel1()
		var ctx2 context.Context

		var pool *EphemeralPool
		var callNum atomic.Int32
		fb := &fakeEphemeralBackend{
			newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
				p := newFakeEphemeralProcess(idx, true)
				n := callNum.Add(1)
				if n == 1 {
					p.onSend = func(fp *fakeEphemeralProcess, _ string) {
						// Mark harness stale so Execute calls slot.closeProcess()
						// synchronously right after runTurn succeeds and before
						// validateResponseJSON / callLog.finish run.
						pool.InvalidateHarness("claude")
						fp.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: `{"tier":"bad"}`, Final: true}}
						fp.events <- Event{TurnEnd: true}
					}
					p.onClose = func(_ *fakeEphemeralProcess) {
						cancel1()
					}
				} else {
					p.onSend = func(fp *fakeEphemeralProcess, _ string) {
						pool.InvalidateHarness("claude")
						fp.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: `{"tier":"small"}`, Final: true}}
						fp.events <- Event{TurnEnd: true}
					}
					p.onClose = func(_ *fakeEphemeralProcess) {
						// Wait for the caller deadline to expire after runTurn
						// already returned the valid reply, before validation/finish.
						<-ctx2.Done()
					}
				}
				return p
			},
		}
		pool = NewEphemeralPool(EphemeralPoolOptions{
			Backends:      map[string]Backend{"claude": fb},
			ScratchRoot:   t.TempDir(),
			SweepInterval: -1,
		})
		defer pool.Close()
		rec := newTransitionRecorder(pool.CallLog())
		schema := json.RawMessage(`{"type":"object","required":["tier"],"properties":{"tier":{"type":"string","enum":["small"]}}}`)

		// Case 1: schema violation with canceled caller context must record failed/schema_violation.
		_, err := pool.Execute(ctx1, EphemeralRequest{
			Acquire:        AcquireSpec{Harness: "claude", Model: "haiku", Mode: BoundedRotation},
			Prompt:         "schema-after-cancel",
			ResponseSchema: schema,
		})
		if !errors.Is(err, ErrSchemaViolation) {
			t.Fatalf("Case 1 err = %v, want ErrSchemaViolation", err)
		}
		if !errors.Is(ctx1.Err(), context.Canceled) {
			t.Fatalf("Case 1 ctx1.Err() = %v, want context.Canceled before finish", ctx1.Err())
		}
		d1, ok := pool.CallLog().Get(rec.latestID())
		if !ok {
			t.Fatal("Case 1 detail missing")
		}
		if d1.Status != EphemeralStatusFailed || d1.ErrorCode == nil || *d1.ErrorCode != EphemeralErrSchemaViolation || !d1.Flags.Rejected || d1.Output == nil || d1.Output.Text != `{"tier":"bad"}` {
			t.Fatalf("schema violation misclassified under expired ctx: %+v", d1)
		}

		// Case 2: valid reply whose caller deadline expires before finish must record succeeded.
		var cancel2 context.CancelFunc
		ctx2, cancel2 = context.WithDeadline(context.Background(), time.Now().Add(80*time.Millisecond))
		defer cancel2()
		got, err2 := pool.Execute(ctx2, EphemeralRequest{
			Acquire:        AcquireSpec{Harness: "claude", Model: "haiku", Mode: BoundedRotation},
			Prompt:         "succeed-at-deadline",
			ResponseSchema: schema,
		})
		if err2 != nil {
			t.Fatalf("Case 2 err = %v, want nil", err2)
		}
		if got != `{"tier":"small"}` {
			t.Fatalf("Case 2 reply = %q", got)
		}
		if !errors.Is(ctx2.Err(), context.DeadlineExceeded) {
			t.Fatalf("Case 2 ctx2.Err() = %v, want context.DeadlineExceeded before finish", ctx2.Err())
		}
		d2, ok := pool.CallLog().Get(rec.latestID())
		if !ok {
			t.Fatal("Case 2 detail missing")
		}
		if d2.Status != EphemeralStatusSucceeded || d2.ErrorCode != nil || d2.Output == nil || d2.Output.Text != `{"tier":"small"}` {
			t.Fatalf("succeeded call misclassified under expired deadline: %+v", d2)
		}
	})
}

func TestEphemeralCallLogActiveDetailOnDemandRedactAndCap(t *testing.T) {
	inTurn := make(chan struct{}, 1)
	releaseTurn := make(chan struct{})
	fb := &fakeEphemeralBackend{
		newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
			p := newFakeEphemeralProcess(idx, true)
			p.onSend = func(fp *fakeEphemeralProcess, text string) {
				inTurn <- struct{}{}
				<-releaseTurn
				fp.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "done", Final: true}}
				fp.events <- Event{TurnEnd: true}
			}
			return p
		},
	}
	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:      map[string]Backend{"claude": fb},
		ScratchRoot:   t.TempDir(),
		SweepInterval: -1,
	})
	defer pool.Close()

	secret := "sk-ant-api03-1234567890abcdef1234567890abcdef"
	bigPrompt := strings.Repeat("a", 40000) + " " + secret + " " + strings.Repeat("b", 40000)
	done := make(chan error, 1)
	go func() {
		_, err := pool.Execute(context.Background(), EphemeralRequest{
			Acquire: AcquireSpec{
				Harness:      "claude",
				Model:        "haiku",
				SystemPrompt: "token=" + secret,
			},
			Prompt:      bigPrompt,
			Attribution: EphemeralAttribution{Role: "tier-router", Tier: "classifier", Session: "sess-live"},
		})
		done <- err
	}()
	<-inTurn

	list := pool.CallLog().List("")
	if list.OnCount != 1 || len(list.Calls) != 1 || list.Calls[0].Status != EphemeralStatusRunning {
		t.Fatalf("active list = %+v", list)
	}
	activeID := list.Calls[0].ID

	detail, ok := pool.CallLog().Get(activeID)
	if !ok {
		t.Fatal("active Get returned false")
	}
	if detail.Output != nil || detail.Error != nil {
		t.Fatalf("active detail must have null output and error: out=%v err=%v", detail.Output, detail.Error)
	}
	if detail.SystemPrompt == nil || detail.Prompt == nil {
		t.Fatal("active detail missing system_prompt or prompt")
	}
	if strings.Contains(detail.SystemPrompt.Text, secret) || detail.SystemPrompt.Redactions == 0 {
		t.Fatalf("active system_prompt was not redacted on demand: %+v", detail.SystemPrompt)
	}
	if strings.Contains(detail.Prompt.Text, secret) || !detail.Prompt.Truncated || detail.Prompt.Redactions == 0 {
		t.Fatalf("active prompt was not redacted+capped on demand: truncated=%v redactions=%d len=%d",
			detail.Prompt.Truncated, detail.Prompt.Redactions, len(detail.Prompt.Text))
	}

	close(releaseTurn)
	if err := <-done; err != nil {
		t.Fatalf("execute err: %v", err)
	}
}

func TestEphemeralCallLogRedactionBeforeTruncationAndRuneBoundaries(t *testing.T) {
	// Place a secret straddling byte 32768 (the 32 KiB head/tail cut boundary)
	// and surround it with multi-byte Korean runes so capping cannot split runes.
	secret := "sk-ant-api03-ABCDEFGHIJKLMNOPQRSTUVWXYZ123456"
	prefix := strings.Repeat("가", 10919) // 10919 * 3 = 32757 bytes
	suffix := strings.Repeat("한", 12000) // 36000 bytes
	raw := prefix + secret + suffix

	body := prepareEphemeralBody(raw, DefaultEphemeralFieldCapBytes)
	if strings.Contains(body.Text, secret) || strings.Contains(body.Text, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
		t.Fatalf("secret straddling 32 KiB boundary leaked into capped output")
	}
	if body.Redactions < 1 {
		t.Fatalf("redactions = %d, want >= 1", body.Redactions)
	}
	if !body.Truncated {
		t.Fatal("expected body.Truncated = true")
	}
	if !utf8.ValidString(body.Text) {
		t.Fatal("capped body split a multi-byte UTF-8 rune")
	}
	if len(body.Text) > DefaultEphemeralFieldCapBytes {
		t.Fatalf("capped body len = %d > %d", len(body.Text), DefaultEphemeralFieldCapBytes)
	}
	// original_bytes is the pre-cap redacted byte length (not raw length, not capped length).
	if body.OriginalBytes <= len(body.Text) {
		t.Fatalf("original_bytes = %d must exceed capped len %d", body.OriginalBytes, len(body.Text))
	}
}

func TestEphemeralCallLogRingEvictionAndActiveSafety(t *testing.T) {
	log := NewEphemeralCallLog(50, DefaultEphemeralLogMaxBodyBytes, time.Now)

	// Keep 2 active calls while recording 60 completed calls.
	active1 := log.begin(EphemeralRequest{Acquire: AcquireSpec{Harness: "claude"}, Attribution: EphemeralAttribution{Session: "s-active"}})
	active2 := log.begin(EphemeralRequest{Acquire: AcquireSpec{Harness: "codex"}, Attribution: EphemeralAttribution{Session: "s-other"}})

	var completedIDs []string
	for i := 0; i < 60; i++ {
		sess := "s-a"
		if i%2 == 1 {
			sess = "s-b"
		}
		id := log.begin(EphemeralRequest{
			Acquire:     AcquireSpec{Harness: "claude"},
			Prompt:      fmt.Sprintf("call-%d", i),
			Attribution: EphemeralAttribution{Role: "tier-router", Session: sess},
		})
		log.setStatus(id, EphemeralStatusRunning)
		status := EphemeralStatusSucceeded
		errCode := ""
		if i == 59 {
			status = EphemeralStatusFailed
			errCode = EphemeralErrTurnFailed
		}
		log.finish(id, ephemeralFinishSpec{status: status, errorCode: errCode, output: "ok", hasError: errCode != "", errText: errCode})
		completedIDs = append(completedIDs, id)
	}

	list := log.List("")
	if list.Capacity != 50 || list.OnCount != 2 || list.ErrCount != 1 || list.TotalRecorded != 62 || list.EvictedCount != 10 {
		t.Fatalf("list counts = %+v", list)
	}
	if len(list.Calls) != 52 {
		t.Fatalf("retained calls = %d, want 52 (2 active + 50 completed)", len(list.Calls))
	}
	// Active calls appear first, newest first.
	if list.Calls[0].ID != active2 || list.Calls[1].ID != active1 {
		t.Fatalf("active order = [%s, %s], want [%s, %s]", list.Calls[0].ID, list.Calls[1].ID, active2, active1)
	}
	// Completed calls appear after active, newest first.
	if list.Calls[2].ID != completedIDs[59] || list.Calls[51].ID != completedIDs[10] {
		t.Fatalf("completed bounds = [%s .. %s], want [%s .. %s]", list.Calls[2].ID, list.Calls[51].ID, completedIDs[59], completedIDs[10])
	}
	// Evicted calls return false on Get.
	if _, ok := log.Get(completedIDs[0]); ok {
		t.Fatal("evicted call still returned by Get")
	}
	// Session filter filters calls while top-level counts stay global.
	filtered := log.List("s-active")
	if len(filtered.Calls) != 1 || filtered.Calls[0].ID != active1 {
		t.Fatalf("filtered calls = %+v", filtered.Calls)
	}
	if filtered.OnCount != 2 || filtered.ErrCount != 1 || filtered.TotalRecorded != 62 || filtered.EvictedCount != 10 {
		t.Fatalf("filtered global counts drifted: %+v", filtered)
	}

	// Byte-cap eviction: 100 KiB cap with 40 KiB calls keeps at most 2 entries;
	// a single entry larger than the cap is still kept as the newest entry.
	smallLog := NewEphemeralCallLog(50, 100<<10, time.Now)
	chunk := strings.Repeat("x", 40<<10)
	var byteIDs []string
	for i := 0; i < 4; i++ {
		id := smallLog.begin(EphemeralRequest{Acquire: AcquireSpec{Harness: "claude"}, Prompt: chunk})
		smallLog.finish(id, ephemeralFinishSpec{status: EphemeralStatusSucceeded, output: "ok"})
		byteIDs = append(byteIDs, id)
	}
	bl := smallLog.List("")
	if len(bl.Calls) != 2 || bl.EvictedCount != 2 || bl.Calls[0].ID != byteIDs[3] || bl.Calls[1].ID != byteIDs[2] {
		t.Fatalf("byte-cap eviction = calls:%d evicted:%d ids:%v", len(bl.Calls), bl.EvictedCount, bl.Calls)
	}

	// Oversized single newest entry (> maxBodyBytes) is still retained.
	tinyLog := NewEphemeralCallLog(50, 1024, time.Now)
	bigID := tinyLog.begin(EphemeralRequest{Acquire: AcquireSpec{Harness: "claude"}, Prompt: strings.Repeat("z", 4096)})
	tinyLog.finish(bigID, ephemeralFinishSpec{status: EphemeralStatusSucceeded, output: "ok"})
	if _, ok := tinyLog.Get(bigID); !ok {
		t.Fatal("newest finished entry was evicted even though it is the sole entry")
	}
}

func TestEphemeralCallLogZeroFileTouches(t *testing.T) {
	// Static guarantee: ephemeral_log.go imports no filesystem or disk-I/O packages.
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "ephemeral_log.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatalf("parse ephemeral_log.go imports: %v", err)
	}
	forbidden := map[string]bool{
		"os":                                       true,
		"io":                                       true,
		"io/fs":                                    true,
		"bufio":                                    true,
		"path/filepath":                            true,
		"syscall":                                  true,
		"github.com/kang-sw/devenv/internal/wsauditstore": true,
	}
	for _, imp := range file.Imports {
		pkg, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			t.Fatalf("unquote import %s: %v", imp.Path.Value, err)
		}
		if forbidden[pkg] {
			t.Fatalf("ephemeral_log.go must remain RAM-only and not import %q", pkg)
		}
	}

	// Runtime guarantee: drive 60 real pool.Execute calls through a backend whose
	// lifecycle declares EphemeralNoScratchCwd=true & EphemeralIsolatedStateDir=false
	// ("werk") and verify the pool's ScratchRoot stays completely empty while the
	// ring buffer records and evicts all 60 calls in RAM.
	if lc := builtinRegistration("werk").Lifecycle; !lc.EphemeralNoScratchCwd || lc.EphemeralIsolatedStateDir {
		t.Fatalf("expected werk lifecycle to be no-scratch/no-state-dir, got %+v", lc)
	}
	scratch := t.TempDir()
	fb := &fakeEphemeralBackend{}
	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:      map[string]Backend{"werk": fb},
		ScratchRoot:   scratch,
		SweepInterval: -1,
	})
	defer pool.Close()

	for i := 0; i < 60; i++ {
		if _, err := pool.Execute(context.Background(), EphemeralRequest{
			Acquire: AcquireSpec{
				Harness:      "werk",
				Model:        "m",
				Mode:         BoundedRotation,
				SystemPrompt: "sys",
			},
			Prompt:      strings.Repeat("p", 512),
			Attribution: EphemeralAttribution{Role: "zero-io", Tier: "small", Session: "s1"},
		}); err != nil {
			t.Fatalf("Execute #%d: %v", i, err)
		}
	}
	list := pool.CallLog().List("")
	if list.TotalRecorded != 60 || list.EvictedCount != 10 || len(list.Calls) != 50 {
		t.Fatalf("unexpected ring counts after 60 Execute calls: total=%d evicted=%d len=%d", list.TotalRecorded, list.EvictedCount, len(list.Calls))
	}
	for _, c := range list.Calls {
		if _, ok := pool.CallLog().Get(c.ID); !ok {
			t.Fatalf("retained call %s missing from Get", c.ID)
		}
	}
	entries, err := os.ReadDir(scratch)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("no-scratch Execute + CallLog created %d entries in scratch dir, want 0", len(entries))
	}
}
