//go:build browser

package wswhiteboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The panel header contract in Chromium over {standalone, paired} x {natural,
// sticky}: the header body (title and mail mark) opens a closed panel and
// scrolls an open one to the top without ever folding it, only the chevron
// folds and reopens (persisted across reload), Enter/Space follow the same
// split, and sibling header actions never fold.
func TestPanelHeaderContractBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	// One topic with an unpaired and a paired panel, both live and open.
	view := BuildView(topicRecapStickyState(t), ViewInput{Layout: LayoutFull, ReplyID: "panel-header-contract", Location: time.UTC})
	regions, err := RenderRegions(view)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(regions.Board), `class="wb-pair-reply"`) {
		t.Fatalf("paired panel missing from the fixture:\n%s", regions.Board)
	}
	assets, err := PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	// Tall bodies and a page tail give every panel room to stick and to be
	// scrolled back to the top.
	page := `<!doctype html><html data-wb-reply="panel-header-contract"><head><meta charset="utf-8"><style>
body { margin: 0; padding: 16px 16px 1600px; }
main { max-width: 960px; margin: 0 auto; }
.entry-panel > .entry-body { min-height: 1400px; }
</style><style>` + string(assets.CSS) + `</style></head><body>` + string(assets.Sprite) + `<main id="bcol">` + string(regions.Board) + `</main><script>` + string(wsi18n.Script(view.Lang)) + `</script><script>` + string(assets.AnswersScript) + `</script><script>(function(){` + string(assets.FormScript) + `})();</script></body></html>`
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(page))
			return
		}
		if data, kind, ok := FrameAsset(strings.TrimPrefix(r.URL.Path, "/")); ok {
			w.Header().Set("Content-Type", kind)
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/panel-header-contract.browser.cjs", srv.URL)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("panel header contract: %v", err)
	}
}
