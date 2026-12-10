//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// bundleBadgeAgentHost serves two hosted leads running on the opus-max tier
// bundle. A model/effort override through /agents/<id>/settings leaves the
// bundle slot, so it clears the session's tier_bundle like wsagent does.
type bundleBadgeAgentHost struct {
	stubWhiteboardAgentHost
	mu     sync.Mutex
	bundle map[string]string
	model  map[string]string
}

func (*bundleBadgeAgentHost) Start(func(string, string)) {}
func (*bundleBadgeAgentHost) InboxChanged(string)        {}
func (*bundleBadgeAgentHost) Close()                     {}

func (h *bundleBadgeAgentHost) SessionMeta(id string) (AgentSessionMeta, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.bundle[id]; !ok {
		return AgentSessionMeta{}, false
	}
	return AgentSessionMeta{Hosted: true, HasProcess: true, SafeStop: true, TierBundle: h.bundle[id], Model: h.model[id], Effort: "max"}, true
}

func (h *bundleBadgeAgentHost) state(id string) map[string]any {
	st := map[string]any{"id": id, "lead": true, "backend": "claude", "model": h.model[id], "effort": "max", "status": "idle", "can_control": true, "process": true}
	if b := h.bundle[id]; b != "" {
		st["tier_bundle"] = b
	}
	return st
}

func (h *bundleBadgeAgentHost) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, AgentRoutePrefix+"/"), "/")
		h.mu.Lock()
		defer h.mu.Unlock()
		id := parts[0]
		if _, ok := h.bundle[id]; !ok {
			http.NotFound(w, r)
			return
		}
		switch {
		case r.Method == http.MethodGet && len(parts) == 1:
		case r.Method == http.MethodPost && len(parts) == 2 && parts[1] == "settings":
			var body struct{ Model, Effort string }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if body.Model != "" {
				h.model[id] = body.Model
			}
			h.bundle[id] = ""
		default:
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(h.state(id))
	})
}

// TestBundleBadgeSurfacesBrowser checks custom Global tier bundle badges on an
// active, hydrated session in headless Chromium: rail rows, the subagent card,
// the HUD node, the live composer emblem and the compact composer, then the
// fallback after the badge entry is deleted through the config API and the
// clear after a manual composer override. WS_BUNDLE_BADGE_SHOTS=<abs dir>
// keeps the captures. Needs WS_PLAYWRIGHT_MODULE.
func TestBundleBadgeSurfacesBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium")
	}
	shots := os.Getenv("WS_BUNDLE_BADGE_SHOTS")
	if shots == "" {
		shots = t.TempDir()
	} else if !filepath.IsAbs(shots) {
		t.Fatal("WS_BUNDLE_BADGE_SHOTS must be absolute")
	}
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	dir, project := t.TempDir(), t.TempDir()
	now := time.Now()
	for _, id := range []string{"badgelead", "badgepeer"} {
		if err := WriteRegistration(dir, Registration{
			ReplyID: id, Project: project, Harness: "claude", Hosted: true, Agent: true,
			RegisteredAt: now.Add(-5 * time.Minute).UTC().Format(time.RFC3339Nano),
			HeartbeatAt:  now.UTC().Format(time.RFC3339),
		}); err != nil {
			t.Fatal(err)
		}
	}
	src := newPageFake()
	src.setPage("badgelead", PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "Bundle badge board")})
	writeSnapshot(t, dir, "badgelead", &wslive.Snapshot{
		SchemaVersion: 1, Adapter: "claude", UpdatedAt: now.UnixMilli(), HeartbeatMs: 3600000,
		Agents: []wslive.Agent{{
			ID: "worker", Label: "worker", Harness: "codex", TierBundle: "opus-max", Status: wslive.StatusRunning,
			StartedAt: now.Add(-time.Minute).UnixMilli(), Model: "gpt-5", Effort: "high",
			Activity: wslive.Activity{Phase: wslive.PhaseThinking, PhaseStartedAt: now.Add(-time.Second).UnixMilli()},
		}},
	})

	cfg := settingsTestBackend(t)
	resolver := wsconfig.NewResolver(cfg.Options, nil, nil, nil)
	if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(`{"bundles":{"opus-max":{"harness":"claude","model":"opus"}}}`), wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	if err := resolver.SetStructured(wsconfig.ItemAgentTierRoutingBadges, json.RawMessage(`{"opus-max":{"text":"OM","color":"#6a4fc4"}}`), wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	stored, _, err := wsconfig.ReadStoredConfig(cfg.Options, wsconfig.ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	host := &bundleBadgeAgentHost{
		stubWhiteboardAgentHost: stubWhiteboardAgentHost{project: project},
		bundle:                  map[string]string{"badgelead": "opus-max", "badgepeer": "opus-max"},
		model:                   map[string]string{"badgelead": "opus", "badgepeer": "opus"},
	}
	d := startIndexedDaemon(t, dir, src, time.Hour, func(o *DaemonOptions) {
		o.noGitBadge = true
		o.Home = t.TempDir()
		o.Agents = host
		o.Config = cfg
	})
	wstestutil.Wait(t, "sessions indexed", func() (bool, string) {
		_, a := d.Index().Session("badgelead")
		_, b := d.Index().Session("badgepeer")
		return d.Index().Loaded() && a && b, fmt.Sprintf("loaded=%v lead=%v peer=%v", d.Index().Loaded(), a, b)
	})
	// Warm the once-per-page Global badge map; a cold map renders default badges.
	wstestutil.Wait(t, "badge map warm", func() (bool, string) {
		got := d.pages().badgeSnapshot()
		return got["opus-max"].Text == "OM", fmt.Sprintf("badges=%v", got)
	})

	base := endpointURL(d.Endpoint(), "")
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/bundle-badge-surfaces.browser.cjs", base, shots, wsconfig.TierRoutingRevision(stored))
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("bundle badge surfaces in Chromium: %v", err)
	}
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.bundle["badgelead"] != "" || host.bundle["badgepeer"] != "opus-max" {
		t.Fatalf("override reached the wrong session: %v", host.bundle)
	}
}
