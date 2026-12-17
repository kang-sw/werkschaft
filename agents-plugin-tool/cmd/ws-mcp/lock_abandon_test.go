package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestLockControllerAbnormalExitClosesLockHandles(t *testing.T) {
	defer installLockProofFault(errors.New("ambiguous"), nil)()
	telemetryDaemonEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	root := wstestutil.CanonicalTempDir(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(root, "profile.json")
	controllerPut(t, profile, `{"lanes":{"default":{"max_concurrent":1}}}`)
	diag := newControllerCapture()
	opts := lockControllerOptions{
		Domain:      uuid.NewString(),
		Lane:        "default",
		LockRoot:    root,
		ProfileFile: profile,
		Executable:  self,
		Env:         os.Environ(),
		Payload:     []string{self, "remote-fixture", "hold-env", "0"},
		Stdout:      io.Discard,
		Stderr:      diag,
	}

	var lock *wslock.Lock
	var lease *wslock.Lease
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()

	code := runLockControllerCore(ctx, opts, nil, lockControllerHooks{
		RetainResult: true,
		Waiting: func(_ context.Context, l *wslock.Lock, _ wslockremote.Clock) func() error {
			lock = l
			return func() error { return nil }
		},
		Acquired: func(l *wslock.Lease) { lease = l },
	})
	if code != 3 {
		t.Fatalf("code=%d want=3 diagnostic=%s", code, diag.String())
	}
	if lock == nil {
		t.Fatal("lock not captured via Waiting hook")
	}
	if lease == nil {
		t.Fatal("lease not captured via Acquired hook")
	}

	ioCounts := lock.CountFileIO()
	if ioCounts.Opens != ioCounts.Closes {
		t.Fatalf("unbalanced FileIO after abnormal controller exit: opens=%d closes=%d (%+v)", ioCounts.Opens, ioCounts.Closes, ioCounts)
	}

	if err := lock.Close(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("second Lock.Close after controller return: err=%v want os.ErrClosed", err)
	}

	bounded, done := wstestutil.WaitContext(t)
	defer done()
	if err := lease.ReleaseContext(bounded); !errors.Is(err, wslock.ErrLeaseAbandoned) {
		t.Fatalf("late ReleaseContext after abnormal exit: err=%v want ErrLeaseAbandoned", err)
	}
}
