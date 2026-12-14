package wsauditstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type manualDeadlineContext struct {
	context.Context
	done chan struct{}
	once sync.Once
	err  atomic.Pointer[error]
}

func newManualDeadlineContext() *manualDeadlineContext {
	return &manualDeadlineContext{
		Context: context.Background(),
		done:    make(chan struct{}),
	}
}

func (c *manualDeadlineContext) Done() <-chan struct{} { return c.done }

func (c *manualDeadlineContext) Err() error {
	if p := c.err.Load(); p != nil {
		return *p
	}
	return nil
}

func (c *manualDeadlineContext) expire(err error) {
	c.once.Do(func() {
		c.err.Store(&err)
		close(c.done)
	})
}

func waitQueuedKind(t *testing.T, s *Store, kind jobKind, want int) {
	t.Helper()
	wstestutil.Wait(t, fmt.Sprintf("%d queued jobs of kind %d", want, kind), func() (bool, string) {
		s.qmu.Lock()
		defer s.qmu.Unlock()
		n := 0
		for _, j := range s.queue {
			if j.kind == kind {
				n++
			}
		}
		if n < want {
			return false, fmt.Sprintf("queued kind %d count=%d, want %d", kind, n, want)
		}
		return true, ""
	})
}

func checkpointItem(session, source string, seq uint64, id string) item {
	cut := sourced(session, seq, wsaudit.KindCompaction)
	cut.ID = id
	cut.id = wsaudit.SourceID{Source: source, Seq: seq}
	return cut
}

func TestCheckpointCancelWhileQueuedSkipsWriteAndAllowsRetry(t *testing.T) {
	cases := []struct {
		name      string
		preCancel bool
		withPrev  bool
		makeCtx   func() (context.Context, func(), error)
	}{
		{
			name: "canceled",
			makeCtx: func() (context.Context, func(), error) {
				ctx, cancel := context.WithCancel(context.Background())
				return ctx, cancel, context.Canceled
			},
		},
		{
			name: "deadline_exceeded",
			makeCtx: func() (context.Context, func(), error) {
				ctx := newManualDeadlineContext()
				return ctx, func() { ctx.expire(context.DeadlineExceeded) }, context.DeadlineExceeded
			},
		},
		{
			name:     "preserves_existing_window",
			withPrev: true,
			makeCtx: func() (context.Context, func(), error) {
				ctx, cancel := context.WithCancel(context.Background())
				return ctx, cancel, context.Canceled
			},
		},
		{
			name:      "pre_canceled",
			preCancel: true,
			makeCtx: func() (context.Context, func(), error) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return ctx, cancel, context.Canceled
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := windowStore(t)
			mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
			flush(t, s)

			wantSegsBefore := 1
			wantWindowBefore := uint64(0)
			wantEventsBefore := 1
			if tc.withPrev {
				prev := checkpointItem("sess", "checkpoint-worker", 1, "cp-prev")
				if err := s.AppendCheckpoint(context.Background(), prev.id, prev.Envelope); err != nil {
					t.Fatal(err)
				}
				wantSegsBefore = 2
				wantWindowBefore = 2
				wantEventsBefore = 2
			}

			cutSeq := uint64(1)
			if tc.withPrev {
				cutSeq = 2
			}
			cut := checkpointItem("sess", "checkpoint-worker", cutSeq, "cp-cancelled")
			ctx, triggerCancel, wantErr := tc.makeCtx()
			defer triggerCancel()

			if tc.preCancel {
				err := s.AppendCheckpoint(ctx, cut.id, cut.Envelope)
				if !errors.Is(err, wantErr) {
					t.Fatalf("pre-canceled AppendCheckpoint err=%v, want %v", err, wantErr)
				}
			} else {
				free := holdAuditWriter(t, s)
				done := make(chan struct{})
				errCh := make(chan error, 1)
				go func() {
					defer close(done)
					errCh <- s.AppendCheckpoint(ctx, cut.id, cut.Envelope)
				}()
				t.Cleanup(func() {
					triggerCancel()
					free()
					wstestutil.WaitSignal(t, "cancelled checkpoint caller joined", done)
				})

				waitQueuedKind(t, s, jobCheckpoint, 1)
				triggerCancel()
				wstestutil.WaitSignal(t, "cancelled AppendCheckpoint returned", done)
				if err := <-errCh; !errors.Is(err, wantErr) {
					t.Fatalf("AppendCheckpoint err=%v, want %v", err, wantErr)
				}
				free()
			}

			flush(t, s)

			evs := events(t, s, "sess")
			if len(evs) != wantEventsBefore {
				t.Fatalf("events after cancelled checkpoint = %d, want %d (%+v)", len(evs), wantEventsBefore, evs)
			}
			for _, ev := range evs {
				if ev.ID == cut.ID {
					t.Fatalf("ghost cut envelope %q written after cancellation", cut.ID)
				}
			}
			if !tc.withPrev && wsaudit.FindModelSeenCut(evs).HasCompaction {
				t.Fatalf("unexpected compaction cut after cancellation: %+v", evs)
			}

			windowWriter(t, s, func() error {
				info := s.sessions["sess"]
				seq, known := info.window()
				if info.ring.windowSeq != wantWindowBefore || seq != wantWindowBefore || !known || len(info.ring.segs) != wantSegsBefore {
					return fmt.Errorf("window mutated: ring=%d mirror=(%d,%v) segs=%d want window=%d segs=%d",
						info.ring.windowSeq, seq, known, len(info.ring.segs), wantWindowBefore, wantSegsBefore)
				}
				return nil
			})

			wantBoundaryBefore := uint64(0)
			if tc.withPrev {
				wantBoundaryBefore = 1
			}
			if got := s.Recover("sess", cut.id.Source).Boundary; got != wantBoundaryBefore {
				t.Fatalf("Recover boundary = %d, want %d", got, wantBoundaryBefore)
			}
			if s.Retained("sess", cut.id) {
				t.Fatalf("cancelled checkpoint identity %v unexpectedly retained", cut.id)
			}
			if lossCount(t, s, "sess") != 0 || s.Dropped() != 0 {
				t.Fatalf("cancelled checkpoint mutated loss=%d dropped=%d", lossCount(t, s, "sess"), s.Dropped())
			}

			// A later retry with the exact same identity succeeds and writes the cut once.
			if err := s.AppendCheckpoint(context.Background(), cut.id, cut.Envelope); err != nil {
				t.Fatalf("retry AppendCheckpoint failed: %v", err)
			}
			evs = events(t, s, "sess")
			if len(evs) != wantEventsBefore+1 || evs[len(evs)-1].Kind != wsaudit.KindCompaction || evs[len(evs)-1].ID != cut.ID {
				t.Fatalf("retry did not land cut once: %+v", evs)
			}
			wantWindowAfter := uint64(wantSegsBefore + 1)
			windowWriter(t, s, func() error {
				info := s.sessions["sess"]
				seq, known := info.window()
				if info.ring.windowSeq != wantWindowAfter || seq != wantWindowAfter || !known || len(info.ring.segs) != wantSegsBefore+1 {
					return fmt.Errorf("retry window = ring=%d mirror=(%d,%v) segs=%d, want window=%d segs=%d",
						info.ring.windowSeq, seq, known, len(info.ring.segs), wantWindowAfter, wantSegsBefore+1)
				}
				return nil
			})
			if got := s.Recover("sess", cut.id.Source).Boundary; got != cut.id.Seq {
				t.Fatalf("retry boundary = %d, want %d", got, cut.id.Seq)
			}
			if !s.Retained("sess", cut.id) {
				t.Fatalf("retry identity %v not retained", cut.id)
			}

			// Duplicate replay remains idempotent (admitDuplicate).
			if err := s.AppendCheckpoint(context.Background(), cut.id, cut.Envelope); err != nil {
				t.Fatalf("duplicate AppendCheckpoint err=%v, want nil", err)
			}
			if got := len(events(t, s, "sess")); got != wantEventsBefore+1 {
				t.Fatalf("duplicate AppendCheckpoint wrote extra event: len=%d, want %d", got, wantEventsBefore+1)
			}
		})
	}
}

func TestCheckpointCancelAfterClaimReturnsWriterOutcome(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		claimed := make(chan struct{})
		waitAfterClaim := make(chan struct{})
		release := make(chan struct{})
		var claimOnce, waitOnce, releaseOnce sync.Once
		free := func() { releaseOnce.Do(func() { close(release) }) }

		s, _ := openTest(t, tempRoot(t), func(o *Options) {
			o.IdleCheckInterval = -1
			o.checkpointClaimed = func() {
				claimOnce.Do(func() { close(claimed) })
				<-release
			}
			o.checkpointWaitAfterClaim = func() {
				waitOnce.Do(func() { close(waitAfterClaim) })
			}
		})
		t.Cleanup(free)

		mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
		flush(t, s)

		cut := checkpointItem("sess", "checkpoint-worker", 1, "cp-claimed-ok")
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		errCh := make(chan error, 1)
		go func() {
			defer close(done)
			errCh <- s.AppendCheckpoint(ctx, cut.id, cut.Envelope)
		}()
		t.Cleanup(func() {
			cancel()
			free()
			wstestutil.WaitSignal(t, "post-claim checkpoint caller joined", done)
		})

		wstestutil.WaitSignal(t, "writer claimed checkpoint", claimed)
		cancel()
		wstestutil.WaitSignal(t, "caller entered post-claim reply wait", waitAfterClaim)
		free()

		wstestutil.WaitSignal(t, "AppendCheckpoint returned after claim", done)
		if err := <-errCh; err != nil {
			t.Fatalf("AppendCheckpoint after claim err=%v, want nil", err)
		}

		evs := events(t, s, "sess")
		if len(evs) != 2 || evs[1].Kind != wsaudit.KindCompaction || evs[1].ID != cut.ID {
			t.Fatalf("claimed checkpoint cut missing: %+v", evs)
		}
		windowWriter(t, s, func() error {
			info := s.sessions["sess"]
			seq, known := info.window()
			if info.ring.windowSeq != 2 || seq != 2 || !known || len(info.ring.segs) != 2 {
				return fmt.Errorf("claimed window = ring=%d mirror=(%d,%v) segs=%d", info.ring.windowSeq, seq, known, len(info.ring.segs))
			}
			return nil
		})
		if got := s.Recover("sess", cut.id.Source).Boundary; got != cut.id.Seq {
			t.Fatalf("claimed checkpoint boundary = %d, want %d", got, cut.id.Seq)
		}
	})

	t.Run("write_error", func(t *testing.T) {
		origWrite := writeFile
		t.Cleanup(func() { writeFile = origWrite })

		claimed := make(chan struct{})
		waitAfterClaim := make(chan struct{})
		release := make(chan struct{})
		var claimOnce, waitOnce, releaseOnce sync.Once
		free := func() { releaseOnce.Do(func() { close(release) }) }

		s, _ := openTest(t, tempRoot(t), func(o *Options) {
			o.IdleCheckInterval = -1
			o.checkpointClaimed = func() {
				claimOnce.Do(func() { close(claimed) })
				<-release
			}
			o.checkpointWaitAfterClaim = func() {
				waitOnce.Do(func() { close(waitAfterClaim) })
			}
		})
		t.Cleanup(free)

		mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
		flush(t, s)

		injectedErr := errors.New("injected claimed checkpoint write failure")
		writeFile = func(f *os.File, p []byte) (int, error) {
			if bytes.Contains(p, []byte(`"id":"cp-claimed-err"`)) {
				return 0, injectedErr
			}
			return origWrite(f, p)
		}

		cut := checkpointItem("sess", "checkpoint-worker", 1, "cp-claimed-err")
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		errCh := make(chan error, 1)
		go func() {
			defer close(done)
			errCh <- s.AppendCheckpoint(ctx, cut.id, cut.Envelope)
		}()
		t.Cleanup(func() {
			cancel()
			free()
			wstestutil.WaitSignal(t, "post-claim failing checkpoint caller joined", done)
		})

		wstestutil.WaitSignal(t, "writer claimed failing checkpoint", claimed)
		cancel()
		wstestutil.WaitSignal(t, "caller entered post-claim reply wait on error", waitAfterClaim)
		free()

		wstestutil.WaitSignal(t, "failing AppendCheckpoint returned after claim", done)
		if err := <-errCh; !errors.Is(err, injectedErr) {
			t.Fatalf("AppendCheckpoint after claim err=%v, want %v", err, injectedErr)
		}
		if got := len(events(t, s, "sess")); got != 1 {
			t.Fatalf("events after failed claimed checkpoint = %d, want 1", got)
		}
		if got := s.Recover("sess", cut.id.Source).Boundary; got != 0 {
			t.Fatalf("failed claimed checkpoint advanced boundary to %d", got)
		}
	})
}

func TestCheckpointCancelLeavesNonCheckpointCallSemanticsUnchanged(t *testing.T) {
	s := windowStore(t)
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
	flush(t, s)
	if got := len(events(t, s, "sess")); got != 1 {
		t.Fatalf("initial events = %d, want 1", got)
	}

	free := holdAuditWriter(t, s)

	delCtx, cancelDel := context.WithCancel(context.Background())
	delDone := make(chan struct{})
	delErrCh := make(chan error, 1)
	go func() {
		defer close(delDone)
		delErrCh <- s.DeleteSession(delCtx, "sess")
	}()

	var barrierRan atomic.Bool
	barCtx, cancelBar := context.WithCancel(context.Background())
	barDone := make(chan struct{})
	barErrCh := make(chan error, 1)
	go func() {
		defer close(barDone)
		_, err := s.call(barCtx, job{kind: jobBarrier, fn: func() { barrierRan.Store(true) }})
		barErrCh <- err
	}()

	t.Cleanup(func() {
		cancelDel()
		cancelBar()
		free()
		wstestutil.WaitSignal(t, "cancelled DeleteSession joined", delDone)
		wstestutil.WaitSignal(t, "cancelled barrier joined", barDone)
	})

	waitQueuedKind(t, s, jobDelete, 1)
	waitQueuedKind(t, s, jobBarrier, 1)

	cancelDel()
	cancelBar()
	wstestutil.WaitSignal(t, "cancelled DeleteSession returned", delDone)
	wstestutil.WaitSignal(t, "cancelled barrier returned", barDone)
	if err := <-delErrCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("DeleteSession err=%v, want context.Canceled", err)
	}
	if err := <-barErrCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("barrier call err=%v, want context.Canceled", err)
	}

	free()
	flush(t, s)

	if !barrierRan.Load() {
		t.Fatal("queued jobBarrier did not run after caller ctx cancel")
	}
	if got := len(events(t, s, "sess")); got != 0 {
		t.Fatalf("queued DeleteSession did not remove session events: len=%d", got)
	}
	windowWriter(t, s, func() error {
		s.mu.Lock()
		_, exists := s.sessions["sess"]
		s.mu.Unlock()
		if exists {
			return errors.New("session still present after queued DeleteSession")
		}
		return nil
	})
}

func TestCheckpointCloseDrainsQueuedNonCancelledAndSkipsCancelled(t *testing.T) {
	root := tempRoot(t)
	s, _ := openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
	flush(t, s)

	free := holdAuditWriter(t, s)

	cancelledCut := checkpointItem("sess", "cp-cancelled", 1, "cp-drain-cancelled")
	drainedCut := checkpointItem("sess", "cp-drained", 1, "cp-drain-kept")

	cancelCtx, cancel := context.WithCancel(context.Background())
	cancelDone := make(chan struct{})
	cancelErrCh := make(chan error, 1)
	go func() {
		defer close(cancelDone)
		cancelErrCh <- s.AppendCheckpoint(cancelCtx, cancelledCut.id, cancelledCut.Envelope)
	}()

	drainedDone := make(chan struct{})
	drainedErrCh := make(chan error, 1)
	go func() {
		defer close(drainedDone)
		drainedErrCh <- s.AppendCheckpoint(context.Background(), drainedCut.id, drainedCut.Envelope)
	}()

	closeDone := make(chan struct{})
	closeErrCh := make(chan error, 1)
	t.Cleanup(func() {
		cancel()
		free()
		wstestutil.WaitSignal(t, "cancelled checkpoint joined", cancelDone)
		wstestutil.WaitSignal(t, "drained checkpoint joined", drainedDone)
	})

	waitQueuedKind(t, s, jobCheckpoint, 2)

	cancel()
	wstestutil.WaitSignal(t, "cancelled checkpoint returned before Close", cancelDone)
	if err := <-cancelErrCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled checkpoint err=%v, want context.Canceled", err)
	}

	go func() {
		defer close(closeDone)
		closeErrCh <- s.Close()
	}()
	t.Cleanup(func() {
		free()
		wstestutil.WaitSignal(t, "Close joined", closeDone)
	})

	wstestutil.Wait(t, "Close marked store closed while writer stalled", func() (bool, string) {
		s.qmu.Lock()
		closed := s.closed
		s.qmu.Unlock()
		if !closed {
			return false, "store not yet marked closed"
		}
		return true, ""
	})

	free()
	wstestutil.WaitSignal(t, "non-cancelled checkpoint completed during Close drain", drainedDone)
	wstestutil.WaitSignal(t, "Close completed drain", closeDone)
	if err := <-drainedErrCh; err != nil {
		t.Fatalf("non-cancelled checkpoint during Close err=%v, want nil", err)
	}
	if err := <-closeErrCh; err != nil {
		t.Fatalf("Close err=%v, want nil", err)
	}

	reopened, _ := openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })
	loaded(t, reopened, "sess")
	evs := events(t, reopened, "sess")
	if len(evs) != 2 || evs[0].ID != "ev-1" || evs[1].Kind != wsaudit.KindCompaction || evs[1].ID != drainedCut.ID {
		t.Fatalf("reopened events after Close drain = %+v, want [ev-1, %s]", evs, drainedCut.ID)
	}
	if got := reopened.Recover("sess", cancelledCut.id.Source).Boundary; got != 0 {
		t.Fatalf("cancelled checkpoint left recovery boundary %d, want 0", got)
	}
	if reopened.Retained("sess", cancelledCut.id) {
		t.Fatalf("cancelled checkpoint identity %v unexpectedly retained after Close", cancelledCut.id)
	}
	if got := reopened.Recover("sess", drainedCut.id.Source).Boundary; got != drainedCut.id.Seq {
		t.Fatalf("drained checkpoint boundary = %d, want %d", got, drainedCut.id.Seq)
	}
	if !reopened.Retained("sess", drainedCut.id) {
		t.Fatalf("drained checkpoint identity %v not retained after Close", drainedCut.id)
	}
	windowWriter(t, reopened, func() error {
		info := reopened.sessions["sess"]
		seq, known := info.window()
		if info.ring.windowSeq != 2 || seq != 2 || !known || len(info.ring.segs) != 2 {
			return fmt.Errorf("reopened window = ring=%d mirror=(%d,%v) segs=%d", info.ring.windowSeq, seq, known, len(info.ring.segs))
		}
		return nil
	})
}
