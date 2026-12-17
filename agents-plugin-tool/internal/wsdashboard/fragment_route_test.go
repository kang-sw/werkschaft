package wsdashboard

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// fetchFragment GETs url with the test client and returns the status, the
// headers and the body.
func fetchFragment(t *testing.T, method, url string) (int, http.Header, string) {
	t.Helper()
	client := testClient()
	client.Timeout = 0
	defer client.CloseIdleConnections()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header, string(body)
}

// TestSessionFragment pins the swap fragment against the framed page it
// stands for (T0, additive): every region it carries is the one ?frame=1
// draws, under the shared render's hash; its boot fields are the page's
// <html> and <body> attributes and its title; each slot is the page's own
// element; kind is the page's data-kind. The answer is never cached.
func TestSessionFragment(t *testing.T) {
	f := frameWindowFixture(t)
	code, page := get(t, f.base+"/s/livesession?frame=1")
	if code != http.StatusOK {
		t.Fatalf("frame = %d", code)
	}
	code, h, body := fetchFragment(t, http.MethodGet, f.base+"/s/livesession/fragment")
	if code != http.StatusOK {
		t.Fatalf("fragment = %d: %s", code, body)
	}
	if h.Get("Cache-Control") != "no-store" || h.Get("ETag") == "" || !strings.HasPrefix(h.Get("Content-Type"), "application/json") {
		t.Errorf("headers %v", h)
	}
	var fr fragmentAnswer
	if err := json.Unmarshal([]byte(body), &fr); err != nil {
		t.Fatal(err)
	}
	if fr.V != fragmentVersion || fr.Kind == "" || fr.Boot.RID != "livesession" || fr.Boot.Mode == "" {
		t.Fatalf("fragment head: v %d kind %q rid %q mode %q", fr.V, fr.Kind, fr.Boot.RID, fr.Boot.Mode)
	}
	if !strings.Contains(page, ` data-kind="`+fr.Kind+`"`) || fr.Boot.Root["data-kind"] != fr.Kind {
		t.Error("the framed page and the fragment name different kinds")
	}
	if fr.Boot.Root["data-rid"] != "livesession" || fr.Boot.Root["data-mode"] != fr.Boot.Mode || fr.Boot.Root["data-frame"] != "1" {
		t.Errorf("boot.root %v", fr.Boot.Root)
	}
	if fr.Boot.Body == nil || !strings.Contains(fr.Boot.Body["class"], fr.Boot.Mode) || fr.Boot.Title == "" || !strings.Contains(page, "<title>") {
		t.Errorf("boot.body %v title %q", fr.Boot.Body, fr.Boot.Title)
	}
	if fr.Assets.ID == "" || fr.Assets.Script == "" || !strings.Contains(page, `/s/`+fr.Assets.Script) || !strings.Contains(page, `/s/`+fr.Assets.CSS) {
		t.Errorf("assets %+v", fr.Assets)
	}
	pr := sharedRender(t, f, "livesession")
	// The framed page and the fragment draw the agents region as its lazy
	// stub (frameLazyTree), the canonical hash kept.
	win := frameLazyTree(frameWindowRegions(pr.regions, pr.entries, pr.board, ""), pr.view)
	if !strings.Contains(fr.Regions[regionTree].HTML, "data-lazy-tree") || fr.Regions[regionTree].H != pr.regions[regionTree].Hash {
		t.Error("the fragment's agents region is not the lazy stub under the canonical hash")
	}
	if len(fr.Regions) != len(win) {
		t.Errorf("fragment holds %d regions, the page %d", len(fr.Regions), len(win))
	}
	for name, r := range win {
		got, ok := fr.Regions[name]
		if !ok || got.H != r.Hash || stripNonces(got.HTML) != stripNonces(string(r.HTML)) {
			t.Errorf("region %s: held %v, hash %q want %q, html equal %v", name, ok, got.H, r.Hash, got.HTML == string(r.HTML))
			continue
		}
		if name != regionMode && !strings.Contains(stripNonces(page), `data-h="`+r.Hash+`">`+stripNonces(got.HTML)) {
			t.Errorf("region %s is not the page's", name)
		}
	}
	if !strings.Contains(fr.Regions[regionEntries].HTML, "data-trimmed=") {
		t.Error("the fragment's entries are not windowed")
	}
	for _, id := range fragmentSlots {
		s, ok := fr.Slots[id]
		if strings.Contains(page, `id="`+id+`"`) != ok {
			t.Errorf("slot %s held %v", id, ok)
		}
		if ok && (!strings.Contains(page, s) || !strings.Contains(s[:strings.Index(s, ">")], `id="`+id+`"`)) {
			t.Errorf("slot %s is not the page's element: %.120s", id, s)
		}
	}
}

// TestSessionFragmentKindAndErrors pins the fragment's refusals: a kind that
// differs is 409 with the session's kind, a matching kind is served, an
// unknown or malformed session is 404, and a write is refused as the page
// refuses it.
func TestSessionFragmentKindAndErrors(t *testing.T) {
	f := frameWindowFixture(t)
	_, _, body := fetchFragment(t, http.MethodGet, f.base+"/s/livesession/fragment")
	var fr fragmentAnswer
	if err := json.Unmarshal([]byte(body), &fr); err != nil {
		t.Fatal(err)
	}
	code, h, conflict := fetchFragment(t, http.MethodGet, f.base+"/s/livesession/fragment?kind=otherkind")
	var k struct {
		Kind string `json:"kind"`
	}
	if code != http.StatusConflict || json.Unmarshal([]byte(conflict), &k) != nil || k.Kind != fr.Kind || h.Get("Cache-Control") != "no-store" {
		t.Errorf("kind mismatch = %d %q", code, conflict)
	}
	if code, _, _ := fetchFragment(t, http.MethodGet, f.base+"/s/livesession/fragment?kind="+fr.Kind); code != http.StatusOK {
		t.Errorf("matching kind = %d", code)
	}
	if code, _, _ := fetchFragment(t, http.MethodGet, f.base+"/s/nosuchsession/fragment"); code != http.StatusNotFound {
		t.Errorf("unknown session = %d", code)
	}
	if code, _, _ := fetchFragment(t, http.MethodGet, f.base+"/s/bad%20id/fragment"); code != http.StatusNotFound {
		t.Errorf("malformed session = %d", code)
	}
	if code, _, _ := fetchFragment(t, http.MethodPost, f.base+"/s/livesession/fragment"); code != http.StatusMethodNotAllowed {
		t.Errorf("POST = %d", code)
	}
}

// TestSessionFragmentTree pins ?regions=tree: the canonical agents region
// of the shared render, unwindowed, under its hash, and nothing else.
func TestSessionFragmentTree(t *testing.T) {
	f := frameWindowFixture(t)
	pr := sharedRender(t, f, "livesession")
	code, h, body := fetchFragment(t, http.MethodGet, f.base+"/s/livesession/fragment?regions=tree")
	if code != http.StatusOK || h.Get("Cache-Control") != "no-store" {
		t.Fatalf("tree = %d", code)
	}
	var fr fragmentAnswer
	if err := json.Unmarshal([]byte(body), &fr); err != nil {
		t.Fatal(err)
	}
	tree := pr.regions[regionTree]
	if len(fr.Regions) != 1 || fr.Regions[regionTree].H != tree.Hash || fr.Regions[regionTree].HTML != string(tree.HTML) {
		t.Errorf("tree fragment: %d regions, hash %q want %q", len(fr.Regions), fr.Regions[regionTree].H, tree.Hash)
	}
	if fr.V != fragmentVersion || fr.Kind != "" || fr.Slots != nil {
		t.Error("the tree answer carries more than the tree")
	}
	if code, _, _ := fetchFragment(t, http.MethodGet, f.base+"/s/nosuchsession/fragment?regions=tree"); code != http.StatusNotFound {
		t.Errorf("unknown session tree = %d", code)
	}
}

// TestFrameKind pins what a kind tells apart: the layout a page's mode and
// capabilities draw, but not what a swap replaces (the session, its label,
// its theme).
func TestFrameKind(t *testing.T) {
	base := sessionPageData{SessionView: SessionView{ReplyID: "a", Label: "one", Adapter: true, Lang: "en"}, Frame: true}
	same := base
	same.ReplyID, same.Label, same.Theme, same.HandedOff = "b", "two", "dark", true
	if frameKind(base) != frameKind(same) {
		t.Error("the session, label, theme or handoff changed the kind")
	}
	for name, edit := range map[string]func(*sessionPageData){
		"adapter":  func(p *sessionPageData) { p.Adapter = false },
		"worktree": func(p *sessionPageData) { p.Worktree = "w" },
		"terminal": func(p *sessionPageData) { p.Terminal = "xterm.js" },
		"sysopen":  func(p *sessionPageData) { p.SysOpen = true },
		"hosted":   func(p *sessionPageData) { p.Hosted = true },
		"child":    func(p *sessionPageData) { p.IsChild = true },
		"compact":  func(p *sessionPageData) { p.Compact = true },
		"board":    func(p *sessionPageData) { p.WhiteboardCapable = true },
		"saved":    func(p *sessionPageData) { p.SavedConversation = true },
		"lang":     func(p *sessionPageData) { p.Lang = "ko" },
		"langpref": func(p *sessionPageData) { p.LangPref = "ko" },
	} {
		p := base
		edit(&p)
		if frameKind(p) == frameKind(base) {
			t.Errorf("%s did not change the kind", name)
		}
	}
}

// TestSplitFramedPage pins the read-back of a rendered page: attributes and
// title decoded, each slot verbatim with its nested elements, void and
// script content passed over.
func TestSplitFramedPage(t *testing.T) {
	doc := `<!DOCTYPE html><html data-rid="x" data-kind="k"><head><title>A &amp; B</title><script>var s = "<div id=\"session-controls-trigger\">";</script></head>` +
		`<body class="dash live" data-split-grid="1"><span class="wp-session-chip" id="wpsession"><b>x</b><br>y</span>` +
		`<div class="harness-trigger" id="composer-harness"><div><input id="z"></div></div><button id="session-controls-trigger" data-wbonly="0">w</button></body></html>`
	out, err := splitFramedPage(doc)
	if err != nil {
		t.Fatal(err)
	}
	if out.Boot.Root["data-rid"] != "x" || out.Boot.Body["data-split-grid"] != "1" || out.Boot.Title != "A & B" {
		t.Errorf("boot %+v", out.Boot)
	}
	want := map[string]string{
		"wpsession":        `<span class="wp-session-chip" id="wpsession"><b>x</b><br>y</span>`,
		"composer-harness": `<div class="harness-trigger" id="composer-harness"><div><input id="z"></div></div>`,
		"session-controls-trigger": `<button id="session-controls-trigger" data-wbonly="0">w</button>`,
	}
	for id, s := range want {
		if out.Slots[id] != s {
			t.Errorf("slot %s = %q", id, out.Slots[id])
		}
	}
	if _, err := splitFramedPage(`<p>no page</p>`); err == nil {
		t.Error("a page with no html or body element split")
	}
}

func TestFragmentCancelledWaiterLeavesProducerRunning(t *testing.T) {
	for _, query := range []string{"", "?regions=tree"} {
		t.Run("fragment"+query, func(t *testing.T) {
			f := startPageFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req := httptest.NewRequest(http.MethodGet, "/s/livesession/fragment"+query, nil).WithContext(ctx)
			lang, _ := requestLang(req)
			src := f.d.sessionPageSource("livesession", lang, requestTheme(req))
			cache := f.d.cache
			p := cache.acquire(src.key)
			defer cache.release(src.key, p)

			entered, release, published := make(chan struct{}), make(chan struct{}), make(chan struct{})
			reads := f.src.readCount("livesession")
			unblock := sync.OnceFunc(func() { close(release) })
			joined := make(chan struct{})
			cache.onFlightWait = sync.OnceFunc(func() { close(joined) })
			render := src.render
			src.render = func(prev *liveRender) pageRender {
				close(entered)
				<-release
				return render(prev)
			}
			var producer pageRender
			go func() {
				defer close(published)
				producer, _ = cache.get(p, src, false)
			}()
			defer func() {
				unblock()
				wstestutil.WaitSignal(t, "shared producer joined", published)
			}()
			wstestutil.WaitSignal(t, "producer owns flight", entered)

			w := httptest.NewRecorder()
			returned := make(chan struct{})
			go func() {
				defer close(returned)
				f.d.handleSessionFragment(w, req, "livesession")
			}()
			defer func() {
				cancel()
				unblock()
				wstestutil.WaitSignal(t, "fragment handler joined", returned)
			}()
			wstestutil.WaitSignal(t, "fragment joined shared flight", joined)
			cancel()
			wstestutil.WaitSignal(t, "cancelled fragment returned before producer release", returned)
			assertServerTiming(t, w.Result().Header, fragmentServerTimingNames)
			if w.Code != http.StatusServiceUnavailable || w.Body.String() != "session temporarily unavailable\n" || w.Header().Get("ETag") != "" {
				t.Fatalf("cancelled fragment: %d %s", w.Code, w.Body)
			}
			if p.generation.Load() != 0 || f.src.readCount("livesession") != reads {
				t.Fatal("cancelled waiter published or started a duplicate read")
			}
			unblock()
			wstestutil.WaitSignal(t, "shared render published", published)
			if !producer.ok || producer.err != nil || producer.regions == nil || p.r.view != producer.view || p.generation.Load() != 1 || f.src.readCount("livesession") != reads+1 {
				t.Fatalf("producer failed: %v, generation=%d reads=%d", producer.err, p.generation.Load(), f.src.readCount("livesession"))
			}
		})
	}
}
