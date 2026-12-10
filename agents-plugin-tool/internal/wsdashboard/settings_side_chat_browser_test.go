//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestSettingsSideChatNode(t *testing.T) {
	runNodeTestSuite(t, "testdata/settings-side-chat.test.cjs")
}

// TestSettingsSideChatBrowser runs the real shell and Settings in Chromium.
// Only the compact Brain document is substituted: it records focus messages,
// document identity, scroll and loads while the real controller moves it.
func TestSettingsSideChatBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: daemon and Chromium subprocess")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Settings side chat Chromium acceptance")
	}
	ensurePlaywrightBrowsersPath(t)
	for _, level := range []string{"messenger", "avatar", "off"} {
		t.Run(level, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
			t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
			t.Setenv("WS_CACHE_HOME", t.TempDir())
			t.Setenv("WS_CONFIG_HOME", t.TempDir())
			wsdevassets.Revert()
			backend := companionSettingsBackend(t, CompanionConfig{
				Level: level, Enabled: level != "off", Director: "agent", Pack: "",
				AgentCooldownSeconds: 30, AgentHourlyCap: 20,
			})
			f := startPageFixture(t, func(o *DaemonOptions) {
				o.Port, o.LAN, o.bindHost, o.Config = 0, false, "127.0.0.1", backend
			})
			f.d.SetCompanionBrain(func() (CompanionBrainInfo, error) {
				return CompanionBrainInfo{ReplyID: "boardsession", PersonaName: "Aria", Ready: true}, nil
			})
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
			defer cancel()
			out, err := exec.CommandContext(ctx, "node", "testdata/settings-side-chat.browser.cjs", f.base, level).CombinedOutput()
			t.Log(string(out))
			if err != nil {
				t.Fatalf("Settings side chat %s Chromium acceptance: %v", level, err)
			}
		})
	}
}
