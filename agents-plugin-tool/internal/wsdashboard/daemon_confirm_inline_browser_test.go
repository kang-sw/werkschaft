//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// TestDaemonConfirmInlineBrowser drives a real shell in Chromium: a daemon
// confirmation docks inside an open Companion Messenger, follows it live when
// it closes and reopens (conversation pane / top-level shell slot) without
// reloading the Brain iframe, and Approve stays a trusted click that POSTs
// /api/daemon/bridge-reply. WS_INLINE_CONFIRM_SHOTS (absolute) keeps captures.
func TestDaemonConfirmInlineBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	shots := os.Getenv("WS_INLINE_CONFIRM_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_INLINE_CONFIRM_SHOTS must be absolute")
	}
	ensurePlaywrightBrowsersPath(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()
	backend := companionSettingsBackend(t, CompanionConfig{
		Enabled: true, Director: "rules", Pack: "", AgentCooldownSeconds: 30, AgentHourlyCap: 20,
	})
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.Config = backend
	})
	f.d.SetCompanionBrain(func() (CompanionBrainInfo, error) {
		return CompanionBrainInfo{ReplyID: "boardsession", PersonaName: "Aria", Ready: true}, nil
	})
	ctrl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/ctrl/tabs":
			_ = json.NewEncoder(w).Encode(map[string]any{"tabs": f.d.DaemonTabs()})
		case "/ctrl/confirm":
			var req DaemonConfirmRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
			defer cancel()
			_ = json.NewEncoder(w).Encode(f.d.RequestDaemonConfirmation(ctx, req))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ctrl.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/daemon-confirm-inline.browser.cjs", f.base, ctrl.URL, shots)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium daemon confirm inline docking: %v", err)
	}
}
