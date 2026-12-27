package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wssplash"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRemoteMailAfterRefresh(t *testing.T) {
	refreshed := make(chan struct{})
	waiting := make(chan struct{})
	reconciled := make(chan struct{})
	started := make(chan struct{})
	var reconcileCalls, bridgeCalls atomic.Int32
	stop := startRemoteMailAfterRefreshWithWaitHook(context.Background(), refreshed, func() {
		close(waiting)
	}, func(context.Context) error {
		select {
		case <-refreshed:
		default:
			t.Error("reconcile ran before initial refresh completed")
		}
		reconcileCalls.Add(1)
		close(reconciled)
		return nil
	}, func(context.Context) error {
		select {
		case <-reconciled:
		default:
			t.Error("bridge before reconcile")
		}
		bridgeCalls.Add(1)
		close(started)
		return nil
	}, io.Discard)
	defer stop()
	wstestutil.WaitSignal(t, "worker reached refresh wait gate", waiting)
	// Yield so a missing refresh select would enter reconcile immediately.
	for range 16 {
		runtime.Gosched()
	}
	if reconcileCalls.Load() != 0 || bridgeCalls.Load() != 0 {
		t.Fatalf("callbacks ran before refresh closed: reconcile=%d bridge=%d", reconcileCalls.Load(), bridgeCalls.Load())
	}
	close(refreshed)
	wstestutil.WaitSignal(t, "bridge started after reconcile", started)
	if reconcileCalls.Load() != 1 || bridgeCalls.Load() != 1 {
		t.Fatalf("unexpected callback counts: reconcile=%d bridge=%d", reconcileCalls.Load(), bridgeCalls.Load())
	}
}

func TestRemoteMailAfterRefreshCancelWhileWaiting(t *testing.T) {
	refreshed := make(chan struct{})
	waiting := make(chan struct{})
	var reconcileCalls, bridgeCalls atomic.Int32
	stop := startRemoteMailAfterRefreshWithWaitHook(context.Background(), refreshed, func() {
		close(waiting)
	}, func(context.Context) error {
		reconcileCalls.Add(1)
		return nil
	}, func(context.Context) error {
		bridgeCalls.Add(1)
		return nil
	}, io.Discard)
	wstestutil.WaitSignal(t, "worker reached refresh wait gate", waiting)
	// Yield so a broken gate would run callbacks before stop cancels the live parent.
	for range 16 {
		runtime.Gosched()
	}
	done := make(chan struct{})
	go func() { stop(); close(done) }()
	wstestutil.WaitSignal(t, "stop joined live waiter without refresh", done)
	if reconcileCalls.Load() != 0 || bridgeCalls.Load() != 0 {
		t.Fatalf("callbacks ran while waiting for refresh: reconcile=%d bridge=%d", reconcileCalls.Load(), bridgeCalls.Load())
	}
}

func TestRemoteMailAfterRefreshCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	stop := startRemoteMailAfterRefresh(ctx, make(chan struct{}), func(context.Context) error { t.Error("reconcile after cancellation"); return nil }, func(context.Context) error { t.Error("bridge after cancellation"); return nil }, io.Discard)
	done := make(chan struct{})
	go func() { stop(); close(done) }()
	wstestutil.WaitSignal(t, "cancelled waiter joined without refresh", done)
}

func TestHashExecutableStableInfo(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "exe")
	if err := os.WriteFile(exe, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	sum, info := hashExecutableWithStableInfo(exe)
	if sum == "" || info == nil {
		t.Fatal("stable file lost identity")
	}
	_, info = hashExecutableWithInfo(exe, func(string) string {
		if err := os.WriteFile(exe, []byte("changed size"), 0600); err != nil {
			t.Fatal(err)
		}
		return sum
	})
	if info != nil {
		t.Fatal("changed file retained identity")
	}
}

func TestRemoteMailAfterRefreshStopJoinsReconcile(t *testing.T) {
	refreshed := make(chan struct{})
	close(refreshed)
	entered := make(chan struct{})
	exited := make(chan struct{})
	stop := startRemoteMailAfterRefresh(context.Background(), refreshed, func(ctx context.Context) error {
		close(entered)
		<-ctx.Done()
		close(exited)
		return ctx.Err()
	}, func(context.Context) error { t.Error("bridge started during shutdown"); return nil }, io.Discard)
	defer stop()
	wstestutil.WaitSignal(t, "reconcile entered", entered)
	stop()
	select {
	case <-exited:
	default:
		t.Fatal("stop did not join reconcile")
	}
}

func TestStartupReadyBarrier(t *testing.T) {
	t.Run("initial_refresh_before_post_start", func(t *testing.T) {
		initialRefreshDone := make(chan struct{})
		postStartDone := make(chan struct{})
		daemonDone := make(chan struct{})
		waits := make(chan struct{}, 4)
		readyCh := make(chan struct{})
		var readyCalls, abortCalls atomic.Int32

		stop := startStartupReadyBarrierWithWaitHook(
			initialRefreshDone,
			postStartDone,
			daemonDone,
			func() { waits <- struct{}{} },
			func() {
				select {
				case <-initialRefreshDone:
				default:
					t.Error("onReady fired before initialRefreshDone closed")
				}
				select {
				case <-postStartDone:
				default:
					t.Error("onReady fired before postStartDone closed")
				}
				if readyCalls.Add(1) == 1 {
					close(readyCh)
				}
			},
			func() { abortCalls.Add(1) },
		)
		defer stop()

		wstestutil.WaitSignal(t, "barrier entered first wait", waits)
		close(initialRefreshDone)
		wstestutil.WaitSignal(t, "barrier advanced to second wait after initialRefreshDone", waits)
		if readyCalls.Load() != 0 || abortCalls.Load() != 0 {
			t.Fatalf("callbacks fired early: ready=%d abort=%d", readyCalls.Load(), abortCalls.Load())
		}

		close(postStartDone)
		wstestutil.WaitSignal(t, "onReady fired after both channels closed", readyCh)
		stop()
		if readyCalls.Load() != 1 || abortCalls.Load() != 0 {
			t.Fatalf("unexpected callback counts: ready=%d abort=%d", readyCalls.Load(), abortCalls.Load())
		}
	})

	t.Run("post_start_before_initial_refresh", func(t *testing.T) {
		initialRefreshDone := make(chan struct{})
		postStartDone := make(chan struct{})
		daemonDone := make(chan struct{})
		waits := make(chan struct{}, 4)
		readyCh := make(chan struct{})
		var readyCalls, abortCalls atomic.Int32

		stop := startStartupReadyBarrierWithWaitHook(
			initialRefreshDone,
			postStartDone,
			daemonDone,
			func() { waits <- struct{}{} },
			func() {
				select {
				case <-initialRefreshDone:
				default:
					t.Error("onReady fired before initialRefreshDone closed")
				}
				select {
				case <-postStartDone:
				default:
					t.Error("onReady fired before postStartDone closed")
				}
				if readyCalls.Add(1) == 1 {
					close(readyCh)
				}
			},
			func() { abortCalls.Add(1) },
		)
		defer stop()

		wstestutil.WaitSignal(t, "barrier entered first wait", waits)
		close(postStartDone)
		wstestutil.WaitSignal(t, "barrier advanced to second wait after postStartDone", waits)
		if readyCalls.Load() != 0 || abortCalls.Load() != 0 {
			t.Fatalf("callbacks fired early: ready=%d abort=%d", readyCalls.Load(), abortCalls.Load())
		}

		close(initialRefreshDone)
		wstestutil.WaitSignal(t, "onReady fired after both channels closed", readyCh)
		stop()
		if readyCalls.Load() != 1 || abortCalls.Load() != 0 {
			t.Fatalf("unexpected callback counts: ready=%d abort=%d", readyCalls.Load(), abortCalls.Load())
		}
	})

	t.Run("daemon_done_aborts_before_both_complete", func(t *testing.T) {
		initialRefreshDone := make(chan struct{})
		postStartDone := make(chan struct{})
		daemonDone := make(chan struct{})
		waits := make(chan struct{}, 4)
		abortCh := make(chan struct{})
		var readyCalls, abortCalls atomic.Int32

		stop := startStartupReadyBarrierWithWaitHook(
			initialRefreshDone,
			postStartDone,
			daemonDone,
			func() { waits <- struct{}{} },
			func() { readyCalls.Add(1) },
			func() {
				if abortCalls.Add(1) == 1 {
					close(abortCh)
				}
			},
		)
		defer stop()

		wstestutil.WaitSignal(t, "barrier entered first wait", waits)
		close(initialRefreshDone)
		wstestutil.WaitSignal(t, "barrier advanced to second wait", waits)
		close(daemonDone)
		wstestutil.WaitSignal(t, "onAbort fired on daemonDone", abortCh)
		stop()
		if readyCalls.Load() != 0 || abortCalls.Load() != 1 {
			t.Fatalf("unexpected callback counts: ready=%d abort=%d", readyCalls.Load(), abortCalls.Load())
		}
	})

	t.Run("stop_before_both_complete", func(t *testing.T) {
		initialRefreshDone := make(chan struct{})
		postStartDone := make(chan struct{})
		daemonDone := make(chan struct{})
		var readyCalls, abortCalls atomic.Int32

		stop := startStartupReadyBarrier(
			initialRefreshDone,
			postStartDone,
			daemonDone,
			func() { readyCalls.Add(1) },
			func() { abortCalls.Add(1) },
		)

		joined := make(chan struct{})
		go func() {
			stop()
			// Repeated stop must remain idempotent.
			stop()
			close(joined)
		}()
		wstestutil.WaitSignal(t, "stop joined barrier cleanly", joined)
		if readyCalls.Load() != 0 || abortCalls.Load() != 1 {
			t.Fatalf("unexpected callback counts: ready=%d abort=%d", readyCalls.Load(), abortCalls.Load())
		}
	})

	t.Run("production_wrapper_completes", func(t *testing.T) {
		initialRefreshDone := make(chan struct{})
		postStartDone := make(chan struct{})
		daemonDone := make(chan struct{})
		readyCh := make(chan struct{})
		var readyCalls, abortCalls atomic.Int32

		stop := startStartupReadyBarrier(
			initialRefreshDone,
			postStartDone,
			daemonDone,
			func() {
				if readyCalls.Add(1) == 1 {
					close(readyCh)
				}
			},
			func() { abortCalls.Add(1) },
		)
		defer stop()

		close(initialRefreshDone)
		close(postStartDone)
		wstestutil.WaitSignal(t, "wrapper fired onReady", readyCh)
		stop()
		if readyCalls.Load() != 1 || abortCalls.Load() != 0 {
			t.Fatalf("unexpected callback counts: ready=%d abort=%d", readyCalls.Load(), abortCalls.Load())
		}
	})
}

type blockingSplashWriter struct {
	mu          sync.Mutex
	buf         bytes.Buffer
	blockOnCall int
	writes      int
	closed      bool
	entered     chan struct{}
	enteredOnce sync.Once
	release     chan struct{}
	releaseOnce sync.Once
	closeCh     chan struct{}
	closeOnce   sync.Once
}

func newBlockingSplashWriter(blockOnCall int) *blockingSplashWriter {
	return &blockingSplashWriter{
		blockOnCall: blockOnCall,
		entered:     make(chan struct{}),
		release:     make(chan struct{}),
		closeCh:     make(chan struct{}),
	}
}

func (b *blockingSplashWriter) Write(p []byte) (int, error) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return 0, io.ErrClosedPipe
	}
	b.writes++
	shouldBlock := b.blockOnCall > 0 && b.writes == b.blockOnCall
	b.mu.Unlock()

	if shouldBlock {
		b.enteredOnce.Do(func() { close(b.entered) })
		select {
		case <-b.release:
		case <-b.closeCh:
			return 0, io.ErrClosedPipe
		}
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return 0, io.ErrClosedPipe
	}
	return b.buf.Write(p)
}

func (b *blockingSplashWriter) Close() error {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	b.closeOnce.Do(func() { close(b.closeCh) })
	return nil
}

func (b *blockingSplashWriter) unblock() {
	b.releaseOnce.Do(func() { close(b.release) })
}

func (b *blockingSplashWriter) bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf.Bytes()...)
}

func (b *blockingSplashWriter) isClosed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed
}

func TestStartupReadyBarrierToSplashSink(t *testing.T) {
	t.Run("delivers_earlier_stage_and_ready_when_write_held_past_onReady", func(t *testing.T) {
		w := newBlockingSplashWriter(1)
		sink := wssplash.NewSink(w)
		defer sink.Close()

		reportStage := func(stage string) {
			sink.Report(stage)
		}

		// Emulate dashboardServeCommand reporting StageIndex before the barrier
		// completes, with that write held until after onReady returns.
		reportStage(wssplash.StageIndex)
		wstestutil.WaitSignal(t, "sink writer entered StageIndex write", w.entered)

		initialRefreshDone := make(chan struct{})
		postStartDone := make(chan struct{})
		daemonDone := make(chan struct{})
		onReadyReturned := make(chan struct{})

		stop := startStartupReadyBarrier(
			initialRefreshDone,
			postStartDone,
			daemonDone,
			func() {
				completeStartupReady(reportStage, sink, time.Minute)
				close(onReadyReturned)
			},
			func() {
				sink.Close()
			},
		)
		defer stop()

		close(initialRefreshDone)
		close(postStartDone)
		wstestutil.WaitSignal(t, "onReady returned while earlier write still held", onReadyReturned)

		// Healthy completion must NOT immediately close the pipe and drop StageReady.
		if w.isClosed() {
			t.Fatal("completeStartupReady closed sink before held StageIndex and queued StageReady drained")
		}

		w.unblock()
		wstestutil.WaitSignal(t, "sink auto-closed after delivering StageReady", sink.Done())
		if !w.isClosed() {
			t.Fatal("expected sink writer to auto-close after StageReady")
		}

		var got []wssplash.Event
		scanner := bufio.NewScanner(bytes.NewReader(w.bytes()))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			ev, err := wssplash.DecodeEvent([]byte(line))
			if err != nil {
				t.Fatalf("DecodeEvent(%q): %v", line, err)
			}
			got = append(got, ev)
		}
		if err := scanner.Err(); err != nil {
			t.Fatal(err)
		}
		want := []wssplash.Event{
			{Stage: wssplash.StageIndex, Seq: 6, Total: wssplash.TotalStages},
			{Stage: wssplash.StageReady, Seq: 7, Total: wssplash.TotalStages},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("delivered events = %+v, want %+v", got, want)
		}
	})

	t.Run("abort_closes_sink_immediately_while_write_held", func(t *testing.T) {
		w := newBlockingSplashWriter(1)
		sink := wssplash.NewSink(w)
		defer sink.Close()

		sink.Report(wssplash.StageIndex)
		wstestutil.WaitSignal(t, "sink writer entered StageIndex write", w.entered)

		initialRefreshDone := make(chan struct{})
		postStartDone := make(chan struct{})
		daemonDone := make(chan struct{})
		onAbortReturned := make(chan struct{})

		stop := startStartupReadyBarrier(
			initialRefreshDone,
			postStartDone,
			daemonDone,
			func() {
				t.Error("onReady fired on daemon abort")
			},
			func() {
				sink.Close()
				close(onAbortReturned)
			},
		)
		defer stop()

		close(daemonDone)
		wstestutil.WaitSignal(t, "onAbort closed sink", onAbortReturned)
		wstestutil.WaitSignal(t, "sink writer exited immediately on abort", sink.Done())
		if !w.isClosed() {
			t.Fatal("expected sink writer closed on abort")
		}
		if len(w.bytes()) != 0 {
			t.Fatalf("expected no delivered bytes after immediate abort, got %q", string(w.bytes()))
		}
	})
}

func TestDashboardStartupProgressReachesDaemonStatus(t *testing.T) {
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: t.TempDir(), Home: t.TempDir(), Port: 0, Version: version, Log: io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	want := func(stage string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+wsdashboard.StartupStatusPath, nil)
		req.RemoteAddr = "127.0.0.1:12345"
		w := httptest.NewRecorder()
		d.Handler().ServeHTTP(w, req)
		var status wsdashboard.StartupStatus
		if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || w.Code != http.StatusOK {
			t.Fatalf("startup status = %d %s (%v)", w.Code, w.Body, err)
		}
		ev, _ := wssplash.EventForStage(stage)
		if !status.Ready || status.Stage != stage || status.Seq != ev.Seq || status.Total != ev.Total || status.Label != wssplash.LabelForStage(stage) {
			t.Fatalf("startup status = %+v, want ready at %s", status, stage)
		}
	}
	var stages []string
	progress := dashboardStartupProgress{onProgress: func(stage string) { stages = append(stages, stage) }}
	progress.report(wssplash.StageIndex)
	want(wssplash.StageServer)
	progress.bindDaemon(d)
	for _, stage := range []string{wssplash.StageIndex, wssplash.StageReady} {
		progress.report(stage)
		want(stage)
	}
	if wantStages := []string{wssplash.StageIndex, wssplash.StageIndex, wssplash.StageReady}; !reflect.DeepEqual(stages, wantStages) {
		t.Fatalf("shell progress = %v, want %v", stages, wantStages)
	}
}

func TestCutoverDashboardSplashOrdering(t *testing.T) {
	for _, tc := range []struct {
		name        string
		desktop, ci bool
		wantLaunch  bool
	}{
		{"standalone", false, false, true},
		{"desktop", true, false, false},
		{"ci", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stages []string
			var attempts, launches int
			getenv := func(k string) string {
				if k == "CI" && tc.ci {
					return "1"
				}
				return ""
			}
			input := dashboardSplashGuardInput("windows", getenv, dashboardServeHooks{desktopStart: tc.desktop}, func() bool { return true })
			progress := dashboardStartupProgress{
				onProgress: func(stage string) { stages = append(stages, stage) },
				launch: func() *wssplash.Sink {
					attempts++
					if wssplash.ShouldShow(input).Allow {
						launches++
					}
					return nil
				},
			}
			progress.report(wssplash.StageLock)
			progress.report(daemonStartStageCutover)
			if attempts != 0 {
				t.Fatal("splash launch attempted before cutover completed")
			}
			progress.report(wssplash.StageMetadata)
			if attempts != 1 || (launches == 1) != tc.wantLaunch {
				t.Fatalf("at metadata got %d attempts, %d launches", attempts, launches)
			}
			progress.report(wssplash.StageServer)
			want := []string{wssplash.StageLock, daemonStartStageCutover, wssplash.StageMetadata, wssplash.StageServer}
			if attempts != 1 || !reflect.DeepEqual(stages, want) {
				t.Fatalf("attempts=%d, stages=%v, want one attempt and %v", attempts, stages, want)
			}
		})
	}
}
