package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// TestBoardWindowStart pins the anchor-first window's placement: centered on
// the anchor's topic, clamped to the board at either end, and the first
// window for an empty or unknown anchor (today's window, T0).
func TestBoardWindowStart(t *testing.T) {
	board := &boardTopics{}
	for i := 0; i < 30; i++ {
		board.order = append(board.order, "k"+string(rune('a'+i/10))+string(rune('0'+i%10)))
	}
	n := frameBoardSpan
	for _, tc := range []struct {
		anchor string
		want   int
	}{
		{"", 0},
		{"unknown", 0},
		{board.order[15], 15 - n/2},
		{board.order[1], 0},
		{board.order[n/2], 0},
		{board.order[29], 30 - n},
		{board.order[27], 30 - n},
	} {
		got := boardWindowStart(board, tc.anchor, n)
		if got != tc.want {
			t.Errorf("anchor %q: start %d, want %d", tc.anchor, got, tc.want)
		}
		if i := indexOf(board.order, tc.anchor); i >= 0 && (i < got || i >= got+n) {
			t.Errorf("anchor %q at %d outside window [%d, %d)", tc.anchor, i, got, got+n)
		}
	}
	if boardWindowStart(nil, "x", n) != 0 {
		t.Error("nil board")
	}
	short := &boardTopics{order: []string{"a", "b", "c"}}
	if got := boardWindowStart(short, "c", n); got != 0 {
		t.Errorf("a board within the window starts at %d", got)
	}
}

func indexOf(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}

// anchorWindowCheck asserts the windowed board holds [start, start+n) and
// every open-ask or small topic whole, every other topic as its stub, with
// the shared render's hash and topic order kept.
func anchorWindowCheck(t *testing.T, full, win renderedRegion, board *boardTopics, start int) {
	t.Helper()
	if win.Hash != full.Hash {
		t.Fatalf("windowed hash %q, full %q", win.Hash, full.Hash)
	}
	split := splitBoardTopics(string(win.HTML))
	if split == nil || strings.Join(split.order, ",") != strings.Join(board.order, ",") {
		t.Fatal("windowed board does not split into the board's topics")
	}
	for i, key := range board.order {
		whole, got := board.topics[key].HTML, split.topics[key].HTML
		_, canStub := topicStub(whole)
		stub := strings.Contains(got, `data-wb-stub="1"`)
		if want := (i < start || i >= start+frameBoardSpan) && canStub; stub != want {
			t.Errorf("topic %d %s: stub %v, want %v", i, key, stub, want)
		}
		if !stub && got != whole {
			t.Errorf("topic %s is not served whole", key)
		}
	}
}

// TestFrameWindowAnchor pins the anchor-first board window: a middle, a
// near-start, and a near-end anchor each draw the frameBoardSpan topics
// around the anchor whole, open-ask and small topics whole wherever they
// stand, the rest as stubs; a missing or unknown anchor draws today's first
// window byte for byte. The shared render is never changed.
func TestFrameWindowAnchor(t *testing.T) {
	st := windowBoardState(t, 31, 2, 12, 25)
	page := windowBoardPage(t, st, "boardsession")
	view := SessionView{ReplyID: "boardsession", HasBoard: true, Board: page.Board.Board, BoardUnits: page.BoardUnits}
	regions, err := renderSessionRegions(view, nil)
	if err != nil {
		t.Fatal(err)
	}
	board := page.BoardUnits.rendered("").topics
	total := len(board.order)
	if total != 31 {
		t.Fatalf("board holds %d topics", total)
	}
	snapshot := string(regions[regionBoard].content())
	base := frameWindowRegions(regions, nil, board, "")
	for _, tc := range []struct {
		name  string
		at    int
		start int
	}{
		{"middle", 16, 16 - frameBoardSpan/2},
		{"near start", 1, 0},
		{"near end", total - 1, total - frameBoardSpan},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := frameWindowRegions(regions, nil, board, board.order[tc.at])
			anchorWindowCheck(t, regions[regionBoard], out[regionBoard], board, tc.start)
			whole := board.topics[board.order[tc.at]].HTML
			if !strings.Contains(string(out[regionBoard].HTML), whole) {
				t.Error("the anchor topic is not whole")
			}
			for _, key := range board.order {
				h := board.topics[key].HTML
				if strings.Contains(h[:strings.Index(h, ">")], `data-open-asks="true"`) && !strings.Contains(string(out[regionBoard].HTML), h) {
					t.Errorf("open-ask topic %s is not whole", key)
				}
			}
		})
	}
	// A small body (under frameStubMinBody) far from the anchor stays whole.
	head := `<div class="tophead"><span class="tname">t</span></div>`
	small := &boardTopics{topics: map[string]boardTopic{}}
	var raw strings.Builder
	raw.WriteString(`<div class="board">`)
	for i := 0; i < 20; i++ {
		key := "s" + string(rune('a'+i))
		body := strings.Repeat("x", frameStubMinBody+10)
		if i == 0 {
			body = "small"
		}
		sec := `<section class="topic" data-topic="` + key + `" data-th="h">` + head + `<div>` + body + `</div></section>`
		small.order = append(small.order, key)
		small.topics[key] = boardTopic{HTML: sec}
		raw.WriteString(sec)
	}
	raw.WriteString(`</div>`)
	s, ok := windowBoard(raw.String(), small, boardWindowStart(small, "sp", frameBoardSpan), frameBoardSpan)
	if !ok || !strings.Contains(s, small.topics["sa"].HTML) || strings.Contains(s, small.topics["sb"].HTML) || !strings.Contains(s, small.topics["sp"].HTML) {
		t.Errorf("small-body window: ok %v", ok)
	}
	anchorWindowCheck(t, regions[regionBoard], base[regionBoard], board, 0)
	for _, anchor := range []string{"unknown", "topic-", `"><script>`} {
		if got := frameWindowRegions(regions, nil, board, anchor); got[regionBoard] != base[regionBoard] {
			t.Errorf("anchor %q changed the default window", anchor)
		}
	}
	if string(regions[regionBoard].content()) != snapshot {
		t.Error("windowing changed the shared render")
	}
}

// TestFrameWindowAnchorPage pins the route end to end: ?anchor= centers the
// framed page's board window, an absent or unknown anchor serves today's
// page, and anchored requests leave the shared render (the stream's
// baseline, held for every later request) and its hashes canonical: a plain
// request after an anchored one is served exactly as before it.
func TestFrameWindowAnchorPage(t *testing.T) {
	f := frameWindowFixture(t)
	pr := sharedRender(t, f, "livesession")
	before := string(pr.regions[regionBoard].content())
	code, plain := get(t, f.base+"/s/livesession?frame=1")
	if code != http.StatusOK {
		t.Fatalf("frame = %d", code)
	}
	at := 20
	anchor := pr.board.order[at]
	code, anchored := get(t, f.base+"/s/livesession?frame=1&anchor="+url.QueryEscape(anchor))
	if code != http.StatusOK {
		t.Fatalf("anchored frame = %d", code)
	}
	start := at - frameBoardSpan/2
	win := frameWindowRegions(pr.regions, pr.entries, pr.board, anchor)
	if !strings.Contains(anchored, string(win[regionBoard].HTML)) || !strings.Contains(anchored, `data-h="`+pr.regions[regionBoard].Hash+`"`) {
		t.Fatal("anchored page does not carry the anchored window under the shared hash")
	}
	if !strings.Contains(anchored, pr.board.topics[anchor].HTML) || strings.Contains(plain, pr.board.topics[anchor].HTML) {
		t.Error("the anchor's topic is whole only on the anchored page")
	}
	first := pr.board.order[0]
	if strings.Contains(anchored, pr.board.topics[first].HTML) || !strings.Contains(plain, pr.board.topics[first].HTML) {
		t.Error("the first topic is whole only on the plain page")
	}
	anchorWindowCheck(t, pr.regions[regionBoard], win[regionBoard], pr.board, start)
	for _, q := range []string{"", "&anchor=", "&anchor=nosuchtopic"} {
		if _, again := get(t, f.base+"/s/livesession?frame=1"+q); stripNonces(again) != stripNonces(plain) {
			t.Errorf("request %q after an anchored one differs from the plain page", q)
		}
	}
	// The swap fragment windows as the page does, ?anchor= included.
	_, _, body := fetchFragment(t, http.MethodGet, f.base+"/s/livesession/fragment?anchor="+url.QueryEscape(anchor))
	var fr fragmentAnswer
	if err := json.Unmarshal([]byte(body), &fr); err != nil {
		t.Fatal(err)
	}
	if got := fr.Regions[regionBoard]; got.H != pr.regions[regionBoard].Hash || stripNonces(got.HTML) != stripNonces(string(win[regionBoard].HTML)) {
		t.Error("the anchored fragment does not carry the anchored window under the shared hash")
	}
	after := sharedRender(t, f, "livesession")
	if string(after.regions[regionBoard].content()) != before || after.regions[regionBoard].Hash != pr.regions[regionBoard].Hash {
		t.Error("an anchored request changed the shared render")
	}
}

// stripNonces drops per-response CSP nonces so two renders of one page
// compare equal.
func stripNonces(s string) string {
	var b strings.Builder
	for {
		i := strings.Index(s, `nonce="`)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i+7])
		s = s[i+7:]
		if j := strings.Index(s, `"`); j >= 0 {
			s = s[j:]
		}
	}
}
