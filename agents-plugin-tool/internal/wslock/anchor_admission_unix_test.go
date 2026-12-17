//go:build darwin || linux

package wslock

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/unix"
)

// Keep the kernel pipe but replace the gate reader so the test controls
// backpressure, EOF and exactly which bytes reached the gate.
func admissionPipe(t *testing.T, spec AnchorSpec) (*unixAnchor, *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
	return &unixAnchor{
		Domain: &fakeDomain{identity: Identity{PID: 123}},
		spec:   spec, pipe: w,
	}, r
}

func admissionCall(t *testing.T, name string, call func() error) func() error {
	t.Helper()
	done := make(chan struct{})
	var err error
	go func() {
		err = call()
		close(done)
	}()
	return func() error {
		t.Helper()
		wstestutil.WaitSignal(t, name, done)
		return err
	}
}

func fillAdmissionPipe(t *testing.T, w *os.File) {
	t.Helper()
	raw, err := w.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var fillErr error
	if err := raw.Control(func(fd uintptr) {
		if fillErr = unix.SetNonblock(int(fd), true); fillErr != nil {
			return
		}
		// A large atomic write may fail while smaller writes still fit.
		var buf [4096]byte
		for _, size := range []int{len(buf), 1} {
			for {
				_, err := unix.Write(int(fd), buf[:size])
				if err == unix.EAGAIN {
					break
				}
				if err != nil && err != unix.EINTR {
					fillErr = err
					return
				}
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if fillErr != nil {
		t.Fatal(fillErr)
	}
}

func TestAnchorAdmissionBlockedPipe(t *testing.T) {
	for _, mode := range []string{"cancel", "abort", "close", "concurrent"} {
		t.Run(mode, func(t *testing.T) {
			a, _ := admissionPipe(t, anchorTestSpec(t, "/bin/sh"))
			fillAdmissionPipe(t, a.pipe)
			blocked := make(chan struct{})
			a.onWouldBlock = sync.OnceFunc(func() { close(blocked) })
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			admit := func() error { return a.Admit(ctx, StartGatePayload{}) }
			join := admissionCall(t, "blocked Admit returned", admit)
			wstestutil.WaitSignal(t, "Admit reached EAGAIN", blocked)

			switch mode {
			case "cancel":
				cancel()
			case "abort":
				if err := admissionCall(t, "Abort returned", a.Abort)(); err != nil {
					t.Fatal(err)
				}
			case "close":
				if err := admissionCall(t, "Close returned", a.Close)(); err != nil {
					t.Fatal(err)
				}
			case "concurrent":
				retry := admissionCall(t, "second Admit returned", admit)
				abort := admissionCall(t, "Abort returned", a.Abort)
				closeAnchor := admissionCall(t, "Close returned", a.Close)
				if err := retry(); err == nil {
					t.Error("second Admit succeeded")
				}
				if err := errors.Join(abort(), closeAnchor()); err != nil {
					t.Fatal(err)
				}
			}
			err := join()
			if mode == "cancel" {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("Admit = %v, want cancellation", err)
				}
			} else if err == nil || errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("Admit = %v, want withdrawal before deadline", err)
			}
			if a.PayloadPID() != 0 || a.pipe != nil || a.state != gateAborted {
				t.Fatalf("withdrawn gate state=%v pipe=%v pid=%d", a.state, a.pipe, a.PayloadPID())
			}
			if err := a.Abort(); err != nil {
				t.Fatalf("repeated Abort: %v", err)
			}
		})
	}
}

func TestAnchorAdmissionBrokenPipe(t *testing.T) {
	for _, stage := range []string{"message", "commit"} {
		t.Run(stage, func(t *testing.T) {
			a, r := admissionPipe(t, anchorTestSpec(t, "/bin/sh"))
			breakPipe := func() {
				if err := r.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if stage == "message" {
				breakPipe()
			} else {
				a.beforeCommit = breakPipe
			}
			if err := a.Admit(testContext(t), StartGatePayload{}); !errors.Is(err, unix.EPIPE) {
				t.Fatalf("Admit = %v, want broken pipe", err)
			}
			if a.PayloadPID() != 0 || a.pipe != nil || a.state != gateAborted {
				t.Fatalf("failed gate state=%v pipe=%v pid=%d", a.state, a.pipe, a.PayloadPID())
			}
		})
	}
}

func captureAdmission(t *testing.T, spec AnchorSpec, p StartGatePayload) (string, error) {
	t.Helper()
	a, r := admissionPipe(t, spec)
	if err := r.SetReadDeadline(wstestutil.WaitDeadline(t)); err != nil {
		t.Fatal(err)
	}
	// Drain concurrently even when the kernel pipe is smaller than 16 KiB.
	var data []byte
	read := admissionCall(t, "admission pipe EOF", func() error {
		var err error
		data, err = io.ReadAll(io.LimitReader(r, (16<<10)+1))
		return err
	})
	err := a.Admit(testContext(t), p)
	if readErr := read(); readErr != nil {
		t.Fatal(readErr)
	}
	if err != nil && a.PayloadPID() != 0 {
		t.Fatalf("failed admission published PID %d", a.PayloadPID())
	}
	return string(data), err
}

func requireRejectedAdmission(t *testing.T, s AnchorSpec, p StartGatePayload, oversized bool) {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err == nil || errors.Is(err, errGateTooLarge) != oversized {
			t.Fatalf("Admit = %v, want rejection (oversized=%v)", err, oversized)
		}
	}
	got, err := captureAdmission(t, s, p)
	check(err)
	if len(got) != 0 {
		t.Fatalf("wrote %d bytes before rejecting admission", len(got))
	}
	a := newTestAnchor(t, s).(*unixAnchor)
	check(a.Admit(testContext(t), p))
	wstestutil.WaitSignal(t, "rejected shell gate exited", a.done)
	anchorCode(t, a, 125)
	if a.PayloadPID() != 0 {
		t.Fatalf("rejected gate published PID %d", a.PayloadPID())
	}
}

func TestAnchorAdmissionMessageLimit(t *testing.T) {
	const limit = 16 << 10
	for _, kind := range []string{"unset", "inherited", "overlay"} {
		t.Run(kind, func(t *testing.T) {
			// Resolve sh through PATH so P costs more than the input name.
			s := anchorTestSpec(t, "sh", "-c", "exit 0")
			var p StartGatePayload
			var want string
			switch kind {
			case "unset":
				s.Env = append(s.Env, "PAD=old")
				value := strings.Repeat("a", limit-len("UPAD\nEpad=\nP/bin/sh\nZ\nG\n"))
				p.Env = map[string]string{"pad": value}
				want = "UPAD\nEpad=" + value + "\nP/bin/sh\nZ\nG\n"
			case "inherited":
				value := strings.Repeat("b", limit-len("P/bin/sh\nL\nG\n"))
				s.Env = append(s.Env, "line="+value)
				want = "P/bin/sh\nL" + value + "\nG\n"
			case "overlay":
				s.Env = append(s.Env, "LINE=old")
				// The shell's read variable needs a second copy of the export.
				value := strings.Repeat("c", (limit-len("ULINE\nEline=\nP/bin/sh\nL\nG\n"))/2)
				p.Env = map[string]string{"line": value}
				want = "ULINE\nEline=" + value + "\nP/bin/sh\nL" + value + "\nG\n"
			}
			got, err := captureAdmission(t, s, p)
			if err != nil || len(got) != limit || got != want {
				t.Fatalf("Admit = %v, message bytes=%d, want exact %d-byte frame", err, len(got), limit)
			}
			a := newTestAnchor(t, s).(*unixAnchor)
			if err := a.Admit(testContext(t), p); err != nil {
				t.Fatal(err)
			}
			wstestutil.WaitSignal(t, "at-limit payload exited", a.done)
			anchorCode(t, a, 0)

			// One extra resolved path byte, with identical U/E/L/Z content.
			s.Argv = []string{"cat"}
			requireRejectedAdmission(t, s, p, true)
		})
	}
}

func TestAnchorAdmissionInvalidInput(t *testing.T) {
	for _, tc := range []struct {
		name, path, inherited, key, value string
	}{
		{"key", "/bin/sh", "", "bad-key", "value"},
		{"value", "/bin/sh", "", "KEY", "bad\x00value"},
		{"line", "/bin/sh", "line=bad\nvalue", "KEY", "value"},
		{"path", "bad\npath", "", "KEY", "value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := anchorTestSpec(t, tc.path, "-c", "exit 0")
			if tc.inherited != "" {
				s.Env = append(s.Env, tc.inherited)
			}
			requireRejectedAdmission(t, s, StartGatePayload{Env: map[string]string{tc.key: tc.value}}, false)
		})
	}
}

func TestAnchorAdmissionCommitCancellation(t *testing.T) {
	for _, stage := range []string{"before", "after"} {
		t.Run(stage, func(t *testing.T) {
			s := anchorTestSpec(t, "/bin/sh", "-c", "echo $$ > started; read -r hold")
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			defer w.Close()
			s.Stdin = r
			a := newTestAnchor(t, s).(*unixAnchor)
			pid := a.Identity().PID
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()

			// Cancel synchronously at the handoff boundary, before Admit
			// can return to the controller. PID must already be observable
			// to another caller once the commit write wins.
			pidAtCancel := -1
			withdraw := func() {
				cancel()
				pidAtCancel = a.PayloadPID()
			}
			if stage == "before" {
				a.beforeCommit = withdraw
			} else {
				a.afterCommit = withdraw
			}
			err = admissionCall(t, "Admit across cancellation", func() error {
				return a.Admit(ctx, StartGatePayload{})
			})()
			marker := filepath.Join(s.Dir, "started")
			if stage == "before" {
				if !errors.Is(err, context.Canceled) || pidAtCancel != 0 || a.PayloadPID() != 0 {
					t.Fatalf("early cancel: Admit=%v PID at cancel=%d now=%d", err, pidAtCancel, a.PayloadPID())
				}
				wstestutil.WaitSignal(t, "withdrawn gate exited", a.done)
				anchorCode(t, a, 125)
				if _, err := os.Stat(marker); !os.IsNotExist(err) {
					t.Fatalf("withdrawn payload ran: stat = %v", err)
				}
				return
			}
			if err != nil || pid <= 0 || pidAtCancel != pid || a.PayloadPID() != pid {
				t.Fatalf("late cancel: Admit=%v PID at cancel=%d now=%d want=%d", err, pidAtCancel, a.PayloadPID(), pid)
			}
			if err := a.Abort(); err != nil {
				t.Fatal(err)
			}
			wstestutil.Wait(t, "committed payload running", func() (bool, string) {
				data, err := os.ReadFile(marker)
				return string(data) == strconv.Itoa(pid)+"\n", fmt.Sprintf("pid=%q err=%v", data, err)
			})
			if err := a.Fence(testContext(t)); err != nil {
				t.Fatal(err)
			}
			wstestutil.WaitSignal(t, "fenced payload exited", a.done)
			anchorCode(t, a, 128+int(unix.SIGKILL))
			if empty, err := a.Empty(); err != nil || !empty || a.PayloadPID() != pid {
				t.Fatalf("fenced domain empty=%v err=%v PID=%d want=%d", empty, err, a.PayloadPID(), pid)
			}
		})
	}
}

func TestAnchorAdmissionDescriptors(t *testing.T) {
	if os.Getenv("WSLOCK_CHECK_GATE_FDS") == "1" {
		// The runtime can reuse fd 3. Check for actual pipes on all
		// non-stdio descriptors, including any duplicated writer.
		entries, err := os.ReadDir("/dev/fd")
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			fd, err := strconv.Atoi(entry.Name())
			if err != nil || fd < 3 {
				continue
			}
			flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
			if err == unix.EBADF {
				continue // ReadDir closed its own descriptor.
			}
			if err != nil {
				t.Fatal(err)
			}
			if flags&unix.FD_CLOEXEC != 0 {
				continue // Opened by the runtime after exec.
			}
			var st unix.Stat_t
			if err := unix.Fstat(fd, &st); err != nil {
				t.Fatal(err)
			}
			if fd == 3 || st.Mode&unix.S_IFMT == unix.S_IFIFO {
				t.Fatalf("payload inherited gate descriptor %d", fd)
			}
		}
		return
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s := anchorTestSpec(t, exe, "-test.run=^TestAnchorAdmissionDescriptors$")
	s.Env = append(s.Env, "WSLOCK_CHECK_GATE_FDS=1")
	output, err := os.Create(filepath.Join(s.Dir, "descriptor-check"))
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	s.Stdout, s.Stderr = output, output
	a := newTestAnchor(t, s).(*unixAnchor)
	raw, err := a.pipe.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var flags int
	if controlErr := raw.Control(func(fd uintptr) {
		flags, err = unix.FcntlInt(fd, unix.F_GETFD, 0)
	}); controlErr != nil {
		t.Fatal(controlErr)
	}
	if err != nil || flags&unix.FD_CLOEXEC == 0 {
		t.Fatalf("gate writer flags=%#x, err=%v, want FD_CLOEXEC", flags, err)
	}
	if err := a.Admit(testContext(t), StartGatePayload{}); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "payload descriptor check exited", a.done)
	if err := a.Wait(); err != nil {
		data, _ := os.ReadFile(output.Name())
		t.Fatalf("descriptor check: %v\n%s", err, data)
	}
}

func TestAnchorAdmissionExecutableFIFO(t *testing.T) {
	s := anchorTestSpec(t, "./fifo")
	path := filepath.Join(s.Dir, "fifo")
	if err := unix.Mkfifo(path, 0700); err != nil {
		t.Fatal(err)
	}
	a := newTestAnchor(t, s).(*unixAnchor)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	// A blocking header probe would wait forever for a writer.
	join := admissionCall(t, "FIFO rejected without a writer", func() error {
		return a.Admit(ctx, StartGatePayload{})
	})
	t.Cleanup(func() {
		if t.Failed() {
			// Release a regressed blocking open before removing the FIFO.
			if f, err := os.OpenFile(path, os.O_RDWR|unix.O_NONBLOCK, 0); err == nil {
				_ = f.Close()
			}
			_ = join()
		}
	})
	err := join()
	var start *PayloadStartError
	if !errors.As(err, &start) || a.PayloadPID() != 0 {
		t.Fatalf("FIFO Admit=%v PID=%d, want start failure", err, a.PayloadPID())
	}
	wstestutil.WaitSignal(t, "FIFO gate exited", a.done)
	anchorCode(t, a, 126)
}
