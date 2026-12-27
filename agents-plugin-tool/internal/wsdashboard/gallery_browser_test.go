//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// galleryBoardState is the gallery acceptance board: 35 closed topics (the
// board serves 30, the closed route the rest), a "deep" topic whose
// answered policy (item 1) stands in its history far above its long log,
// and open topics with
// body and panel frames; "epsilon"'s last line, a reply, references item 1, so
// a click on it navigates into "deep" wherever it stands. Logs fold into
// 1-line runs, so replies (which never fold) keep "deep"'s history tall. The
// page mounts only the bottom 1000px of history rows, so the replies after
// item 1 must outgrow a docked pane yet stay under that window: a few
// replies of short one-line paragraphs, whose height ignores pane width.
// closed closes "gamma" as a later board update would.
func galleryBoardState(t *testing.T, closed bool) *wswhiteboard.State {
	t.Helper()
	st := &wswhiteboard.State{}
	apply := func(text string) {
		t.Helper()
		if _, problems := wswhiteboard.Apply(st, text, wswhiteboard.Env{Now: time.Now()}); len(problems) != 0 {
			t.Fatalf("fixture Apply: %v", problems)
		}
	}
	for i := 0; i < 35; i++ {
		apply(fmt.Sprintf(`<wb:topic name="archive%03d"><wb:body>Archived body %d.</wb:body><wb:close result="Archived"/></wb:topic>`, i, i))
	}
	apply(`<wb:topic name="deep" label="Deep topic"><wb:body># Deep topic

Deep body frame.</wb:body><wb:add class="policy"><wb:title>Deep target policy</wb:title><wb:option>A</wb:option><wb:option>B</wb:option></wb:add></wb:topic>`)
	apply(`<wb:answer id="1" value="a">pick A</wb:answer>`)
	for i := 0; i < 7; i++ {
		apply(fmt.Sprintf("<wb:topic name=\"deep\"><wb:reply>deep reply %02d\n\nsecond line\n\nthird line\n\nfourth line</wb:reply></wb:topic>", i))
	}
	for _, name := range []string{"alpha", "beta", "gamma", "epsilon", "zeta"} {
		apply(fmt.Sprintf(`<wb:topic name="%s" label="%s topic"><wb:body># %s body

Frame identity sentinel for %s.</wb:body><wb:panel recap="%s panel">Panel payload for %s.</wb:panel><wb:log>%s first log line.</wb:log></wb:topic>`, name, name, name, name, name, name, name))
	}
	for _, row := range [][2]string{{"deep", "implementing"}, {"alpha", "researching"}, {"beta", "waiting"}, {"gamma", "discussing"}, {"epsilon", "awaiting-confirmation"}} {
		attrs := ""
		if row[1] == "implementing" {
			attrs = ` owner="gallery fixture" eta_minutes="60"`
		}
		apply(fmt.Sprintf(`<wb:topic name="%s"><wb:state value="%s"%s/></wb:topic>`, row[0], row[1], attrs))
	}
	apply(`<wb:topic name="epsilon"><wb:reply>the deep policy <ws:wref q="1"/> decides this</wb:reply></wb:topic>`)
	if closed {
		apply(`<wb:topic name="gamma"><wb:close result="Done"/></wb:topic>`)
	}
	return st
}

// startGalleryFixture serves the gallery acceptance daemon: galleryBoardState
// on two sessions, a project whose files fill a docked explorer's list past
// its height, and a control server that closes "gamma" on /close-gamma.
func startGalleryFixture(t *testing.T, extra ...func(*DaemonOptions)) (f *pageFixture, controlURL string) {
	t.Helper()
	ensurePlaywrightBrowsersPath(t)
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	opts := append([]func(*DaemonOptions){func(o *DaemonOptions) { o.Holders = &stateFilterTerminalHost{newFakeHolders()} }}, extra...)
	f = startPageFixture(t, opts...)
	// The project's files fill a docked explorer's list past its height, so
	// the wheel over it scrolls natively before the gate engages.
	for i := 0; i < 120; i++ {
		if err := os.WriteFile(filepath.Join(f.project, fmt.Sprintf("file%03d.txt", i)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeSnapshot(t, f.dir, "livesession", &wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 3600000,
		Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}})
	update, ok := wslive.NewWhiteboardEffects([]wswhiteboard.Effect{{Kind: "log", Topic: "beta", EntryID: "e1", Field: "text", After: "beta update card marker"}})
	if !ok {
		t.Fatal("effects carrier not built")
	}
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "livesession")), []wslive.RingEntry{update}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	seq := 10
	publish := func(closed bool) {
		mu.Lock()
		defer mu.Unlock()
		for _, id := range []string{"livesession", "boardsession"} {
			st := galleryBoardState(t, closed)
			board, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: id}))
			if err != nil {
				t.Error(err)
				return
			}
			// ReadClosedTopics may run concurrently: install an immutable snapshot.
			raw, _ := json.Marshal(st)
			snapshot := &wswhiteboard.State{}
			if err := json.Unmarshal(raw, snapshot); err != nil {
				t.Error(err)
				return
			}
			f.src.mu.Lock()
			f.src.boards[id] = snapshot
			f.src.mu.Unlock()
			seq++
			f.src.setPage(id, PageContent{HasBoard: true, Seq: seq, Board: board})
			f.d.index.Nudge(id, f.project)
		}
		f.d.index.Settle()
	}
	publish(false)
	f.d.Index().Refresh()
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		publish(strings.HasSuffix(r.URL.Path, "/close-gamma"))
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(control.Close)
	return f, control.URL
}

// TestGalleryBrowser drives the paged docking gallery (cards.js over
// gallery.js) in Chromium against a disposable daemon: drag docking from
// the Main Board, the rail on drag start, + with no page, ⌂ unpinning, dot
// reordering, the pin buttons and keyboard, touch taps on the dots, page
// activation by reveal/navigate/update card, inactive pages and the narrow
// Main Board reported out of view with their frames and terminal still
// mounted, closed and missing docked topics, the layout modes at real
// viewports, the docked-topic deep link below its header, and the split
// tree (Phase 2): five-zone drops with their preview, pane moves within
// and across pages, the center swap, divider drags kept across a reload,
// a split collapsing when one pane unpins, the last pane's page going,
// and the docked frames never reloading on the way; and Phase 3: the 300ms
// spring-loaded rail dots during a drag (and a drop on + before then), the
// wheel bounce-snap gate on the hovered pane of a split page, at the
// narrow Main Board's top and rendered bottom (inert with no docked page),
// the damped micro-bounce at the first page's top and +'s bottom, the
// refractory lock and the idle spring-back, terminals and non-doc frames never
// charging it (while docked topic doc-frames forward to the gate), touch
// scrolling never charging it, a docked explorer's
// own list scrolling natively before its end pulls, the narrow board
// drag kept on the board after the last page went while + showed, and
// the wheel handler's cost. The
// terminal capability is synthetic (no shell starts); the terminal list
// and socket are routed in the browser.
func TestGalleryBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f, controlURL := startGalleryFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	// WS_GALLERY_CAPTURES=<dir> also writes the live and mockup v4 captures
	// for the side-by-side review (ai-docs/assets/captures/261119-gallery-phase1
	// and, for the split pages, 261119-gallery-phase2).
	mockup, _ := filepath.Abs("../../../ai-docs/assets/mockups/261119/right-pinned-panel-concept/paged-docking-gallery-v4.html")
	if _, err := os.Stat(mockup); err != nil {
		mockup = ""
	}
	cmd := exec.CommandContext(ctx, node, "testdata/gallery.browser.cjs", f.base, controlURL, mockup)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium gallery: %v", err)
	}
}

// The built shell reads alert history and the lock projection on first wake.
func bindGalleryShellServices(t *testing.T, d *Daemon) {
	t.Helper()
	bindTestAlertHistory(t, d)
	projection, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		d.SetLockService(nil)
		if err := projection.Close(); err != nil {
			t.Error(err)
		}
	})
	d.SetLockService(wakeLockService{projection})
}

// TestGalleryLaunchBrowser drives the + page's quick-launch cards
// (gallery-launch.browser.cjs) on the same fixture, in both themes: render
// and gating, the terminal, files and web flows that pin their card, the
// drag-and-drop pin onto +, and no page or console errors.
func TestGalleryLaunchBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f, _ := startGalleryFixture(t, func(o *DaemonOptions) { o.Config, _ = workflowModeTestBackend(t) })
	bindGalleryShellServices(t, f.d)
	// Both launchers exercise real WebGL setup and rendering; software Chromium
	// also runs the Center dark/light/reduced/unavailable matrix in this suite.
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/gallery-launch.browser.cjs", f.base).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium gallery quick-launch: %v", err)
	}
}

// The inline explorer contract has its own browser script so it can run without
// the gallery's wheel/touch timing scenarios, using the same disposable daemon.
func TestGalleryInlinePreviewBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f, _ := startGalleryFixture(t)
	addLivePeer(t, f)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/gallery-inline-preview.browser.cjs", f.base).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium inline explorer preview: %v", err)
	}
}

// TestGalleryGlobalPanelsBrowser verifies the 3-section gallery rail, global
// pinned panels, warm-swap preservation, history/remote placeholders, multi-tab
// SSE sync, drag-to-pin eligibility, Symmetric Move (.lmenu Promote/Demote),
// .gal-plus launcher/preset extensions, and < 1100px narrow transitions.
// Set WS_GALLERY_GLOBAL_CAPTURES=<dir> to also capture wide/narrow screenshots.
func TestGalleryGlobalPanelsBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f, _ := startGalleryFixture(t, lanMode, func(o *DaemonOptions) { o.Config, _ = workflowModeTestBackend(t) })
	bindGalleryShellServices(t, f.d)
	addLivePeer(t, f)

	// Add an offline history session (!live, !worktree -> data-mode="history").
	histTime := time.Now().Add(-time.Hour)
	register(t, f.dir, "histsession", f.project, histTime)
	f.src.setPage("histsession", PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "archived history board")})
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "histsession")), []wslive.RingEntry{
		{Kind: wslive.RingUser, Origin: wslive.OriginTerminal, Text: "saved history prompt"},
	}); err != nil {
		t.Fatal(err)
	}
	f.d.Index().Refresh()
	waitFor(t, "histsession in the index", func() bool { _, ok := f.d.Index().Session("histsession"); return ok })

	// Create fixture files/folder for explorer, preview, preset, and static web checks.
	if err := os.WriteFile(filepath.Join(f.project, "hello.txt"), []byte("Global panel preview hello sentinel\nline two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(f.project, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.project, "subdir", "nested.txt"), []byte("Nested folder sentinel\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.project, "static-page.html"), []byte("<!doctype html><html><body><h1>Static webcard</h1></body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Local web target with atomic hit counter for iframe survival verification.
	var webHits atomic.Int64
	webTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/hits":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			fmt.Fprintf(w, `{"hits":%d}`, webHits.Load())
		case "/reset":
			webHits.Store(0)
			w.WriteHeader(http.StatusNoContent)
		default:
			n := webHits.Add(1)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			fmt.Fprintf(w, `<!doctype html><html><head><title>Global Web Target</title></head><body><main id="web-sentinel">Global Web Target</main><span id="hit-count">%d</span><script>window.__webSentinel="alive-%d";</script></body></html>`, n, n)
		}
	}))
	t.Cleanup(webTarget.Close)

	// Remote/LAN viewer proxy against the same daemon: non-loopback peer + LAN
	// cookie => SysOpen == false and GET /api/gallery/global-panels writable == false.
	lanTok, err := f.d.lanToken()
	if err != nil {
		t.Fatalf("lanToken: %v", err)
	}
	lanSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r2 := r.Clone(r.Context())
		r2.RemoteAddr = "198.51.100.10:54321"
		r2.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: lanTok})
		f.d.Handler().ServeHTTP(w, r2)
	}))
	t.Cleanup(lanSrv.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/gallery-global-panels.browser.cjs", f.base, lanSrv.URL, webTarget.URL, filepath.Clean(f.project))
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium gallery global panels: %v", err)
	}
}
