//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/unix"
)

// Observe the production syscall's retry request while the mux still owns
// writeMu. Signalling at entry to Write could let Close win before any I/O.
type blockedStdioRaw struct {
	syscall.RawConn
	once sync.Once
}

func (r *blockedStdioRaw) Write(write func(uintptr) bool) error {
	return r.RawConn.Write(func(fd uintptr) bool {
		done := write(fd)
		if !done {
			r.once.Do(func() { fmt.Fprintln(os.Stderr, "blocked on EAGAIN") })
		}
		return done
	})
}

type blockedStdioWriter struct {
	io.WriteCloser
	state   string
	closing atomic.Bool
}

func (w *blockedStdioWriter) Close() error {
	w.closing.Store(true)
	return w.WriteCloser.Close()
}

func (w *blockedStdioWriter) Write(p []byte) (int, error) {
	if !bytes.Contains(p, []byte(`"state":"`+w.state+`"`)) {
		return w.WriteCloser.Write(p)
	}
	// A launcher retaining a duplicate can restore the original blocking
	// mode after hello. Fill even the tail of a partially occupied pipe.
	filled, err := fillWorkerStdout()
	if err != nil || filled == 0 {
		panic(fmt.Sprintf("fill stdout: %d bytes, %v", filled, err))
	}
	fmt.Fprintln(os.Stderr, "full pipe", w.state, filled)
	if s, ok := w.WriteCloser.(*remoteWorkerStream); ok {
		s.raw = &blockedStdioRaw{RawConn: s.raw}
	} else {
		// A plain inherited file has no poll callback. Let the watchdog
		// fire against that implementation too, to reproduce a stuck join.
		fmt.Fprintln(os.Stderr, "blocked on inherited file")
	}
	n, err := w.WriteCloser.Write(p)
	// RawConn returns a poll error directly, without os.File's error mapping.
	if w.closing.Load() && n == 0 && err != nil {
		fmt.Fprintln(os.Stderr, "write returned interrupted", err)
	} else {
		fmt.Fprintln(os.Stderr, "write returned unexpectedly", n, err)
	}
	return n, err
}

func fillWorkerStdout() (total int, err error) {
	if err = unix.SetNonblock(1, true); err != nil {
		return
	}
	defer func() {
		if restore := unix.SetNonblock(1, false); restore != nil {
			err = restore
		}
	}()
	buf := make([]byte, 4096)
	for {
		n, e := unix.Write(1, buf)
		switch e {
		case nil:
			total += n
		case unix.EINTR:
		case unix.EAGAIN:
			if len(buf) == 1 {
				return total, nil
			}
			buf = buf[:1]
		default:
			return total, e
		}
	}
}

type blockedStdioClock struct{ *controllerTimerClock }
type blockedStdioTimer struct{ *controllerTimer }

func (c blockedStdioClock) NewTimer(d time.Duration) wslockremote.Timer {
	return blockedStdioTimer{c.controllerTimerClock.NewTimer(d).(*controllerTimer)}
}

func (t blockedStdioTimer) Reset(d time.Duration) bool {
	active := t.controllerTimer.Reset(d)
	t.clock.timerCh <- t.controllerTimer // The sync guard reuses its idle timer for grace.
	return active
}

// The parent controls each expiry over fd 3, independently of both mux
// directions. Leave the keepalive ticker silent throughout.
func (c blockedStdioClock) drive(state string) {
	advance := os.NewFile(3, "advance")
	defer advance.Close()
	stage := 0
	for timer := range c.timerCh {
		stage++
		timer.mu.Lock()
		d := timer.duration
		timer.mu.Unlock()
		fmt.Fprintln(os.Stderr, "timer", stage, d)
		if stage == 1 && state == "syncing" {
			continue // Allow the ordinary queue drain to complete.
		}
		if _, err := io.ReadFull(advance, make([]byte, 1)); err != nil {
			return
		}
		c.mu.Lock()
		c.now = c.now.Add(d)
		now := c.now
		c.mu.Unlock()
		select {
		case timer.ch <- now:
		case <-timer.stoppedCh:
			return
		}
		fmt.Fprintln(os.Stderr, "expired", stage, d)
		if state == "queued" || stage == 3 {
			return
		}
	}
}

func init() {
	if len(os.Args) < 3 || os.Args[1] != "lock-worker-blocked-stdio" {
		return
	}
	unix.CloseOnExec(3)
	state := os.Args[2]
	// File.Fd can change the flags being tested.
	if flags, err := unix.FcntlInt(1, unix.F_GETFL, 0); err != nil || flags&unix.O_NONBLOCK != 0 {
		panic(fmt.Sprintf("expected inherited blocking stdout, flags=%x err=%v", flags, err))
	}
	in, out, err := remoteWorkerStdio(os.Stdin, os.Stdout)
	if err != nil {
		panic(err)
	}
	fence := lockFenceDomain
	lockFenceDomain = func(ctx context.Context, d wslock.Domain) error {
		if err := fence(ctx, d); err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "fenced, payload PID", d.(wslock.Anchor).PayloadPID())
		return nil
	}
	clock := blockedStdioClock{newControllerTimerClock(time.Unix(20, 0))}
	go clock.drive(state)
	writer := &blockedStdioWriter{WriteCloser: out.(io.WriteCloser), state: state}
	os.Exit(lockRemoteWorkerWithClock(os.Args[3:], in, writer, os.Stderr, clock, 0))
}

type blockedStdioWorker struct {
	cmd     *exec.Cmd
	log     *controllerCapture
	done    <-chan struct{}
	advance *os.File
}

func startBlockedStdioWorker(t *testing.T, locks, state string, s wslockremote.Control) *blockedStdioWorker {
	t.Helper()
	nonce, err := wslockremote.NewNonce()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(s.Argv[0], "lock-worker-blocked-stdio", state, "--nonce", nonce.String(),
		"--lock-root", locks, "--profile-file", filepath.Join(locks, "absent"))
	cmd.Env = lockTestEnv(t, os.Environ())
	pipe := func() (*os.File, *os.File) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
		return r, w
	}
	reader, out := pipe()
	ticks, advance := pipe()
	in, stdin := pipe()
	log := newControllerCapture()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, log
	cmd.ExtraFiles = []*os.File{ticks}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = in.Close()
	_ = out.Close()
	_ = ticks.Close()
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	// Single waiter and unconditional cleanup registered immediately on
	// successful Start, before the fallible peer send. The passing path
	// already exited with stdout undrained, so cleanup returns without
	// draining (the blocked-stdio proof is preserved and no early drain
	// starts); only a worker still running at test end is drained so its
	// blocked write can be interrupted, fenced and reaped. Parent pipe
	// ends are closed by the pipe() cleanups after this one.
	t.Cleanup(func() {
		select {
		case <-done:
			return
		default:
		}
		if t.Failed() {
			t.Logf("worker %d before cleanup:\n%s", cmd.Process.Pid, log.String())
		}
		// On regression release the kernel write so the real
		// controller can still fence and reap its anchor.
		_ = stdin.Close()
		_ = advance.Close()
		drained := make(chan struct{})
		go func() {
			defer close(drained)
			_, _ = io.Copy(io.Discard, reader)
		}()
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		select {
		case <-done:
		case <-ctx.Done():
			_ = cmd.Process.Kill()
			wstestutil.WaitSignal(t, "worker reaped", done)
			t.Error("worker required forced cleanup")
		}
		_ = reader.Close()
		wstestutil.WaitSignal(t, "cleanup drain joined", drained)
	})
	// Send only. Starting the peer read loop would drain the pipe.
	peer := wslockremote.NewConn(reader, stdin, nonce, wslockremote.ConnOptions{})
	if err := peer.SendControl(s); err != nil {
		t.Fatal(err)
	}

	return &blockedStdioWorker{cmd, log, done, advance}
}

func (w *blockedStdioWorker) await(t *testing.T, event string) {
	t.Helper()
	wstestutil.Wait(t, event, func() (bool, string) {
		select {
		case <-w.done:
			t.Fatalf("worker exited before %s: %s", event, w.log.String())
		default:
		}
		trace := w.log.String()
		return strings.Contains(trace, event), trace
	})
}

func TestLockRemoteWorkerBlockedStdio(t *testing.T) {
	for _, tc := range []struct{ name, state, failure string }{
		{"queued", "queued", "draining queued snapshot"},
		{"sync", "syncing", "sync stalled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			locks := filepath.Join(root, "locks")
			s := remoteStart(t, filepath.Join(root, "remote"), "key", "p1", "hold-env", 0)
			s.Transport, s.StdinOpen = wslockremote.SyncDriverTar, false
			marker := filepath.Join(root, "ran")
			s.Env["REMOTE_FIXTURE_FILE"] = marker
			controllerPut(t, filepath.Join(s.RemoteRoot, ".ws-prune-last"), "")
			var holder *localLockAttempt
			if tc.state == "queued" {
				holder = startLocalLockAttempt(t, locks, 0, "hold", lockControllerHooks{})
				holder.out.line(t, "READY ")
			}

			w := startBlockedStdioWorker(t, locks, tc.state, s)
			w.await(t, "blocked on ")
			if holder != nil {
				holder.stop <- os.Interrupt
				holder.wait(t, lockSignalCode(os.Interrupt), wslock.OutcomeStopped)
			}
			w.await(t, "timer 1 3s\n")
			if tc.state == "syncing" {
				w.await(t, "timer 2 5m0s\n")
			}
			snap, err := lockObserver(t, locks, s.Lane).Snapshot(context.Background())
			if err != nil || len(snap.Attempts) != 1 {
				t.Fatalf("snapshot=%+v err=%v", snap, err)
			}
			held := snap.Attempts[0]
			if held.ID != s.Domain || held.Phase != "held" || held.Liveness != wslock.Alive {
				t.Fatalf("expected live worker holding the slot: %+v", held)
			}
			claim := filepath.Join(locks, s.Lane, ".tmp", s.Domain+".queue-claimed")
			if _, err := os.Stat(claim); err != nil {
				t.Fatal(err)
			}
			fire := func() {
				t.Helper()
				if strings.Contains(w.log.String(), "write returned") {
					t.Fatalf("write completed before expiry: %s", w.log.String())
				}
				if _, err := w.advance.Write([]byte{1}); err != nil {
					t.Fatal(err)
				}
			}
			fire()
			if tc.state == "syncing" {
				w.await(t, "timer 3 3s\n")
				fire()
			}
			wstestutil.WaitSignal(t, "worker exit with stdout undrained", w.done)
			trace := w.log.String()
			if w.cmd.ProcessState.ExitCode() != 1 || !strings.Contains(trace, tc.failure) ||
				!strings.Contains(trace, context.DeadlineExceeded.Error()) || !strings.Contains(trace, "blocked on EAGAIN") ||
				!strings.Contains(trace, "write returned interrupted ") || !strings.Contains(trace, "fenced, payload PID 0\n") {
				t.Fatalf("expected interrupted write and pre-payload failure, worker %v: %s", w.cmd.ProcessState, trace)
			}
			checkAdmissionRecord(t, locks, s.Lane, s.Domain, false)
			if _, err := os.Stat(claim); !os.IsNotExist(err) {
				t.Fatalf("claim after worker exit: %v", err)
			}
			remoteDomainEmpty(t, held.Identity)
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("payload marker: %v", err)
			}

			slot := -1
			next := startLocalLockAttempt(t, locks, 0, "0", lockControllerHooks{
				Acquired: func(l *wslock.Lease) { slot = l.Slot },
			})
			next.wait(t, 0, wslock.OutcomePass)
			if slot != held.Slot {
				t.Fatalf("successor acquired slot %d, want %d", slot, held.Slot)
			}
		})
	}
}
