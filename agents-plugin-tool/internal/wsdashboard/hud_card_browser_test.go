//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// TestHUDCardBrowser renders the Agent Tree HUD hover card
// (frontend/src/hud-card.ts) on a fixture session page in disposable
// Chromium, in the dark and light themes: daemon-fed identity chips (a
// playbook worker, a hosted worker with role and authority only, a row
// without either, a nested reviewer's lineage), then the approved mockup's
// five scenarios, a native row and an over-long title projected through the
// HUD carrier, with WCAG AA text contrast measured on every card. With
// WS_HUD_CARD_SHOTS=<dir> it also captures each scenario card beside the
// mockup's Option A for visual comparison. Needs WS_PLAYWRIGHT_MODULE.
func TestHUDCardBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for disposable Chromium acceptance")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	f := startPageFixture(t)
	now := time.Now().UnixMilli()
	mk := func(id, parent, label, harness, playbook, role, authority string) wslive.Agent {
		return wslive.Agent{ID: id, ParentID: parent, Label: label, Harness: harness, Status: wslive.StatusRunning,
			Activity: wslive.Activity{Phase: wslive.PhaseTool}, TurnStartedAt: now - 30_000, StartedAt: now - 30_000, ActiveMs: 30_000, Alive: true,
			Model: "gpt-5.4", Effort: "high", Playbook: playbook, Role: role, Authority: authority}
	}
	snap := wslive.Snapshot{SchemaVersion: 1, Adapter: "claude", UpdatedAt: now, HeartbeatMs: 30000,
		Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseThinking}},
		Agents: []wslive.Agent{
			mk("c1", "", "ticket worker", "codex", "ticket-worker", "worker", "workdir-write"),
			mk("c2", "", "hosted helper", "claude", "", "worker", "read-only"),
			mk("c3", "", "bare agent", "agy", "", "", ""),
			mk("c4", "c1", "nested reviewer", "claude", "code-review-lite", "reviewer", "read-only"),
		}}
	f.d.snapshots.SetLive(f.dir, "livesession", snap)
	f.d.broker.wake(liveDep("livesession"))

	mockupPath, _ := filepath.Abs(filepath.Join("..", "..", "..", "ai-docs", "assets", "mockups", "261209", "agent-hud-hover-rework", "index.html"))
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/hud-card.browser.cjs")
	cmd.Env = append(os.Environ(), "HUDCARD_BASE="+f.base, "HUDCARD_MOCKUP="+mockupPath, "HUDCARD_SHOTS="+os.Getenv("WS_HUD_CARD_SHOTS"))
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("hud card browser: %v", err)
	}
}
