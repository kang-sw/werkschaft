package wsdashboard

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
	"golang.org/x/net/html"
)

// windowBoardState is a board of n topics shaped as agents write them (a
// log, a recapped panel); each topic in asks also holds an open policy ask.
// (An unacknowledged announcement is an open ask too.)
func windowBoardState(t *testing.T, n int, asks ...int) *wswhiteboard.State {
	t.Helper()
	st := &wswhiteboard.State{}
	ask := map[int]bool{}
	for _, i := range asks {
		ask[i] = true
	}
	para := strings.Repeat("The window keeps the viewport's topics whole and leaves each further body to the server until it nears. ", 4)
	for i := 0; i < n; i++ {
		var b strings.Builder
		fmt.Fprintf(&b, `<wb:topic name="topic-%03d"><wb:log>Prepared step %d.</wb:log><wb:panel recap="Recap of topic %d">`, i, i, i)
		for p := 0; p < 4; p++ {
			fmt.Fprintf(&b, "<p>Section %d of topic %d. %s</p>", p, i, para)
		}
		b.WriteString(`</wb:panel>`)
		if ask[i] {
			fmt.Fprintf(&b, `<wb:add class="policy"><wb:title>Open ask %d</wb:title><wb:option>Keep</wb:option><wb:option>Drop</wb:option></wb:add>`, i)
		}
		b.WriteString(`</wb:topic>`)
		if _, probs := wswhiteboard.Apply(st, b.String(), wswhiteboard.Env{Now: time.Date(2026, 11, 29, 10, 0, i, 0, time.UTC)}); len(probs) != 0 {
			t.Fatalf("apply topic %d: %v", i, probs)
		}
	}
	return st
}

func windowBoardPage(t *testing.T, st *wswhiteboard.State, replyID string) PageContent {
	t.Helper()
	regions, topics, err := wswhiteboard.RenderRegionsWithTopics(wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: replyID}), nil)
	if err != nil {
		t.Fatal(err)
	}
	return PageContent{HasBoard: true, Seq: st.Seq, Board: regions, BoardUnits: NewBoardUnits(topics)}
}

// TestBoardStubContracts runs the client's stub fill (dashboard-board-stub.js)
// against the production functions: batching, the failure stop and its reset
// on stream reopen, the data-th match, docked stubs, the stream's precedence.
func TestBoardStubContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/board-stub.test.cjs")
}

// TestEntriesFloorContracts runs the trimmed conversation box's floor against
// the production merge: rows the frame left out stay out, and a turn whose
// closing row is drawn keeps its summary from under the floor.
func TestEntriesFloorContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/entries-floor.test.cjs")
}

// TestFrameWindowBoardStubs pins the board window: the first
// frameBoardSpan topics and every topic holding an open ask stay whole;
// each further topic becomes its stub, which keeps the section's identity
// (id, data-topic, data-th) and head (name, recap) and drops the body; the
// windowed board still splits into the same topics in the same order, and
// the region keeps the shared render's hash.
func TestFrameWindowBoardStubs(t *testing.T) {
	st := windowBoardState(t, 24, 3, 14, 20)
	page := windowBoardPage(t, st, "boardsession")
	view := SessionView{ReplyID: "boardsession", HasBoard: true, Board: page.Board.Board, BoardUnits: page.BoardUnits}
	regions, err := renderSessionRegions(view, nil)
	if err != nil {
		t.Fatal(err)
	}
	board := page.BoardUnits.rendered("").topics
	if len(board.order) != 24 {
		t.Fatalf("board holds %d topics", len(board.order))
	}
	out := frameWindowRegions(regions, nil, board, "")
	full, win := regions[regionBoard], out[regionBoard]
	if win.Hash != full.Hash || len(win.HTML) >= len(full.content())*3/5 {
		t.Fatalf("windowed board: hash %q (full %q), %d of %d bytes", win.Hash, full.Hash, len(win.HTML), len(full.content()))
	}
	split := splitBoardTopics(string(win.HTML))
	if split == nil || strings.Join(split.order, ",") != strings.Join(board.order, ",") {
		t.Fatalf("windowed board does not split into the board's topics")
	}
	stubs := 0
	for i, key := range board.order {
		whole, got := board.topics[key], split.topics[key]
		asks := strings.Contains(whole.HTML[:strings.Index(whole.HTML, ">")], `data-open-asks="true"`)
		stub := strings.Contains(got.HTML, `data-wb-stub="1"`)
		if want := i >= frameBoardSpan && !asks; stub != want {
			t.Errorf("topic %d %s (asks %v): stub %v, want %v", i, key, asks, stub, want)
		}
		if !stub {
			if got.HTML != whole.HTML {
				t.Errorf("topic %s is not served whole", key)
			}
			continue
		}
		stubs++
		open, head := got.HTML[:strings.Index(got.HTML, ">")+1], whole.HTML[:strings.Index(whole.HTML, ">")]
		if got.Hash != whole.Hash || !strings.HasPrefix(open, head) || !strings.Contains(open, `data-wb-virtual="1" data-wb-stub="1">`) {
			t.Errorf("stub %s open tag %q lost the section's identity", key, open)
		}
		n := strings.TrimPrefix(key, "topic-")
		idx, _ := strconv.Atoi(n)
		if !strings.Contains(got.HTML, `class="tophead"`) || !strings.Contains(got.HTML, fmt.Sprintf("Recap of topic %d", idx)) || strings.Contains(got.HTML, "Section 0 of topic") || !strings.HasSuffix(got.HTML, "</div></section>") {
			t.Errorf("stub %s is not its head alone: %.600s", key, got.HTML)
		}
		// Header controls grow independently of topic bodies. Pin the removed
		// payload rather than a header/body ratio; the window-wide bound above
		// still limits the full initial board response.
		if removed := len(whole.HTML) - len(got.HTML); removed < frameStubMinBody {
			t.Errorf("stub %s removed only %d body bytes, want at least %d", key, removed, frameStubMinBody)
		}
	}
	if stubs < 24-frameBoardSpan-3 {
		t.Errorf("%d stubs", stubs)
	}
	// A board within the window, or one whose split units are not the
	// region's own, is served whole.
	if _, ok := windowBoard(string(full.content()), board, 0, 24); ok {
		t.Error("a board within the window was windowed")
	}
	if _, ok := windowBoard(strings.Replace(string(full.content()), "Section 0 of topic 23", "edited", 1), board, 0, frameBoardSpan); ok {
		t.Error("a board whose units differ from its region was windowed")
	}
	if _, ok := windowBoard(string(full.content()), nil, 0, frameBoardSpan); ok {
		t.Error("a board without units was windowed")
	}
}

// TestFrameWindowTopicStubRefusals pins the topics that keep their body: an
// open ask, a body under frameStubMinBody, a section already carrying a
// board-side marker, and a section whose first child is not its head.
func TestFrameWindowTopicStubRefusals(t *testing.T) {
	head := `<div class="tophead"><span class="tname">t</span><img src="x"><br></div>`
	body := `<div class="topbody">` + strings.Repeat("x", frameStubMinBody) + `</div>`
	if s, ok := topicStub(`<section class="topic" id="topic-t" data-topic="t" data-th="h">` + head + body + `</section>`); !ok ||
		s != `<section class="topic" id="topic-t" data-topic="t" data-th="h" data-wb-virtual="1" data-wb-stub="1">`+head+`</section>` {
		t.Fatalf("stub = %q, %v", s, ok)
	}
	for name, section := range map[string]string{
		"open ask":   `<section class="topic" data-topic="t" data-open-asks="true">` + head + body + `</section>`,
		"small body": `<section class="topic" data-topic="t">` + head + `<div>` + strings.Repeat("x", frameStubMinBody/2) + `</div></section>`,
		"marked":     `<section class="topic" data-topic="t" data-wb-virtual="1">` + head + body + `</section>`,
		"no head":    `<section class="topic" data-topic="t">` + body + head + `</section>`,
		"text first": `<section class="topic" data-topic="t">loose` + head + body + `</section>`,
		"not topic":  `<div class="topic">` + head + body + `</div>`,
	} {
		if s, ok := topicStub(section); ok {
			t.Errorf("%s: stub %q", name, s)
		}
	}
}

func windowRows(rows ...string) *keyedRows {
	out := &keyedRows{order: []string{}, rows: map[string]keyedRow{}, shell: []string{`<div class="convo"><div id="entries" class="centries">`}}
	for i, row := range rows {
		key := fmt.Sprintf("k%03d", i)
		out.order = append(out.order, key)
		out.rows[key] = keyedRow{Key: key, HTML: strings.ReplaceAll(row, "KEY", key)}
		out.shell = append(out.shell, "\n")
	}
	out.shell[len(out.shell)-1] = `</div></div>`
	return out
}

func visibleRow() string { return `<div class="entry" data-entry="KEY">row</div>` }

// TestFrameWindowEntries pins the conversation window: the newest
// frameEntryFirst visible rows, the hidden markers among them not counted,
// every shell byte kept, and data-trimmed naming the rows left out; a turn
// whose closing row the window keeps keeps its summary (data-turn-key), so
// the window reaches back to it; a conversation within the window is served
// whole.
func TestFrameWindowEntries(t *testing.T) {
	rows := make([]string, 30)
	for i := range rows {
		rows[i] = visibleRow()
	}
	got, ok := windowEntries(windowRows(rows...), frameEntryFirst)
	if !ok || !strings.HasPrefix(got, `<div class="convo"><div id="entries" class="centries" data-trimmed="18"><div class="entry" data-entry="k018">`) ||
		strings.Contains(got, `"k017"`) || !strings.HasSuffix(got, `data-entry="k029">row</div></div></div>`) || strings.Count(got, "data-entry=") != frameEntryFirst || strings.Count(got, "\n") != frameEntryFirst-1 {
		t.Fatalf("window = %v %q", ok, got)
	}
	// Hidden markers are not counted: four absorbed rows in the window reach
	// it four rows further back.
	for i := 20; i < 24; i++ {
		rows[i] = `<span hidden data-entry="KEY" data-turn-absorbed="1"></span>`
	}
	if start := entryWindowStart(windowRows(rows...), frameEntryFirst); start != 14 {
		t.Errorf("start with hidden rows = %d", start)
	}
	// A turn summary at k003 whose closing row (k025) the window keeps pulls
	// the window to k003; one at k001 closing outside the window does not.
	rows[3] = `<div class="entry turnsum" data-entry="KEY" data-turn-key="k025">summary</div>`
	rows[1] = `<div class="entry turnsum" data-entry="KEY" data-turn-key="k001">summary</div>`
	if start := entryWindowStart(windowRows(rows...), frameEntryFirst); start != 3 {
		t.Errorf("start with an outside turn = %d", start)
	}
	rows[0] = `<div class="entry turnsum" data-entry="KEY" data-turn-key="k026">summary</div>`
	if start := entryWindowStart(windowRows(rows...), frameEntryFirst); start != 0 {
		t.Errorf("start with a kept turn at k000 = %d", start)
	}
	if _, ok := windowEntries(windowRows(rows...), frameEntryFirst); ok {
		t.Error("a window reaching the first row was trimmed")
	}
	if _, ok := windowEntries(windowRows(rows[:frameEntryFirst]...), frameEntryFirst); ok {
		t.Error("a conversation within the window was trimmed")
	}
	bad := windowRows(rows[4:]...)
	bad.shell[0] = `<div class="other">`
	if _, ok := windowEntries(bad, frameEntryFirst); ok {
		t.Error("a box without the entries class was trimmed")
	}
}

// frameWindowFixture serves livesession with a 30-topic board (three open
// asks past the window) and 60 more conversation entries.
func frameWindowFixture(t *testing.T, options ...func(*DaemonOptions)) *pageFixture {
	t.Helper()
	f := startPageFixture(t, options...)
	page := windowBoardPage(t, windowBoardState(t, 30, 2, 12, 25), "livesession")
	page.Contacts = []Contact{{Address: "id:boardsession", ReplyID: "boardsession", LastExchange: time.Now()}}
	f.src.setPage("livesession", page)
	entries := make([]wslive.RingEntry, 0, 60)
	for i := 0; i < 30; i++ {
		entries = append(entries,
			wslive.RingEntry{Kind: wslive.RingUser, Origin: wslive.OriginTerminal, Text: fmt.Sprintf("user message %d", i)},
			wslive.RingEntry{Kind: wslive.RingReply, Text: fmt.Sprintf("Reply %d. %s", i, strings.Repeat("The agent explains what it changed and why. ", 6))})
	}
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "livesession")), entries); err != nil {
		t.Fatal(err)
	}
	return f
}

// sharedRender reads the shared render the framed page and its stream use.
func sharedRender(t *testing.T, f *pageFixture, id string) pageRender {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/s/"+id+"?frame=1", nil)
	lang, _ := requestLang(r)
	src := f.d.sessionPageSourceWith(id, lang, requestTheme(r), false)
	page := f.d.cache.acquire(src.key)
	pr, _ := f.d.cache.get(page, src, false)
	f.d.cache.release(src.key, page)
	if pr.err != nil || !pr.ok || pr.regions == nil {
		t.Fatalf("shared render of %s: ok %v err %v", id, pr.ok, pr.err)
	}
	return pr
}

type domCount struct{ elements, topics, stubs, entries int }

func countDOM(t *testing.T, raw string) domCount {
	t.Helper()
	var c domCount
	z := html.NewTokenizer(strings.NewReader(raw))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return c
		case html.StartTagToken, html.SelfClosingTagToken:
			c.elements++
			tag := string(z.Raw())
			if strings.HasPrefix(tag, `<section class="topic"`) {
				c.topics++
				if strings.Contains(tag, "data-wb-stub") {
					c.stubs++
				}
			}
			if strings.Contains(tag, " data-entry=") && !strings.HasPrefix(tag, "<span hidden") {
				c.entries++
			}
		}
	}
}

// TestFrameWindowPage pins the framed page's window end to end and logs its
// before/after size: the page draws the newest frameEntryFirst entries and
// the board's window with stubs, each windowed region keeping the shared
// render's hash (so the stream's first frame sends nothing for it); the
// oldest drawn entry is the history route's cursor, whose first older page
// ends exactly where the window starts; the full page is not windowed.
func TestFrameWindowPage(t *testing.T) {
	f := frameWindowFixture(t)
	code, after := get(t, f.base+"/s/livesession?frame=1")
	if code != http.StatusOK {
		t.Fatalf("frame = %d", code)
	}
	pr := sharedRender(t, f, "livesession")
	win := frameWindowRegions(pr.regions, pr.entries, pr.board, "")
	before := after
	for _, name := range []string{regionBoard, regionEntries} {
		w, full := string(win[name].content()), string(pr.regions[name].content())
		if w == full || !strings.Contains(after, w) || win[name].Hash != pr.regions[name].Hash {
			t.Fatalf("region %s is not windowed in the page", name)
		}
		if !strings.Contains(after, `data-h="`+pr.regions[name].Hash+`"`) {
			t.Errorf("region %s does not advertise the shared hash", name)
		}
		before = strings.Replace(before, w, full, 1)
	}
	b, a := countDOM(t, before), countDOM(t, after)
	bb, ab := countDOM(t, string(pr.regions[regionBoard].content())), countDOM(t, string(win[regionBoard].HTML))
	be, ae := countDOM(t, string(pr.regions[regionEntries].HTML)), countDOM(t, string(win[regionEntries].HTML))
	t.Logf("frame page: %d -> %d bytes, %d -> %d elements", len(before), len(after), b.elements, a.elements)
	t.Logf("board region: %d -> %d bytes, %d -> %d elements, %d topics -> %d whole + %d stubs", len(pr.regions[regionBoard].content()), len(win[regionBoard].HTML), bb.elements, ab.elements, bb.topics, ab.topics-ab.stubs, ab.stubs)
	t.Logf("entries region: %d -> %d bytes, %d -> %d elements, %d -> %d entries", len(pr.regions[regionEntries].HTML), len(win[regionEntries].HTML), be.elements, ae.elements, be.entries, ae.entries)
	asksPast := 0
	for _, key := range pr.board.order[frameBoardSpan:] {
		h := pr.board.topics[key].HTML
		if strings.Contains(h[:strings.Index(h, ">")], `data-open-asks="true"`) {
			asksPast++
		}
	}
	if asksPast == 0 || a.topics != 30 || a.stubs != 30-frameBoardSpan-asksPast || b.stubs != 0 || ae.entries != frameEntryFirst || be.entries != wslive.RingCap {
		t.Errorf("page draws %d topics (%d stubs, full %d), %d entries (full %d)", a.topics, a.stubs, b.stubs, ae.entries, be.entries)
	}
	if len(after) >= len(before)*2/3 {
		t.Errorf("window saves too little: %d of %d bytes", len(after), len(before))
	}
	// Cursor continuity: the history page before the oldest drawn entry
	// holds exactly the rows the window left out.
	oldest := pr.entries.order[len(pr.entries.order)-frameEntryFirst]
	if !strings.Contains(after, `data-trimmed="`+strconv.Itoa(wslive.RingCap-frameEntryFirst)+`"><div`) {
		t.Error("entries box lacks data-trimmed")
	}
	older := getHistory(t, f.base+"/s/livesession/history?n=50&before="+url.QueryEscape(oldest))
	for _, key := range pr.entries.order[:len(pr.entries.order)-frameEntryFirst] {
		if !strings.Contains(older.HTML, `data-entry="`+key+`"`) {
			t.Errorf("history before the window lacks %s", key)
		}
	}
	if strings.Contains(older.HTML, `data-entry="`+oldest+`"`) {
		t.Error("history before the window repeats its oldest entry")
	}
	// The unframed shell and the history route are not windowed.
	if _, shell := get(t, f.base+"/s/livesession"); strings.Contains(shell, `data-wb-stub="1"`) || strings.Contains(shell, `data-trimmed="`) {
		t.Error("the unframed page is windowed")
	}
}

type boardTopicsJSON struct {
	Topics []struct {
		Name string `json:"name"`
		Hash string `json:"hash"`
		HTML string `json:"html"`
	} `json:"topics"`
}

// TestBoardTopicsRoute pins the stub fill route: the named topics as the
// shared render holds them (data-th hash, whole section) in board order, a
// name the board lacks left out; a request without names or with too many is
// refused, an unknown session is not found, writes are not allowed, and a
// LAN viewer needs the token like the page itself.
func TestBoardTopicsRoute(t *testing.T) {
	f := frameWindowFixture(t, lanMode)
	local := viewer{peer: "127.0.0.1:3456", host: "localhost", localCookie: true}
	lan := viewer{peer: "192.168.1.23:3456", host: "192.168.1.2", cookie: readLANToken(t, f.dir)}
	pr := sharedRender(t, f, "livesession")
	k1, k2 := pr.board.order[20], pr.board.order[9]
	for _, v := range []viewer{local, lan} {
		rec := serve(f.d, v, http.MethodGet, "/s/livesession/board/topics?name="+url.QueryEscape(k1)+"&name=missing&name="+url.QueryEscape(k2), "")
		var ans boardTopicsJSON
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &ans) != nil || len(ans.Topics) != 2 {
			t.Fatalf("topics: %d %.300s", rec.Code, rec.Body.String())
		}
		for i, key := range []string{k2, k1} {
			want := pr.board.topics[key]
			if got := ans.Topics[i]; got.Name != key || got.Hash != want.Hash || got.HTML != want.HTML || strings.Contains(got.HTML, "data-wb-stub") {
				t.Errorf("topic %d = %s %s, want %s %s", i, got.Name, got.Hash, key, want.Hash)
			}
		}
		if rec.Header().Get("ETag") == "" {
			t.Error("answer has no ETag")
		}
	}
	tooMany := "/s/livesession/board/topics?" + strings.Repeat("name=x&", topicHistoryMax+1)
	for _, tc := range []struct {
		method, path string
		v            viewer
		status       int
	}{
		{http.MethodGet, "/s/livesession/board/topics", local, http.StatusBadRequest},
		{http.MethodGet, tooMany, local, http.StatusBadRequest},
		{http.MethodGet, "/s/nosuchsession/board/topics?name=a", local, http.StatusNotFound},
		{http.MethodPost, "/s/livesession/board/topics?name=a", local, http.StatusMethodNotAllowed},
		{http.MethodGet, "/s/livesession/board/topics?name=a", viewer{peer: lan.peer, host: lan.host}, http.StatusUnauthorized},
	} {
		if rec := serve(f.d, tc.v, tc.method, tc.path, ""); rec.Code != tc.status {
			t.Errorf("%s %s = %d, want %d: %s", tc.method, tc.path, rec.Code, tc.status, rec.Body.String())
		}
	}
	// Only names the board lacks: an empty list.
	rec := serve(f.d, local, http.MethodGet, "/s/livesession/board/topics?name=missing", "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"topics":[]}` {
		t.Errorf("missing topic: %d %q", rec.Code, rec.Body.String())
	}
	// A failed read keeps the last good render (pageCache.get): it is served,
	// the stub fills; with no render behind it the read is unavailable, and
	// a session that is gone is not found.
	stale := pr
	stale.err = fmt.Errorf("store busy")
	if code, raw := boardTopicsAnswer(stale, []string{k1}); code != http.StatusOK || !strings.Contains(string(raw), `"name":`+strconv.Quote(k1)) {
		t.Errorf("a failed read over a good render = %d %.200s, want the cached topic", code, raw)
	}
	for _, tc := range []struct {
		pr   pageRender
		want int
	}{
		{pageRender{ok: true, err: fmt.Errorf("store busy")}, http.StatusServiceUnavailable},
		{pageRender{err: fmt.Errorf("store busy")}, http.StatusServiceUnavailable},
		{pageRender{}, http.StatusNotFound},
		{pageRender{ok: true}, http.StatusNotFound},
	} {
		if code, _ := boardTopicsAnswer(tc.pr, []string{k1}); code != tc.want {
			t.Errorf("answer to ok %v err %v regions %v = %d, want %d", tc.pr.ok, tc.pr.err, tc.pr.regions != nil, code, tc.want)
		}
	}
}
