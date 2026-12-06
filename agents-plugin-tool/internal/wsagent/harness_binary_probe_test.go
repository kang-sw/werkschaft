//go:build !windows

package wsagent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHarnessBinaryProbeDoesNotBlockStatus(t *testing.T) {
	path, key := binaryFixture(t)
	marker := filepath.Join(t.TempDir(), "entered")
	// The shell blocks on its own stdin FIFO so cancellation kills the direct
	// process without leaving a child. The marker establishes probe entry.
	fifo := filepath.Join(t.TempDir(), "gate")
	if err := makeProbeFIFO(fifo); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho entered > '"+marker+"'\nread line < '"+fifo+"'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	resolver := wsconfig.NewResolver(wsconfig.Options{}, nil, nil, nil)
	if err := resolver.Set(key, path, wsconfig.SetOptions{}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); probeHarnessBinaryVersion(ctx, BackendCodex, path) }()
	defer func() { cancel(); wstestutil.WaitSignal(t, "probe canceled", done) }()
	wstestutil.Wait(t, "probe entered", func() (bool, string) { _, err := os.Stat(marker); return err == nil, "waiting for marker" })
	statusDone := make(chan struct{})
	go func() {
		defer close(statusDone)
		harnessBinaryStatus(BackendCodex, builtinRegistration(BackendCodex), wsconfig.Options{}, nil)
	}()
	wstestutil.WaitSignal(t, "status while probe blocked", statusDone)
}

func TestHarnessBinaryProbeBoundsInheritedOutput(t *testing.T) {
	path, _ := binaryFixture(t)
	marker := filepath.Join(t.TempDir(), "child")
	// tail deliberately holds inherited output indefinitely. WaitDelay must
	// close the pipe after the launcher exits; cleanup kills the fixture child.
	if err := os.WriteFile(path, []byte("#!/bin/sh\ntail -f /dev/null &\necho $! > '"+marker+"'\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { defer close(done); probeHarnessBinaryVersion(ctx, BackendCodex, path) }()
	defer func() {
		raw, _ := os.ReadFile(marker)
		pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
		if pid > 0 {
			if proc, err := os.FindProcess(pid); err == nil {
				_ = proc.Kill()
			}
		}
		cancel()
		wstestutil.WaitSignal(t, "probe joined", done)
	}()
	wstestutil.Wait(t, "inherited output child", func() (bool, string) { raw, _ := os.ReadFile(marker); return len(raw) > 0, "waiting for child pid" })
	wstestutil.WaitSignal(t, "probe bounded by WaitDelay", done)
	binaryVersions.Lock()
	version := binaryVersions.values[candidateBinaryIdentity(BackendCodex, path)]
	binaryVersions.Unlock()
	if version != "" {
		t.Fatalf("failed probe cached %q", version)
	}
}

func makeProbeFIFO(path string) error { return exec.Command("mkfifo", path).Run() }
