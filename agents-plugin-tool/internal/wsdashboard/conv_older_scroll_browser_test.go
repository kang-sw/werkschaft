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
	"github.com/kang-sw/devenv/internal/wstestutil"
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
	t.Run("date-edge", func(t *testing.T) { runConvOlderScroll(t, entries, convOlderRun{scenario: "date-edge", floor: 1000}) })
	t.Run("other-day", func(t *testing.T) { runConvOlderScroll(t, entries, convOlderRun{scenario: "other-day", floor: 1000}) })
	t.Run("wheeling", func(t *testing.T) { runConvOlderScroll(t, entries, convOlderRun{scenario: "wheeling", floor: 1000}) })
	t.Run("phone", func(t *testing.T) { runConvOlderScroll(t, entries, convOlderRun{scenario: "phone", floor: 1000}) })
	// Land on a temporary date wrapper in the initial frame, then on a
	// hidden marker or a whiteboard continuation at the next page cut.
	first := len(entries) - frameEntryFirst
	cut := first - 50
	t.Run("card", func(t *testing.T) {
		rows := append([]wslive.RingEntry(nil), entries...)
		rows[first] = wslive.RingEntry{Kind: wslive.RingCard, Card: &wslive.CardRef{Store: "fixture", Alias: "f1", Title: "Reading a card"}}
		runConvOlderScroll(t, rows, convOlderRun{scenario: "card", floor: 1000})
	})
	t.Run("hidden", func(t *testing.T) {
		rows := append([]wslive.RingEntry(nil), entries...)
		rows[cut] = wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{}}
		runConvOlderScroll(t, rows, convOlderRun{scenario: "hidden", floor: 1000})
	})
	t.Run("topic", func(t *testing.T) {
		rows := append([]wslive.RingEntry(nil), entries...)
		rows[cut-1], rows[cut] = dashboardEffect("older panel"), dashboardEffect("reading here")
		runConvOlderScroll(t, rows, convOlderRun{scenario: "topic", floor: 1000})
	})
}

// TestConvOlderScrollTurnsBrowser cuts each long chronological turn across
// history pages; original tool/reply rows remain stable scroll anchors.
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

// TestConvOlderScrollWhiteboardOnlyBrowser checks paging with prompt posture
// enabled. Long runs of replies remain visible in chronological order.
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
	// frameEntryFirst); the 12-row tail cuts each page across long reply runs.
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
	scenario string // "near" follows the wheel, "date-edge" straddles the date, others reach scrollTop 0
	floor    int    // scrollTop the reader stays above after a page lands
	wbOnly   bool   // whiteboard-only mode on
}

func runConvOlderScroll(t *testing.T, entries []wslive.RingEntry, run convOlderRun) {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	wstestutil.RequirePlaywright(t)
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
