//go:build browser

package wsdashboard

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Real reference renderer, shared CSS, compiled controller and snapshot handler;
// the small host leaves retained targets unmaterialized without a live daemon.
func TestWrefHoverBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	module, err := generatedAssetFrom(nil, wrefHoverModule)
	if err != nil {
		t.Fatal("build frontend first", err)
	}
	assets, err := wswhiteboard.PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	st := dashboardWrefState()
	st.Items[0].Title = "Question summary"
	st.Topics[0].Entries = []wswhiteboard.Entry{{ID: "e8", Kind: wswhiteboard.EntryAgent, Text: "Retained entry summary"}, {ID: "e9", Kind: wswhiteboard.EntryPanel, PanelID: "p2", PanelName: "state", Recap: "Panel summary", Text: "Current body"}}
	refs := wswhiteboard.NewReferenceLookup(st)
	source := dashboardWrefs + ` <ws:wref topic="plan" panel="state"/> <ws:wref topic="plan">긴 사용자 지정 한글 참조 레이블과 English words wrap naturally across narrow lines</ws:wref>`
	for _, target := range []string{`q="42"`, `p="2"`, `e="8"`} {
		source += ` <ws:wref ` + target + `>42</ws:wref> <ws:wref ` + target + `>Long paired 한글 reference label wraps naturally over lines</ws:wref>`
	}
	rendered := wswhiteboard.RenderText(source, wswhiteboard.TextTargets{References: refs})
	// doc-frame.js schedules through layout-phase.js, so that loads first.
	var frameScript []byte
	for _, name := range []string{"layout-phase.js", "doc-frame.js"} {
		part, err := os.ReadFile("../wswhiteboard/assets/" + name)
		if err != nil {
			t.Fatal(err)
		}
		frameScript = append(append(frameScript, part...), '\n')
	}
	frameBody := fmt.Sprintf(`<html><head><meta name="wb-doc-key" content="entry:e9"><style>%s</style></head><body><div class="doc-body">%s</div><script>function wbWatchChanges(){}</script><script>%s</script></body></html>`, assets.CSS, rendered, frameScript)
	d := &Daemon{cache: newPageCache(nil, nil)}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	lang, _ := requestLang(req)
	key := pageKey{replyID: "refsession", lang: lang, theme: requestTheme(req)}
	page := d.cache.acquire(key)
	defer d.cache.release(key, page)
	page.r = pageRender{ok: true, reads: &sessionReads{page: PageContent{References: refs}}}
	mux := http.NewServeMux()
	mux.HandleFunc("/s/refsession/board/ref", func(w http.ResponseWriter, r *http.Request) { d.handleBoardRef(w, r, "refsession") })
	mux.HandleFunc("/hover.mjs", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write(module)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, `<!doctype html><html data-rid="refsession"><head><style>%s
  .fixture{width:240px;line-height:1.7;margin:20px}.chat{margin-bottom:24px}</style></head><body><div class="fixture chat">%s</div><div id="r-board" class="fixture">%s<section class="topic" id="topic-706c616e" data-wb-stub="1"><div class="tname">Current plan</div></section><section class="topic" id="dom-topic"><div id="item-42"><span class="title">DOM question</span><div class="ctx">DOM-first summary</div></div></section></div><iframe data-doc-key="entry:e9" data-doc="entry:e9" sandbox="allow-scripts" srcdoc="%s" style="width:280px;height:130px"></iframe><script type="module" src="/hover.mjs"></script></body></html>`, assets.CSS, rendered, rendered, html.EscapeString(frameBody))
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/wref-hover.browser.cjs", server.URL)
	out, err := cmd.CombinedOutput()
	t.Log(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatal(err)
	}
}
