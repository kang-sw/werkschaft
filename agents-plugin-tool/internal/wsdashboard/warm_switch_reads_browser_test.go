//go:build browser

package wsdashboard

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// TestWarmSwitchReadsBrowser checks in Chromium that the region updates a
// hidden framed page held apply across tasks, without reading pane offsets
// that belong to the conversation and board anchor controllers.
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
// Its board-restore subtests swap boards of 1, 280 and 1,000 topics.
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
		f.d.Index().Refresh()
	})
	// The board's reading place survives A -> B -> A on its own: the swap back
	// lands A's reading card at the same offset with no caller selecting it.
	for _, n := range []int{1, 280, 1000} {
		t.Run(fmt.Sprintf("board-restore-%d", n), func(t *testing.T) {
			t.Setenv("WS_BOARD_TOPICS", strconv.Itoa(n))
			runPageBrowser(t, "testdata/session-swap-board.browser.cjs", func(f *pageFixture) {
				addLivePeer(t, f)
				for _, id := range []string{"livesession", "livepeer"} {
					page := f.src.page(id)
					page.HasBoard = true
					page.Board = sessionBoardOf(t, id, n)
					f.src.setPage(id, page)
				}
				f.d.Index().Refresh()
			})
		})
	}
}

// sessionBoardOf renders n topics of varied height, named after the session so
// the two boards never share a card key.
func sessionBoardOf(t *testing.T, id string, n int) wswhiteboard.Regions {
	t.Helper()
	state := &wswhiteboard.State{Seq: 1}
	for i := 0; i < n; i++ {
		body := strings.Repeat(fmt.Sprintf("%s paragraph %d.\n\n", id, i), 1+i%5)
		state.Topics = append(state.Topics, wswhiteboard.TopicDoc{Name: fmt.Sprintf("%s topic %d", id, i), Body: body, Changed: 1})
	}
	regions, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(state, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull}))
	if err != nil {
		t.Fatal(err)
	}
	return regions
}

// TestPhase1ProgressiveLookBrowser observes the real deferred diagram's loading
// placeholder and fill, and final content after a swapped session's region burst.
func TestPhase1ProgressiveLookBrowser(t *testing.T) {
	runPageBrowser(t, "testdata/phase1-progressive-look.browser.cjs", func(f *pageFixture) { addLivePeer(t, f) })
}

// TestSwapForcedLayoutsBrowser checks in Chromium, from a trace, how many
// layouts a session swap forces: the boot's geometry reads run in one read
// phase (../../wswhiteboard/assets/layout-phase.js), not one per write, and the count stays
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
	wsdevassets.Revert()
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
	})
	if setup != nil {
		setup(f)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", script, f.base).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("%s Chromium acceptance: %v", script, err)
	}
}
