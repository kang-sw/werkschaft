//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"strings"
	"syscall"
	"testing"
)

func TestLockRemoteControllerUnixStopCode(t *testing.T) {
	f := newControllerFixture(t)
	opts := f.opts
	opts.Payload = []string{f.self, "remote-fixture", "tree", "0"}
	a := f.start(t, opts, lockRemoteControllerDeps{})
	a.out.line(t, "READY ")
	a.stop <- syscall.SIGTERM
	a.wait(t, 143)
	remoteEmpty(t, f.root, opts.Lane, opts.Domain)
}

func TestLockRemoteCLIShellAndPayloadSignal(t *testing.T) {
	f := newControllerFixture(t)
	for _, entry := range f.opts.Env {
		key, value, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "LOCK_CONTROLLER_") {
			t.Setenv(key, value)
		}
	}
	for _, tc := range []struct {
		line string
		code int
		out  string
	}{
		{"printf shell-output; printf shell-error >&2; exit 7", 7, "shell-output"},
		{"kill -TERM $$", 143, ""},
	} {
		var stdout, stderr bytes.Buffer
		got := lockMain([]string{"--profile", "build", "--project", "my-project", "--worktree", f.work, "--ssh-program", f.self,
			"--shell", "--lane", "cli", "--eta", "1m", "--", tc.line}, nil, &stdout, &stderr)
		if got != tc.code || stdout.String() != tc.out {
			t.Fatalf("code=%d stdout=%s stderr=%s", got, &stdout, &stderr)
		}
	}
	f.connections(t, 2)
	// Exercise the local wrapper dispatch as well as direct controller tests.
	opts := f.opts
	opts.Remote.Shell = true
	opts.Payload = []string{"exit 19"}
	opts.Stdin = nil
	var stdout, stderr bytes.Buffer
	opts.Stdout, opts.Stderr = &stdout, &stderr
	if got := runLockController(context.Background(), opts, nil); got != 19 {
		t.Fatalf("code=%d stderr=%s", got, &stderr)
	}
}
