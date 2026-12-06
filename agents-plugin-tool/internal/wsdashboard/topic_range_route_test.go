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
	frames template.HTML
}

func (s *rangeRouteFake) ReadTopicRange(reg Registration, lang, name string, q TopicRangeQuery) (TopicRange, bool) {
	s.query = q
	if reg.ReplyID != "boardsession" {
		return TopicRange{}, false
	}
	out := TopicRange{Topic: name, Incarnation: "instance", Revision: 23}
	if name == "missing" || q.Before && q.Cursor == 0 {
		return out, true
	}
	first, last := 10, 20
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
