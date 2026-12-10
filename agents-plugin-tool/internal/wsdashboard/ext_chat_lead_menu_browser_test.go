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
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wslive"
)

type extChatLeadMenuAgents struct {
	mu               sync.Mutex
	running          bool
	safeStop         bool
	extChatAccess    []string
	extChatEffective []string
	calls            []convUIAgentCall
}

func (a *extChatLeadMenuAgents) Start(func(string, string)) {}
func (a *extChatLeadMenuAgents) InboxChanged(string)        {}
func (a *extChatLeadMenuAgents) Close()                     {}

func (a *extChatLeadMenuAgents) leadStateJSON() map[string]any {
	st := map[string]any{
		"id":                     "leadsess",
		"lead":                   true,
		"is_child":               false,
		"backend":                "claude",
		"model":                  "claude-opus-4-7",
		"effort":                 "high",
		"permission_mode":        "auto",
		"active_mode":            "auto",
		"permission_level":       "workdir-write",
		"permission_source":      "explicit",
		"permission_enforcement": "partial",
		"can_control":            true,
		"status":                 "idle",
		"process":                a.running,
		"safe_stop":              a.safeStop,
	}
	if len(a.extChatAccess) > 0 {
		st["ext_chat_access"] = slices.Clone(a.extChatAccess)
	}
	if len(a.extChatEffective) > 0 {
		st["ext_chat_access_effective"] = slices.Clone(a.extChatEffective)
	}
	return st
}

func (a *extChatLeadMenuAgents) childStateJSON() map[string]any {
	return map[string]any{
		"id":              "childsess",
		"lead":            false,
		"is_child":        true,
		"backend":         "claude",
		"model":           "claude-opus-4-7",
		"effort":          "high",
		"can_control":     true,
		"status":          "idle",
		"process":         true,
		"safe_stop":       true,
		"ext_chat_access": []string{"mock-chat"},
	}
}

func (a *extChatLeadMenuAgents) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		defer a.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/agents/leadsess":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(a.leadStateJSON())
		case r.Method == http.MethodGet && r.URL.Path == "/agents/childsess":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(a.childStateJSON())
		case r.Method == http.MethodPost && r.URL.Path == "/agents/leadsess/settings":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			a.calls = append(a.calls, convUIAgentCall{Method: r.Method, Path: r.URL.Path, Body: body})
			if raw, ok := body["ext_chat_access"].([]any); ok {
				next := make([]string, 0, len(raw))
				for _, item := range raw {
					if s, ok := item.(string); ok && s != "" {
						next = append(next, s)
					}
				}
				slices.Sort(next)
				a.extChatAccess = slices.Compact(next)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(a.leadStateJSON())
		case r.Method == http.MethodPost && r.URL.Path == "/agents/leadsess/stop":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			a.calls = append(a.calls, convUIAgentCall{Method: r.Method, Path: r.URL.Path, Body: body})
			a.running = false
			a.extChatEffective = slices.Clone(a.extChatAccess)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(a.leadStateJSON())
		default:
			http.NotFound(w, r)
		}
	})
}

func (a *extChatLeadMenuAgents) reset() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.running = true
	a.safeStop = true
	a.extChatAccess = nil
	a.extChatEffective = nil
	a.calls = nil
}

func (a *extChatLeadMenuAgents) restartWithCurrent() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.running = true
	a.safeStop = true
	a.extChatEffective = slices.Clone(a.extChatAccess)
	a.calls = nil
}

func (a *extChatLeadMenuAgents) seedStaleGrant() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.running = false
	a.safeStop = true
	a.extChatAccess = []string{"gone-plugin"}
	a.extChatEffective = []string{"gone-plugin"}
	a.calls = nil
}

func (a *extChatLeadMenuAgents) snapshotCalls() []convUIAgentCall {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]convUIAgentCall, len(a.calls))
	copy(out, a.calls)
	return out
}

// TestExtChatLeadMenuBrowser verifies the Phase 1 lead-menu ext_chat_access
// control in headless Chromium across en/ko locales and dark/light themes.
func TestExtChatLeadMenuBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	ensurePlaywrightBrowsersPath(t)

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()

	agents := &extChatLeadMenuAgents{running: true, safeStop: true}
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.Agents = agents
		o.Worktrees = permUIWorktrees{}
		o.Support = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/support/choices" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"harnesses":[{"harness":"claude","lead":true,"available":true,"models":[{"id":"claude-opus-4-7"}],"efforts":["low","high"],"permission_modes":["auto","plan","acceptEdits","bypassPermissions"],"permission_levels":["read-only","workdir-write","full"]}]}`))
		})
	})

	runtime := &extChatTestRuntime{snapshots: map[string]wsext.PluginSnapshot{}}
	f.d.extChat = wschat.NewService(f.d.extCache, runtime, f.d.extBlobs, wschat.Options{})
	runtime.set("mock-chat", wsext.PluginSnapshot{
		PluginID:  "mock-chat",
		Enabled:   true,
		Running:   true,
		Status:    "ready",
		AuthState: "ready",
	})
	runtime.set("slack", wsext.PluginSnapshot{
		PluginID: "slack",
		Enabled:  true,
		Running:  false,
		Status:   "stopped",
	})
	f.d.rememberExtChatPlugin("mock-chat", "Mock Chat")
	f.d.rememberExtChatPlugin("slack", "Slack")

	repo := filepath.Join(t.TempDir(), "devenv")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	writeTestReg(t, f.dir, Registration{
		ReplyID:      "leadsess",
		Project:      repo,
		Harness:      "claude",
		Hosted:       true,
		HostPID:      12345,
		RegisteredAt: now.UTC().Format(time.RFC3339),
		HeartbeatAt:  now.UTC().Format(time.RFC3339),
	})
	writeTestReg(t, f.dir, Registration{
		ReplyID:       "childsess",
		Project:       repo,
		Harness:       "claude",
		Hosted:        true,
		HostPID:       12346,
		ParentReplyID: "leadsess",
		RegisteredAt:  now.Add(-10 * time.Second).UTC().Format(time.RFC3339),
		HeartbeatAt:   now.Add(-10 * time.Second).UTC().Format(time.RFC3339),
	})
	f.src.setPage("leadsess", PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "lead board")})
	f.src.setPage("childsess", PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "child board")})
	writeSnapshot(t, f.dir, "leadsess", &wslive.Snapshot{
		SchemaVersion: 1,
		ReplyID:       "leadsess",
		Adapter:       "claude",
		UpdatedAt:     now.UnixMilli(),
		HeartbeatMs:   30000,
		Lead:          wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
	})

	f.d.Index().Refresh()
	waitFor(t, "ext-chat lead menu browser sessions indexed", func() bool {
		_, ok1 := f.d.Index().Session("leadsess")
		_, ok2 := f.d.Index().Session("childsess")
		return ok1 && ok2
	})

	ctrl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/reset":
			agents.reset()
			w.WriteHeader(http.StatusNoContent)
		case "/restart":
			agents.restartWithCurrent()
			w.WriteHeader(http.StatusNoContent)
		case "/seed-stale-grant":
			agents.seedStaleGrant()
			w.WriteHeader(http.StatusNoContent)
		case "/calls":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(agents.snapshotCalls())
		default:
			http.NotFound(w, r)
		}
	}))
	defer ctrl.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/ext-chat-lead-menu.browser.cjs", f.base, ctrl.URL)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("ext-chat lead menu UI in Chromium: %v", err)
	}
}
