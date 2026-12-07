package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func init() {
	if len(os.Args) == 3 && os.Args[1] == "lock-p1-exit" {
		code, _ := strconv.Atoi(os.Args[2])
		fmt.Fprint(os.Stderr, "payload stderr")
		os.Exit(code)
	}
}

type localLockAttempt struct {
	opts        lockControllerOptions
	out, stderr *controllerCapture
	done        chan struct{}
	code        int
	stop        chan os.Signal
}

func startLocalLockAttempt(t *testing.T, root string, timeout time.Duration, mode string, hooks lockControllerHooks) *localLockAttempt {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	a := &localLockAttempt{out: newControllerCapture(), stderr: newControllerCapture(), done: make(chan struct{}), stop: make(chan os.Signal, 1)}
	a.opts = lockControllerOptions{Domain: uuid.NewString(), Lane: "p1", LockRoot: root, ProfileFile: filepath.Join(root, "absent"), Executable: self, Env: os.Environ(), Timeout: timeout,
		Payload: []string{self, "remote-fixture", mode, "0"}, Stdout: a.out, Stderr: a.stderr}
	if mode == "124" || mode == "0" {
		a.opts.Payload = []string{self, "lock-p1-exit", mode}
	}
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, time.Minute))
	go func() { a.code = runLockControllerCore(ctx, a.opts, a.stop, hooks); close(a.done) }()
	t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "local controller joined", a.done) })
	return a
}

func (a *localLockAttempt) wait(t *testing.T, code int, outcome string) {
	t.Helper()
	wstestutil.WaitSignal(t, "local controller completed", a.done)
	trailer := wslock.FormatResult(a.opts.Domain, outcome, code, nil)
	if a.code != code || !strings.HasSuffix(a.stderr.String(), trailer) {
		t.Fatalf("exit=%d want=%d stderr=%q trailer=%q", a.code, code, a.stderr.String(), trailer)
	}
}

func localLockIdentity(t *testing.T, a *localLockAttempt, phase string) wslock.Identity {
	t.Helper()
	l, err := wslock.New(filepath.Join(a.opts.LockRoot, a.opts.Lane), wslock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var identity wslock.Identity
	wstestutil.Wait(t, "local lock "+phase, func() (bool, string) {
		snap, err := l.Snapshot(context.Background())
		if err != nil {
			return false, err.Error()
		}
		for _, attempt := range snap.Attempts {
			if attempt.ID == a.opts.Domain && attempt.Phase == phase {
				identity = attempt.Identity
				return true, fmt.Sprint(attempt)
			}
		}
		return false, fmt.Sprint(snap.Attempts)
	})
	return identity
}

func assertLocalLockEmpty(t *testing.T, a *localLockAttempt, identity wslock.Identity) {
	t.Helper()
	d, err := wslock.OpenDomain(identity)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if empty, err := d.Empty(); err != nil || !empty {
		t.Fatalf("domain empty=%v err=%v", empty, err)
	}
	l, err := wslock.New(filepath.Join(a.opts.LockRoot, a.opts.Lane), wslock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	snap, err := l.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, attempt := range snap.Attempts {
		if attempt.ID == a.opts.Domain {
			t.Fatalf("released entry remains: %+v", attempt)
		}
	}
}

func TestLockControllerTimeoutAndHandoff(t *testing.T) {
	for _, mode := range []string{"hold", "tree"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			// The hook establishes queue contention before starting the holder's own
			// execution timeout; it is also excluded from the execution clock.
			acquired, run := make(chan struct{}), make(chan struct{})
			first := startLocalLockAttempt(t, root, 2*time.Second, mode, lockControllerHooks{BeforeRun: func(ctx context.Context) error {
				close(acquired)
				select {
				case <-run:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}})
			wstestutil.WaitSignal(t, "holder acquired before run", acquired)
			firstID := localLockIdentity(t, first, "held")
			next := startLocalLockAttempt(t, root, time.Second, "hold", lockControllerHooks{})
			localLockIdentity(t, next, "waiting")
			close(run)
			first.out.line(t, "READY ")
			first.wait(t, 124, wslock.OutcomeTimeout)
			// READY proves a waiter queued longer than its own timeout reached payload
			// start. A queue-wide deadline would have withdrawn it before handoff.
			next.out.line(t, "READY ")
			nextID := localLockIdentity(t, next, "held")
			assertLocalLockEmpty(t, first, firstID)
			next.wait(t, 124, wslock.OutcomeTimeout)
			assertLocalLockEmpty(t, next, nextID)
		})
	}
}

func TestLockControllerPayload124IsFail(t *testing.T) {
	a := startLocalLockAttempt(t, t.TempDir(), time.Minute, "124", lockControllerHooks{})
	a.wait(t, 124, wslock.OutcomeFail)
	if !strings.HasPrefix(a.stderr.String(), "payload stderr") {
		t.Fatal(a.stderr.String())
	}
}

func TestLockControllerStopOutcomes(t *testing.T) {
	root := t.TempDir()
	running := startLocalLockAttempt(t, root, 0, "tree", lockControllerHooks{})
	running.out.line(t, "READY ")
	runningID := localLockIdentity(t, running, "held")
	queued := startLocalLockAttempt(t, root, 0, "hold", lockControllerHooks{})
	queuedID := localLockIdentity(t, queued, "waiting")
	queued.stop <- os.Interrupt
	queued.wait(t, lockSignalCode(os.Interrupt), wslock.OutcomeCancelled)
	assertLocalLockEmpty(t, queued, queuedID)
	running.stop <- os.Interrupt
	running.wait(t, lockSignalCode(os.Interrupt), wslock.OutcomeStopped)
	assertLocalLockEmpty(t, running, runningID)
}

func TestLockControllerResultHookAndUsage(t *testing.T) {
	called := make(chan string, 1)
	a := startLocalLockAttempt(t, t.TempDir(), 0, "0", lockControllerHooks{Result: func(outcome string, code int) { called <- fmt.Sprintf("%s/%d", outcome, code) }})
	wstestutil.WaitSignal(t, "hook controller completed", a.done)
	if got := spikeResult(t, "result hook", called); got != "pass/0" || strings.Contains(a.stderr.String(), "ws-mcp lock[") {
		t.Fatalf("hook=%s stderr=%s", got, a.stderr.String())
	}
	for _, duration := range []string{"-1s", "168h1ns"} {
		stderr := newControllerCapture()
		domain := uuid.NewString()
		code := lockMain([]string{"--domain", domain, "--timeout", duration, "--", "unused"}, nil, io.Discard, stderr)
		if code != 2 || !strings.HasSuffix(stderr.String(), wslock.FormatResult(domain, wslock.OutcomeFail, 2, nil)) {
			t.Fatalf("duration=%s code=%d stderr=%s", duration, code, stderr.String())
		}
	}
}

func TestLockControllerTimeoutCLI(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root, domain := t.TempDir(), uuid.NewString()
	out, stderr := newControllerCapture(), newControllerCapture()
	done := make(chan struct{})
	var code int
	go func() {
		code = lockMain([]string{"--domain", domain, "--timeout", "300ms", "--lock-root", root, "--profile-file", filepath.Join(root, "absent"), "--", self, "remote-fixture", "hold", "0"}, nil, out, stderr)
		close(done)
	}()
	wstestutil.WaitSignal(t, "CLI payload timeout", done)
	if code != 124 || !strings.HasSuffix(stderr.String(), wslock.FormatResult(domain, wslock.OutcomeTimeout, 124, nil)) {
		t.Fatalf("code=%d stderr=%s", code, stderr.String())
	}
}

func TestLockControllerStopAfterAcquisitionBeforePayload(t *testing.T) {
	acquired := make(chan struct{})
	a := startLocalLockAttempt(t, t.TempDir(), 0, "hold", lockControllerHooks{BeforeRun: func(ctx context.Context) error {
		close(acquired)
		<-ctx.Done()
		return ctx.Err()
	}})
	wstestutil.WaitSignal(t, "acquired before stop", acquired)
	identity := localLockIdentity(t, a, "held")
	a.stop <- os.Interrupt
	a.wait(t, lockSignalCode(os.Interrupt), wslock.OutcomeStopped)
	assertLocalLockEmpty(t, a, identity)
	if a.out.String() != "" {
		t.Fatalf("payload ran: %s", a.out.String())
	}
}
