package execjob

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
)

// Exercise the production Launch implementation with Windows preparation;
// Spawn only observes the argv and file that Launch has already prepared.
func TestHostedWindowsRemoteSpillBeforeSpawn(t *testing.T) {
	for _, mode := range []string{"lock", "probe"} {
		t.Run(mode, func(t *testing.T) {
			fx := newHostedFixture(t, time.Hour)
			defer fx.h.Close()
			fx.h.opts.LockBinary = "ws-mcp.exe"
			script := strings.Repeat("# remote shell payload\n", 2300)
			input := "payload stdin\x00kept"
			var path string
			called := false
			fx.h.opts.Holders = scriptOutcomeHolders{HostedHolders: fx.holders, spawn: func(id string, spec wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
				called = true
				fx.h.mu.Lock()
				j := fx.h.byHolder[id]
				if j != nil {
					path = j.scriptPath
				}
				fx.h.mu.Unlock()
				if path == "" {
					t.Fatal("production Launch did not assign cleanup ownership before Spawn")
				}
				i := slices.Index(spec.Argv, "--cmd-file")
				if i < 0 || i+1 >= len(spec.Argv) || spec.Argv[i+1] != path || slices.Contains(spec.Argv, script) || remoteControllerOversized(spec.Argv, true) {
					t.Fatalf("controller argv not shortened to owned file: %q", spec.Argv)
				}
				if !slices.Contains(spec.Argv, "--shell") || spec.Argv[len(spec.Argv)-1] != "--" {
					t.Fatalf("lost shell framing: %q", spec.Argv)
				}
				data, err := os.ReadFile(path)
				if err != nil || string(data) != script {
					t.Fatalf("spill content: bytes=%d err=%v", len(data), err)
				}
				if string(spec.Input) != input || !spec.InputEOF {
					t.Fatalf("stdin changed: %q EOF=%v", spec.Input, spec.InputEOF)
				}
				return fx.holders.Spawn(id, spec)
			}}
			req := HostedLaunch{Argv: []string{script}, Stdin: []byte(input), StdinSet: true, Async: true}
			if mode == "lock" {
				req.Lock = &LockSpec{Profile: "builder", Shell: true}
			} else {
				req.Probe = &ProbeSpec{Profile: "builder", Shell: true}
			}
			req.Owner, req.Tool, req.Root, req.Cwd = "lead", "exec.run", fx.exitDir, fx.exitDir
			v, err := fx.h.launchForPlatform(context.Background(), nil, req, true)
			if err != nil {
				t.Fatal(err)
			}
			if !called {
				t.Fatal("Spawn not reached")
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("live controller lost spill: %v", err)
			}
			if _, err := fx.h.Stop("lead", v.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("confirmed stop left spill: %v", err)
			}
		})
	}
}
