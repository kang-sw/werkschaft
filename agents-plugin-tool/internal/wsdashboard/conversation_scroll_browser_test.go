//go:build browser

package wsdashboard

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// TestConversationScrollBrowser drives the real #convo scroll controller in
// Chromium: a slow upward wheel while streaming, swaps and resizes while
// reading, height changes above the viewport, composer growth while following
// and re-arming at the bottom. The daemon has only disposable data and no
// provider; set WS_SCROLL_ONLY to a comma list of case names to narrow a run.
func TestConversationScrollBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for disposable Chromium acceptance")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("OWN test_pid=%d (daemon is in-process)", os.Getpid())
	home := t.TempDir()
	for _, key := range []string{"HOME", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "WS_CACHE_HOME", "WS_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME"} {
		dir := filepath.Join(home, key)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(key, dir)
	}
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	f := startPageFixture(t, func(o *DaemonOptions) { o.Home = os.Getenv("HOME") })
	updates := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stage := r.URL.Query().Get("stage")
		n, ok := map[string]int{"initial": 35, "reply": 43, "growth": 51, "cancelled": 59}[stage]
		if !ok {
			http.Error(w, "unknown fixture stage", http.StatusBadRequest)
			return
		}
		var text strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&text, "Conversation paragraph %02d. Real streamed reply text for the scroll controller browser fixture.\n\n", i)
		}
		text.WriteString("TAIL-" + stage)
		f.d.snapshots.SetLive(f.dir, "livesession", wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 3600000,
			Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying}, Reply: &wslive.Reply{Text: text.String()}}})
		f.d.broker.wake(liveDep("livesession"))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer updates.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/convo-scroll.browser.cjs")
	cmd.Env = append(os.Environ(), "SCROLL_BASE="+f.base, "SCROLL_UPDATES="+updates.URL, "SCROLL_SHOTS="+os.Getenv("WS_SCROLL_SHOTS"), "SCROLL_ONLY="+os.Getenv("WS_SCROLL_ONLY"))
	cmd.WaitDelay = 5 * time.Second
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Logf("OWN node_pid=%d fixture=%s updates=%s isolated_home=%s", cmd.Process.Pid, f.base, updates.URL, home)
	err = cmd.Wait()
	t.Log(out.String())
	if err != nil {
		t.Fatalf("conversation scroll Chromium: %v", err)
	}
	t.Logf("OWN node_pid=%d reaped", cmd.Process.Pid)
}
