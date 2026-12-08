//go:build heavy

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Registered before daemon cleanup so all producers have stopped before holders
// are drained, and before TempDir removes their descriptors and sockets.
func cleanupMetaHolders(t *testing.T, dir string) {
	t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 30*time.Second))
	defer cancel()
	entries, err := core.Discover(ctx, core.DiscoveryOptions{CacheDir: dir})
	if err != nil {
		t.Errorf("discover meta holders: %v", err)
	}
	seen := map[string]bool{}
	for _, entry := range entries {
		if !entry.Supported {
			t.Errorf("unsupported meta holder %s: %v", entry.Name, entry.Err)
			continue
		}
		identity := core.ExecutableIdentity{Hash: entry.Record.BinaryHash}
		if seen[identity.Generation()] {
			continue
		}
		seen[identity.Generation()] = true
		cleanupHolderGeneration(t, dir, identity, []int{entry.Record.PID})
	}
	// The legacy manager authenticates descriptors and joins stop/kill confirmation,
	// including the child process tree; killing only descriptor.PID leaks children.
	legacy := wsholder.New(wsholder.Options{Dir: filepath.Join(dir, wsholder.DirName)})
	defer legacy.Close()
	legacy.Scan()
	identities := map[int]string{}
	for _, holder := range legacy.List().Holders {
		if holder.Attached {
			if stamp, err := dashboardProcessIdentity(holder.PID); err == nil && stamp != "" {
				identities[holder.PID] = stamp
			}
		}
	}
	result := legacy.StopAll() // StopAll also rescans before each drain round.
	for _, holder := range result.Remaining {
		if stamp := identities[holder.PID]; stamp != "" {
			cleanupHolderProcess(t, holder.PID, stamp)
		} else {
			t.Errorf("legacy holder %s remains without authenticated identity: %+v", holder.ID, holder)
		}
	}
}

// An unreleased turn must end when its holder closes stdin during cleanup.
func TestMetaCutoverFakeClaudeGateStopsOnEOF(t *testing.T) {
	env := writeFakeClaudeOnPath(t, os.Environ())
	claude := ""
	for _, dir := range filepath.SplitList(envValue(t, env, "PATH")) {
		candidate := filepath.Join(dir, "claude")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			claude = candidate
			break
		}
	}
	if claude == "" {
		t.Fatal("fake claude missing")
	}
	gate := filepath.Join(t.TempDir(), "unreleased")
	input, err := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"content": "WAIT_UNTIL_FILE:" + gate}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 5*time.Second))
	defer cancel()
	cmd := exec.CommandContext(ctx, claude)
	cmd.Env = env
	cmd.Stdin = strings.NewReader(string(input) + "\n")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fake Claude failed to exit on EOF: %v (%v)\n%s", err, ctx.Err(), out)
	}
	if !strings.Contains(string(out), `"subtype": "init"`) || strings.Contains(string(out), `"type": "result"`) {
		t.Fatalf("unreleased gate unexpectedly completed: %s", out)
	}
}

func TestMetaCutoverHolderCleanupEscalates(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX signal fixture")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 unavailable")
	}
	cmd := exec.Command(python, "-c", "import signal; signal.signal(signal.SIGTERM, signal.SIG_IGN); print('ready', flush=True); signal.pause()")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("fixture readiness: %q %v", line, err)
	}
	identity, err := dashboardProcessIdentity(cmd.Process.Pid)
	if err != nil || identity == "" {
		t.Fatalf("fixture identity: %q %v", identity, err)
	}
	cleanupHolderProcess(t, cmd.Process.Pid, identity)
	if err := cmd.Wait(); err == nil {
		t.Fatal("TERM-ignoring holder should require forced kill")
	}
}
