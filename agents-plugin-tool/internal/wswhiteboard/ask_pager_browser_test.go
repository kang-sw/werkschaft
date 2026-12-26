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
// (2, 3), a short technical ack (4), a short policy (5), a policy taller
// than a short pane's page budget (6), and a closing check (7).
func askPagerState(t *testing.T) *State {
	t.Helper()
	st := &State{}
	for i := 1; i <= 24; i++ {
		mustApply(t, st, fmt.Sprintf(`<wb:topic name="t"><wb:reply>reply %d: a reasonably long line of text that keeps the history taller than the pane, so the dock sticks to the bottom edge</wb:reply></wb:topic>`, i))
	}
	opt := func(tag string, n int) string {
		return tag + " " + strings.Repeat("an option sentence long enough to wrap across the dock width, ", n)
	}
	mustApply(t, st, `<wb:topic name="t"><wb:add class="policy"><wb:title>tall policy</wb:title><wb:option>`+opt("A", 3)+`</wb:option><wb:option>`+opt("B", 3)+`</wb:option><wb:option>`+opt("C", 2)+`</wb:option></wb:add></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:add class="check"><wb:title>short check one</wb:title><wb:why>look at the draft</wb:why></wb:add></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:add class="check"><wb:title>short check two</wb:title><wb:why>look at the copy</wb:why></wb:add></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:add class="technical"><wb:title>short technical note</wb:title><wb:why>a detail to acknowledge</wb:why></wb:add></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:add class="policy"><wb:title>short policy</wb:title><wb:option>X</wb:option><wb:option>Y</wb:option></wb:add></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:add class="policy"><wb:title>very tall policy</wb:title><wb:option>`+opt("P", 6)+`</wb:option><wb:option>`+opt("Q", 6)+`</wb:option><wb:option>`+opt("R", 5)+`</wb:option><wb:option>`+opt("S", 5)+`</wb:option></wb:add></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:add class="check"><wb:title>closing check</wb:title><wb:why>last look</wb:why></wb:add></wb:topic>`)
	return st
}

// The open-question pager dock in Chromium: every ask stays mounted in
// .wb-asks while pages pack greedily (short asks share a page, a tall one
// keeps its natural height alone), prev/next and snap scrolling turn pages,
// the dock follows the active page's height and collapses to its bar, a
// batch answer spans pages, and answering neither regroups nor turns the
// page. Requires Playwright. WS_ASK_PAGER_SHOTS=<dir> saves light and dark
// captures at 1280x900 and 1280x600.
func TestAskPagerDockBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	view := BuildView(askPagerState(t), ViewInput{Layout: LayoutFull, ReplyID: "ask-pager", Location: time.UTC})
	view.Lang = "ko"
	regions, err := RenderRegions(view)
	if err != nil {
		t.Fatal(err)
	}
	assets, err := PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	page := `<!DOCTYPE html><html><head><style>` + string(assets.CSS) + `</style></head><body>` + string(assets.Sprite) + `<main>` + string(regions.Board) + `</main><aside>` + string(regions.Panels) + `</aside><script>` + string(wsi18n.Script(view.Lang)) + `</script><script>` + string(assets.AnswersScript) + `</script><script>(function(){` + string(assets.FormScript) + `})();</script></body></html>`
	path := filepath.Join(t.TempDir(), "ask-pager.html")
	if err := os.WriteFile(path, []byte(page), 0o600); err != nil {
		t.Fatal(err)
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/ask-pager.browser.cjs", path, os.Getenv("WS_ASK_PAGER_SHOTS"))
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("ask pager: %v", err)
	}
}
