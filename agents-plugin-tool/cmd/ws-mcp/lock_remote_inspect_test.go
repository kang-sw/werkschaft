package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func inspectFixtureEnv(t *testing.T, f *controllerFixture) {
	t.Helper()
	for _, entry := range f.opts.Env {
		key, value, ok := strings.Cut(entry, "=")
		if ok && strings.HasPrefix(key, "LOCK_CONTROLLER_") {
			t.Setenv(key, value)
		}
	}
}

func TestLockRemoteInspectionSnapshotFence(t *testing.T) {
	f := newControllerFixture(t)
	// Inspection requires the second attempt to queue behind the first until fenced.
	if err := os.WriteFile(f.profile, []byte(`{"lanes":{"heavy":{"max_concurrent":1}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	inspectFixtureEnv(t, f)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	controllerPut(t, filepath.Join(f.work, "tree", "source"), "contents")
	f.opts.Remote.Sync = []string{"tree"}
	firstOpts := f.opts
	firstOpts.Payload = []string{f.self, "remote-fixture", "hold"}
	first := f.start(t, firstOpts, lockRemoteControllerDeps{})
	first.out.line(t, "READY ")
	queuedOpts := f.opts
	queuedOpts.Domain = uuid.NewString()
	queued := make(chan struct{}, 1)
	queuedWakes := func(opts lockControllerOptions) *lockWakes {
		return newLockWakesSender(opts, "", func(context.Context) func(context.Context, wsdashboard.LockWakeBody) {
			return func(_ context.Context, b wsdashboard.LockWakeBody) {
				if b.Event == "queued" {
					select {
					case queued <- struct{}{}:
					default:
					}
				}
			}
		})
	}
	queuedOpts.Stdin = nil
	// The queued payload must remain queued until the explicit fence kills first.
	second := f.start(t, queuedOpts, lockRemoteControllerDeps{Wakes: queuedWakes})
	wstestutil.WaitSignal(t, "remote waiter published", queued)
	raw, err := remoteLockInspect(ctx, "build", wslockremote.Control{Type: wslockremote.ControlSnapshot}, f.opts.Remote)
	if err != nil {
		t.Fatal(err)
	}
	var lanes map[string]wslock.Snapshot
	if err = json.Unmarshal(raw, &lanes); err != nil {
		t.Fatal(err)
	}
	snap := lanes["heavy"]
	held, waiting := false, false
	var identity wslock.Identity
	for _, a := range snap.Attempts {
		if a.ID == f.opts.Domain && a.Phase == "held" {
			held = true
			identity = a.Identity
		}
		if a.ID == queuedOpts.Domain && a.Phase == "waiting" {
			waiting = true
		}
	}
	if !held || !waiting {
		t.Fatalf("snapshot=%s", raw)
	}
	_, err = remoteLockInspect(ctx, "build", wslockremote.Control{Type: wslockremote.ControlFence, Lane: "heavy", Attempt: f.opts.Domain}, f.opts.Remote)
	if err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "remote fenced domain empty", func() (bool, string) {
		d, e := wslock.OpenDomain(identity)
		if e != nil {
			return false, e.Error()
		}
		defer d.Close()
		empty, e := d.Empty()
		return empty && e == nil, fmt.Sprint(empty, e)
	})
	second.out.line(t, "{")
	second.wait(t, 0)
	// A fence may race the first controller's post-exit drain. Join without
	// constraining its payload-specific signal exit code.
	_ = spikeResult(t, "fenced controller completion", first.result)
	f.connections(t, 4) // two controllers plus one snapshot and one fence
}

func TestLockRemoteInspectionErrorsAndCancellation(t *testing.T) {
	f := newControllerFixture(t)
	inspectFixtureEnv(t, f)
	t.Setenv("LOCK_CONTROLLER_PROTOCOL", "access_denied")
	_, err := remoteLockInspect(context.Background(), "build", wslockremote.Control{Type: wslockremote.ControlFence, Lane: "heavy", Attempt: uuid.NewString()}, f.opts.Remote)
	if !errors.Is(err, wslockremote.ErrAccessDenied) || errors.Is(err, wslockremote.ErrFenceNotFound) {
		t.Fatal(err)
	}
	t.Setenv("LOCK_CONTROLLER_PROTOCOL", "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = remoteLockInspect(ctx, "build", wslockremote.Control{Type: wslockremote.ControlSnapshot}, f.opts.Remote)
	if err == nil || errors.Is(err, wslockremote.ErrFenceNotFound) {
		t.Fatal("canceled context accepted or misclassified")
	}
	// Validate exported dashboard methods before opening any SSH session.
	link := &hostedExecLink{}
	if err = link.RemoteFence(context.Background(), "build", "heavy", "not-uuid"); err == nil {
		t.Fatal("bad UUID accepted")
	}
}

func TestLockRemoteInspectionFenceNotFound(t *testing.T) {
	f := newControllerFixture(t)
	if err := os.WriteFile(f.profile, []byte(`{"lanes":{"heavy":{"max_concurrent":1}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	inspectFixtureEnv(t, f)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	// The attempt never existed on the remote host: Lock.Fence reports the
	// positive absent-attempt marker, which the worker surfaces as
	// ErrFenceNotFound and nothing else.
	_, err := remoteLockInspect(ctx, "build", wslockremote.Control{Type: wslockremote.ControlFence, Lane: "heavy", Attempt: uuid.NewString()}, f.opts.Remote)
	if !errors.Is(err, wslockremote.ErrFenceNotFound) {
		t.Fatalf("absent remote fence err=%v, want ErrFenceNotFound", err)
	}
	if errors.Is(err, wslockremote.ErrAccessDenied) {
		t.Fatalf("absent remote fence misclassified as access denied: %v", err)
	}
}

// Only the positive absent-attempt marker from Lock.Fence earns the
// fence_not_found wire code. Generic ENOENT — a raced record load or a
// domain probe joined with ErrDomainNotEmpty — must never be classified as
// absent proof.
func TestFenceAbsentProofRequiresPositiveMarker(t *testing.T) {
	l, err := wslock.New(t.TempDir(), wslock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	genuine := l.Fence(context.Background(), uuid.NewString())
	if genuine == nil || !errors.Is(genuine, os.ErrNotExist) {
		t.Fatalf("genuine absent fence err=%v, want os.ErrNotExist", genuine)
	}
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"genuine_absent", genuine, true},
		{"genuine_wrapped", fmt.Errorf("fence: %w", genuine), true},
		{"generic_enoent", fmt.Errorf("open record: %w", os.ErrNotExist), false},
		{"joined_domain_not_empty", errors.Join(wslock.ErrDomainNotEmpty, os.ErrNotExist), false},
		{"joined_generic", errors.Join(errors.New("probe"), fmt.Errorf("stat: %w", os.ErrNotExist)), false},
		{"nil", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := fenceAbsentProof(tc.err); got != tc.want {
				t.Fatalf("fenceAbsentProof(%v)=%v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// A generic worker error code on the wire never maps to ErrFenceNotFound:
// only the explicit fence_not_found code does.
func TestLockRemoteInspectionGenericWorkerErrorIsNotFenceNotFound(t *testing.T) {
	f := newControllerFixture(t)
	inspectFixtureEnv(t, f)
	t.Setenv("LOCK_CONTROLLER_PROTOCOL", "lock")
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	_, err := remoteLockInspect(ctx, "build", wslockremote.Control{Type: wslockremote.ControlFence, Lane: "heavy", Attempt: uuid.NewString()}, f.opts.Remote)
	if err == nil || errors.Is(err, wslockremote.ErrFenceNotFound) {
		t.Fatalf("generic worker error err=%v, must not be fence-not-found proof", err)
	}
}
