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

// TestConversationEntriesFollowBrowser proves bottom auto-follow in Chromium
// for real ring entries appended through the #r-entries merge, for burst
// appends and for streaming reply growth, that an upward wheel disengages it
// and that returning to the bottom re-engages it. Disposable data, no provider.
func TestConversationEntriesFollowBrowser(t *testing.T) {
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
	ringDir := wslive.RingDir(SessionDir(f.dir, "livesession"))
	updates := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		stage := q.Get("stage")
		if stage == "entry" {
			var text strings.Builder
			for i := 0; i < 6; i++ {
				fmt.Fprintf(&text, "%s line %d of a real appended entry\n\n", q.Get("tag"), i)
			}
			if err := wslive.AppendRing(ringDir, []wslive.RingEntry{{Kind: wslive.RingUser, Origin: wslive.OriginTerminal, Text: text.String()}}); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			f.d.broker.wake(ringDep("livesession"))
			w.WriteHeader(http.StatusNoContent)
			return
		}
		now := time.Now().UnixMilli()
		if stage == "tool" {
			if err := wslive.AppendRing(ringDir, []wslive.RingEntry{{Kind: wslive.RingMail, Direction: wslive.MailSent, Peer: "worker@worktree", Title: "Live tool status", HistoryKey: "follow-live-mail"}}); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			start := now - 95000
			background := 7
			f.d.snapshots.SetLive(f.dir, "livesession", wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: now, HeartbeatMs: 3600000,
				Usage: &wslive.Usage{Background: &background},
				Lead: wslive.Lead{
					TurnStartedAt: start, TurnAddedTokens: 21200,
					ToolGap: &wslive.ToolSummary{Calls: 1, Batches: []wslive.ToolBatch{
						{Names: []string{"mcp_ws_mailbox_send"}, Calls: 1, CallArgs: []wslive.ToolCallArgs{{ID: "follow-live-send", Name: "mcp_ws_mailbox_send", ArgsPreview: "Live tool status"}}},
					}},
					Activity: wslive.Activity{Phase: wslive.PhaseTool, PhaseStartedAt: now - 1000, Done: 10, Batches: []wslive.BatchView{
						{StartedAt: now - 1000, Running: &wslive.RunningView{ToolName: "mcp_ws_mailbox_send", StartedAt: now - 1000}},
					}},
				}})
			f.d.broker.wake(ringDep("livesession"))
			f.d.broker.wake(liveDep("livesession"))
			w.WriteHeader(http.StatusNoContent)
			return
		}
		n, ok := map[string]int{"initial": 35, "reply": 43, "growth": 51, "cancelled": 59}[stage]
		if !ok {
			http.Error(w, "unknown fixture stage", http.StatusBadRequest)
			return
		}
		var text strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&text, "Conversation paragraph %02d. Real streamed reply text for the entries-follow browser fixture.\n\n", i)
		}
		text.WriteString("TAIL-" + stage)
		f.d.snapshots.SetLive(f.dir, "livesession", wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: now, HeartbeatMs: 3600000,
			Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying}, Reply: &wslive.Reply{Text: text.String()}}})
		f.d.broker.wake(liveDep("livesession"))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer updates.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/convo-entries-follow.browser.cjs")
	cmd.Env = append(os.Environ(), "EFOLLOW_BASE="+f.base, "EFOLLOW_UPDATES="+updates.URL, "EFOLLOW_SHOTS="+os.Getenv("WS_EFOLLOW_SHOTS"))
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
		t.Fatalf("conversation entries follow Chromium: %v", err)
	}
	t.Logf("OWN node_pid=%d reaped", cmd.Process.Pid)
}
