//go:build browser

package wswhiteboard

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// askPagerState is one topic with a reply-tall history and seven open asks
// of mixed heights, in creation order: a tall policy (1), two short checks
// (2, 3), a short technical ack (4), a short policy (5, held on the board),
// a very tall policy (6), and a closing check (7).
func askPagerState(t *testing.T) *State {
	t.Helper()
	st := &State{}
	for i := 1; i <= 24; i++ {
		mustApply(t, st, fmt.Sprintf(`<wb:topic name="t"><wb:reply>reply %d: a reasonably long line of text that keeps the history taller than the pane, so the jump bar sticks to the bottom edge</wb:reply></wb:topic>`, i))
	}
	opt := func(tag string, n int) string {
		return tag + " " + strings.Repeat("an option sentence long enough to wrap across the topic width, ", n)
	}
	mustApply(t, st, `<wb:topic name="t"><wb:add class="policy"><wb:title>tall policy</wb:title><wb:option>`+opt("A", 3)+`</wb:option><wb:option>`+opt("B", 3)+`</wb:option><wb:option>`+opt("C", 2)+`</wb:option></wb:add></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:add class="check"><wb:title>short check one</wb:title><wb:why>look at the draft</wb:why></wb:add></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:add class="check"><wb:title>short check two</wb:title><wb:why>look at the copy</wb:why></wb:add></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:add class="technical"><wb:title>short technical note</wb:title><wb:why>a detail to acknowledge</wb:why></wb:add></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:add class="policy"><wb:title>short policy</wb:title><wb:option>X</wb:option><wb:option>Y</wb:option></wb:add></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:add class="policy"><wb:title>very tall policy</wb:title><wb:option>`+opt("P", 6)+`</wb:option><wb:option>`+opt("Q", 6)+`</wb:option><wb:option>`+opt("R", 5)+`</wb:option><wb:option>`+opt("S", 5)+`</wb:option></wb:add></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:add class="check"><wb:title>closing check</wb:title><wb:why>last look</wb:why></wb:add></wb:topic>`)
	// Model a single published batch so all replies start mounted. An
	// automatic gap fill can otherwise move the reading position after
	// the fixture has already scrolled to the top.
	entries := st.topicDoc("t").Entries
	for i := range entries {
		entries[i].Seq = st.Seq
	}
	return st
}

// askJumpHarnessCSS mirrors the dashboard rules the bar's layout depends on:
// the sticky reply bar the bar clears (dashboard-board.css .r-board .reply)
// and the maximized topic sheet that becomes the bar's scroller
// (dashboard-board.css section.topic[data-max]).
const askJumpHarnessCSS = `body { margin: 0; padding: 16px; }
.r-board .reply { position: sticky; bottom: 10px; z-index: 1; }
section.topic[data-max] { position: fixed; z-index: 70; top: 52px; left: 16px; right: 16px; bottom: 12px; margin: 0; overflow: auto; overscroll-behavior: contain; background: var(--wb-card); }`

// The open-question jump bar in Chromium: every ask renders expanded inline
// in .wb-asks; the client-only 36px bar before the stack sticks to the
// bottom above the reply bar and the bottom capsule while the body is read,
// docks flush above the stack without covering an ask, jumps smoothly to the
// first open unheld ask (a dot to its own ask, the stack when none is left),
// tracks answers and holds live, sticks to a maximized topic sheet without a
// board reserve, and switches to the latest message when the stack empties.
// The page mirrors the dashboard's sticky reply bar and maximized topic sheet
// (askJumpHarnessCSS). Requires Playwright. WS_ASK_PAGER_SHOTS=<dir> saves
// both modes in dark and light at 1280x800 and 390x844.
func TestAskJumpBarBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	view := BuildView(askPagerState(t), ViewInput{Layout: LayoutFull, ReplyID: "ask-pager", Held: []int{5}, Location: time.UTC})
	view.Lang = "ko"
	regions, err := RenderRegions(view)
	if err != nil {
		t.Fatal(err)
	}
	assets, err := PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	page := `<!DOCTYPE html><html><head><meta charset="utf-8"><style>` + string(assets.CSS) + `</style><style>` + askJumpHarnessCSS + `</style></head><body>` + string(assets.Sprite) + `<main id="bcol" class="r-board">` + string(regions.Board) + `</main><aside>` + string(regions.Panels) + `</aside><script>` + string(wsi18n.Script(view.Lang)) + `</script><script>` + string(assets.AnswersScript) + `</script><script>(function(){` + string(assets.FormScript) + `})();</script></body></html>`
	path := filepath.Join(t.TempDir(), "ask-pager.html")
	if err := os.WriteFile(path, []byte(page), 0o600); err != nil {
		t.Fatal(err)
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/ask-pager.browser.cjs", path, os.Getenv("WS_ASK_PAGER_SHOTS"))
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("ask jump bar: %v", err)
	}
}
