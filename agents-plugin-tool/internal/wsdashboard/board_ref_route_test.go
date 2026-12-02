package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestBoardRefSnapshotOnly(t *testing.T) {
	st := dashboardWrefState()
	st.Topics[0].Entries = []wswhiteboard.Entry{{ID: "e8", Kind: wswhiteboard.EntryAgent, Text: "Old retained entry"}, {ID: "e9", Kind: wswhiteboard.EntryPanel, PanelID: "p2", PanelName: "state", Recap: "Latest panel", Text: "<b>Body</b>"}}
	st.ClosedTopics = []string{"plan"}
	d := &Daemon{cache: newPageCache(nil, nil)}
	request := func(method, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		d.handleBoardRef(rec, httptest.NewRequest(method, path, nil), "refsession")
		return rec
	}
	path := "/s/refsession/board/ref?target=e8"
	if rec := request(http.MethodGet, path); rec.Code != http.StatusServiceUnavailable {
		t.Fatal(rec.Code, rec.Body)
	}
	// The common localhost auth guard retains its established secret-file stat
	// baseline (localhost_auth.go); the preview adds zero store/file operations.
	// No page source/index exists: a route that refreshes or reads a store would
	// panic. A loaded snapshot includes closed topics and history absent in DOM.
	req := httptest.NewRequest(http.MethodGet, path, nil)
	lang, _ := requestLang(req)
	key := pageKey{replyID: "refsession", lang: lang, theme: requestTheme(req)}
	page := d.cache.acquire(key)
	defer d.cache.release(key, page)
	page.r = pageRender{ok: true, reads: &sessionReads{page: PageContent{References: wswhiteboard.NewReferenceLookup(st)}}}
	for target, want := range map[string]string{"e8": "Old retained entry", "p2": "Latest panel Body", "topic-706c616e": "Latest panel", "item-42": ""} {
		rec := request(http.MethodGet, "/s/refsession/board/ref?target="+target)
		var preview struct{ Title, Summary, Status string }
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &preview) != nil || preview.Title == "" || preview.Summary != want {
			t.Fatalf("%s: %d %s", target, rec.Code, rec.Body)
		}
		if target != "item-42" && preview.Status != "closed" {
			t.Fatal(preview)
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(rec.Header())
		}
	}
	for _, tc := range []struct {
		method, target string
		status         int
	}{{http.MethodPost, "e8", 405}, {http.MethodGet, "bad", 400}, {http.MethodGet, "e999", 404}} {
		if rec := request(tc.method, "/s/refsession/board/ref?target="+tc.target); rec.Code != tc.status {
			t.Fatal(tc, rec.Code)
		}
	}
	before := wsstate.FileIOCounters()["file_io_total"]
	for i := 0; i < 200; i++ {
		if rec := request(http.MethodGet, path); rec.Code != 200 {
			t.Fatal(rec.Code)
		}
	}
	if ops := wsstate.FileIOCounters()["file_io_total"] - before; ops != 0 {
		t.Fatalf("200 reference previews made %d file operations", ops)
	}
	t.Log("200 snapshot hover requests: 0 additional file operations (common auth baseline excluded)")
	// A hover never blocks on the render lock, including while its holder is
	// refreshing a source. The lock is released before joining on any failure.
	page.mu.Lock()
	done := make(chan struct{})
	var code int
	go func() { defer close(done); code = request(http.MethodGet, path).Code }()
	defer func() { page.mu.Unlock(); <-done }()
	wstestutil.WaitSignal(t, "hover returns while render is locked", done)
	if code != http.StatusServiceUnavailable {
		t.Fatal(code)
	}

}

func TestBoardRefRouteAccess(t *testing.T) {
	f := startPageFixture(t)
	request := authRequest(http.MethodGet, "/s/livesession/board/ref?target=e8", "")
	request.Header.Set("Sec-Fetch-Mode", "cors")
	if rec := authServe(f.d, request); rec.Code != http.StatusUnauthorized {
		t.Fatal(rec.Code, rec.Body)
	}
	request.AddCookie(authCookie(t, f.d))
	if rec := authServe(f.d, request); rec.Code != http.StatusServiceUnavailable {
		t.Fatal(rec.Code, rec.Body)
	}
}
