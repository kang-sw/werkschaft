package wsdashboard

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// A session page's URL serves the iframe shell: the session rail and the
// header, and a frame loading the page itself with ?frame=1. The page in the
// frame holds the session's regions under a placeholder for the rail, and no
// rail of its own.
func TestSessionURLServesTheShellAroundItsFramedPage(t *testing.T) {
	f := startStoredRailFixture(t)
	code, shell := get(t, f.base+"/s/livesession")
	if code != http.StatusOK {
		t.Fatalf("GET /s/livesession = %d", code)
	}
	for _, want := range []string{
		`data-mode="shell"`, `data-shell="1"`, `data-scenery-portal-support="1"`, `data-rid="livesession"`,
		`<aside id="rail" class="rail"`, `data-region="rail"`, `href="/s/boardsession"`,
		`data-region="head"`, `id="railbtn"`, `id="qsslot"`,
		`<iframe class="sframe on" src="/s/livesession?frame=1"`,
		"window.WsShell", "window.WsRail",
	} {
		if !strings.Contains(shell, want) {
			t.Errorf("the shell lacks %q", want)
		}
	}
	for _, not := range []string{`data-region="entries"`, `data-region="board"`, `id="convo"`, `data-frame="1"`} {
		if strings.Contains(shell, not) {
			t.Errorf("the shell holds the page's own %q", not)
		}
	}
	// The rail's stored marks apply before it shows: rail.js loads in the
	// head, and the inline script right after the rail lifts data-premark.
	head, body, _ := strings.Cut(shell, "</head>")
	if !strings.Contains(head, "window.WsRail") {
		t.Error("rail.js does not load in the shell's head")
	}
	_, afterRail, _ := strings.Cut(body, `data-premark>`)
	if i := strings.Index(afterRail, "</aside><script>"); i < 0 {
		t.Error("no inline script applies the rail's marks right after the rail")
	} else if script, _, ok := strings.Cut(afterRail[i:], "</script>"); !ok || !strings.Contains(script, "R.marks(") {
		t.Error("no inline script applies the rail's marks right after the rail")
	}

	code, page := get(t, f.base+"/s/livesession?frame=1")
	if code != http.StatusOK {
		t.Fatalf("GET /s/livesession?frame=1 = %d", code)
	}
	page = frameDependencies(t, page)
	for _, want := range []string{`data-frame="1"`, `class="rail rail-ph"`, `data-region="entries"`, `data-region="head"`, "window.WsShell"} {
		if !strings.Contains(page, want) {
			t.Errorf("the framed page lacks %q", want)
		}
	}
	for _, not := range []string{`data-region="rail"`, `<aside id="rail"`, `data-shell="1"`} {
		if strings.Contains(page, not) {
			t.Errorf("the framed page holds the shell's %q", not)
		}
	}
	// An unknown session is not found, framed or not.
	for _, path := range []string{"/s/nosuchsession", "/s/nosuchsession?frame=1"} {
		if code, body := get(t, f.base+path); code != http.StatusNotFound || strings.Contains(body, "<iframe") {
			t.Errorf("GET %s = %d, want a 404 with no shell", path, code)
		}
	}
}

// The root serves the ordinary shell with no selected session. Its frame
// keeps the session geometry but has an empty main panel and header.
func TestIndexServesTheShellAroundItsFramedPage(t *testing.T) {
	f := startPageFixture(t)
	code, shell := get(t, f.base+"/")
	if code != http.StatusOK {
		t.Fatalf("GET / = %d", code)
	}
	for _, want := range []string{
		`data-mode="shell"`, `data-shell="1"`, `data-scenery-portal-support="1"`, `data-rid=""`, `class="top"`,
		`<aside id="rail" class="rail"`, `data-region="rail"`, `id="railbtn"`,
		`<iframe class="sframe on" src="/?frame=1"`, "window.WsShell", "window.WsRail",
	} {
		if !strings.Contains(shell, want) {
			t.Errorf("the index shell lacks %q", want)
		}
	}
	for _, not := range []string{`data-region="sessions"`, `data-frame="1"`} {
		if strings.Contains(shell, not) {
			t.Errorf("the index shell holds %q", not)
		}
	}
	// The head slot a session frame fills stays empty.
	if !strings.Contains(shell, `data-region="head" data-h=""></div>`) {
		t.Error("the index shell's head slot is not empty")
	}

	code, page := get(t, f.base+"/?frame=1")
	if code != http.StatusOK {
		t.Fatalf("GET /?frame=1 = %d", code)
	}
	for _, want := range []string{
		`data-mode="index" data-rid=""`, `data-frame="1"`, `class="dwrap"`, `id="railbtn"`,
		`class="rail rail-ph"`, `<main id="grid" class="dgrid"><div class="dlanding">`, "window.WsShell",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the framed index lacks %q", want)
		}
	}
	for _, not := range []string{`data-region="rail"`, `<aside id="rail"`, `data-shell="1"`, `dwrap narrow`, `data-region="sessions"`, `<h1>ws dashboard</h1>`} {
		if strings.Contains(page, not) {
			t.Errorf("the framed index holds %q", not)
		}
	}
}

// pageFraming reads a page's framing headers.
func pageFraming(t *testing.T, url string) (status int, xfo, csp string) {
	t.Helper()
	resp, err := testClient().Get(url)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("X-Frame-Options"), resp.Header.Get("Content-Security-Policy")
}

// TestPagesRefuseFraming pins the clickjacking guard: every daemon HTML page
// refuses to be framed, since a framed page's posts pass the same-origin
// guards, but for the pages one of the daemon's own pages frames, which
// only the daemon's own origin may frame. sameOrigin lists those; a route
// some daemon page frames joins it.
func TestPagesRefuseFraming(t *testing.T) {
	f := startPageFixture(t)
	writeFile(t, filepath.Join(f.project, "a.md"), "# A\n")
	writeFile(t, filepath.Join(f.project, "blob.bin"), "BIN\x00")
	// Each path answers its status: a session page, or the finding page
	// (404) of a session not registered yet.
	refused := map[string]int{
		"/": http.StatusOK, "/s/livesession": http.StatusOK, "/s/boardsession": http.StatusOK,
		"/s/livesession/file?path=a.md": http.StatusOK, "/s/livesession/file?path=blob.bin": http.StatusOK,
		"/s/livesession/file?path=a.md&frame=1": http.StatusOK, "/s/newlead": http.StatusNotFound,
	}
	sameOrigin := map[string]int{
		// The iframe shell's frames: the index, a session page, and the
		// finding page a frame shows before its session registers.
		"/?frame=1": http.StatusOK, "/s/livesession?frame=1": http.StatusOK, "/s/boardsession?frame=1": http.StatusOK, "/s/newlead?frame=1": http.StatusNotFound,
	}
	for path, want := range refused {
		status, xfo, csp := pageFraming(t, f.base+path)
		if status != want {
			t.Errorf("GET %s = %d, want %d", path, status, want)
			continue
		}
		if xfo != "DENY" || !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Errorf("GET %s is frameable: X-Frame-Options %q, CSP %q", path, xfo, csp)
		}
	}
	for path, want := range sameOrigin {
		status, xfo, csp := pageFraming(t, f.base+path)
		if status != want {
			t.Errorf("GET %s = %d, want %d", path, status, want)
			continue
		}
		if xfo != "SAMEORIGIN" || !strings.Contains(csp, "frame-ancestors 'self'") || strings.Contains(csp, "'none'") {
			t.Errorf("GET %s: X-Frame-Options %q, CSP %q, want only its own origin to frame it", path, xfo, csp)
		}
	}
}

// TestSessionPageFramesOnlyItsOwnOrigin pins the session page's frame-src,
// the shell's and the framed page's alike: a frame on it (the shell's
// frames, a preview's sandboxed document) cannot navigate itself to another
// origin, where it would carry off its capability.
func TestSessionPageFramesOnlyItsOwnOrigin(t *testing.T) {
	f := startPageFixture(t)
	for path, want := range map[string]string{
		"/s/livesession":         "frame-src 'self'; frame-ancestors 'none'",
		"/s/livesession?frame=1": "frame-src 'self'; frame-ancestors 'self'",
	} {
		if status, _, csp := pageFraming(t, f.base+path); status != http.StatusOK || csp != want {
			t.Errorf("GET %s = %d, policy %q, want %q", path, status, csp, want)
		}
	}
}

// The shell streams the rail alone (/rail/events), and a page it frames
// streams its own regions without the rail, which the session page standing
// alone carries over its own stream.
func TestShellStreamsTheRailAndItsFramesTheirRegions(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: repeated real-time stream settling")
	}

	f := startStoredRailFixture(t)
	rail := openStream(t, f.base+railEventsRoute)
	framed := openStream(t, f.base+"/s/livesession/events?frame=1")
	alone := openStream(t, f.base+"/s/livesession/events")
	first := quiet(t, rail)
	if len(first) == 0 {
		t.Fatal("the rail stream sent no first rail")
	}
	// The rail stream also carries the sibling archive high-water sequence
	// region (railHistorySeqRegion, ticket 261212 Phase 2), the daemon's
	// companion settings (event "companion", commit fa2b5d917), so the shells
	// stay in step, the stream's companion focus token (event
	// "companion-focus", ticket 261122-feat-ws-companion-director Phase 2), and
	// the initial companion smartphone/embodiment snapshot (event
	// "companion-phone", commit b326952ee), the initial Companion Brain
	// state/activity snapshot (event "companion-brain-state", one per stream),
	// and the initial Companion Brain unread count (event
	// "companion-brain-unread", one per stream), and the alarm-history revision
	// the shell's topbar bell loads from (event "alert-history", one per
	// stream, ticket 261206-feat-topbar-alarm-history-and-durable-alert-store);
	// any other non-rail event is a leak.
	sawRail, sawSeq, focusTokens, brainState, brainUnread, historyRevs := false, false, 0, 0, 0, 0
	for _, ev := range first {
		switch ev.Name {
		case regionRail:
			sawRail = true
		case railHistorySeqRegion:
			sawSeq = true
		case "event:companion":
		case "event:companion-focus":
			focusTokens++
		case "event:companion-phone":
		case "event:" + companionBrainEvent:
			brainState++
		case "event:" + companionBrainUnreadEvent:
			brainUnread++
		case "event:alert-history":
			historyRevs++
		default:
			t.Errorf("the rail stream sent %s", ev.Name)
		}
	}
	if !sawRail {
		t.Error("the rail stream sent no rail region")
	}
	if !sawSeq {
		t.Error("the rail stream sent no rhseq region")
	}
	if historyRevs != 1 {
		t.Errorf("the rail stream sent %d alert-history revisions, want 1", historyRevs)
	}
	if focusTokens != 1 {
		t.Errorf("the rail stream sent %d companion focus tokens, want 1", focusTokens)
	}
	if brainState != 1 {
		t.Errorf("the rail stream sent %d companion-brain-state events, want 1", brainState)
	}
	if brainUnread != 1 {
		t.Errorf("the rail stream sent %d companion-brain-unread events, want 1", brainUnread)
	}
	for _, ev := range quiet(t, framed) {
		if ev.Name == regionRail || ev.Name == railHistorySeqRegion {
			t.Errorf("a framed page's stream sent %s", ev.Name)
		}
	}
	quiet(t, alone)

	loner := t.TempDir()
	if _, err := f.d.workspaces.add(loner, false); err != nil {
		t.Fatal(err)
	}
	f.addSession(t, "lonersession", loner, "alone")
	waitRegionHolding(t, rail, regionRail, `data-rid="lonersession"`)
	waitRegionHolding(t, alone, regionRail, `data-rid="lonersession"`)
	for _, ev := range quiet(t, framed) {
		if ev.Name == regionRail || ev.Name == railHistorySeqRegion {
			t.Errorf("a framed page's stream sent %s on a new session", ev.Name)
		}
	}
	for _, ev := range quiet(t, rail) {
		if ev.Name != regionRail {
			t.Errorf("the rail stream sent %s", ev.Name)
		}
	}
}
