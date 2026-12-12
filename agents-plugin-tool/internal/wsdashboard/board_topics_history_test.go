package wsdashboard

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

type boardTopicsColdSource struct {
	*pageFake
	coldMu    sync.Mutex
	coldNames [][]string
	fail      bool
}

func (s *boardTopicsColdSource) view(reg Registration, lang string, closed *wswhiteboard.ClosedWindow) wswhiteboard.View {
	s.mu.Lock()
	st := s.boards[reg.ReplyID]
	s.mu.Unlock()
	view := wswhiteboard.BuildView(st, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull, ReplyID: reg.ReplyID, LazyHistory: true, Closed: closed})
	view.Lang = lang
	return view
}

func (s *boardTopicsColdSource) ReadClosedTopics(reg Registration, lang string, from, n int) (template.HTML, bool) {
	raw, err := wswhiteboard.RenderClosedTopics(s.view(reg, lang, &wswhiteboard.ClosedWindow{From: from, N: n}))
	return raw, err == nil
}

func (s *boardTopicsColdSource) ReadTopicTail(reg Registration, lang string, names []string, limit int) ([]wswhiteboard.TopicFragment, bool) {
	s.coldMu.Lock()
	s.coldNames = append(s.coldNames, append([]string(nil), names...))
	fail := s.fail
	s.coldMu.Unlock()
	if fail {
		return nil, false
	}
	if limit != wswhiteboard.DisplayTail {
		panic("unexpected display tail")
	}
	frags, err := wswhiteboard.RenderTopicTailFragmentsReuse(s.view(reg, lang, nil), names, nil)
	return frags, err == nil
}

func TestBoardTopicsRestoresClosedBeyondMainWindow(t *testing.T) {
	var source *boardTopicsColdSource
	f := startPageFixture(t, func(o *DaemonOptions) {
		source = &boardTopicsColdSource{pageFake: o.Sessions.(*pageFake)}
		o.Sessions = source
	})
	st := closedTopicsBoard(35)
	// Exercise a real lazy gap: full-history rendering would produce a different
	// data-th from /closed and be rejected by the stub client.
	for i := 1; i <= 75; i++ {
		st.Topics[0].Entries = append(st.Topics[0].Entries, wswhiteboard.Entry{ID: fmt.Sprintf("e%d", i), Kind: wswhiteboard.EntryAgent, Text: fmt.Sprintf("old row %d", i), At: "2026-12-13T00:00:00Z"})
	}
	source.mu.Lock()
	source.boards["boardsession"] = st
	source.mu.Unlock()
	regions, units, err := wswhiteboard.RenderRegionsWithTopics(source.view(Registration{ReplyID: "boardsession"}, "en", nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	source.setPage("boardsession", PageContent{HasBoard: true, Seq: st.Seq, Board: regions, BoardUnits: NewBoardUnits(units)})
	f.d.index.Nudge("boardsession", f.project)
	f.d.index.Settle()
	pr := sharedRender(t, f, "boardsession")
	if len(pr.board.order) != 30 || pr.board.topics["c1"].HTML != "" {
		t.Fatal("fixture did not cap the initial closed window")
	}
	local := viewer{peer: "127.0.0.1:3456", host: "localhost", localCookie: true}
	closed := serve(f.d, local, http.MethodGet, "/s/boardsession/closed?from=30", "")
	var page struct {
		HTML string `json:"html"`
	}
	if closed.Code != 200 || json.Unmarshal(closed.Body.Bytes(), &page) != nil {
		t.Fatalf("closed: %d %s", closed.Code, closed.Body.String())
	}
	older := splitBoardTopics(strings.TrimSuffix(strings.TrimPrefix(page.HTML, `<div class="closed-page">`), `</div>`))
	if older == nil || older.topics["c1"].Hash == "" {
		t.Fatal("closed page omitted c1")
	}
	request := func(query, etag string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/s/boardsession/board/topics?"+query, nil)
		r.Header.Set("If-None-Match", etag)
		w := httptest.NewRecorder()
		f.d.handleBoardTopics(w, r, "boardsession")
		return w
	}
	decode := func(w *httptest.ResponseRecorder) boardTopicsJSON {
		t.Helper()
		var ans boardTopicsJSON
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &ans) != nil {
			t.Fatalf("topics: %d %s", w.Code, w.Body.String())
		}
		return ans
	}
	warm := decode(request("name=c35", ""))
	if len(warm.Topics) != 1 {
		t.Fatal("warm topic missing")
	}
	source.coldMu.Lock()
	calls := len(source.coldNames)
	source.coldMu.Unlock()
	if calls != 0 {
		t.Fatalf("warm request made %d cold reads", calls)
	}
	w := request("name=c1&name=c35&name=c1&name=absent", "")
	ans := decode(w)
	if len(ans.Topics) != 2 || ans.Topics[0].Name != "c35" || ans.Topics[1].Name != "c1" {
		t.Fatalf("mixed response = %+v", ans.Topics)
	}
	got, want := ans.Topics[1], older.topics["c1"]
	if got.Hash != want.Hash || got.HTML != want.HTML || !strings.Contains(got.HTML, "data-lazy") {
		t.Fatal("restored c1 differs from its paginated lazy HTML/hash")
	}
	source.coldMu.Lock()
	names := source.coldNames[0]
	source.coldMu.Unlock()
	if !reflect.DeepEqual(names, []string{"c1", "absent"}) {
		t.Fatalf("unbounded or duplicate cold selection: %v", names)
	}
	if pr.board.topics["c1"].HTML != "" || len(pr.board.order) != 30 {
		t.Fatal("cold request mutated the shared render")
	}
	etag := w.Header().Get("ETag")
	if etag == "" || request("name=c1&name=c35&name=c1&name=absent", etag).Code != http.StatusNotModified {
		t.Fatal("cold response does not revalidate")
	}
	one, two := request("name=c1", ""), request("name=c2", "")
	if one.Header().Get("ETag") == two.Header().Get("ETag") {
		t.Fatal("different cold selections share an ETag/cache entry")
	}
	if a := decode(two); len(a.Topics) != 1 || a.Topics[0].Name != "c2" {
		t.Fatal("wrong cached cold response")
	}
	source.coldMu.Lock()
	source.fail = true
	source.coldMu.Unlock()
	if ans := decode(request("name=c1&name=c35", "")); len(ans.Topics) != 1 || ans.Topics[0].Name != "c35" {
		t.Fatal("unavailable history must preserve the warm response and omit unresolved names")
	}
	if w := request("name=c35", ""); w.Code != http.StatusOK {
		t.Fatalf("cold failure affected warm path: %d", w.Code)
	}
}
