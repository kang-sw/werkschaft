//go:build browser

package wsdashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsalerthistory"
	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// The shell's header strip and rail on real pages, in Chromium: the 34px
// handles hang from the top edge of the stage column beside the
// full-height docked rail, the overlay rail covers them, and the strip
// steps down center-first down to the desktop shell's 760px minimum.
// WS_SHELL_TOPBAR_SHOTS (absolute) keeps the screenshots, with the approved
// mockup's for a side-by-side look.
func TestShellTopbarBrowser(t *testing.T) {
	runShellTopbarBrowser(t, false)
}

func TestUnifiedTitlebarBrowser(t *testing.T) {
	runShellTopbarBrowser(t, true)
}

func runShellTopbarBrowser(t *testing.T, unified bool) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	shots := os.Getenv("WS_SHELL_TOPBAR_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_SHELL_TOPBAR_SHOTS must be absolute")
	}
	mockup, err := filepath.Abs(filepath.Join("..", "..", "..", "ai-docs", "assets", "mockups", "261119", "shell-redesign", "shell-redesign-v4.html"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mockup); err != nil {
		mockup = ""
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()
	f := startPageFixture(t, func(o *DaemonOptions) {
		if unified {
			o.Tracker = extChatBrowserTracker{newFakeTracker()}
		}
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
	})
	// The alarm-history bell shows only after an OK history load: seed one
	// urgent call and one fired alarm so the badge and popover have rows.
	history := bindTestAlertHistory(t, f.d)
	for _, e := range []wsalerthistory.Entry{
		{Kind: wsalerthistory.KindAlarmFired, ReplyID: "livesession", SessionLabel: "livesession", Title: "CI is green", Condition: "ci passes on main", AlarmID: "al1"},
		{Kind: wsalerthistory.KindCallUser, Urgency: "alarm", ReplyID: "livesession", SessionLabel: "livesession", Topic: "release", Title: "Review the release notes", Message: "The draft is ready for a final look."},
	} {
		if _, _, err := history.Record(e); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	titlebarMockup, err := filepath.Abs(filepath.Join("..", "..", "..", "ai-docs", "assets", "mockups", "261202", "electron-unified-titlebar", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"testdata/shell-topbar.browser.cjs", f.base, shots, mockup, titlebarMockup}
	if unified {
		// The login gate is the unauthenticated response to a navigation,
		// not a /login route. Serve its real renderer on a test-only origin
		// while the shell fixture keeps its authenticated loopback behavior.
		gate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			f.d.serveLoginGate(w, r, false)
		}))
		defer gate.Close()
		args = append(args, "unified", gate.URL)
	}
	out, err := exec.CommandContext(ctx, "node", args...).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium shell header strip: %v", err)
	}
}
