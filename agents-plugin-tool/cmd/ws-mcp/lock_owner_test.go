package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestLockProbeRejectsOwner(t *testing.T) {
	for _, flag := range []string{"--owner=lead", "--owner="} {
		var diagnostic bytes.Buffer
		rt := lockRuntime{Dir: t.TempDir(), Stderr: &diagnostic}
		code := runLockCommand(context.Background(), []string{"probe", "--profile", "build", flag, "--", "unused"}, rt)
		if code != 2 || !strings.Contains(diagnostic.String(), "lock probe rejects --owner") {
			t.Fatalf("%s: code=%d stderr=%q", flag, code, diagnostic.String())
		}
	}
}

// The runtime fixture prints RUNTIME after admission and retains the slot
// until its stdin closes. Both local and remote attempts enter via the CLI.
type ownerAttempt struct {
	domain, owner string
	out, diag     *controllerCapture
	input         *io.PipeWriter
	done          chan struct{}
	code          int
}

func startOwnerAttempt(t *testing.T, rt lockRuntime, owner string, flags ...string) *ownerAttempt {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	reader, writer := io.Pipe()
	a := &ownerAttempt{domain: uuid.NewString(), owner: owner, out: newControllerCapture(),
		diag: newControllerCapture(), input: writer, done: make(chan struct{})}
	rt.Stdin, rt.Stdout, rt.Stderr = reader, a.out, a.diag
	args := append(flags, "--domain", a.domain, "--owner", owner, "--", rt.Executable, "lock-runtime-payload")
	go func() {
		defer close(a.done)
		a.code = runLockCommand(ctx, args, rt)
	}()
	t.Cleanup(func() {
		cancel()
		_ = writer.Close()
		_ = reader.Close()
		wstestutil.WaitSignal(t, "join lock "+owner, a.done)
	})
	return a
}

func (a *ownerAttempt) release(t *testing.T) {
	t.Helper()
	if err := a.input.Close(); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "release lock "+a.owner, a.done)
	if a.code != 0 {
		t.Fatalf("owner %q: exit=%d stderr=%s", a.owner, a.code, a.diag.String())
	}
}

// Snapshot intentionally omits owner. Read the published generation directly,
// sharing delete access with the controller on Windows.
func (a *ownerAttempt) waitRecord(t *testing.T, dir, phase string) {
	t.Helper()
	wstestutil.Wait(t, a.owner+" "+phase, func() (bool, string) {
		select {
		case <-a.done:
			t.Fatalf("owner %q exited before %s: code=%d stderr=%s", a.owner, phase, a.code, a.diag.String())
		default:
		}
		if phase == "held" && !strings.Contains(a.out.String(), "RUNTIME ") {
			return false, a.diag.String()
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			parts := strings.Split(entry.Name(), "_")
			if len(parts) != 6 || parts[3] != a.domain || parts[5] != phase {
				continue
			}
			data, err := wsstate.ReadFileShared(filepath.Join(dir, entry.Name()))
			if err != nil {
				t.Fatal(err)
			}
			var record struct {
				Owner string `json:"owner"`
			}
			if err := json.Unmarshal(data, &record); err != nil || record.Owner != a.owner {
				t.Fatalf("%s: want owner %q, got %s, err=%v", entry.Name(), a.owner, data, err)
			}
			return true, ""
		}
		return false, "missing " + a.domain + " in " + dir
	})
}

func TestLockCLIOwnerFairOrdering(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	locks := filepath.Join(root, "locks")
	dir, err := wslock.LaneDir(locks, "default")
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	rt := lockRuntime{Dir: root, Executable: self, Env: isolatedHolderLockEnv(t, root, filepath.Join(root, "config"))}
	profile := filepath.Join(root, "lanes.json")
	controllerPut(t, profile, `{"lanes":{"default":{"max_concurrent":2}}}`)
	start := func(owner, phase string) *ownerAttempt {
		t.Helper()
		a := startOwnerAttempt(t, rt, owner, "--lock-root", locks, "--profile-file", profile)
		a.waitRecord(t, dir, phase)
		return a
	}

	// Fill both slots, then establish ticket order before freeing just one.
	busy := start("A", "held")
	blocker := start("X", "held")
	earlier := start("A", "waiting")
	fresh := start("B", "waiting")
	blocker.release(t)
	wstestutil.Wait(t, "first queued payload", func() (bool, string) {
		if strings.Contains(earlier.out.String(), "RUNTIME ") {
			t.Fatal("A took a second slot ahead of fresh owner B")
		}
		return strings.Contains(fresh.out.String(), "RUNTIME "), fresh.diag.String()
	})
	fresh.waitRecord(t, dir, "held")
	earlier.waitRecord(t, dir, "waiting")
	fresh.release(t)
	earlier.waitRecord(t, dir, "held")
	earlier.release(t)
	busy.release(t)
}
