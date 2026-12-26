//go:build browser

package wswhiteboard

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// openAsksState is one topic whose history folds around an answered policy
// (1), an open check (2) and an open policy (3), each far enough from the
// others and from the latest line (which references (1)) that a jump to one
// leaves folds on both sides. Every log, ask line and answer folds into
// 1-line runs, so every tenth line is a reply (which never folds) to keep
// enough whole rows around each target; the latest line is a reply so its
// reference stays clickable outside a run.
func openAsksState(t *testing.T) *State {
	t.Helper()
	st := &State{}
	seq := 0
	logs := func(n int) {
		for i := 0; i < n; i++ {
			seq++
			kind := "log"
			if seq%10 == 0 {
				kind = "reply"
			}
			mustApply(t, st, fmt.Sprintf(`<wb:topic name="t"><wb:%s>%s %d: a reasonably long line of text for the history window</wb:%s></wb:topic>`, kind, kind, seq, kind))
		}
	}
	logs(30)
	mustApply(t, st, `<wb:topic name="t"><wb:add class="policy"><wb:title>answered policy</wb:title><wb:option>A</wb:option><wb:option>B</wb:option></wb:add></wb:topic>`)
	logs(10)
	mustApply(t, st, `<wb:answer id="1" value="a">pick A</wb:answer>`)
	logs(100)
	mustApply(t, st, `<wb:topic name="t"><wb:add class="check"><wb:title>open check</wb:title><wb:why>look at the draft</wb:why></wb:add></wb:topic>`)
	logs(100)
	mustApply(t, st, `<wb:topic name="t"><wb:add class="policy"><wb:title>open policy</wb:title><wb:option>X</wb:option><wb:option>Y</wb:option><wb:recommend>a</wb:recommend></wb:add></wb:topic>`)
	// Older logs fold into one row per contiguous range (Fold Bar B); the
	// panel, which never folds, splits this range so a row still stays in the
	// gap between the policy's ask line and the latest window.
	logs(75)
	mustApply(t, st, `<wb:topic name="t"><wb:panel title="ctx">between the folds</wb:panel></wb:topic>`)
	logs(75)
	mustApply(t, st, `<wb:topic name="t"><wb:reply>the earlier pick <ws:wref q="1"/> still holds</wb:reply></wb:topic>`)
	return st
}

// Open asks in Chromium: the cards stack after the history in creation
// order with no check chip in the head; a card's jump and an item reference
// each materialize only the region around a folded target, ring it, and
// bring it into view. Requires Playwright. WS_OPEN_ASKS_PAGE=<path>
// keeps the rendered page; WS_OPEN_ASKS_SHOTS=<dir> saves dark captures at
// 806 and 420 px.
func TestOpenAsksStackAtTheCardBottomBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	view := BuildView(openAsksState(t), ViewInput{Layout: LayoutFull, ReplyID: "open-asks", Location: time.UTC})
	regions, err := RenderRegions(view)
	if err != nil {
		t.Fatal(err)
	}
	assets, err := PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	page := `<!DOCTYPE html><html><head><style>` + string(assets.CSS) + `</style></head><body>` + string(assets.Sprite) + `<main>` + string(regions.Board) + `</main><aside>` + string(regions.Panels) + `</aside><script>` + string(wsi18n.Script(view.Lang)) + `</script><script>` + string(assets.AnswersScript) + `</script><script>(function(){` + string(assets.FormScript) + `})();</script></body></html>`
	path := os.Getenv("WS_OPEN_ASKS_PAGE")
	if path == "" {
		path = filepath.Join(t.TempDir(), "open-asks.html")
	}
	if err := os.WriteFile(path, []byte(page), 0o600); err != nil {
		t.Fatal(err)
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/open-asks.browser.cjs", path, os.Getenv("WS_OPEN_ASKS_SHOTS"))
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("open asks: %v", err)
	}
}
