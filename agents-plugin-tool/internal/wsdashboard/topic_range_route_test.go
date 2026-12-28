package wsdashboard

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

type rangeRouteFake struct {
	*pageFake
	query  TopicRangeQuery
	calls  int
	frames template.HTML
}

func (s *rangeRouteFake) ReadTopicRange(reg Registration, lang, name string, q TopicRangeQuery) (TopicRange, bool) {
	s.query, s.calls = q, s.calls+1
	if reg.ReplyID != "boardsession" || name == "stale" {
		return TopicRange{}, false
	}
	out := TopicRange{Topic: name, Incarnation: "instance", Revision: 23}
	if name == "missing" || q.Before && q.Cursor == 0 {
		return out, true
	}
	first, last := 10, 20
	if q.FoldFirst > 0 {
		first, last = q.FoldFirst, q.FoldLast
		out.Fold = &TopicRangeFold{First: fmt.Sprint("e", first), Last: fmt.Sprint("e", last)}
	}
	out.FirstSeq, out.LastSeq = &first, &last
	out.Remaining = 9
	out.RowsHTML = template.HTML(fmt.Sprintf("<div>rows %d %s</div>", q.Limit, lang))
	if s.frames != "" {
		out.RowsHTML = s.frames
	}
	return out, true
}

func TestTopicRangeRouteValidationAndEnvelope(t *testing.T) {
	f := startPageFixture(t)
	fake := &rangeRouteFake{pageFake: f.src}
	d := &Daemon{source: agentSessions{inner: fake}, index: f.d.index}
	request := func(id, query string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("GET", "/s/"+id+"/topic?"+query, nil)
		w := httptest.NewRecorder()
		d.handleTopicHistory(w, r, id)
		return w
	}
	for _, q := range []string{
		"name=x&before=1&after=2", "name=x&before=-1", "name=x&before=x", "name=x&after=1.5", "name=x&before=",
		"name=x&before=1&limit=x", "name=x&limit=3", "name=x&target=e1&before=4",
		"name=x&name=y&before=2", "name=x&before=1&before=2", "name=x&after=2&limit=1&limit=2",
		"name=x&before=4&tail=3", "name=x&before=4&entry=e1", "before=1", "name=&after=0",
	} {
		if w := request("boardsession", q); w.Code != 400 {
			t.Errorf("%s => %d %s", q, w.Code, w.Body.String())
		}
	}
	for _, test := range []struct {
		q    string
		want TopicRangeQuery
	}{
		{"name=x&before=100", TopicRangeQuery{Before: true, Cursor: 100, Limit: 50}},
		{"name=x&after=0&limit=0", TopicRangeQuery{Cursor: 0, Limit: 1}},
		{"name=x&after=0&limit=-4", TopicRangeQuery{Cursor: 0, Limit: 1}},
		{"name=x&after=9&limit=999", TopicRangeQuery{Cursor: 9, Limit: 200}},
	} {
		w := request("boardsession", test.q)
		if w.Code != 200 || fake.query != test.want {
			t.Fatalf("%s => %d query %+v", test.q, w.Code, fake.query)
		}
		var ans map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &ans); err != nil {
			t.Fatal(err)
		}
		if len(ans) != 7 || ans["topic"] != "x" || ans["incarnation"] != "instance" || ans["revision"] != float64(23) || ans["first_seq"] != float64(10) || ans["last_seq"] != float64(20) || ans["remaining"] != float64(9) {
			t.Fatalf("envelope %v", ans)
		}
		r := httptest.NewRequest("GET", "/topic?"+test.q, nil)
		r.Header.Set("If-None-Match", w.Header().Get("ETag"))
		again := httptest.NewRecorder()
		d.handleTopicHistory(again, r, "boardsession")
		if again.Code != 304 || again.Body.Len() != 0 || w.Header().Get("Cache-Control") != "private, no-cache" {
			t.Fatal("revalidation changed")
		}
	}
	for _, q := range []string{"name=missing&before=100", "name=x&before=0"} {
		w := request("boardsession", q)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"rows_html":"","first_seq":null,"last_seq":null,"remaining":0`) {
			t.Fatal(w.Body.String())
		}
	}
	if w := request("absent", "name=x&after=0"); w.Code != 404 {
		t.Fatal(w.Code)
	}
	if w := request("livesession", "name=x&after=0"); w.Code != 404 {
		t.Fatal(w.Code)
	}
	if _, ok := (agentSessions{inner: fake}).ReadTopicRange(Registration{Agent: true}, "", "x", TopicRangeQuery{}); ok {
		t.Fatal("agent conversation has a board")
	}
}

// rangeRoute serves the topic route over a fake source, so a test can see
// exactly which queries reach a board.
func rangeRoute(t *testing.T) (*rangeRouteFake, func(id, query, etag string) *httptest.ResponseRecorder) {
	t.Helper()
	f := startPageFixture(t)
	fake := &rangeRouteFake{pageFake: f.src}
	d := &Daemon{source: agentSessions{inner: fake}, index: f.d.index}
	return fake, func(id, query, etag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/s/"+id+"/topic?"+query, nil)
		if etag != "" {
			r.Header.Set("If-None-Match", etag)
		}
		w := httptest.NewRecorder()
		d.handleTopicHistory(w, r, id)
		return w
	}
}

func TestTopicRangeRouteRejectsMalformedStubAndFoldQueries(t *testing.T) {
	fake, request := rangeRoute(t)
	const pair = "name=x&fold=e10&through=e20"
	for _, group := range []struct {
		body    string
		queries []string
	}{
		{"invalid topic range", []string{
			"name=x&before=9&stubs=", "name=x&before=9&stubs=0", "name=x&before=9&stubs=true", "name=x&before=9&stubs=01",
			"name=x&before=9&stubs=1&stubs=1", "name=x&stubs=1", "name=x&stubs=1&limit=5", "name=x&before=9&after=2&stubs=1",
			"name=x&before=-1&stubs=1", "name=x&before=9&limit=x&stubs=1", "name=x&target=e1&before=9&stubs=1",
			"before=9&stubs=1", "name=&before=9&stubs=1", "name=x&name=y&before=9&stubs=1",
			// Both opt-ins at once, valid or empty.
			pair + "&before=21&limit=200&stubs=1", pair + "&before=21&limit=200&stubs=", "name=x&before=21&limit=200&stubs=1&fold=",
			// Exactly one nonempty pair of canonical entry IDs, in order.
			"name=x&fold=e10&before=21&limit=200", "name=x&through=e20&before=21&limit=200", "name=x&fold=e10&through=e20",
			"name=x&fold=&through=e20&before=21&limit=200", "name=x&fold=e10&through=&before=1&limit=200", "name=x&fold=&through=&before=1&limit=200",
			pair + "&fold=e10&before=21&limit=200", pair + "&through=e20&before=21&limit=200",
			"name=x&fold=e0&through=e20&before=21&limit=200", "name=x&fold=e010&through=e20&before=21&limit=200",
			"name=x&fold=10&through=20&before=21&limit=200", "name=x&fold=E10&through=e20&before=21&limit=200",
			"name=x&fold=e10%20&through=e20&before=21&limit=200", "name=x&fold=e-1&through=e20&before=21&limit=200",
			"name=x&fold=ask:1&through=e20&before=21&limit=200", "name=x&fold=e10&through=e12345678901&before=12345678902&limit=200",
			"name=x&fold=e20&through=e10&before=11&limit=200",
			// The cursor is the one an older server needs to end its page at the fold.
			pair + "&limit=200", pair + "&after=9&limit=200", pair + "&after=21&limit=200", pair + "&before=21&after=9&limit=200",
			pair + "&before=20&limit=200", pair + "&before=22&limit=200", pair + "&before=021&limit=200", pair + "&before=%2B21&limit=200",
			pair + "&before=&limit=200", pair + "&before=21&before=21&limit=200",
			pair + "&before=21", pair + "&before=21&limit=", pair + "&before=21&limit=199", pair + "&before=21&limit=999",
			pair + "&before=21&limit=0200", pair + "&before=21&limit=%2B200", pair + "&before=21&limit=200&limit=200",
			pair + "&before=21&limit=200&target=e10", pair + "&before=21&limit=200&name=y",
			"fold=e10&through=e20&before=21&limit=200", "name=&fold=e10&through=e20&before=21&limit=200",
		}},
		// Hydration owns every mixed request, even one with empty values.
		{"invalid topic hydration", []string{
			"name=x&tail=5&stubs=1", "name=x&tail=5&stubs=", "name=x&tail=5&fold=e10", "name=x&tail=5&fold=", "name=x&tail=5&through=e20", "name=x&tail=&through=",
			"name=x&entry=e10&stubs=1", "name=x&entry=e10&fold=e10", "name=x&entry=e10&through=e20", "name=x&entry=&stubs=1",
			"name=x&tail=5&before=9&stubs=1", "name=x&entry=e10&before=9&stubs=1",
			pair + "&before=21&limit=200&tail=5", pair + "&before=21&limit=200&entry=e10",
		}},
	} {
		for _, q := range group.queries {
			// A malformed request is refused before the session is looked up.
			for _, id := range []string{"boardsession", "absent"} {
				if w := request(id, q, ""); w.Code != 400 || strings.TrimSpace(w.Body.String()) != group.body {
					t.Errorf("%s %s => %d %s", id, q, w.Code, w.Body.String())
				}
			}
		}
	}
	if fake.calls != 0 {
		t.Fatalf("malformed requests read a board %d times, last %+v", fake.calls, fake.query)
	}
}

func TestTopicRangeRouteServesStubsAndFolds(t *testing.T) {
	fake, request := rangeRoute(t)
	const fold = "name=x&fold=e10&through=e20&before=21&limit=200"
	etags := map[string]bool{}
	for _, test := range []struct {
		q, fold     string
		want        TopicRangeQuery
		first, last int
	}{
		{"name=x&before=21&limit=200", "", TopicRangeQuery{Before: true, Cursor: 21, Limit: 200}, 10, 20},
		{"name=x&before=100&stubs=1", "", TopicRangeQuery{Before: true, Cursor: 100, Limit: 50, Stubs: true}, 10, 20},
		{"name=x&after=0&limit=7&stubs=1", "", TopicRangeQuery{Limit: 7, Stubs: true}, 10, 20},
		{"name=x&after=9&limit=999&stubs=1", "", TopicRangeQuery{Cursor: 9, Limit: 200, Stubs: true}, 10, 20},
		{fold, `"fold":{"first":"e10","last":"e20"}`, TopicRangeQuery{Before: true, Cursor: 21, Limit: 200, FoldFirst: 10, FoldLast: 20}, 10, 20},
		{"name=x&fold=e7&through=e7&before=8&limit=200", `"fold":{"first":"e7","last":"e7"}`, TopicRangeQuery{Before: true, Cursor: 8, Limit: 200, FoldFirst: 7, FoldLast: 7}, 7, 7},
	} {
		calls := fake.calls
		w := request("boardsession", test.q, "")
		if w.Code != 200 || fake.query != test.want || fake.calls != calls+1 {
			t.Fatalf("%s => %d query %+v calls %d", test.q, w.Code, fake.query, fake.calls-calls)
		}
		var ans map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &ans); err != nil {
			t.Fatal(err)
		}
		keys := 7
		if test.fold != "" {
			keys = 8
		}
		_, marked := ans["fold"]
		if len(ans) != keys || marked != (test.fold != "") || !strings.Contains(w.Body.String(), test.fold) ||
			string(ans["first_seq"]) != fmt.Sprint(test.first) || string(ans["last_seq"]) != fmt.Sprint(test.last) {
			t.Fatalf("%s envelope %s", test.q, w.Body.String())
		}
		etag := w.Header().Get("ETag")
		if again := request("boardsession", test.q, etag); etag == "" || again.Code != 304 || again.Body.Len() != 0 {
			t.Fatalf("%s did not revalidate: %q %d", test.q, etag, again.Code)
		}
		etags[etag] = true
	}
	if len(etags) < 3 {
		t.Fatalf("different answers share a tag: %v", etags)
	}
	if w := request("boardsession", "name=missing&before=9&stubs=1", ""); w.Code != 200 || strings.Contains(w.Body.String(), `"fold"`) ||
		!strings.Contains(w.Body.String(), `"rows_html":"","first_seq":null,"last_seq":null,"remaining":0`) {
		t.Fatalf("empty stub page %d %s", w.Code, w.Body.String())
	}
	for _, test := range []struct{ id, q, body string }{
		{"boardsession", strings.Replace(fold, "name=x", "name=stale", 1), "unknown topic fold"},
		{"absent", fold, "unknown topic fold"},
		{"livesession", fold, "unknown topic fold"},
		{"absent", "name=x&before=9&stubs=1", "unknown session"},
		{"livesession", "name=x&before=9&stubs=1", "unknown session"},
	} {
		if w := request(test.id, test.q, ""); w.Code != 404 || strings.TrimSpace(w.Body.String()) != test.body {
			t.Errorf("%s %s => %d %s", test.id, test.q, w.Code, w.Body.String())
		}
	}
	calls := fake.calls
	if _, ok := (agentSessions{inner: fake}).ReadTopicRange(Registration{Agent: true, ReplyID: "boardsession"}, "", "x", TopicRangeQuery{Stubs: true}); ok || fake.calls != calls {
		t.Fatal("agent conversation has a board")
	}
}

func TestTopicRangeLegacyWireIdentity(t *testing.T) {
	f := startPageFixture(t)
	f.src.mu.Lock()
	f.src.boards["boardsession"] = closedTopicsBoard(2)
	f.src.mu.Unlock()
	fake := &rangeRouteFake{pageFake: f.src}
	d := &Daemon{source: agentSessions{inner: fake}, index: f.d.index}
	session, _ := f.d.index.Session("boardsession")
	for _, query := range []string{"name=c1&name=c2", "target=e999"} {
		r := httptest.NewRequest("GET", "/topic?"+query, nil)
		w := httptest.NewRecorder()
		d.handleTopicHistory(w, r, "boardsession")
		names, target := r.URL.Query()["name"], r.URL.Query().Get("target")
		frags, ok := f.src.ReadTopicHistory(session.Registration, "en", names, target)
		if !ok {
			t.Fatal("fixture board")
		}
		type fragment struct {
			Name string `json:"name"`
			HTML string `json:"html"`
		}
		expected := struct {
			Topics []fragment `json:"topics"`
		}{Topics: []fragment{}}
		for _, fr := range frags {
			expected.Topics = append(expected.Topics, fragment{fr.Name, string(wswhiteboard.ThemeFrames(fr.HTML, requestTheme(r)))})
		}
		raw, _ := json.Marshal(expected)
		if w.Code != 200 || w.Body.String() != string(raw) {
			t.Fatalf("legacy %s bytes changed\n%.400s\n%.400s", query, w.Body.String(), raw)
		}
	}
}

func TestTopicRangeThemePerRequest(t *testing.T) {
	f := startPageFixture(t)
	fake := &rangeRouteFake{pageFake: f.src, frames: template.HTML(`<div data-srcdoc="&lt;!DOCTYPE html&gt;&lt;html&gt;body"></div>`)}
	d := &Daemon{source: agentSessions{inner: fake}, index: f.d.index}
	for _, theme := range []string{"light", "dark"} {
		r := httptest.NewRequest("GET", "/topic?name=x&before=99", nil)
		r.AddCookie(&http.Cookie{Name: themeCookie, Value: theme})
		w := httptest.NewRecorder()
		d.handleTopicHistory(w, r, "boardsession")
		var out TopicRange
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(out.RowsHTML), "data-theme=&#34;"+theme+"&#34;") {
			t.Fatalf("unthemed %s", out.RowsHTML)
		}
	}
	if strings.Contains(string(fake.frames), "data-theme") {
		t.Fatal("source cache was themed")
	}
}
