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

// TestEphemeralAuditBrowser exercises the shipped bottom-bar EphemeralPool
// trigger, upward matrix popover, and separate floating Audit Log popup in
// Chromium against a live disposable dashboard daemon with real /rail/events
// ephemeral-calls pushes, /api/ephemeral/calls[?session=] and
// /api/ephemeral/calls/<id> routes, and /s/ephemeral-audit-<hash>.mjs.
// Set WS_EPHEMERAL_AUDIT_SHOTS (absolute) to capture shipped vs mockup v2
// screenshots across Dark/Light x 1440px, 900px+alert, and 580px.
func TestEphemeralAuditBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	shots := os.Getenv("WS_EPHEMERAL_AUDIT_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_EPHEMERAL_AUDIT_SHOTS must be absolute")
	}
	mockup, err := filepath.Abs(filepath.Join("..", "..", "..", "ai-docs", "assets", "mockups", "261201", "ephemeral-pool-audit-ui", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mockup); err != nil {
		mockup = ""
	}
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		if real, err := os.UserHomeDir(); err == nil {
			for _, c := range []string{filepath.Join(real, "Library", "Caches", "ms-playwright"), filepath.Join(real, ".cache", "ms-playwright")} {
				if _, err := os.Stat(c); err == nil {
					t.Setenv("PLAYWRIGHT_BROWSERS_PATH", c)
					break
				}
			}
		}
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()

	src := newFakeEphemeralCallSource()
	ctl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path {
		case "/reset":
			var body struct {
				Calls         []EphemeralCallDetail `json:"calls"`
				TotalRecorded uint64                `json:"total_recorded"`
				EvictedCount  uint64                `json:"evicted_count"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			src.reset(body.Calls, body.TotalRecorded, body.EvictedCount)
			w.WriteHeader(http.StatusNoContent)
		case "/add":
			var detail EphemeralCallDetail
			if err := json.NewDecoder(r.Body).Decode(&detail); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			src.add(detail)
			w.WriteHeader(http.StatusNoContent)
		case "/update":
			var patch struct {
				ID        string              `json:"id"`
				Status    string              `json:"status"`
				Usage     *EphemeralCallUsage `json:"usage"`
				EndedAt   *int64              `json:"ended_at"`
				Output    *EphemeralCallBody  `json:"output"`
				Error     *EphemeralCallBody  `json:"error"`
				ErrorCode *string             `json:"error_code"`
			}
			if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			ok := src.update(patch.ID, func(c *EphemeralCallDetail) {
				if patch.Status != "" {
					c.Status = patch.Status
				}
				if patch.Usage != nil {
					c.Usage = patch.Usage
				}
				if patch.EndedAt != nil {
					c.EndedAt = patch.EndedAt
				}
				if patch.Output != nil {
					c.Output = patch.Output
				}
				if patch.Error != nil {
					c.Error = patch.Error
				}
				if patch.ErrorCode != nil {
					c.ErrorCode = patch.ErrorCode
				}
			})
			if !ok {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case "/evict":
			var body struct {
				ID string `json:"id"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			src.evict(body.ID)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ctl.Close()

	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.EphemeralCalls = src
		o.Holders = &stateFilterTerminalHost{newFakeHolders()}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/ephemeral-audit.browser.cjs", f.base, ctl.URL, shots, mockup).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium ephemeral audit: %v", err)
	}
}
