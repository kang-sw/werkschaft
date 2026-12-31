//go:build browser

package wswhiteboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestTopicNavBottomBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: Chromium subprocess")
	}
	wstestutil.RequirePlaywright(t)
	st := askPagerState(t)
	mustApply(t, st, `<wb:topic name="s"><wb:reply>short</wb:reply></wb:topic>`)
	view := BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "topic-nav", Location: time.UTC})
	regions, err := RenderRegions(view)
	if err != nil {
		t.Fatal(err)
	}
	assets, err := PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	// Leave room to distinguish an exact card landing from an extent clamp.
	page := `<!doctype html><html><head><meta charset="utf-8"><style>` + string(assets.CSS) + `
html { scroll-padding-top: 57px; overflow-anchor: auto; }
section.topic { scroll-margin-bottom: 83px; }
nav { position: fixed; top: 0; z-index: 100; }
main { padding: 920px 0; }
section.topic[data-max] { position: fixed; inset: 46px 8px 8px; overflow: auto; margin: 0; }
.overview-preview-stage > section.topic, .gal-pbody { height: 260px; overflow: auto; }
</style></head><body>` + string(assets.Sprite) + `
<nav><a href="#topic-74">t</a><a href="#topic-73">s</a><a href="#item-1">item</a></nav>
<main id="bcol">` + string(regions.Board) + `</main>
<script>` + string(wsi18n.Script(view.Lang)) + `</script>
<script>` + string(assets.AnswersScript) + `</script><script src="/form.js"></script></body></html>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/form.js":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write([]byte("(function(){" + string(assets.FormScript) + "})();"))
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(page))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/topic-nav-bottom.browser.cjs", srv.URL)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("topic navigation: %v\n%s", err, out)
	}
}
