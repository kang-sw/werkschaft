package wsdashboard

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// TestWarmSwitchReadsBrowser checks in Chromium that the region updates a
// hidden framed page held apply on its show with one scroll read phase, not
// one per region.
func TestWarmSwitchReadsBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runPageBrowser(t, "testdata/warm-switch-reads.browser.cjs", nil)
}

// TestSessionSwapBrowser checks in Chromium that a framed session page swaps
// another session in place (dashboard-session-swap.js) with nothing of the
// one it ended left behind (A -> B -> A), and that the shell switches
// sessions in its one frame. livepeer is a second live session of
// livesession's kind; boardsession, of another kind, loads in the same frame.
func TestSessionSwapBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runPageBrowser(t, "testdata/session-swap.browser.cjs", func(f *pageFixture) {
		addLivePeer(t, f)
		peer, ok := f.d.Index().Session("livepeer")
		if !ok {
			t.Fatal("livepeer missing from fixture")
		}
		peer.Harness = "pi"
		if err := WriteRegistration(f.dir, peer.Registration); err != nil {
			t.Fatal(err)
		}
		// Each session has a real panel so the browser pins the served article.
		for _, row := range []struct{ id, text string }{
			{"livesession", "live board text"}, {"livepeer", "peer board text"},
		} {
			state := &wswhiteboard.State{Seq: 1, Topics: []wswhiteboard.TopicDoc{{
				Name: "Plan", Entries: []wswhiteboard.Entry{{
					ID: "e1", Kind: wswhiteboard.EntryPanel, PanelID: "p1",
					Recap: row.text, Text: row.text,
				}},
			}}}
			board, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(state, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull}))
			if err != nil {
				t.Fatal(err)
			}
			page := f.src.page(row.id)
			page.Board = board
			f.src.setPage(row.id, page)
		}
		// Real served boards exercise reset and mount at both bounded and large sizes.
		for _, count := range []int{1, 280, 1000} {
			for _, side := range []string{"a", "b"} {
				id := fmt.Sprintf("viewport%s%d", side, count)
				now := time.Now()
				register(t, f.dir, id, f.project, now)
				state := &wswhiteboard.State{Seq: 1}
				for i := 0; i < count; i++ {
					state.Topics = append(state.Topics, wswhiteboard.TopicDoc{
						Name: fmt.Sprintf("Viewport %s %d", side, i),
						Body: strings.Repeat("A readable board paragraph.\n\n", 40),
					})
				}
				board, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(state, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull}))
				if err != nil {
					t.Fatal(err)
				}
				f.src.setPage(id, PageContent{HasBoard: true, Seq: 1, Board: board})
				writeSnapshot(t, f.dir, id, &wslive.Snapshot{SchemaVersion: 1, Adapter: "claude", UpdatedAt: now.UnixMilli(), HeartbeatMs: 30000})
			}
		}
		f.d.Index().Refresh()
	})
}

// TestSwapForcedLayoutsBrowser checks in Chromium, from a trace, how many
// layouts a session swap forces: the boot's geometry reads run in one read
// phase (dashboard-layout-phase.js), not one per write, and the count stays
// within the script's bound.
func TestSwapForcedLayoutsBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runPageBrowser(t, "testdata/swap-layouts.browser.cjs", func(f *pageFixture) { addLivePeer(t, f) })
}

// addLivePeer adds livepeer, a second live session of livesession's kind.
func addLivePeer(t *testing.T, f *pageFixture) {
	t.Helper()
	now := time.Now()
	register(t, f.dir, "livepeer", f.project, now)
	f.src.setPage("livepeer", PageContent{HasBoard: true, Seq: 2, Board: boardRegions(t, "peer board text")})
	writeSnapshot(t, f.dir, "livepeer", &wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: now.UnixMilli(), HeartbeatMs: 30000})
	f.d.Index().Refresh()
	waitFor(t, "livepeer in the index", func() bool { _, ok := f.d.Index().Session("livepeer"); return ok })
}

// runPageBrowser runs a Chromium script against a page fixture.
func runPageBrowser(t *testing.T, script string, setup func(*pageFixture)) {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	SetDevAssets(nil)
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
	})
	if setup != nil {
		setup(f)
	}
	budget := 2 * time.Minute
	if script == "testdata/session-swap.browser.cjs" {
		// Resource/shell coverage plus six real 1/280/1000-card viewport cases
		// share this process; each assertion still keeps its own bounded wait.
		budget = 4 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	args := []string{script, f.base}
	if selected := os.Getenv("WS_SESSION_VIEWPORT_CASE"); script == "testdata/session-swap.browser.cjs" && selected != "" {
		args = append(args, selected)
	}
	out, err := exec.CommandContext(ctx, "node", args...).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("%s Chromium acceptance: %v", script, err)
	}
}
