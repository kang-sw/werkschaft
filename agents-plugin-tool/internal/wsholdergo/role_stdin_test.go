package wsholdergo

import (
	"context"
	"fmt"
	"io"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type blockingInput struct {
	mu      sync.Mutex
	data    []byte
	closed  bool
	release chan struct{}
	closedC chan struct{}
	writing chan struct{}
	onceR   sync.Once
	onceC   sync.Once
	onceW   sync.Once
}

func newBlockingInput() *blockingInput {
	return &blockingInput{
		release: make(chan struct{}),
		closedC: make(chan struct{}),
		writing: make(chan struct{}),
	}
}

func (p *blockingInput) unblock() {
	p.onceR.Do(func() { close(p.release) })
}

func (p *blockingInput) Write(b []byte) (int, error) {
	p.onceW.Do(func() { close(p.writing) })
	select {
	case <-p.release:
	case <-p.closedC:
		return 0, io.ErrClosedPipe
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return 0, io.ErrClosedPipe
	}
	p.data = append(p.data, b...)
	return len(b), nil
}

func (p *blockingInput) Close() error {
	p.mu.Lock()
	p.closed = true
	p.onceC.Do(func() { close(p.closedC) })
	p.mu.Unlock()
	return nil
}

func (p *blockingInput) snapshot() (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return string(p.data), p.closed
}

type blockingProcess struct {
	*fakeProcess
	stdin *blockingInput
}

func newBlockingProcess() *blockingProcess {
	return &blockingProcess{
		fakeProcess: newProcess(),
		stdin:       newBlockingInput(),
	}
}

func (p *blockingProcess) Stdin() io.WriteCloser { return p.stdin }

func assertStdinInvariant(t *testing.T, s *Service) (total, execBytes, nonExecBytes int) {
	t.Helper()
	s.mu.Lock()
	total, execBytes, nonExecBytes = s.stdinBytes, s.execStdin, s.nonExecStdin
	s.mu.Unlock()
	if total != execBytes+nonExecBytes {
		t.Fatalf("stdin invariant violated: stdinBytes=%d != execStdin=%d + nonExecStdin=%d", total, execBytes, nonExecBytes)
	}
	return total, execBytes, nonExecBytes
}

func TestRoleStdinLimitsNormalization(t *testing.T) {
	n, err := (Limits{}).normalized()
	if err != nil {
		t.Fatalf("default limits failed: %v", err)
	}
	if n.ExecStdinBytes != 8<<20 || n.NonExecStdinBytes != 8<<20 || n.StdinBytes != 16<<20 {
		t.Fatalf("unexpected defaults: %+v", n)
	}

	small, err := (Limits{ChildStdinBytes: 4, StdinBytes: 4}).normalized()
	if err != nil {
		t.Fatalf("small limits failed: %v", err)
	}
	if small.ChildStdinBytes != 4 || small.StdinBytes != 4 || small.ExecStdinBytes != 8<<20 || small.NonExecStdinBytes != 8<<20 {
		t.Fatalf("unexpected small normalization: %+v", small)
	}

	for _, limits := range []Limits{
		{ExecStdinBytes: -1},
		{NonExecStdinBytes: -1},
		{ExecStdinBytes: 8<<20 + 1},
		{NonExecStdinBytes: 8<<20 + 1},
	} {
		_, err := NewService(Options{Endpoint: endpoint(), Limits: limits})
		code(t, err, "invalid_limits")
	}
}

func TestRoleStdinIsolationExecAndNonExec(t *testing.T) {
	runCase := func(t *testing.T, saturateKind, otherKind string) {
		t.Helper()
		entered, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		t.Cleanup(func() { once.Do(func() { close(release) }) })

		s := testService(t, Options{
			Limits: Limits{
				ChildStdinBytes:   4,
				ExecStdinBytes:    4,
				NonExecStdinBytes: 4,
				StdinBytes:        16,
			},
			Starter: StartFunc(func(_ context.Context, spec SpawnSpec) (Process, error) {
				if spec.Kind == saturateKind {
					close(entered)
					<-release
				}
				return newProcess(), nil
			}),
		})
		c := testClient(t, s)
		ctx := testContext(t)

		satID, err := c.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		satSpec := fakeSpec(t, satID)
		satSpec.Kind = saturateKind
		satSpec.Input = []byte("12")

		spawned := make(chan struct{})
		var spawnErr error
		go func() { _, spawnErr = c.Spawn(ctx, satSpec); close(spawned) }()
		wstestutil.WaitSignal(t, "saturated child pending in starter", entered)

		fSat, err := c.Attach(ctx, satID, 0)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := c.Stdin(ctx, satID, fSat.AttachmentEpoch, []byte("34"), false); err != nil || n != 2 {
			t.Fatalf("fill role bucket: n=%d err=%v", n, err)
		}
		assertStdinInvariant(t, s)

		// Same role via stdin RPC must be rejected with capacity.
		if n, err := c.Stdin(ctx, satID, fSat.AttachmentEpoch, []byte("5"), false); err == nil || n != 0 {
			t.Fatalf("expected capacity refusal on saturated role stdin, got n=%d err=%v", n, err)
		} else {
			code(t, err, "capacity")
		}

		// Same role via spawn Input on a second child must also be rejected with capacity.
		satID2, err := c.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		satSpec2 := fakeSpec(t, satID2)
		satSpec2.Kind = saturateKind
		satSpec2.Input = []byte("x")
		_, err = c.Spawn(ctx, satSpec2)
		code(t, err, "capacity")

		// Opposite role must still be able to spawn with Input and queue stdin up to its own 4-byte cap.
		otherID, err := c.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		otherSpec := fakeSpec(t, otherID)
		otherSpec.Kind = otherKind
		otherSpec.Input = []byte("ab")
		if _, err := c.Spawn(ctx, otherSpec); err != nil {
			t.Fatalf("opposite role spawn failed while %s saturated: %v", saturateKind, err)
		}
		fOther, err := c.Attach(ctx, otherID, 0)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := c.Stdin(ctx, otherID, fOther.AttachmentEpoch, []byte("cd"), true); err != nil || n != 2 {
			t.Fatalf("opposite role stdin failed: n=%d err=%v", n, err)
		}

		once.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "saturated child launch completes", spawned)
		if spawnErr != nil {
			t.Fatal(spawnErr)
		}
		if _, err := c.Stdin(ctx, satID, fSat.AttachmentEpoch, nil, true); err != nil {
			t.Fatal(err)
		}

		wstestutil.Wait(t, "all stdin drained and counters zeroed", func() (bool, string) {
			total, ex, nonEx := assertStdinInvariant(t, s)
			return total == 0 && ex == 0 && nonEx == 0, fmt.Sprintf("total=%d exec=%d nonExec=%d", total, ex, nonEx)
		})
	}

	t.Run("exec_saturated_does_not_block_lead", func(t *testing.T) {
		runCase(t, "exec", "lead")
	})
	t.Run("worker_saturated_does_not_block_exec", func(t *testing.T) {
		runCase(t, "worker", "exec")
	})
}

func TestRoleStdinAggregateBoundStillEnforced(t *testing.T) {
	execProc := newBlockingProcess()
	leadProc := newBlockingProcess()
	t.Cleanup(func() {
		execProc.stdin.unblock()
		leadProc.stdin.unblock()
		execProc.finish()
		leadProc.finish()
	})

	s := testService(t, Options{
		Limits: Limits{
			ChildStdinBytes:   8,
			ExecStdinBytes:    4,
			NonExecStdinBytes: 4,
			StdinBytes:        6,
		},
		Starter: StartFunc(func(_ context.Context, spec SpawnSpec) (Process, error) {
			if spec.Kind == "exec" {
				return execProc, nil
			}
			return leadProc, nil
		}),
	})
	c := testClient(t, s)
	ctx := testContext(t)

	execID, err := c.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	execSpec := fakeSpec(t, execID)
	execSpec.Kind = "exec"
	execSpec.Input = []byte("1234")
	if _, err := c.Spawn(ctx, execSpec); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "exec inputLoop blocked in Write", execProc.stdin.writing)

	// Role cap (4) binds before ChildStdinBytes (8) and aggregate StdinBytes (6).
	fExec, err := c.Attach(ctx, execID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := c.Stdin(ctx, execID, fExec.AttachmentEpoch, []byte("5"), false); err == nil || n != 0 {
		t.Fatalf("expected role cap refusal, got n=%d err=%v", n, err)
	} else {
		code(t, err, "capacity")
	}

	// Non-exec can still take 2 bytes (aggregate 4 + 2 == 6).
	leadID, err := c.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	leadSpec := fakeSpec(t, leadID)
	leadSpec.Kind = "lead"
	leadSpec.Input = []byte("ab")
	if _, err := c.Spawn(ctx, leadSpec); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "lead inputLoop blocked in Write", leadProc.stdin.writing)

	total, ex, nonEx := assertStdinInvariant(t, s)
	if total != 6 || ex != 4 || nonEx != 2 {
		t.Fatalf("unexpected stdin counters: total=%d exec=%d nonExec=%d", total, ex, nonEx)
	}

	// Aggregate StdinBytes (6) must refuse even though nonExecStdin (2) < NonExecStdinBytes (4).
	fLead, err := c.Attach(ctx, leadID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := c.Stdin(ctx, leadID, fLead.AttachmentEpoch, []byte("c"), false); err == nil || n != 0 {
		t.Fatalf("expected aggregate cap refusal on stdin, got n=%d err=%v", n, err)
	} else {
		code(t, err, "capacity")
	}

	workerID, err := c.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	workerSpec := fakeSpec(t, workerID)
	workerSpec.Kind = "worker"
	workerSpec.Input = []byte("x")
	_, err = c.Spawn(ctx, workerSpec)
	code(t, err, "capacity")

	execProc.stdin.unblock()
	leadProc.stdin.unblock()
	wstestutil.Wait(t, "drained aggregate test counters to zero", func() (bool, string) {
		tot, e, ne := assertStdinInvariant(t, s)
		return tot == 0 && e == 0 && ne == 0, fmt.Sprintf("total=%d exec=%d nonExec=%d", tot, e, ne)
	})
}

func TestRoleStdinDrainAndExitRelease(t *testing.T) {
	t.Run("drain_via_input_loop", func(t *testing.T) {
		execProc := newBlockingProcess()
		workerProc := newBlockingProcess()
		t.Cleanup(func() {
			execProc.stdin.unblock()
			workerProc.stdin.unblock()
			execProc.finish()
			workerProc.finish()
		})

		s := testService(t, Options{
			Limits: Limits{
				ChildStdinBytes:   8,
				ExecStdinBytes:    8,
				NonExecStdinBytes: 8,
				StdinBytes:        16,
			},
			Starter: StartFunc(func(_ context.Context, spec SpawnSpec) (Process, error) {
				if spec.Kind == "exec" {
					return execProc, nil
				}
				return workerProc, nil
			}),
		})
		c := testClient(t, s)
		ctx := testContext(t)

		execID, err := c.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		execSpec := fakeSpec(t, execID)
		execSpec.Kind = "exec"
		execSpec.Input = []byte("123")
		if _, err := c.Spawn(ctx, execSpec); err != nil {
			t.Fatal(err)
		}
		wstestutil.WaitSignal(t, "exec inputLoop blocked in Write", execProc.stdin.writing)

		workerID, err := c.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		workerSpec := fakeSpec(t, workerID)
		workerSpec.Kind = "worker"
		workerSpec.Input = []byte("ab")
		if _, err := c.Spawn(ctx, workerSpec); err != nil {
			t.Fatal(err)
		}
		wstestutil.WaitSignal(t, "worker inputLoop blocked in Write", workerProc.stdin.writing)

		fExec, err := c.Attach(ctx, execID, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Stdin(ctx, execID, fExec.AttachmentEpoch, []byte("45"), true); err != nil {
			t.Fatal(err)
		}
		fWorker, err := c.Attach(ctx, workerID, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Stdin(ctx, workerID, fWorker.AttachmentEpoch, []byte("cde"), true); err != nil {
			t.Fatal(err)
		}

		total, ex, nonEx := assertStdinInvariant(t, s)
		if total != 10 || ex != 5 || nonEx != 5 {
			t.Fatalf("unexpected queued counters: total=%d exec=%d nonExec=%d", total, ex, nonEx)
		}

		execProc.stdin.unblock()
		wstestutil.Wait(t, "exec stdin drained while worker remains queued", func() (bool, string) {
			data, closed := execProc.stdin.snapshot()
			tot, e, ne := assertStdinInvariant(t, s)
			return closed && data == "12345" && tot == 5 && e == 0 && ne == 5, fmt.Sprintf("data=%q closed=%v total=%d exec=%d nonExec=%d", data, closed, tot, e, ne)
		})

		workerProc.stdin.unblock()
		wstestutil.Wait(t, "worker stdin drained and all counters zeroed", func() (bool, string) {
			data, closed := workerProc.stdin.snapshot()
			tot, e, ne := assertStdinInvariant(t, s)
			return closed && data == "abcde" && tot == 0 && e == 0 && ne == 0, fmt.Sprintf("data=%q closed=%v total=%d exec=%d nonExec=%d", data, closed, tot, e, ne)
		})
	})

	t.Run("release_on_child_exit_clearInputLocked", func(t *testing.T) {
		execProc := newBlockingProcess()
		leadProc := newBlockingProcess()
		t.Cleanup(func() {
			execProc.stdin.unblock()
			leadProc.stdin.unblock()
			execProc.finish()
			leadProc.finish()
		})

		s := testService(t, Options{
			Limits: Limits{
				ChildStdinBytes:   8,
				ExecStdinBytes:    8,
				NonExecStdinBytes: 8,
				StdinBytes:        16,
			},
			Starter: StartFunc(func(_ context.Context, spec SpawnSpec) (Process, error) {
				if spec.Kind == "exec" {
					return execProc, nil
				}
				return leadProc, nil
			}),
		})
		c := testClient(t, s)
		ctx := testContext(t)

		execID, err := c.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		execSpec := fakeSpec(t, execID)
		execSpec.Kind = "exec"
		execSpec.Input = []byte("123")
		if _, err := c.Spawn(ctx, execSpec); err != nil {
			t.Fatal(err)
		}
		wstestutil.WaitSignal(t, "exec inputLoop blocked in Write", execProc.stdin.writing)

		leadID, err := c.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		leadSpec := fakeSpec(t, leadID)
		leadSpec.Kind = "lead"
		leadSpec.Input = []byte("ab")
		if _, err := c.Spawn(ctx, leadSpec); err != nil {
			t.Fatal(err)
		}
		wstestutil.WaitSignal(t, "lead inputLoop blocked in Write", leadProc.stdin.writing)

		fExec, err := c.Attach(ctx, execID, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Stdin(ctx, execID, fExec.AttachmentEpoch, []byte("45"), false); err != nil {
			t.Fatal(err)
		}
		fLead, err := c.Attach(ctx, leadID, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Stdin(ctx, leadID, fLead.AttachmentEpoch, []byte("cd"), false); err != nil {
			t.Fatal(err)
		}

		total, ex, nonEx := assertStdinInvariant(t, s)
		if total != 9 || ex != 5 || nonEx != 4 {
			t.Fatalf("unexpected queued counters: total=%d exec=%d nonExec=%d", total, ex, nonEx)
		}

		execProc.finish()
		waitState(t, s, execID, "exited")
		total, ex, nonEx = assertStdinInvariant(t, s)
		if total != 4 || ex != 0 || nonEx != 4 {
			t.Fatalf("exec exit did not release exec bucket cleanly: total=%d exec=%d nonExec=%d", total, ex, nonEx)
		}

		leadProc.finish()
		waitState(t, s, leadID, "exited")
		total, ex, nonEx = assertStdinInvariant(t, s)
		if total != 0 || ex != 0 || nonEx != 0 {
			t.Fatalf("lead exit did not release non-exec bucket cleanly: total=%d exec=%d nonExec=%d", total, ex, nonEx)
		}
	})
}
