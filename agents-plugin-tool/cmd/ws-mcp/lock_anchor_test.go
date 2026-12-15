package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestLockControllerUsesAnchorAndLegacyPeer(t *testing.T) {
	root := t.TempDir()
	domain := uuid.NewString()
	ready, done := make(chan struct{}), make(chan struct{})
	stops := make(chan os.Signal, 1)
	diagnostic := newControllerCapture()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	code := -1
	opts := isolatedLockOptions(t, lockControllerOptions{
		Domain: domain, Lane: "default", LockRoot: root, ProfileFile: filepath.Join(root, "absent"),
		// This path cannot start a supervisor. The payload is never admitted.
		Executable: filepath.Join(root, "no-ws-mcp-binary"), Env: []string{},
		Cwd: root, Payload: []string{"never-admitted"}, Stdout: io.Discard, Stderr: diagnostic,
	})
	go func() {
		defer close(done)
		code = runLockControllerCore(ctx, opts, stops, lockControllerHooks{BeforeRun: func(ctx context.Context) error {
			close(ready)
			<-ctx.Done()
			return ctx.Err()
		}})
	}()
	t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "anchor controller joined", done) })
	wstestutil.WaitSignal(t, "anchor held before admission", ready)
	l, err := wslock.New(filepath.Join(root, "default"), wslock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	snapshot, err := l.Snapshot(ctx)
	if err != nil || len(snapshot.Attempts) != 1 {
		t.Fatalf("snapshot=%+v err=%v", snapshot, err)
	}
	identity := snapshot.Attempts[0].Identity
	image, err := lockTestAnchorImage(identity.PID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(filepath.Base(image), lockTestAnchorBase()) {
		t.Fatalf("identity image=%q", image)
	}
	peer, err := wslock.OpenDomain(identity)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if state := peer.Probe(); state != wslock.Alive {
		t.Fatalf("legacy Probe=%v", state)
	}
	if err := peer.Fence(ctx); err != nil {
		t.Fatal(err)
	}
	stops <- os.Interrupt
	wstestutil.WaitSignal(t, "controller stopped after peer fence", done)
	if code != lockSignalCode(os.Interrupt) {
		t.Fatalf("code=%d stderr=%s", code, diagnostic.String())
	}
	if empty, err := peer.Empty(); err != nil || !empty {
		t.Fatalf("legacy Empty=%v err=%v", empty, err)
	}
}

func TestLockAnchorBridgeLookupExit127(t *testing.T) {
	root := t.TempDir()
	diagnostic := newControllerCapture()
	domain := uuid.NewString()
	code := runLockControllerCore(context.Background(), isolatedLockOptions(t, lockControllerOptions{
		Domain: domain, Lane: "default", LockRoot: root, ProfileFile: filepath.Join(root, "absent"),
		Env: []string{}, Cwd: root, Payload: []string{"missing-lock-anchor-payload"},
		Stdout: io.Discard, Stderr: diagnostic,
	}), nil, lockControllerHooks{})
	if code != 127 || !strings.HasSuffix(diagnostic.String(), wslock.FormatResult(domain, wslock.OutcomeFail, 127, nil)) {
		t.Fatalf("code=%d stderr=%s", code, diagnostic.String())
	}
	if strings.Contains(diagnostic.String(), "ws-mcp lock: exec:") {
		t.Fatalf("duplicate controller failure: %s", diagnostic.String())
	}
}

func TestLockAnchorBridgeSharedOutput(t *testing.T) {
	streams := &lockAnchorIO{}
	defer streams.close()
	out := newControllerCapture()
	spec, err := streams.spec([]string{"unused"}, "", nil, nil, out, out)
	if err != nil {
		t.Fatal(err)
	}
	if spec.Stdout != spec.Stderr {
		t.Fatal("shared writer must preserve one pipe's ordering")
	}
	if _, err = fmt.Fprint(spec.Stdout, "out\n"); err != nil {
		t.Fatal(err)
	}
	if _, err = fmt.Fprint(spec.Stderr, "err\n"); err != nil {
		t.Fatal(err)
	}
	streams.close()
	if out.String() != "out\nerr\n" {
		t.Fatal(out.String())
	}
}

func TestLockControllerAnchorRunsWithoutExecutable(t *testing.T) {
	root := t.TempDir()
	out, diagnostic := newControllerCapture(), newControllerCapture()
	domain := uuid.NewString()
	code := runLockControllerCore(context.Background(), isolatedLockOptions(t, lockControllerOptions{
		Domain: domain, Lane: "default", LockRoot: root, ProfileFile: filepath.Join(root, "absent"),
		Env: []string{}, Cwd: root, Payload: lockTestAnchorCommand(), Stdout: out, Stderr: diagnostic,
	}), nil, lockControllerHooks{})
	if code != 0 || !strings.Contains(out.String(), "anchor-payload") || !strings.HasSuffix(diagnostic.String(), wslock.FormatResult(domain, wslock.OutcomePass, 0, nil)) {
		t.Fatalf("code=%d stdout=%s stderr=%s", code, out.String(), diagnostic.String())
	}
}
