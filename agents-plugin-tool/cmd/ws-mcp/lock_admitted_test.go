package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// lockAdmittedPipe mirrors one remote worker stream: a parent-owned *os.File
// write end handed to the anchor, drained by a reader that ends only on EOF.
type lockAdmittedPipe struct {
	w    *os.File
	got  string
	done chan struct{}
}

func newLockAdmittedPipe(t *testing.T) *lockAdmittedPipe {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	p := &lockAdmittedPipe{w: w, done: make(chan struct{})}
	go func() {
		defer close(p.done)
		defer r.Close()
		b, _ := io.ReadAll(r)
		p.got = string(b)
	}()
	// Safety net so a failed assertion cannot strand the reader.
	t.Cleanup(func() { _ = w.Close(); <-p.done })
	return p
}

// eof waits for the reader's EOF; got is safe to read afterwards.
func (p *lockAdmittedPipe) eof(t *testing.T, condition string) string {
	t.Helper()
	wstestutil.WaitSignal(t, condition, p.done)
	return p.got
}

func runLockAdmittedAttempt(t *testing.T, payload []string, out, errOut *lockAdmittedPipe, hooks lockControllerHooks) (int, *controllerCapture) {
	t.Helper()
	root := t.TempDir()
	diagnostic := newControllerCapture()
	hooks.Diagnostic = diagnostic
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, time.Minute))
	defer cancel()
	code := runLockControllerCore(ctx, lockControllerOptions{
		Domain: uuid.NewString(), Lane: "default", LockRoot: root, ProfileFile: filepath.Join(root, "absent"),
		Env: os.Environ(), Cwd: root, Payload: payload, Stdout: out.w, Stderr: errOut.w,
	}, nil, hooks)
	return code, diagnostic
}

// Regression (B1): parent write ends must stay valid until Admit, because the
// Windows anchor creates the payload there. Closing them from Admitted alone
// must still deliver payload output and EOF, including when Admit itself fails.
func TestLockControllerAdmittedClosesStdioAfterPayloadStart(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		payload []string
		code    int
		stderr  string
	}{
		{name: "started", payload: []string{self, "lock-p1-exit", "0"}, code: 0, stderr: "payload stderr"},
		{name: "lookup failure", payload: []string{"missing-lock-admitted-payload"}, code: 127},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, errOut := newLockAdmittedPipe(t), newLockAdmittedPipe(t)
			var admitted atomic.Int32
			var admittedEarly atomic.Bool
			code, diagnostic := runLockAdmittedAttempt(t, tc.payload, out, errOut, lockControllerHooks{
				BeforeRun: func(context.Context) error {
					admittedEarly.Store(admitted.Load() != 0)
					return nil
				},
				Admitted: func() {
					admitted.Add(1)
					_ = out.w.Close()
					_ = errOut.w.Close()
				},
			})
			if code != tc.code {
				t.Fatalf("code=%d want=%d diagnostic=%s", code, tc.code, diagnostic.String())
			}
			if got := admitted.Load(); got != 1 || admittedEarly.Load() {
				t.Fatalf("Admitted calls=%d early=%v, want exactly one after BeforeRun", got, admittedEarly.Load())
			}
			stdout := out.eof(t, "stdout EOF after Admitted close")
			stderr := errOut.eof(t, "stderr EOF after Admitted close")
			if stdout != "" || !strings.Contains(stderr, tc.stderr) {
				t.Fatalf("stdout=%q stderr=%q want stderr containing %q", stdout, stderr, tc.stderr)
			}
		})
	}
}

// Pre-admission exits never call Admitted; the caller's own close after the
// controller returns must still reach EOF because the fenced anchor kept no copy.
func TestLockControllerAdmittedSkippedBeforeAdmission(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out, errOut := newLockAdmittedPipe(t), newLockAdmittedPipe(t)
	var admitted atomic.Int32
	refused := errors.New("refused before admission")
	code, diagnostic := runLockAdmittedAttempt(t, []string{self, "lock-p1-exit", "0"}, out, errOut, lockControllerHooks{
		BeforeRun: func(context.Context) error { return refused },
		Admitted:  func() { admitted.Add(1) },
	})
	if code != 3 || !strings.Contains(diagnostic.String(), refused.Error()) {
		t.Fatalf("code=%d diagnostic=%s", code, diagnostic.String())
	}
	if got := admitted.Load(); got != 0 {
		t.Fatalf("Admitted calls=%d, want 0", got)
	}
	_ = out.w.Close()
	_ = errOut.w.Close()
	stdout := out.eof(t, "stdout EOF after pre-admission close")
	stderr := errOut.eof(t, "stderr EOF after pre-admission close")
	if stdout != "" || stderr != "" {
		t.Fatalf("payload never admitted, got stdout=%q stderr=%q", stdout, stderr)
	}
}
