//go:build browser

package wsdashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestTerminalChatTabsBrowser(t *testing.T) {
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
	dir, _ := termHoldersDir(t)
	manager := newTermGoHub(t, dir, 0)
	f := startPageFixture(t, withHolders(manager), func(o *DaemonOptions) { o.terminalShell = termTestShell })
	now := time.Now().UnixMilli()
	agent := wslive.Agent{ID: "a1", Label: "worker-tabs", Status: wslive.StatusRunning, StartedAt: now - 15000}
	agent.Phase, agent.TurnStartedAt = wslive.PhaseTool, now-8000
	snap := wslive.Snapshot{
		SchemaVersion: 1,
		Adapter:       "pi",
		UpdatedAt:     now,
		HeartbeatMs:   30000,
		Lead:          wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
		Agents:        []wslive.Agent{agent},
	}
	writeSnapshot(t, f.dir, "livesession", &snap)
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "livesession")), []wslive.RingEntry{
		{Kind: wslive.RingUser, Text: "Hello from the session"},
		{Kind: wslive.RingReply, Text: "Ready to inspect terminal tabs."},
	}); err != nil {
		t.Fatal(err)
	}
	f.d.Index().Refresh()
	slot, ok := f.d.OpenHostedSlot(SessionDir(f.dir, "livesession"))
	if !ok {
		t.Fatal("no hosted slot for livesession")
	}

	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "livesession")), []wslive.RingEntry{
			{Kind: wslive.RingReply, Text: "New reply while terminal tab active"},
		})
		slot.RingAppended()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer control.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/terminal-chat-tabs.browser.cjs", f.base, control.URL)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium chat terminal tabs: %v", err)
	}
}
