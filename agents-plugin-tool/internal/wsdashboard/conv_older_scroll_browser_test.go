//go:build browser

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

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
)

// TestConvOlderScrollBrowser scrolls a real multi-page conversation upward in
// Chromium with wheel input and checks that each older page is prepended with
// the reader's top message held at the same viewport offset: no rocket to the
// top, no runaway chain of pages, no snap to the bottom.
func TestConvOlderScrollBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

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
	// Every page is several screens: the reader stays far above 1000px.
	t.Run("near-top", func(t *testing.T) { runConvOlderScroll(t, entries, convOlderRun{scenario: "near", floor: 1000}) })
	// 261129-1735: momentum pins the pane at scrollTop 0 before the page lands.
	t.Run("at-top", func(t *testing.T) { runConvOlderScroll(t, entries, convOlderRun{scenario: "edge", floor: 1000}) })
}

// TestConvOlderScrollTurnsBrowser is the lead conversation of 261129-1735:
// every completed turn is longer than a 50-entry page, so each page boundary
// cuts a turn and the box's top row is that turn's summary, which the next
// page supersedes (dedupTurn absorbs it into a hidden marker).
func TestConvOlderScrollTurnsBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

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
	t.Run("near-top", func(t *testing.T) { runConvOlderScroll(t, entries, convOlderRun{scenario: "near", floor: 160}) })
	t.Run("at-top", func(t *testing.T) { runConvOlderScroll(t, entries, convOlderRun{scenario: "edge", floor: 160}) })
}

// TestConvOlderScrollWhiteboardOnlyBrowser is the owner's mode in 261129-1735:
// whiteboard-only folds every reply of a completed turn and collapses a run
// of completed turns behind one cluster header. Each 50-entry period is two
// questions and four turns [Q Q' t1 t2 t3 t4], and the ring ends 5 entries
// into one, so every page starts at t2: the box's top row is the header of
// t2..t4, with 42+ hidden rows after it. The older page brings t1, which
// joins the run, so the header is rebuilt above and the old one removed.
func TestConvOlderScrollWhiteboardOnlyBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	var entries []wslive.RingEntry
	turn := func(n, replies int) {
		entries = append(entries, wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{
			Calls: 1, DurationMs: 400, Batches: []wslive.ToolBatch{{Names: []string{"Read"}, Calls: 1, DurationMs: 400}},
		}})
		for i := 0; i < replies; i++ {
			entries = append(entries, wslive.RingEntry{Kind: wslive.RingReply, Text: fmt.Sprintf("Turn #%d progress %d", n, i)})
		}
		entries = append(entries, wslive.RingEntry{Kind: wslive.RingTurn, Origin: wslive.OriginWhiteboard, Done: 1, DurationMs: 60_000, AddedTokens: 4_000, Reason: "completed"})
	}
	question := func(n int, tag string) {
		entries = append(entries, wslive.RingEntry{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard,
			Text: fmt.Sprintf("Question %d%s\n\n%s", n, tag, strings.Repeat("A long question paragraph that wraps over a few lines in the pane.\n\n", 40))})
	}
	for p := 0; p <= 8; p++ {
		question(p, "a")
		question(p, "b")
		turn(p*4, 1) // 3 entries
		if p == 8 {
			break
		}
		for k := 1; k <= 3; k++ {
			turn(p*4+k, 13) // 15 entries each
		}
	}
	// The framed page draws only the newest 12 rows (frame_window.go
	// frameEntryFirst), and the pages that follow are cut 12 rows from the
	// ring's end, so a 12-row tail keeps every page boundary at t2 as above.
	question(9, "a")
	turn(33, 9)
	if len(entries)%50 != 17 {
		t.Fatalf("fixture misaligned: %d entries", len(entries))
	}
	t.Run("at-top", func(t *testing.T) {
		runConvOlderScroll(t, entries, convOlderRun{scenario: "edge", floor: 160, wbOnly: true})
	})
}

type convOlderRun struct {
	scenario string // "near" or "edge"
	floor    int    // scrollTop the reader stays above after a page lands
	wbOnly   bool   // whiteboard-only mode on
}

func runConvOlderScroll(t *testing.T, entries []wslive.RingEntry, run convOlderRun) {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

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
	wsdevassets.Revert()

	repo := filepath.Join(t.TempDir(), "devenv")
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		if run.wbOnly {
			o.Agents = &stubWhiteboardAgentHost{project: repo, meta: map[string]AgentSessionMeta{
				"leadsess": {Hosted: true, Active: true, WhiteboardOnly: true, WhiteboardOnlyRev: 1},
			}}
		}
	})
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
	wb := "0"
	if run.wbOnly {
		wb = "1"
	}
	cmd := exec.CommandContext(ctx, "node", "testdata/conv-older-scroll.browser.cjs", f.base, run.scenario, fmt.Sprint(run.floor), wb)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("older-history scroll in Chromium (%+v): %v", run, err)
	}
}
