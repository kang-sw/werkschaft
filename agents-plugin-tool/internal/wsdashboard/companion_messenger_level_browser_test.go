//go:build browser

package wsdashboard

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslockview"
)

// TestCompanionMessengerLevelBrowser drives the real shell in Chromium at the
// three-tier companion levels that mount no VRM:
//
//   - messenger (director agent): the Messenger-only host. Zero
//     companion-vrm-runtime.mjs requests, zero canvases or WebGL contexts in any
//     document, zero /api/companion/focus POSTs, companion-gate never active in
//     a session frame; the Variant A entry rides the wide rail footer, floats
//     bottom-left with a collapsed rail or at 1280px, and sits top-right below
//     1100px; it opens and closes #companion-messenger, and a Brain handoff
//     published on the daemon (SetCompanionBrainReplyID, the SSE
//     companion-brain-state path) swaps the Brain frame. A runtime level
//     change off -> messenger leaves exactly one entry and one popup.
//   - avatar with an empty pack: the same entry and no VRM runtime import.
//
// Both run in dark and light with zero console errors. WS_COMPANION_SHOTS
// (absolute) keeps the captures.
func TestCompanionMessengerLevelBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	shots := os.Getenv("WS_COMPANION_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_COMPANION_SHOTS must be absolute")
	}
	ensurePlaywrightBrowsersPath(t)
	for _, tc := range []struct {
		name string
		cfg  CompanionConfig
	}{
		{"messenger", CompanionConfig{Level: "messenger", Enabled: true, Director: "agent", Pack: "", AgentCooldownSeconds: 30, AgentHourlyCap: 20}},
		{"avatar-nopack", CompanionConfig{Level: "avatar", Enabled: true, Director: "agent", Pack: "", AgentCooldownSeconds: 30, AgentHourlyCap: 20}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
			t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
			t.Setenv("WS_CACHE_HOME", t.TempDir())
			t.Setenv("WS_CONFIG_HOME", t.TempDir())
			wsdevassets.Revert()
			backend := companionSettingsBackend(t, tc.cfg)
			f := startPageFixture(t, func(o *DaemonOptions) {
				o.Port = 0
				o.LAN = false
				o.bindHost = "127.0.0.1"
				o.Config = backend
			})
			bindTestAlertHistory(t, f.d)
			// The shell's lock badge reads /api/locks even in companion fixtures.
			projection, err := wslockview.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = projection.Close() })
			f.d.SetLockService(&wakeLockService{projection})
			f.d.SetCompanionBrain(func() (CompanionBrainInfo, error) {
				return CompanionBrainInfo{ReplyID: "boardsession", PersonaName: "Aria", Ready: true}, nil
			})
			dir := ""
			if shots != "" {
				dir = filepath.Join(shots, tc.name)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, "node", "testdata/companion-messenger-level.browser.cjs", f.base, dir, tc.name)
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			var stderr strings.Builder
			cmd.Stderr = &stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			// The script asks for a daemon-side Brain handoff on stdout and
			// waits for the SSE to swap the frame.
			var log strings.Builder
			sc := bufio.NewScanner(stdout)
			sc.Buffer(make([]byte, 1<<20), 1<<22)
			for sc.Scan() {
				line := sc.Text()
				log.WriteString(line + "\n")
				if rid, ok := strings.CutPrefix(line, "@@handoff "); ok {
					f.d.SetCompanionBrainReplyID(strings.TrimSpace(rid))
				}
			}
			_, _ = io.Copy(io.Discard, stdout)
			err = cmd.Wait()
			t.Log(log.String() + stderr.String())
			if err != nil {
				t.Fatalf("Chromium companion %s level: %v", tc.name, err)
			}
		})
	}
}
