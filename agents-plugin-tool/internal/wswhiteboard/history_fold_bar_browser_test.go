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

// foldBarState is one topic of older log ranges split by replies: fold A
// (the topic's creation and a state change among 40 logs, so it carries a
// system toggle), reply R0, fold B (60 logs and one state change), the
// quoted reply R1, fold C (five logs) and the live batch's tail run L (the
// sixth log; every log folds, a run never crosses into the live part). Folds
// count at their expanded height, so B fills the window and A and R0 stay
// in the history gap. extra appends that many further logs.
func foldBarState(t *testing.T, extra int) *State {
	t.Helper()
	st := &State{}
	seq := 0
	logs := func(n int) {
		for i := 0; i < n; i++ {
			seq++
			mustApply(t, st, fmt.Sprintf(`<wb:topic name="t"><wb:log>log %d: a reasonably long line of text for the history window</wb:log></wb:topic>`, seq))
		}
	}
	logs(20)
	mustApply(t, st, `<wb:topic name="t"><wb:state value="researching"/></wb:topic>`)
	logs(20)
	mustApply(t, st, `<wb:topic name="t"><wb:reply>Plain reply without a quoted question.</wb:reply></wb:topic>`)
	logs(30)
	mustApply(t, st, `<wb:topic name="t"><wb:state value="discussing"/></wb:topic>`)
	logs(30)
	mustApply(t, st, `<wb:topic name="t"><wb:reply about="Why does the &lt;b&gt;fold&lt;/b&gt; keep three logs?">Three keeps the **latest context** visible, see <ws:wref topic="t"/>.

- older logs fold
- replies never fold</wb:reply></wb:topic>`)
	logs(6 + extra)
	return st
}

// foldBarResizeState is 60 runs of four long logs and a short reply. Each
// run is one closed fold of prose that wraps differently by width, so the
// window cut after a resize shows whether expanded heights were re-measured.
func foldBarResizeState(t *testing.T) *State {
	t.Helper()
	st := &State{}
	prose := strings.Repeat("a long line of history prose that wraps differently at each board width ", 4)
	for i := 1; i <= 60; i++ {
		for j := 1; j <= 4; j++ {
			mustApply(t, st, fmt.Sprintf(`<wb:topic name="t"><wb:log>run %d log %d: %s</wb:log></wb:topic>`, i, j, prose))
		}
		mustApply(t, st, fmt.Sprintf(`<wb:topic name="t"><wb:reply>reply %d</wb:reply></wb:topic>`, i))
	}
	return st
}

func foldBarPage(t *testing.T, st *State, path string) {
	t.Helper()
	view := BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "fold-bar", Location: time.UTC})
	regions, err := RenderRegions(view)
	if err != nil {
		t.Fatal(err)
	}
	assets, err := PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	page := `<!DOCTYPE html><html><head><style>` + string(assets.CSS) + `</style></head><body>` + string(assets.Sprite) + `<main>` + string(regions.Board) + `</main><aside>` + string(regions.Panels) + `</aside><script>` + string(wsi18n.Script(view.Lang)) + `</script><script>` + string(assets.AnswersScript) + `</script><script>(function(){` + string(assets.FormScript) + `})();</script></body></html>`
	if err := os.WriteFile(path, []byte(page), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Fold Bar B and the compact reply card in Chromium, dark and light: closed
// folds hold the window at their expanded height; the bar toggles by
// keyboard with aria-expanded; expand/collapse all and the system toggle are
// independent and reversible; a jump into a fold reveals its entry; a swap
// restores the fold state; a further log becomes the tail run; after a
// narrowing and a widening resize, load older cuts at fresh expanded
// heights, not ones cached at the old width; the reply
// clock sits beside the quote or the first line of prose. Toggles and loads
// are measured (DOM mutations, forced layouts, requests). Needs
// Playwright. WS_FOLD_BAR_SHOTS=<dir> saves dark/light captures
// and the mockup references beside them.
func TestHistoryFoldBarBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	dir := t.TempDir()
	three, four := filepath.Join(dir, "three.html"), filepath.Join(dir, "four.html")
	foldBarPage(t, foldBarState(t, 0), three)
	foldBarPage(t, foldBarState(t, 1), four)
	resize := filepath.Join(dir, "resize.html")
	foldBarPage(t, foldBarResizeState(t), resize)
	mockup, err := filepath.Abs("../../../ai-docs/assets/mockups/261208/wb-log-compaction/index.html")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/history-fold-bar.cjs", three, four, resize, mockup, os.Getenv("WS_FOLD_BAR_SHOTS"))
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("fold bar: %v", err)
	}
}
