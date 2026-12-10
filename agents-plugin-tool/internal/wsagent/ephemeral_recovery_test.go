package wsagent

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestEphemeralPoolReclaimsWarmTurn(t *testing.T) {
	t.Parallel()
	for _, mode := range []AcquireMode{PureOneShot, BoundedRotation} {
		for _, timeout := range []bool{false, true} {
			name := "cancel"
			if timeout {
				name = "timeout"
			}
			t.Run(name+map[AcquireMode]string{PureOneShot: "/one-shot", BoundedRotation: "/rotation"}[mode], func(t *testing.T) {
				sent, resetEntered, resetRelease := make(chan struct{}), make(chan struct{}), make(chan struct{})
				var release sync.Once
				defer release.Do(func() { close(resetRelease) })
				backend := &fakeEphemeralBackend{newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
					p := newFakeEphemeralProcess(idx, true)
					normal := p.onSend
					p.onSend = func(fp *fakeEphemeralProcess, text string) {
						if text == "stall" {
							close(sent)
							return
						}
						normal(fp, text)
					}
					p.onResetCtx = func(ctx context.Context) error {
						close(resetEntered)
						select {
						case <-resetRelease:
							return nil
						case <-ctx.Done():
							return ctx.Err()
						}
					}
					return p
				}}
				pool := NewEphemeralPool(EphemeralPoolOptions{Backends: map[string]Backend{BackendAgy: backend}, ScratchRoot: t.TempDir(), SweepInterval: -1})
				defer pool.Close()
				spec := AcquireSpec{Harness: BackendAgy, Mode: mode}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				budget := time.Minute
				if timeout {
					budget = time.Second
				}
				done := make(chan error, 1)
				go func() {
					_, err := pool.Execute(ctx, EphemeralRequest{Acquire: spec, Prompt: "stall", Timeout: budget})
					done <- err
				}()
				wstestutil.WaitSignal(t, "stalled turn sent", sent)
				if !timeout {
					cancel()
				}
				timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 5*time.Second)))
				defer timer.Stop()
				select {
				case err := <-done:
					want := context.Canceled
					if timeout {
						want = context.DeadlineExceeded
					}
					if !errors.Is(err, want) {
						t.Fatalf("Execute error=%v, want %v", err, want)
					}
				case <-timer.C:
					t.Fatal("Execute did not return")
				}
				wstestutil.WaitSignal(t, "recovery reset entered after caller returned", resetEntered)
				// Recovery owns the gate while the caller is already free to fall back.
				pool.mu.Lock()
				slot := pool.slots[slotKeyFor(spec)]
				pool.mu.Unlock()
				slot.gate.mu.Lock()
				locked := slot.gate.locked
				slot.gate.mu.Unlock()
				if !locked {
					t.Fatal("recovery released gate before reset")
				}
				stateDir := backend.specs[0].ephemeralStateDir
				release.Do(func() { close(resetRelease) })
				reply, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "healthy"})
				if err != nil || reply != "p1:healthy" {
					t.Fatalf("warm reply=%q, %v", reply, err)
				}
				if backend.startCount() != 1 {
					t.Fatal("successful recovery restarted process")
				}
				p := backend.procs[0]
				p.mu.Lock()
				resets, interrupts, closed := p.resets, p.interrupts, p.closed
				p.mu.Unlock()
				if resets != 1 || interrupts != 1 || closed {
					t.Fatalf("resets=%d interrupts=%d closed=%v", resets, interrupts, closed)
				}
				if _, err := os.Stat(stateDir); err != nil {
					t.Fatalf("warm state directory lost: %v", err)
				}
			})
		}
	}
}

func TestEphemeralPoolRecoveryFallback(t *testing.T) {
	t.Parallel()
	for _, failure := range []string{"interrupt-error", "interrupt-timeout", "reset-error", "reset-timeout", "reset-exit", "exit", "shutdown"} {
		t.Run(failure, func(t *testing.T) {
			sent, closed, controlDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
			backend := &fakeEphemeralBackend{newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
				p := newFakeEphemeralProcess(idx, true)
				if idx != 1 {
					return p
				}
				p.onSend = func(*fakeEphemeralProcess, string) { close(sent) }
				p.onClose = func(*fakeEphemeralProcess) { close(closed) }
				switch failure {
				case "interrupt-error":
					p.onInterrupt = func(*fakeEphemeralProcess) error { return errors.New("interrupt failed") }
				case "interrupt-timeout", "shutdown":
					p.onInterrupt = func(*fakeEphemeralProcess) error { defer close(controlDone); <-closed; return errors.New("closed") }
				case "reset-exit":
					p.onResetCtx = func(context.Context) error { return p.Close() }
				case "reset-error":
					p.resetErr = errors.New("reset failed")
				case "reset-timeout":
					p.onResetCtx = func(context.Context) error { defer close(controlDone); <-closed; return errors.New("closed") }
				case "exit":
					p.onInterrupt = func(p *fakeEphemeralProcess) error { return p.Close() }
				}
				return p
			}}
			pool := NewEphemeralPool(EphemeralPoolOptions{Backends: map[string]Backend{BackendAgy: backend}, ScratchRoot: t.TempDir(), SweepInterval: -1})
			defer pool.Close()
			// Only blocked controls wait for this budget. Completion waits below use
			// the shared scheduler-aware watchdog and make no elapsed-time assertion.
			pool.recoveryTimeout = 50 * time.Millisecond
			spec := AcquireSpec{Harness: BackendAgy, Mode: BoundedRotation}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan struct{})
			go func() { defer close(done); _, _ = pool.Execute(ctx, EphemeralRequest{Acquire: spec, Prompt: "stall"}) }()
			wstestutil.WaitSignal(t, "stalled turn", sent)
			if failure == "shutdown" {
				if err := pool.Close(); err != nil {
					t.Fatal(err)
				}
			} else {
				cancel()
			}
			wstestutil.WaitSignal(t, "caller cancellation", done)
			if failure != "shutdown" {
				reply, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "healthy"})
				if err != nil || reply != "p2:healthy" {
					t.Fatalf("replacement=%q, %v", reply, err)
				}
			}
			wstestutil.WaitSignal(t, "failed process closed", closed)
			if failure == "interrupt-timeout" || failure == "reset-timeout" || failure == "shutdown" {
				wstestutil.WaitSignal(t, "blocked control joined", controlDone)
			}
			if _, err := os.Stat(backend.specs[0].ephemeralStateDir); !os.IsNotExist(err) {
				t.Fatalf("failed process state survived: %v", err)
			}
		})
	}
}

func TestEphemeralPoolStartupBudgetBoundsHungStart(t *testing.T) {
	t.Parallel()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	backend := &fakeEphemeralBackend{}
	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends: map[string]Backend{BackendCodex: backend}, ScratchRoot: t.TempDir(), SweepInterval: -1, StartupTimeout: time.Second,
		ResolveAccountSlot: func(string, string) (string, error) { close(entered); <-release; return "/slot", nil },
	})
	defer pool.Close()
	defer once.Do(func() { close(release) })
	done := make(chan error, 1)
	go func() {
		_, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: AcquireSpec{Harness: BackendCodex, AccountSlotID: "a"}, Prompt: "test", Timeout: time.Minute})
		done <- err
	}()
	wstestutil.WaitSignal(t, "startup entered", entered)
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 5*time.Second)))
	defer timer.Stop()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("startup error=%v", err)
		}
	case <-timer.C:
		t.Fatal("startup not bounded")
	}
	rows := pool.CallLog().List("")
	if rows.OnCount != 0 || rows.ErrCount != 1 {
		t.Fatalf("startup log counts=%+v", rows)
	}
	once.Do(func() { close(release) })
	if err := pool.Close(); err != nil {
		t.Fatal(err)
	}
	if backend.startCount() != 0 {
		t.Fatal("expired preflight launched a process")
	}
}

func TestEphemeralPoolShutdownJoinsRecoveryAndWaiter(t *testing.T) {
	t.Parallel()
	sent, resetEntered := make(chan struct{}), make(chan struct{})
	backend := &fakeEphemeralBackend{newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
		p := newFakeEphemeralProcess(idx, true)
		p.onSend = func(*fakeEphemeralProcess, string) { close(sent) }
		p.onResetCtx = func(ctx context.Context) error { close(resetEntered); <-ctx.Done(); return ctx.Err() }
		return p
	}}
	pool := NewEphemeralPool(EphemeralPoolOptions{Backends: map[string]Backend{BackendClaude: backend}, ScratchRoot: t.TempDir(), SweepInterval: -1})
	defer pool.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	spec := AcquireSpec{Harness: BackendClaude, Mode: BoundedRotation}
	done := make(chan struct{})
	go func() { defer close(done); _, _ = pool.Execute(ctx, EphemeralRequest{Acquire: spec, Prompt: "stall"}) }()
	wstestutil.WaitSignal(t, "turn sent", sent)
	cancel()
	wstestutil.WaitSignal(t, "caller returned", done)
	wstestutil.WaitSignal(t, "recovery waiting for reset", resetEntered)
	waiterDone := make(chan struct{})
	var waiterErr error
	go func() {
		defer close(waiterDone)
		_, waiterErr = pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "queued"})
	}()
	wstestutil.Wait(t, "waiter queued behind recovery", func() (bool, string) {
		pool.mu.Lock()
		slot := pool.slots[slotKeyFor(spec)]
		pool.mu.Unlock()
		slot.gate.mu.Lock()
		defer slot.gate.mu.Unlock()
		return len(slot.gate.waiters) == 1, "waiting for gate enrollment"
	})
	if err := pool.Close(); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "queued caller cancelled on shutdown", waiterDone)
	if !errors.Is(waiterErr, context.Canceled) {
		t.Fatalf("queued caller error=%v", waiterErr)
	}
	if backend.startCount() != 1 {
		t.Fatal("shutdown launched a replacement process")
	}
	if !backend.procs[0].closed {
		t.Fatal("shutdown retained warm process")
	}
}
