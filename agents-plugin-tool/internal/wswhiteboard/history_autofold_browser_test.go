//go:build browser

package wswhiteboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// History an owner loaded above a fold folds back into the gap once the whole
// topic card has left the viewport, while the visible line below stays put;
// the fold row loads again afterwards. Also pins the dedicated GitLab-diff
// tonal gap band, left gutter, and right-aligned borderless load action in
// both themes. Requires Playwright.
func TestHistoryAutoFoldBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	dir := t.TempDir()
	st := &State{}
	// Three 150-line pages leave enough history for two visible-height windows and a reload.
	for _, topic := range []string{"a", "b"} {
			for i := 1; i <= 450; i++ {
			mustApply(t, st, windowLine(topic, i))
		}
	}
	view := BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "fold", Location: time.UTC})
	regions, err := RenderRegions(view)
	if err != nil {
		t.Fatal(err)
	}
	assets, err := PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	page := `<!DOCTYPE html><html><head><style>` + string(assets.CSS) + `</style></head><body>` + string(assets.Sprite) + `<main>` + string(regions.Board) + `</main><aside>` + string(regions.Panels) + `</aside><script>` + string(wsi18n.Script(view.Lang)) + `</script><script>` + string(assets.AnswersScript) + `</script><script>(function(){` + string(assets.FormScript) + `})();</script></body></html>`
	path := filepath.Join(dir, "board.html")
	if err := os.WriteFile(path, []byte(page), 0o600); err != nil {
		t.Fatal(err)
	}
	shots := os.Getenv("WS_AUTOFOLD_SHOTS")
	if shots == "" {
		shots = dir
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/history-autofold.cjs", path, shots)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("auto-fold: %v", err)
	}
}
