package wsdashboard

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// TestConvOlderScrollBrowser scrolls a real multi-page conversation upward in
// Chromium with wheel input and checks that each older page is prepended with
// the reader's top message held at the same viewport offset: no rocket to the
// top, no runaway chain of pages, no snap to the bottom.
func TestConvOlderScrollBrowser(t *testing.T) {
	// 400 entries of varying height (short lines, long paragraphs, code
	// blocks), so every 50-entry page is several screens tall.
	entries := make([]wslive.RingEntry, 0, 400)
	for i := 0; i < 400; i++ {
		kind, text := wslive.RingUser, fmt.Sprintf("Turn #%03d question", i)
		if i%2 == 1 {
			kind = wslive.RingReply
			switch i % 6 {
			case 1:
				text = fmt.Sprintf("Turn #%03d answer\n\n%s", i, strings.Repeat("A long explanatory paragraph that wraps over several lines in the pane. ", 12))
			case 3:
				text = fmt.Sprintf("Turn #%03d answer\n\n```go\n%s```", i, strings.Repeat("func f() { println(\"code line\") }\n", 14))
			default:
				text = fmt.Sprintf("Turn #%03d answer\n\nshort", i)
			}
		}
		entries = append(entries, wslive.RingEntry{Kind: kind, Text: text})
	}
	t.Run("near-top", func(t *testing.T) { runConvOlderScroll(t, entries, "near") })
	// 261129-1735: momentum pins the pane at scrollTop 0 before the page lands.
	t.Run("at-top", func(t *testing.T) { runConvOlderScroll(t, entries, "edge") })
}

// TestConvOlderScrollTurnsBrowser is the lead conversation of 261129-1735:
// every completed turn is longer than a 50-entry page, so each page boundary
// cuts a turn and the box's top row is that turn's summary, which the next
// page supersedes (dedupTurn absorbs it into a hidden marker).
func TestConvOlderScrollTurnsBrowser(t *testing.T) {
	var entries []wslive.RingEntry
	for turn := 0; turn < 8; turn++ {
		entries = append(entries, wslive.RingEntry{Kind: wslive.RingUser, Text: fmt.Sprintf("Turn #%d question", turn)})
		for i := 0; i < 64; i++ {
			if i%8 == 7 {
				entries = append(entries, wslive.RingEntry{Kind: wslive.RingReply, Text: fmt.Sprintf("Turn #%d progress %d\n\n%s", turn, i, strings.Repeat("Progress notes that wrap over a few lines in the pane. ", 6))})
				continue
			}
			entries = append(entries, wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{
				Calls: 1, DurationMs: 400, Batches: []wslive.ToolBatch{{Names: []string{"Read"}, Calls: 1, DurationMs: 400}},
			}})
		}
		entries = append(entries, wslive.RingEntry{Kind: wslive.RingReply, Text: fmt.Sprintf("Turn #%d answer\n\n%s", turn, strings.Repeat("The final answer of the turn, long enough to wrap. ", 8))})
		entries = append(entries, wslive.RingEntry{Kind: wslive.RingTurn, Done: 56, DurationMs: 60_000, AddedTokens: 4_000, Reason: "completed"})
	}
	t.Run("near-top", func(t *testing.T) { runConvOlderScroll(t, entries, "near") })
	t.Run("at-top", func(t *testing.T) { runConvOlderScroll(t, entries, "edge") })
}

func runConvOlderScroll(t *testing.T, entries []wslive.RingEntry, scenario string) {
	t.Helper()
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		if h, err := os.UserHomeDir(); err == nil {
			t.Setenv("PLAYWRIGHT_BROWSERS_PATH", filepath.Join(h, "Library", "Caches", "ms-playwright"))
		}
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	SetDevAssets(nil)

	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
	})
	repo := filepath.Join(t.TempDir(), "devenv")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	writeTestReg(t, f.dir, Registration{
		ReplyID: "leadsess", Project: repo, Harness: "claude", Hosted: true, HostPID: 12345,
		RegisteredAt: now.UTC().Format(time.RFC3339), HeartbeatAt: now.UTC().Format(time.RFC3339),
	})
	f.src.setPage("leadsess", PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "lead board")})
	writeSnapshot(t, f.dir, "leadsess", &wslive.Snapshot{
		SchemaVersion: 1, ReplyID: "leadsess", Adapter: "claude", UpdatedAt: now.UnixMilli(), HeartbeatMs: 30000,
		Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
	})
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "leadsess")), entries); err != nil {
		t.Fatal(err)
	}
	f.d.Index().Refresh()
	waitFor(t, "session indexed", func() bool { _, ok := f.d.Index().Session("leadsess"); return ok })

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/conv-older-scroll.browser.cjs", f.base, scenario)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("older-history scroll in Chromium (%s): %v", scenario, err)
	}
}
