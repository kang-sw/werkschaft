package wsagent

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func retirementPool(t *testing.T, start ephemeralBackendFunc) *EphemeralPool {
	t.Helper()
	root := t.TempDir()
	p := NewEphemeralPool(EphemeralPoolOptions{
		Backends: map[string]Backend{BackendAgy: start}, ScratchRoot: root, SweepInterval: -1,
	})
	// Exercise production timeout paths with a barrier held past both budgets.
	p.shutdownTimeout, p.recoveryTimeout = 10*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() {
		_ = p.Close()
		eventually(t, "last owner removed namespace", func() bool {
			entries, err := os.ReadDir(root)
			return err == nil && len(entries) == 0
		})
	})
	return p
}

func closeRetirementPool(t *testing.T, p *EphemeralPool, spec StartSpec) {
	t.Helper()
	ns := filepath.Dir(spec.Cwd)
	if filepath.Dir(ns) != p.scratchRoot || !strings.HasPrefix(filepath.Base(ns), ephemeralNamespacePrefix) ||
		filepath.Dir(spec.ephemeralStateDir) != ns {
		t.Fatalf("unexpected scratch layout: cwd=%q state=%q", spec.Cwd, spec.ephemeralStateDir)
	}
	payload := filepath.Join(spec.ephemeralStateDir, "in-use")
	if err := os.WriteFile(payload, []byte("active"), 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- p.Close() }()
	if err := waitValue(t, "bounded pool shutdown", done); err != nil {
		t.Fatal(err)
	}
	checkEphemeralStartup(t, p.scratchRoot, spec.Cwd, payload)
}

func executeForRetirement(p *EphemeralPool, ctx context.Context, req EphemeralRequest) <-chan error {
	done := make(chan error, 1)
	go func() { _, err := p.Execute(ctx, req); done <- err }()
	return done
}

func TestEphemeralPoolCloseBlockedSinglePhaseSend(t *testing.T) {
	blocked := newBlockedEphemeralSend()
	var spec StartSpec
	p := retirementPool(t, func(_ context.Context, s StartSpec) (Process, error) {
		spec = s
		return blocked, nil
	})
	defer close(blocked.release)
	done := executeForRetirement(p, context.Background(), EphemeralRequest{Acquire: AcquireSpec{Harness: BackendAgy}})
	wstestutil.WaitSignal(t, "single-phase Send entered", blocked.entered)
	closeRetirementPool(t, p, spec)
	if err := waitValue(t, "interrupted single-phase Execute", done); !errors.Is(err, context.Canceled) {
		t.Fatalf("Execute returned %v", err)
	}
	wstestutil.WaitSignal(t, "transport closed before Send returned", blocked.closed)
}

func TestEphemeralPoolRetiredGeneration(t *testing.T) {
	for _, stuck := range []string{"Send", "Close", "Interrupt"} {
		t.Run(stuck, func(t *testing.T) {
			blocked := newBlockedEphemeralSend()
			defer close(blocked.release)
			var first Process = blocked
			interrupted := make(chan struct{})
			req := EphemeralRequest{Acquire: AcquireSpec{Harness: BackendAgy, Mode: BoundedRotation}}
			if stuck == "Send" {
				req.ResponseStartTimeout = time.Minute
			} else {
				proc := blocked.fakeEphemeralProcess
				first = proc
				// An unbuffered event proves the single-phase Send already returned.
				proc.events = make(chan Event)
				proc.onSend = func(*fakeEphemeralProcess, string) {
					proc.events <- Event{TurnStart: true}
					close(blocked.entered)
				}
				proc.onInterrupt = func(*fakeEphemeralProcess) error {
					close(interrupted)
					if stuck == "Interrupt" {
						<-blocked.release
					}
					return io.ErrClosedPipe
				}
				proc.onClose = func(*fakeEphemeralProcess) {
					close(blocked.closed)
					if stuck == "Close" {
						<-blocked.release
					}
				}
			}
			var starts []StartSpec
			p := retirementPool(t, func(_ context.Context, spec StartSpec) (Process, error) {
				starts = append(starts, spec)
				if len(starts) == 1 {
					return first, nil
				}
				return newFakeEphemeralProcess(len(starts), true), nil
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			timers := installEphemeralPhaseTimers(p)
			done := executeForRetirement(p, ctx, req)
			wstestutil.WaitSignal(t, "turn entered", blocked.entered)
			want := context.Canceled
			if stuck == "Send" {
				waitValue(t, "phase timer", timers).fire()
				want = ErrResponseStartTimeout
			} else {
				cancel()
			}
			if err := waitValue(t, "first call returned", done); !errors.Is(err, want) {
				t.Fatalf("Execute returned %v, want %v", err, want)
			}
			if stuck != "Send" {
				wstestutil.WaitSignal(t, "interrupt entered", interrupted)
			}
			wstestutil.WaitSignal(t, "retired process closing", blocked.closed)
			next, stop := wstestutil.WaitContext(t)
			defer stop()
			reply, err := p.Execute(next, EphemeralRequest{Acquire: req.Acquire, Prompt: "fresh"})
			if err != nil || reply != "p2:fresh" {
				t.Fatalf("successor returned %q, %v", reply, err)
			}
			if len(starts) != 2 || starts[0].ephemeralStateDir == starts[1].ephemeralStateDir {
				t.Fatal("expected two generations with separate state")
			}
			closeRetirementPool(t, p, starts[0])
		})
	}
}

func TestEphemeralPoolLateStartLease(t *testing.T) {
	stream := newStreamProcess(nil, claudeProtocol{})
	stream.child = &testPipeChild{} // stop returns before the child exits.
	start := newGate(t, func() {})
	var spec StartSpec
	p := retirementPool(t, func(_ context.Context, s StartSpec) (Process, error) {
		spec = s
		start.wait()
		s.ephemeralChildStarted(stream.exited)
		return &claudeProcess{streamProcess: stream}, nil
	})
	defer stream.finish(nil)
	defer start.release()
	done := executeForRetirement(p, context.Background(), EphemeralRequest{Acquire: AcquireSpec{Harness: BackendAgy}})
	start.awaitEntered(t)
	closeRetirementPool(t, p, spec)
	if err := waitValue(t, "abandoned start", done); !errors.Is(err, context.Canceled) {
		t.Fatalf("Execute returned %v", err)
	}
	start.release()
	wstestutil.WaitSignal(t, "late process closing", stream.closing)
	if err := stream.Close(); err == nil {
		t.Fatal("stream reported success before exit")
	}
	checkEphemeralStartup(t, p.scratchRoot, spec.Cwd, spec.ephemeralStateDir)
}

func TestEphemeralPoolFailedStartChildExit(t *testing.T) {
	// No Process reaches the pool after a handshake failure. The stream's
	// registered exit signal alone must keep the child's state leased.
	var spec StartSpec
	var stream *streamProcess
	p := retirementPool(t, func(_ context.Context, s StartSpec) (Process, error) {
		cmd := exec.Command(os.Args[0], "-test.run=^$")
		cmd.Dir = s.Cwd
		cmd.Env = []string{standinOutEnv + "=" + s.ephemeralStateDir}
		child, err := startChild(s, cmd, nopMapper{}, claudeProtocol{})
		if err != nil {
			return nil, err
		}
		spec, stream = s, child
		return nil, io.ErrUnexpectedEOF
	})
	_, err := p.Execute(context.Background(), EphemeralRequest{Acquire: AcquireSpec{Harness: BackendAgy}})
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("start error = %v", err)
	}
	defer stream.Close()
	ready := filepath.Join(spec.ephemeralStateDir, "ready")
	readEventually(t, "stand-in reading stdin", func() (os.FileInfo, error) { return os.Stat(ready) })
	closeRetirementPool(t, p, spec)
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "stand-in exit", stream.exited)
}
